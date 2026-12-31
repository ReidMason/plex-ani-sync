package syncing

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/cache"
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

// showsKey includes the sign-in, so Shows read with an earlier one are never used, even if that read ends after signing in again.
func showsKey(sourceID int64, signInID, libraryKey string) string {
	return fmt.Sprintf("shows:%d:%s:%s", sourceID, signInID, libraryKey)
}

func (c *cached[T]) invalidate(ctx context.Context, key string) {
	if err := c.store.Delete(ctx, key); err != nil {
		c.logger.Warn(c.name+" cache invalidation failed", "error", err)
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
