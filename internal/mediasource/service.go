// Package mediasource manages Users' Media Sources of every kind, including how each kind gets its credentials.
package mediasource

import (
	"context"
	"errors"
	"fmt"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type Kind string

const KindPlex Kind = "plex"

// SignInError marks a Media Source that can't be read until the User signs in to it again.
type SignInError struct{ error }

func (e SignInError) Unwrap() error { return e.error }

type Options struct {
	PlexAccount *plexaccount.Service
	Readers     map[Kind]media.Source
}

type Service struct {
	plexAccount *plexaccount.Service
	readers     map[Kind]media.Source
}

func New(o Options) *Service {
	return &Service{plexAccount: o.PlexAccount, readers: o.Readers}
}

// OpenSource reads one Media Source with the credentials it was opened with.
type OpenSource struct {
	reader media.Source
	conn   media.Connection
}

// Open returns a SignInError when the User has no usable sign-in for the Media Source. It doesn't contact the server.
func (s *Service) Open(ctx context.Context, userID int64, src store.MediaSource) (OpenSource, error) {
	kind := Kind(src.Kind)
	reader, ok := s.readers[kind]
	if !ok {
		return OpenSource{}, fmt.Errorf("no media source for kind %q", kind)
	}
	token, err := s.token(ctx, userID, kind)
	if err != nil {
		return OpenSource{}, err
	}
	return OpenSource{reader: reader, conn: media.Connection{URL: src.URL, Token: token}}, nil
}

func (s *Service) token(ctx context.Context, userID int64, kind Kind) (string, error) {
	switch kind {
	case KindPlex:
		token, err := s.plexAccount.AccountToken(ctx, userID)
		if errors.Is(err, plexaccount.ErrNotLinked) || errors.Is(err, plexaccount.ErrUnusableSignIn) {
			return "", SignInError{err}
		}
		return token, err
	default:
		return "", fmt.Errorf("no credentials for media source kind %q", kind)
	}
}

func (o OpenSource) Libraries(ctx context.Context) ([]media.Library, error) {
	return o.reader.Libraries(ctx, o.conn)
}

func (o OpenSource) Shows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	return o.reader.Shows(ctx, o.conn, libraryKey)
}

// RecheckSignIns reports, by Media Source ID, which of the sources that rejected their credentials need the User to sign in again.
func (s *Service) RecheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error) {
	return needSignIn(ctx, userID, rejected, s.plexAccount.RecheckSignIn)
}

func needSignIn(ctx context.Context, userID int64, sources []store.MediaSource, checkPlex func(context.Context, int64) (bool, error)) (map[int64]bool, error) {
	needed := map[int64]bool{}
	plexChecked, plexNeeded := false, false
	for _, src := range sources {
		if Kind(src.Kind) != KindPlex {
			continue
		}
		if !plexChecked {
			var err error
			if plexNeeded, err = checkPlex(ctx, userID); err != nil {
				return nil, err
			}
			plexChecked = true
		}
		needed[src.ID] = plexNeeded
	}
	return needed, nil
}
