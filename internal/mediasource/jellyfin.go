package mediasource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const KindJellyfin Kind = "jellyfin"

// AddJellyfinWithPassword returns ErrAlreadyAdded or the jellyfin.Client errors when the server cannot be added. The password is not kept.
func (s *Service) AddJellyfinWithPassword(ctx context.Context, userID int64, rawURL, username, password string) (MediaSource, error) {
	serverURL, err := s.checkNewJellyfin(ctx, userID, rawURL)
	if err != nil {
		return MediaSource{}, err
	}
	if strings.TrimSpace(username) == "" {
		return MediaSource{}, jellyfin.ErrWrongCredentials
	}
	signIn, err := s.jellyfin.client.SignInWithPassword(ctx, serverURL, uuid.NewString(), username, password)
	if err != nil {
		return MediaSource{}, err
	}
	return s.saveJellyfin(ctx, userID, serverURL, signIn)
}

// checkNewJellyfin returns the normalised address of a server the User can sign in to and hasn't added yet.
func (s *Service) checkNewJellyfin(ctx context.Context, userID int64, rawURL string) (string, error) {
	serverURL, err := media.NormalizeServerURL(rawURL)
	if err != nil {
		return "", err
	}
	existing, err := s.db.ListMediaSources(ctx, userID)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(existing, func(src store.MediaSource) bool { return src.URL == serverURL }) {
		return "", ErrAlreadyAdded
	}
	return serverURL, s.jellyfin.client.CheckServer(ctx, serverURL)
}

// saveJellyfin signs out again when the Media Source can't be saved, so no unused sign-in is left on the server. Saving the same sign-in twice returns the source it already has.
func (s *Service) saveJellyfin(ctx context.Context, userID int64, serverURL string, signIn jellyfin.SignIn) (MediaSource, error) {
	src, err := s.insertJellyfin(ctx, userID, serverURL, signIn)
	if errors.Is(err, ErrAlreadyAdded) {
		src, err = s.sourceSignedInWith(ctx, userID, serverURL, signIn.DeviceID)
	}
	if err != nil {
		s.jellyfin.revoke(context.WithoutCancel(ctx), serverURL, signIn)
		return MediaSource{}, err
	}
	return MediaSource{ID: src.ID, URL: src.URL, Kind: Kind(src.Kind)}, nil
}

// sourceSignedInWith returns ErrAlreadyAdded when the server's Media Source uses another sign-in.
func (s *Service) sourceSignedInWith(ctx context.Context, userID int64, serverURL, deviceID string) (store.MediaSource, error) {
	sources, err := s.db.ListMediaSources(ctx, userID)
	if err != nil {
		return store.MediaSource{}, err
	}
	i := slices.IndexFunc(sources, func(src store.MediaSource) bool { return src.URL == serverURL })
	if i < 0 {
		return store.MediaSource{}, ErrAlreadyAdded
	}
	saved, err := s.db.JellyfinSignIn(ctx, sources[i].ID)
	if errors.Is(err, store.ErrNotFound) || err == nil && saved.DeviceID != deviceID {
		return store.MediaSource{}, ErrAlreadyAdded
	}
	return sources[i], err
}

func (s *Service) insertJellyfin(ctx context.Context, userID int64, serverURL string, signIn jellyfin.SignIn) (src store.MediaSource, err error) {
	sealed, err := s.jellyfin.box.Seal([]byte(signIn.Token))
	if err != nil {
		return src, err
	}
	err = s.db.InTx(ctx, func(tx store.Store) error {
		src, err = tx.InsertMediaSource(ctx, userID, serverURL, string(KindJellyfin))
		if errors.Is(err, store.ErrNotFound) {
			return ErrAlreadyAdded
		}
		if err != nil {
			return err
		}
		return tx.InsertJellyfinSignIn(ctx, src.ID, store.JellyfinSignIn{TokenEncrypted: sealed, DeviceID: signIn.DeviceID, JellyfinUserID: signIn.UserID})
	})
	return src, err
}

var errUnusableJellyfinSignIn = errors.New("stored jellyfin sign-in unusable")

// jellyfinConnector uses the sign-in that belongs to each Jellyfin Media Source.
type jellyfinConnector struct {
	client jellyfin.Client
	box    *secretbox.Box
	db     store.Store
	logger *slog.Logger
}

func (j jellyfinConnector) open(ctx context.Context, _ int64, src store.MediaSource) (OpenSource, error) {
	signIn, err := j.signIn(ctx, src)
	if errors.Is(err, errUnusableJellyfinSignIn) {
		return nil, SignInError{err}
	}
	if err != nil {
		return nil, err
	}
	return openJellyfin{client: j.client, url: src.URL, signIn: signIn}, nil
}

func (j jellyfinConnector) signInsNeeded(ctx context.Context, _ int64, sources []store.MediaSource) (map[int64]bool, error) {
	needed := map[int64]bool{}
	for _, src := range sources {
		_, err := j.signIn(ctx, src)
		if err != nil && !errors.Is(err, errUnusableJellyfinSignIn) {
			return nil, err
		}
		needed[src.ID] = err != nil
	}
	return needed, nil
}

func (j jellyfinConnector) recheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error) {
	return j.signInsNeeded(ctx, userID, rejected)
}

func (j jellyfinConnector) signOut(ctx context.Context, src store.MediaSource) {
	signIn, err := j.signIn(ctx, src)
	if err != nil {
		j.logger.Warn("jellyfin sign-out skipped", "media_source_id", src.ID, "error", err)
		return
	}
	j.revoke(ctx, src.URL, signIn)
}

func (j jellyfinConnector) revoke(ctx context.Context, serverURL string, signIn jellyfin.SignIn) {
	if err := j.client.SignOut(ctx, serverURL, signIn); err != nil {
		j.logger.Warn("jellyfin sign-out failed", "url", serverURL, "error", err)
	}
}

// signIn returns errUnusableJellyfinSignIn when the stored token is missing or can't be opened.
func (j jellyfinConnector) signIn(ctx context.Context, src store.MediaSource) (jellyfin.SignIn, error) {
	stored, err := j.db.JellyfinSignIn(ctx, src.ID)
	if errors.Is(err, store.ErrNotFound) {
		return jellyfin.SignIn{}, errUnusableJellyfinSignIn
	}
	if err != nil {
		return jellyfin.SignIn{}, err
	}
	token, err := j.box.Open(stored.TokenEncrypted)
	if err != nil {
		return jellyfin.SignIn{}, fmt.Errorf("%w: %w", errUnusableJellyfinSignIn, err)
	}
	return jellyfin.SignIn{Token: string(token), UserID: stored.JellyfinUserID, DeviceID: stored.DeviceID}, nil
}

type openJellyfin struct {
	client jellyfin.Client
	url    string
	signIn jellyfin.SignIn
}

func (o openJellyfin) Libraries(ctx context.Context) ([]media.Library, error) {
	libraries, err := o.client.Libraries(ctx, o.url, o.signIn)
	return libraries, needingSignIn(err)
}

func (o openJellyfin) Shows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	shows, err := o.client.Shows(ctx, o.url, o.signIn, libraryKey)
	return shows, needingSignIn(err)
}

func needingSignIn(err error) error {
	if errors.Is(err, jellyfin.ErrSignInRejected) {
		return SignInError{err}
	}
	return err
}
