package mediasource

import (
	"context"
	"errors"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// CheckJellyfinSource returns store.ErrNotFound unless the user has a Jellyfin Media Source with that ID, or the jellyfin.Client errors when its server can't be signed in to.
func (s *Service) CheckJellyfinSource(ctx context.Context, userID, sourceID int64) (JellyfinServerInfo, error) {
	src, err := s.checkedJellyfinSource(ctx, userID, sourceID)
	if err != nil {
		return JellyfinServerInfo{}, err
	}
	return s.jellyfin.serverInfo(ctx, src.URL)
}

// SignInToJellyfinAgain replaces the Media Source's sign-in and keeps its Anime Libraries. It fails like CheckJellyfinSource, and leaves the old sign-in in place when it does.
func (s *Service) SignInToJellyfinAgain(ctx context.Context, userID, sourceID int64, username, password string) (MediaSource, error) {
	src, err := s.checkedJellyfinSource(ctx, userID, sourceID)
	if err != nil {
		return MediaSource{}, err
	}
	signIn, err := s.jellyfin.signInWithPassword(ctx, src.URL, username, password)
	if err != nil {
		return MediaSource{}, err
	}
	return s.replaceJellyfinSignIn(ctx, userID, src, signIn, nil)
}

// StartJellyfinQuickConnectAgain returns the same errors as CheckJellyfinSource, or jellyfin.ErrQuickConnectDisabled.
func (s *Service) StartJellyfinQuickConnectAgain(ctx context.Context, userID, sourceID int64) (QuickConnect, error) {
	src, err := s.checkedJellyfinSource(ctx, userID, sourceID)
	if err != nil {
		return QuickConnect{}, err
	}
	current, err := s.db.JellyfinSignIn(ctx, src.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return QuickConnect{}, err
	}
	return s.jellyfin.startQuickConnect(ctx, purposeOfSigningInAgain(userID, src), current.DeviceID)
}

// SignInToJellyfinAgainWithQuickConnect returns nil while the code awaits approval, and jellyfin.ErrQuickConnectExpired for a request that has expired, was issued for anything else or was overtaken by another sign-in.
func (s *Service) SignInToJellyfinAgainWithQuickConnect(ctx context.Context, userID, sourceID int64, sealed []byte) (*MediaSource, error) {
	src, err := s.jellyfinSource(ctx, userID, sourceID)
	if err != nil {
		return nil, err
	}
	request, err := s.jellyfin.openQuickConnect(purposeOfSigningInAgain(userID, src), sealed)
	if err != nil {
		return nil, err
	}
	signIn, err := s.jellyfin.finishQuickConnect(ctx, request)
	if err != nil || signIn == nil {
		return nil, err
	}
	if err := s.jellyfin.confirmQuickConnect(context.WithoutCancel(ctx), src.URL, *signIn); err != nil {
		return nil, err
	}
	signedIn, err := s.replaceJellyfinSignIn(ctx, userID, src, *signIn, &request.ReplacesDeviceID)
	if err != nil {
		return nil, err
	}
	return &signedIn, nil
}

func purposeOfSigningInAgain(userID int64, src store.MediaSource) quickConnectPurpose {
	return quickConnectPurpose{UserID: userID, ServerURL: src.URL, MediaSourceID: src.ID}
}

func (s *Service) jellyfinSource(ctx context.Context, userID, sourceID int64) (store.MediaSource, error) {
	src, err := s.db.MediaSource(ctx, sourceID, userID)
	if err == nil && Kind(src.Kind) != KindJellyfin {
		return store.MediaSource{}, store.ErrNotFound
	}
	return src, err
}

func (s *Service) checkedJellyfinSource(ctx context.Context, userID, sourceID int64) (store.MediaSource, error) {
	src, err := s.jellyfinSource(ctx, userID, sourceID)
	if err != nil {
		return src, err
	}
	return src, s.jellyfin.client.CheckServer(ctx, src.URL)
}

// replaceJellyfinSignIn revokes whichever sign-in ends up unused. A non-nil replaces is the only sign-in it may replace.
func (s *Service) replaceJellyfinSignIn(ctx context.Context, userID int64, src store.MediaSource, signIn jellyfin.SignIn, replaces *string) (MediaSource, error) {
	// The server has already signed the app in, so a User who leaves now must still get the result.
	ctx = context.WithoutCancel(ctx)
	replaced, err := s.swapJellyfinSignIn(ctx, userID, src.ID, signIn, replaces)
	if err != nil {
		if !s.jellyfin.isSaved(ctx, src.ID, signIn) {
			s.jellyfin.revoke(ctx, src.URL, signIn)
		}
		return MediaSource{}, err
	}
	if replaced != nil {
		s.jellyfin.revokeStored(ctx, src, *replaced)
	}
	return MediaSource{ID: src.ID, URL: src.URL, Kind: Kind(src.Kind)}, nil
}

// swapJellyfinSignIn returns the sign-in it replaced, or nil when there was none or signIn was already saved, as repeated Quick Connect polls get the same one.
func (s *Service) swapJellyfinSignIn(ctx context.Context, userID, sourceID int64, signIn jellyfin.SignIn, replaces *string) (replaced *store.JellyfinSignIn, err error) {
	sealed, err := s.jellyfin.box.Seal([]byte(signIn.Token))
	if err != nil {
		return nil, err
	}
	err = s.db.InTx(ctx, func(tx store.Store) error {
		if _, err := tx.LockMediaSource(ctx, sourceID, userID); err != nil {
			return err
		}
		current, err := tx.JellyfinSignIn(ctx, sourceID)
		missing := errors.Is(err, store.ErrNotFound)
		switch {
		case err != nil && !missing:
			return err
		case current.DeviceID == signIn.DeviceID:
			return nil
		case replaces != nil && current.DeviceID != *replaces:
			return jellyfin.ErrQuickConnectExpired
		case !missing:
			replaced = &current
		}
		return tx.SaveJellyfinSignIn(ctx, sourceID, store.JellyfinSignIn{TokenEncrypted: sealed, DeviceID: signIn.DeviceID, JellyfinUserID: signIn.UserID})
	})
	return replaced, err
}

func (j jellyfinConnector) isSaved(ctx context.Context, sourceID int64, signIn jellyfin.SignIn) bool {
	saved, err := j.db.JellyfinSignIn(ctx, sourceID)
	return err == nil && saved.DeviceID == signIn.DeviceID
}

func (j jellyfinConnector) revokeStored(ctx context.Context, src store.MediaSource, stored store.JellyfinSignIn) {
	signIn, err := j.unseal(stored)
	if err != nil {
		j.logger.Warn("jellyfin sign-out skipped", "media_source_id", src.ID, "error", err)
		return
	}
	j.revoke(ctx, src.URL, signIn)
}
