package mediasource

import (
	"context"
	"errors"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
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
	return mediaSourceOf(row), nil
}

// PlexServers reads and marks items on any Plex server.
type PlexServers interface {
	media.Source
	// ServerID is the same at every address of a server.
	ServerID(ctx context.Context, c media.Connection) (string, error)
	// PlayState can also return media.ErrItemGone.
	PlayState(ctx context.Context, c media.Connection, itemID string) (media.PlayState, error)
	// MarkPlayed always stamps the server's current time, and raises the play count each time. It returns the date the server then shows,
	// media.ErrItemGone, or media.ErrUnconfirmed when the item may have been marked.
	MarkPlayed(ctx context.Context, c media.Connection, itemID string) (*time.Time, error)
	// MarkUnplayed also clears the play date, play count and resume position. It returns media.ErrItemGone, or media.ErrUnconfirmed when the item may have been marked.
	MarkUnplayed(ctx context.Context, c media.Connection, itemID string) error
}

type plexConnector struct {
	account *plexaccount.Service
	servers PlexServers
	// Both are by token.
	accountIDs *answers[string]
	accessible *answers[[]plex.Server]
}

func (p plexConnector) open(ctx context.Context, userID int64, src store.MediaSource) (OpenSource, error) {
	return p.connect(ctx, userID, src)
}

func (p plexConnector) openToUnwatch(ctx context.Context, userID int64, src store.MediaSource) (UnwatchingSource, error) {
	opened, err := p.connect(ctx, userID, src)
	return unwatchingPlex{opened}, err
}

func (p plexConnector) connect(ctx context.Context, userID int64, src store.MediaSource) (openPlex, error) {
	token, err := p.account.AccountToken(ctx, userID)
	if errors.Is(err, plexaccount.ErrNotLinked) || errors.Is(err, plexaccount.ErrUnusableSignIn) {
		return openPlex{}, SignInError{err}
	}
	if err != nil {
		return openPlex{}, err
	}
	return openPlex{account: p.account, servers: p.servers, conn: media.Connection{URL: src.URL, Token: token}}, nil
}

type openPlex struct {
	account *plexaccount.Service
	servers PlexServers
	conn    media.Connection
}

// The Plex Account outlives any one sign-in.
func (openPlex) SignInID() string { return "" }

// A User has one Plex Account for every server.
func (o openPlex) Identity(ctx context.Context) (string, error) {
	id, err := o.servers.ServerID(ctx, o.conn)
	return identityOf(KindPlex, id), err
}

func (o openPlex) AccountID(ctx context.Context) (string, error) {
	return o.account.AccountID(ctx, o.conn.Token)
}

func (o openPlex) Libraries(ctx context.Context) ([]media.Library, error) {
	return o.servers.Libraries(ctx, o.conn)
}

func (o openPlex) Shows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	return o.servers.Shows(ctx, o.conn, libraryKey)
}

func (o openPlex) ShowsWithFiles(ctx context.Context, libraryKey string) ([]media.Show, error) {
	return o.servers.ShowsWithFiles(ctx, o.conn, libraryKey)
}

func (o openPlex) DetailedShows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	return o.servers.DetailedShows(ctx, o.conn, libraryKey)
}

func (o openPlex) ListShows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	return o.servers.ListShows(ctx, o.conn, libraryKey)
}

// Plex lists every Show.
func (openPlex) UnlistedShow(context.Context, string) (media.Show, error) {
	return media.Show{}, media.ErrItemGone
}

func (o openPlex) ShowWithFiles(ctx context.Context, listed media.Show) ([]media.Show, error) {
	return o.servers.ShowWithFiles(ctx, o.conn, listed)
}

func (o openPlex) PlayState(ctx context.Context, itemID string) (media.PlayState, error) {
	return o.servers.PlayState(ctx, o.conn, itemID)
}

// Plex ignores any date it is sent.
func (o openPlex) MarkPlayed(ctx context.Context, itemID string, _ *time.Time) (*time.Time, error) {
	return o.servers.MarkPlayed(ctx, o.conn, itemID)
}

type unwatchingPlex struct{ openPlex }

func (r unwatchingPlex) MarkUnplayed(ctx context.Context, itemID string) error {
	return r.servers.MarkUnplayed(ctx, r.conn, itemID)
}

func (p plexConnector) signInsNeeded(ctx context.Context, userID int64, sources []store.MediaSource) (map[int64]bool, error) {
	needed, err := p.account.NeedsSignIn(ctx, userID)
	return sameForAll(sources, needed), err
}

func (p plexConnector) recheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error) {
	needed, err := p.account.RecheckSignIn(ctx, userID)
	return sameForAll(rejected, needed), err
}

// The Plex Account outlives any one Media Source.
func (plexConnector) signOut(context.Context, store.MediaSource) {}

func sameForAll(sources []store.MediaSource, needed bool) map[int64]bool {
	out := make(map[int64]bool, len(sources))
	for _, src := range sources {
		out[src.ID] = needed
	}
	return out
}
