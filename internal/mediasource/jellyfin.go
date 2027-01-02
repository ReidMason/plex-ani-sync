package mediasource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/logging"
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
	signIn, err := s.jellyfin.signInWithPassword(ctx, serverURL, username, password)
	if err != nil {
		return MediaSource{}, err
	}
	return s.saveJellyfin(ctx, userID, serverURL, signIn, func(context.Context) error { return nil })
}

func (j jellyfinConnector) signInWithPassword(ctx context.Context, serverURL, username, password string) (jellyfin.SignIn, error) {
	if strings.TrimSpace(username) == "" {
		return jellyfin.SignIn{}, jellyfin.ErrWrongCredentials
	}
	return j.client.SignInWithPassword(ctx, serverURL, uuid.NewString(), username, password)
}

func (s *Service) checkNewJellyfin(ctx context.Context, userID int64, rawURL string) (string, error) {
	serverURL, err := media.NormalizeServerURL(rawURL)
	if err != nil {
		return "", err
	}
	return serverURL, s.checkNewJellyfinAt(ctx, userID, serverURL)
}

func (s *Service) checkNewJellyfinAt(ctx context.Context, userID int64, candidates ...string) error {
	existing, err := s.db.ListMediaSources(ctx, userID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(existing, func(src store.MediaSource) bool { return slices.Contains(candidates, src.URL) }) {
		return ErrAlreadyAdded
	}
	return s.jellyfin.client.CheckServer(ctx, candidates[0])
}

func (s *Service) findNewJellyfin(ctx context.Context, userID int64, rawURL string) (string, error) {
	candidates, err := media.ServerURLCandidates(rawURL)
	if err != nil {
		return "", err
	}
	err = s.checkNewJellyfinAt(ctx, userID, candidates...)
	mayAnswerElsewhere := errors.Is(err, media.ErrUnreachable) || errors.Is(err, jellyfin.ErrNotJellyfin)
	if len(candidates) == 1 || !mayAnswerElsewhere {
		return candidates[0], err
	}
	fallbackErr := s.jellyfin.client.CheckServer(ctx, candidates[1])
	if errors.Is(fallbackErr, media.ErrUnreachable) {
		return "", err
	}
	return candidates[1], fallbackErr
}

func (s *Service) saveJellyfin(ctx context.Context, userID int64, serverURL string, signIn jellyfin.SignIn, confirm func(context.Context) error) (MediaSource, error) {
	src, err := s.insertJellyfin(ctx, userID, serverURL, signIn, confirm)
	if errors.Is(err, ErrAlreadyAdded) {
		src, err = s.sourceSignedInWith(ctx, userID, serverURL, signIn.DeviceID)
	}
	// The next poll gets the same sign-in, and can still save it.
	if errors.Is(err, media.ErrUnreachable) {
		return MediaSource{}, err
	}
	if err != nil {
		s.jellyfin.revoke(context.WithoutCancel(ctx), serverURL, signIn)
		return MediaSource{}, err
	}
	return mediaSourceOf(src), nil
}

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

func (s *Service) insertJellyfin(ctx context.Context, userID int64, serverURL string, signIn jellyfin.SignIn, confirm func(context.Context) error) (src store.MediaSource, err error) {
	err = s.db.InTx(ctx, func(tx store.Store) error {
		src, err = tx.InsertMediaSource(ctx, userID, serverURL, string(KindJellyfin))
		if errors.Is(err, store.ErrNotFound) {
			return ErrAlreadyAdded
		}
		if err != nil {
			return err
		}
		// Once inserted, any earlier source with this sign-in is gone and its token already revoked.
		if err := confirm(ctx); err != nil {
			return err
		}
		return s.jellyfin.save(ctx, tx, src.ID, signIn)
	})
	return src, err
}

var errUnusableJellyfinSignIn = fmt.Errorf("stored jellyfin sign-in unusable: %w", media.ErrNoAccess)

type jellyfinConnector struct {
	client jellyfin.Client
	box    *secretbox.Box
	db     store.Store
	logger *slog.Logger
}

func (j jellyfinConnector) open(ctx context.Context, _ int64, src store.MediaSource) (OpenSource, error) {
	return j.connect(ctx, src)
}

func (j jellyfinConnector) openToUnwatch(ctx context.Context, _ int64, src store.MediaSource) (UnwatchingSource, error) {
	opened, err := j.connect(ctx, src)
	return unwatchingJellyfin{opened}, err
}

func (j jellyfinConnector) connect(ctx context.Context, src store.MediaSource) (openJellyfin, error) {
	signIn, _, err := j.signIn(ctx, src)
	if errors.Is(err, errUnusableJellyfinSignIn) {
		return openJellyfin{}, SignInError{err}
	}
	if err != nil {
		return openJellyfin{}, err
	}
	return openJellyfin{connector: j, source: src, signIn: signIn}, nil
}

// A server that is slow or down must not hold up the list.
func (j jellyfinConnector) signInsNeeded(ctx context.Context, _ int64, sources []store.MediaSource) (map[int64]bool, error) {
	needed := map[int64]bool{}
	for _, src := range sources {
		_, rejected, err := j.signIn(ctx, src)
		if err != nil && !errors.Is(err, errUnusableJellyfinSignIn) {
			return nil, err
		}
		needed[src.ID] = rejected || err != nil
	}
	return needed, nil
}

func (j jellyfinConnector) recheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error) {
	return j.signInsNeeded(ctx, userID, rejected)
}

