package mediasource

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/ids"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	maxAnswerAge  = time.Hour
	maxFailureAge = time.Minute
)

var errOwnershipUnknown = errors.New("not known whether the account owns the server")

// ServerID is the ID of the server a Media Source reaches, whatever its address. An answer up to maxAge old is given again.
func (s *Service) ServerID(ctx context.Context, src store.MediaSource, maxAge time.Duration) (string, error) {
	c, ok := s.connectors[Kind(src.Kind)]
	if !ok {
		return "", UnknownKindError{Kind(src.Kind)}
	}
	return s.serverIDs.get(src.Kind+" "+src.URL, maxAge, func() (string, error) { return c.serverID(ctx, src) })
}

// ViewerID says whose watched state a Media Source gives: the Jellyfin user's ID, or the Plex Account's ID at plex.tv, which can be an hour old.
func (s *Service) ViewerID(ctx context.Context, userID int64, src store.MediaSource) (string, error) {
	c, ok := s.connectors[Kind(src.Kind)]
	if !ok {
		return "", UnknownKindError{Kind(src.Kind)}
	}
	return c.viewerID(ctx, userID, src)
}

// OwnsServer says whether the viewer of a Media Source owns the server with that ID, and fails when that can't be told. The answer can be an hour old.
func (s *Service) OwnsServer(ctx context.Context, userID int64, src store.MediaSource, serverID string) (bool, error) {
	c, ok := s.connectors[Kind(src.Kind)]
	if !ok {
		return false, UnknownKindError{Kind(src.Kind)}
	}
	return c.ownsServer(ctx, userID, serverID)
}

func (p plexConnector) serverID(ctx context.Context, src store.MediaSource) (string, error) {
	return p.servers.ServerID(ctx, media.Connection{URL: src.URL})
}

func (p plexConnector) viewerID(ctx context.Context, userID int64, _ store.MediaSource) (string, error) {
	token, err := p.account.AccountToken(ctx, userID)
	if err != nil {
		return "", err
	}
	return p.accountIDs.get(string(ids.Hash(token)), maxAnswerAge, func() (string, error) { return p.account.AccountID(ctx, token) })
}

func (p plexConnector) ownsServer(ctx context.Context, userID int64, serverID string) (bool, error) {
	token, err := p.account.AccountToken(ctx, userID)
	if err != nil {
		return false, err
	}
	servers, err := p.accessible.get(string(ids.Hash(token)), maxAnswerAge, func() ([]plex.Server, error) { return p.account.Servers(ctx, token) })
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(servers, func(srv plex.Server) bool { return strings.EqualFold(srv.ID, serverID) })
	if i < 0 {
		return false, fmt.Errorf("%w: plex.tv doesn't list it", errOwnershipUnknown)
	}
	return servers[i].Owned, nil
}

func (j jellyfinConnector) serverID(ctx context.Context, src store.MediaSource) (string, error) {
	return j.client.ServerID(ctx, src.URL)
}

func (j jellyfinConnector) viewerID(ctx context.Context, _ int64, src store.MediaSource) (string, error) {
	signIn, err := j.db.JellyfinSignIn(ctx, src.ID)
	return signIn.JellyfinUserID, err
}

func (jellyfinConnector) ownsServer(context.Context, int64, string) (bool, error) {
	return false, errOwnershipUnknown
}

// answers keeps what servers said about themselves, so that a burst of messages doesn't ask again for each.
type answers[T any] struct {
	now   func() time.Time
	mu    sync.Mutex
	given map[string]answer[T]
}

type answer[T any] struct {
	value T
	err   error
	at    time.Time
}

func newAnswers[T any](now func() time.Time) *answers[T] {
	return &answers[T]{now: now, given: map[string]answer[T]{}}
}

func (a *answers[T]) get(key string, maxAge time.Duration, ask func() (T, error)) (T, error) {
	a.mu.Lock()
	last, ok := a.given[key]
	a.mu.Unlock()
	if last.err != nil {
		maxAge = min(maxAge, maxFailureAge)
	}
	if ok && a.now().Sub(last.at) < maxAge {
		return last.value, last.err
	}
	fresh := answer[T]{at: a.now()}
	fresh.value, fresh.err = ask()
	a.mu.Lock()
	defer a.mu.Unlock()
	maps.DeleteFunc(a.given, func(_ string, old answer[T]) bool { return fresh.at.Sub(old.at) >= maxAnswerAge })
	a.given[key] = fresh
	return fresh.value, fresh.err
}
