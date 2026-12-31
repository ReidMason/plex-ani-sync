package mediasource

import (
	"context"
	"errors"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const KindPlex Kind = "plex"

// AddPlex returns media.ErrInvalidURL, plexaccount.ErrNotLinked, ErrAlreadyAdded or the plex access errors when the server cannot be added.
func (s *Service) AddPlex(ctx context.Context, userID int64, rawURL string) (MediaSource, error) {
	serverURL, err := media.NormalizeServerURL(rawURL)
	if err != nil {
		return MediaSource{}, err
	}
	if err := s.plexAccount.CheckServerAccess(ctx, userID, serverURL); err != nil {
		return MediaSource{}, err
	}
	row, err := s.db.InsertMediaSource(ctx, userID, serverURL, string(KindPlex))
	if errors.Is(err, store.ErrNotFound) {
		return MediaSource{}, ErrAlreadyAdded
	}
	if err != nil {
		return MediaSource{}, err
	}
	return MediaSource{ID: row.ID, URL: row.URL, Kind: Kind(row.Kind)}, nil
}

// plexConnector reads every Plex Media Source of a User with their one Plex Account.
type plexConnector struct {
	account *plexaccount.Service
	reader  media.Source
}

func (p plexConnector) open(ctx context.Context, userID int64, src store.MediaSource) (OpenSource, error) {
	token, err := p.account.AccountToken(ctx, userID)
	if errors.Is(err, plexaccount.ErrNotLinked) || errors.Is(err, plexaccount.ErrUnusableSignIn) {
		return nil, SignInError{err}
	}
	if err != nil {
		return nil, err
	}
	return openPlex{reader: p.reader, conn: media.Connection{URL: src.URL, Token: token}}, nil
}

type openPlex struct {
	reader media.Source
	conn   media.Connection
}

// SignInID is empty, as the Plex Account outlives any one sign-in.
func (openPlex) SignInID() string { return "" }

func (o openPlex) Libraries(ctx context.Context) ([]media.Library, error) {
	return o.reader.Libraries(ctx, o.conn)
}

func (o openPlex) Shows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	return o.reader.Shows(ctx, o.conn, libraryKey)
}

func (p plexConnector) signInsNeeded(ctx context.Context, userID int64, sources []store.MediaSource) (map[int64]bool, error) {
	needed, err := p.account.NeedsSignIn(ctx, userID)
	return sameForAll(sources, needed), err
}

func (p plexConnector) recheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error) {
	needed, err := p.account.RecheckSignIn(ctx, userID)
	return sameForAll(rejected, needed), err
}

// signOut does nothing, as the Plex Account outlives any one Media Source.
func (plexConnector) signOut(context.Context, store.MediaSource) {}

func sameForAll(sources []store.MediaSource, needed bool) map[int64]bool {
	out := make(map[int64]bool, len(sources))
	for _, src := range sources {
		out[src.ID] = needed
	}
	return out
}