func (j jellyfinConnector) signOut(ctx context.Context, src store.MediaSource) {
	stored, err := j.db.JellyfinSignIn(ctx, src.ID)
	if err != nil {
		j.logger.Warn("jellyfin sign-in to revoke not found", "media_source_id", src.ID, "error", err)
		return
	}
	j.revokeStored(ctx, src, stored)
}

func (j jellyfinConnector) revokeStored(ctx context.Context, src store.MediaSource, stored store.JellyfinSignIn) {
	signIn, err := j.unseal(stored)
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

func (j jellyfinConnector) signIn(ctx context.Context, src store.MediaSource) (signIn jellyfin.SignIn, rejected bool, err error) {
	stored, err := j.db.JellyfinSignIn(ctx, src.ID)
	if errors.Is(err, store.ErrNotFound) {
		return signIn, false, errUnusableJellyfinSignIn
	}
	if err != nil {
		return signIn, false, err
	}
	signIn, err = j.unseal(stored)
	return signIn, stored.Rejected, err
}

func (j jellyfinConnector) save(ctx context.Context, tx store.Store, sourceID int64, signIn jellyfin.SignIn) error {
	sealed, err := j.box.Seal([]byte(signIn.Token))
	if err != nil {
		return err
	}
	return tx.SaveJellyfinSignIn(ctx, sourceID, store.JellyfinSignIn{TokenEncrypted: sealed, DeviceID: signIn.DeviceID, JellyfinUserID: signIn.UserID})
}

func (j jellyfinConnector) unseal(stored store.JellyfinSignIn) (jellyfin.SignIn, error) {
	token, err := j.box.Open(stored.TokenEncrypted)
	if err != nil {
		return jellyfin.SignIn{}, fmt.Errorf("%w: %w", errUnusableJellyfinSignIn, err)
	}
	return jellyfin.SignIn{Token: string(token), UserID: stored.JellyfinUserID, DeviceID: stored.DeviceID}, nil
}

type openJellyfin struct {
	connector jellyfinConnector
	source    store.MediaSource
	signIn    jellyfin.SignIn
}

// Every sign-in has its own device ID.
func (o openJellyfin) SignInID() string { return o.signIn.DeviceID }

// Identity has the user already.
func (openJellyfin) AccountID(context.Context) (string, error) { return "", nil }

func (o openJellyfin) Identity(ctx context.Context) (string, error) {
	id, err := o.connector.client.ServerID(ctx, o.source.URL)
	return identityOf(KindJellyfin, id, o.signIn.UserID), err
}

func (o openJellyfin) Libraries(ctx context.Context) ([]media.Library, error) {
	libraries, err := o.connector.client.Libraries(ctx, o.source.URL, o.signIn)
	return libraries, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) Shows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	shows, err := o.connector.client.Shows(ctx, o.source.URL, o.signIn, libraryKey)
	return shows, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) ShowsWithFiles(ctx context.Context, libraryKey string) ([]media.Show, error) {
	shows, err := o.connector.client.ShowsWithFiles(ctx, o.source.URL, o.signIn, libraryKey)
	return shows, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) DetailedShows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	shows, err := o.connector.client.DetailedShows(ctx, o.source.URL, o.signIn, libraryKey)
	return shows, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) ListShows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	shows, err := o.connector.client.ListShows(ctx, o.source.URL, o.signIn, libraryKey)
	return shows, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) UnlistedShow(ctx context.Context, showID string) (media.Show, error) {
	show, err := o.connector.client.UnlistedShow(ctx, o.source.URL, o.signIn, showID)
	return show, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) ShowWithFiles(ctx context.Context, listed media.Show) ([]media.Show, error) {
	shows, err := o.connector.client.ShowWithFiles(ctx, o.source.URL, o.signIn, listed)
	return shows, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) PlayState(ctx context.Context, itemID string) (media.PlayState, error) {
	state, err := o.connector.client.PlayState(ctx, o.source.URL, o.signIn, itemID)
	return state, o.recordAndConvertError(ctx, err)
}

func (o openJellyfin) MarkPlayed(ctx context.Context, itemID string, playedAt *time.Time) (*time.Time, error) {
	shownAt, err := o.connector.client.MarkPlayed(ctx, o.source.URL, o.signIn, itemID, playedAt)
	return shownAt, o.recordAndConvertError(ctx, err)
}

type unwatchingJellyfin struct{ openJellyfin }

func (r unwatchingJellyfin) MarkUnplayed(ctx context.Context, itemID string) error {
	err := r.connector.client.MarkUnplayed(ctx, r.source.URL, r.signIn, itemID)
	return r.recordAndConvertError(ctx, err)
}

// A read that failed for another reason doesn't show whether the sign-in was accepted.
func (o openJellyfin) recordAndConvertError(ctx context.Context, readErr error) error {
	rejected := errors.Is(readErr, jellyfin.ErrSignInRejected)
	if readErr != nil && !rejected {
		return readErr
	}
	// A read of another Library can fail first and cancel this one.
	if err := o.connector.db.SetJellyfinSignInRejected(context.WithoutCancel(ctx), o.source.ID, o.signIn.DeviceID, rejected); err != nil {
		logging.From(ctx, o.connector.logger).Warn("jellyfin sign-in status not saved", "media_source_id", o.source.ID, "error", err)
	}
	if rejected {
		return SignInError{readErr}
	}
	return nil
}
