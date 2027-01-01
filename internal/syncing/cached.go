package syncing

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/cache"
	"github.com/ReidMason/plex-ani-sync/internal/logging"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const (
	defaultAniListListTTL = 5 * time.Minute
	defaultShowsTTL       = 5 * time.Minute
)

type cached[T any] struct {
	store  cache.Cache
	ttl    time.Duration
	name   string
	logger *slog.Logger
}

type aniListListCache = cached[[]anilist.ListEntry]
type showsCache = cached[[]media.Show]

func aniListListKey(username string) string { return "anilist-list:" + username }

// showsVersions counts the times each Media Source was written to.
type showsVersions struct {
	mu       sync.Mutex
	bySource map[int64]int
}

func (v *showsVersions) of(sourceID int64) int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.bySource[sourceID]
}

func (v *showsVersions) next(sourceID int64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.bySource[sourceID]++
}

// A read started with an earlier sign-in, or before a write, can end after it.
func (sy *syncer) showsKey(sourceID int64, signInID, libraryKey string) string {
	return fmt.Sprintf("shows:%d:%d:%s:%s", sourceID, sy.showsVersions.of(sourceID), signInID, libraryKey)
}

func (sy *syncer) dropCachedShows(ctx context.Context, sel selection, signInID string) {
	for _, key := range sel.keys {
		sy.shows.invalidate(ctx, sy.showsKey(sel.source.ID, signInID, key))
	}
	sy.showsVersions.next(sel.source.ID)
	for _, source := range sel.sameAs {
		sy.showsVersions.next(source.ID)
	}
}

func (c *cached[T]) invalidate(ctx context.Context, key string) {
	if err := c.store.Delete(ctx, key); err != nil {
		logging.From(ctx, c.logger).Warn(c.name+" cache invalidation failed", "error", err)
	}
}

func (c *cached[T]) get(ctx context.Context, key string, load func() (T, error)) (T, error) {
	if raw, ok, err := c.store.Get(ctx, key); err != nil {
		c.logger.Warn(c.name+" cache read failed", "error", err)
	} else if ok {
		var v T
		if err := json.Unmarshal(raw, &v); err == nil {
			return v, nil
		}
	}
	v, err := load()
	if err != nil {
		var zero T
		return zero, err
	}
	if raw, err := json.Marshal(v); err == nil {
		if err := c.store.Set(ctx, key, raw, c.ttl); err != nil {
			c.logger.Warn(c.name+" cache write failed", "error", err)
		}
	}
	return v, nil
}
