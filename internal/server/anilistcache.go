package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const (
	defaultAniListMetadataTTL = 24 * time.Hour
	aniListFetchWindow        = 10 * time.Second
)

type aniListCache struct {
	client    *anilist.Client
	queries   *dbgen.Queries
	clock     Clock
	ttl       time.Duration
	pollEvery time.Duration
	logger    *slog.Logger

	mu      sync.Mutex
	pending map[int]struct{}
	kick    chan struct{}

	draining sync.Mutex
}

func newAniListCache(client *anilist.Client, queries *dbgen.Queries, clock Clock, ttl, pollEvery time.Duration, logger *slog.Logger) *aniListCache {
	return &aniListCache{client: client, queries: queries, clock: clock, ttl: ttl, pollEvery: pollEvery, logger: logger, pending: map[int]struct{}{}, kick: make(chan struct{}, 1)}
}

type cachedMedia struct {
	AniListID    int    `json:"anilist_id"`
	Episodes     *int   `json:"episodes"`
	TitleRomaji  string `json:"title_romaji"`
	TitleEnglish string `json:"title_english"`
	Missing      bool   `json:"missing"`
}

type mediaLookup struct {
	media    map[int]anilist.Media
	fresh    map[int]bool
	readFail bool
}

func emptyLookup() mediaLookup {
	return mediaLookup{media: map[int]anilist.Media{}, fresh: map[int]bool{}}
}

// mediaFor serves cached rows, including stale ones, and queues stale IDs for the background worker.
func (c *aniListCache) mediaFor(ctx context.Context, ids []int) mediaLookup {
	media, fresh, err := c.cachedMedia(ctx, ids)
	if err != nil {
		return mediaLookup{media: media, fresh: fresh, readFail: true}
	}
	c.enqueue(slices.DeleteFunc(slices.Clone(ids), func(id int) bool { return fresh[id] }))
	return mediaLookup{media: media, fresh: fresh}
}

// fetchAbsent fetches ids the lookup never saw cached right away and adds them to it; unresolved holds IDs that could not be fetched.
func (c *aniListCache) fetchAbsent(ctx context.Context, lk mediaLookup, ids []int) (unresolved map[int]bool) {
	unresolved = map[int]bool{}
	markUnresolved := func(ids []int) {
		for _, id := range ids {
			unresolved[id] = true
		}
	}
	if lk.readFail {
		markUnresolved(ids)
		return unresolved
	}
	absent := slices.DeleteFunc(slices.Clone(ids), func(id int) bool { return lk.fresh[id] })
	if len(absent) == 0 {
		return unresolved
	}
	// the background worker may have cached these since the lookup was taken
	late, lateCached, err := c.cachedMedia(ctx, absent)
	if err != nil {
		markUnresolved(absent)
		return unresolved
	}
	maps.Copy(lk.media, late)
	absent = slices.DeleteFunc(absent, func(id int) bool { _, ok := lateCached[id]; return ok })
	for batch := range slices.Chunk(absent, anilist.MaxBatch) {
		fetchCtx, cancel := context.WithTimeout(ctx, aniListFetchWindow)
		fetched, err := c.client.FetchInteractive(fetchCtx, batch)
		cancel()
		if err != nil || !c.store(ctx, batch, fetched, c.clock.Now()) {
			markUnresolved(batch)
			continue
		}
		for _, m := range fetched {
			lk.media[m.ID] = m
		}
	}
	return unresolved
}

// cachedMedia reads the cache without queueing fetches; fresh marks IDs within the TTL.
func (c *aniListCache) cachedMedia(ctx context.Context, ids []int) (media map[int]anilist.Media, fresh map[int]bool, err error) {
	media, fresh = map[int]anilist.Media{}, map[int]bool{}
	if len(ids) == 0 {
		return media, fresh, nil
	}
	wanted := make([]int64, len(ids))
	for i, id := range ids {
		wanted[i] = int64(id)
	}
	rows, err := c.queries.ListAniListMedia(ctx, wanted)
	if err != nil {
		c.logger.Warn("could not read anilist cache", "error", err)
		return media, fresh, err
	}
	now := c.clock.Now()
	for _, row := range rows {
		id := int(row.AnilistID)
		fresh[id] = now.Sub(row.FetchedAt.Time) < c.ttl
		if row.Missing {
			continue
		}
		media[id] = anilist.Media{ID: id, Episodes: optionalInt(row.Episodes), TitleRomaji: row.TitleRomaji, TitleEnglish: row.TitleEnglish}
	}
	return media, fresh, nil
}

func (c *aniListCache) enqueue(ids []int) {
	if len(ids) == 0 {
		return
	}
	c.mu.Lock()
	for _, id := range ids {
		c.pending[id] = struct{}{}
	}
	c.mu.Unlock()
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

func (c *aniListCache) nextBatch() []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	batch := slices.Sorted(maps.Keys(c.pending))
	return batch[:min(len(batch), anilist.MaxBatch)]
}

func (c *aniListCache) settle(ids []int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range ids {
		delete(c.pending, id)
	}
}

// run fetches queued IDs until ctx ends, one batch per slot the client allows, on every kick and clock tick.
func (c *aniListCache) run(ctx context.Context) {
	stop := c.clock.Every(c.pollEvery, func() { c.drain(ctx) })
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.kick:
			c.drain(ctx)
		}
	}
}

func (c *aniListCache) drain(ctx context.Context) {
	c.draining.Lock()
	defer c.draining.Unlock()
	for ctx.Err() == nil {
		batch := c.nextBatch()
		if len(batch) == 0 {
			return
		}
		fetchCtx, cancel := context.WithTimeout(ctx, aniListFetchWindow)
		fetched, err := c.client.Fetch(fetchCtx, batch)
		cancel()
		var throttled *anilist.ThrottledError
		if errors.As(err, &throttled) {
			c.logger.Info("anilist metadata fetch paused by throttle", "until", throttled.Until, "queued", len(batch))
			return
		}
		if err != nil {
			c.logger.Warn("could not fetch anilist metadata", "error", err)
			return
		}
		if c.store(ctx, batch, fetched, c.clock.Now()) {
			c.logger.Info("anilist metadata cached", "requested", len(batch), "returned", len(fetched))
			c.settle(batch)
		}
	}
}

// store caches what AniList returned and remembers requested IDs it didn't know as missing; it reports whether the write succeeded.
func (c *aniListCache) store(ctx context.Context, requested []int, media []anilist.Media, now time.Time) bool {
	rows := make([]cachedMedia, 0, len(requested))
	returned := map[int]bool{}
	for _, m := range media {
		returned[m.ID] = true
		rows = append(rows, cachedMedia{AniListID: m.ID, Episodes: m.Episodes, TitleRomaji: m.TitleRomaji, TitleEnglish: m.TitleEnglish})
	}
	for _, id := range requested {
		if !returned[id] {
			rows = append(rows, cachedMedia{AniListID: id, Missing: true})
		}
	}
	if len(rows) == 0 {
		return true
	}
	payload, err := json.Marshal(rows)
	if err == nil {
		err = c.queries.UpsertAniListMedia(ctx, dbgen.UpsertAniListMediaParams{FetchedAt: pgtype.Timestamptz{Time: now, Valid: true}, Rows: payload})
	}
	if err != nil {
		c.logger.Warn("could not cache anilist metadata", "error", err)
		return false
	}
	return true
}
