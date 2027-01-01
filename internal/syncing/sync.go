package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/cache"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

type skippedJSON struct {
	Title  string        `json:"title"`
	Status mappingStatus `json:"status"`
	Reason string        `json:"reason"`
}

type SyncPlan struct {
	Changes     []planChange      `json:"changes"`
	Skipped     []skippedJSON     `json:"skipped"`
	Unavailable []unavailableJSON `json:"unavailableMediaSources"`
}

type StoredPlan struct {
	SyncPlan
	ComputedAt time.Time         `json:"computedAt"`
	Trigger    syncTrigger       `json:"trigger"`
	Outcome    string            `json:"outcome"`
	Mode       syncMode          `json:"mode"`
	Written    int               `json:"written"`
	Failed     []failedEntryJSON `json:"failed"`
	Notice     string            `json:"notice,omitempty"`
}

// MediaError marks a failure to read the user's media sources.
type MediaError struct{ error }

func (e MediaError) Unwrap() error { return e.error }

type syncer struct {
	mediaSources    *mediasource.Service
	trackers        *trackers.Service
	aniListMetadata *aniListCache
	aniListClient   *anilist.Client
	lists           *aniListListCache
	shows           *showsCache
	showsVersions   *showsVersions
	store           cache.Cache
	datasets        datasetSync
	coordinator     *runCoordinator
	activity        *activityPublisher
	runCtx          context.Context
	db              store.Store
	box             *secretbox.Box
	failedBackups   *failedBackups
	decodingUpload  sync.Mutex
	logger          *slog.Logger
	now             func() time.Time
}

var (
	ErrSyncInProgress = errors.New("sync in progress")
	ErrNoPlan         = errors.New("no stored sync plan")
)

// SyncNow computes a fresh plan, or joins the one already being computed; it returns ErrSyncInProgress while a write or a Mirror run is active.
func (sy *syncer) SyncNow(ctx context.Context, userID int64, username string) (SyncPlan, error) {
	plan, ok, err := sy.coordinator.compute(ctx, userID, func() (SyncPlan, error) {
		return sy.runSync(sy.runCtx, userID, username, triggerManual)
	})
	if !ok {
		sy.logger.Info("manual sync refused, another sync is running", "user_id", userID)
		return SyncPlan{}, ErrSyncInProgress
	}
	return plan, err
}

// StoredPlan returns ErrNoPlan when no plan has been computed for the user.
func (sy *syncer) StoredPlan(ctx context.Context, userID int64) (StoredPlan, error) {
	row, err := sy.db.SyncPlan(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return StoredPlan{}, ErrNoPlan
	}
	if err != nil {
		return StoredPlan{}, err
	}
	out := StoredPlan{
		ComputedAt: row.ComputedAt, Trigger: syncTrigger(row.Trigger), Outcome: row.Outcome,
		Mode: syncMode(row.Mode), Written: row.Written, Notice: row.Notice,
	}
	err = json.Unmarshal(row.Plan, &out.SyncPlan)
	if err == nil {
		err = json.Unmarshal(row.Failed, &out.Failed)
	}
	if err != nil {
		return StoredPlan{}, err
	}
	if out.Unavailable == nil {
		out.Unavailable = []unavailableJSON{}
	}
	return out, nil
}

// Subscribe streams the user's sync activity, replaying the run in progress first.
func (sy *syncer) Subscribe(userID int64) (replay []ActivityEvent, live <-chan ActivityEvent, cancel func()) {
	return sy.activity.Subscribe(userID)
}

func (sy *syncer) runSync(ctx context.Context, userID int64, username string, trigger syncTrigger) (plan SyncPlan, err error) {
	run := sy.activity.begin(userID, trigger, scheduleModeDryRun)
	plan, err = sy.computeSyncPlan(ctx, run, userID, username, trigger, scheduleModeDryRun)
	if err != nil {
		run.failed(err)
		return plan, err
	}
	run.finished(len(plan.Changes), 0, 0)
	return plan, nil
}

func (sy *syncer) computeSyncPlan(ctx context.Context, run *runActivity, userID int64, username string, trigger syncTrigger, mode syncMode) (plan SyncPlan, err error) {
	run.readingMediaSources()
	read, err := sy.userShows(ctx, userID)
	if err != nil {
		return SyncPlan{}, MediaError{err}
	}
	run.readingAniList()
	sy.lists.invalidate(ctx, aniListListKey(username))
	list, err := sy.lists.get(ctx, aniListListKey(username), func() ([]anilist.ListEntry, error) {
		return sy.aniListClient.UserList(ctx, username)
	})
	if err != nil {
		return SyncPlan{}, err
	}
	plan = sy.planFor(ctx, read, list)
	run.unavailable = plan.Unavailable
	if err := sy.storePlan(ctx, userID, plan, trigger, mode); err != nil {
		return SyncPlan{}, err
	}
	sy.logger.Info("sync plan computed", "user_id", userID, "trigger", trigger, "mode", mode, "shows", len(read.shows), "unavailable_media_sources", len(read.unavailable), "anilist_entries", len(list), "changes", len(plan.Changes), "skipped", len(plan.Skipped))
	return plan, nil
}

func (sy *syncer) planFor(ctx context.Context, read mediaRead, list []anilist.ListEntry) SyncPlan {
	shows, lookup := read.shows, read.lookup
	current := map[int64]listState{}
	totals := map[int64]*int{}
	for _, e := range list {
		current[int64(e.MediaID)] = listState{Status: e.Status, Progress: e.Progress}
		totals[int64(e.MediaID)] = e.Episodes
	}

	unresolved := sy.reassessMapped(ctx, shows, lookup, totals)

	plan := SyncPlan{Changes: []planChange{}, Skipped: []skippedJSON{}, Unavailable: toUnavailableJSON(read.unavailable)}
	for _, show := range shows {
		if show.status != statusMapped {
			plan.Skipped = append(plan.Skipped, skippedJSON{Title: show.title, Status: show.status, Reason: show.reason})
		}
	}
	for _, f := range entryFactsOf(shows) {
		f.total = totals[f.anilistID]
		if f.total == nil {
			if unresolved[int(f.anilistID)] {
				plan.Skipped = append(plan.Skipped, skippedJSON{Title: f.title, Status: statusMapped, Reason: "AniList episode count unavailable, will retry on the next sync"})
				continue
			}
			f.total = lookup.media[int(f.anilistID)].Episodes
		}
		f.now = sy.now()
		var cur *listState
		if state, ok := current[f.anilistID]; ok {
			cur = &state
		}
		change, ok := planEntry(f, cur)
		if !ok {
			continue
		}
		if plan.holdsBack(change.Proposed.Status) {
			plan.Skipped = append(plan.Skipped, skippedJSON{Title: f.title, Status: statusMapped, Reason: "Would be marked " + heldBackStatuses[change.Proposed.Status] + ", held back until every media source can be read"})
			continue
		}
		plan.Changes = append(plan.Changes, change)
	}
	return plan
}

func (sy *syncer) reassessMapped(ctx context.Context, shows []show, lookup mediaLookup, listTotals map[int64]*int) (unresolved map[int]bool) {
	var ids []int
	for _, s := range shows {
		if s.status != statusMapped {
			continue
		}
		for _, m := range s.mappings {
			ids = append(ids, int(m.anilistID))
		}
	}
	slices.Sort(ids)
	unresolved = sy.aniListMetadata.fetchAbsent(ctx, lookup, slices.Compact(ids))
	for id := range unresolved {
		if total := listTotals[int64(id)]; total != nil && lookup.media[id].Episodes == nil {
			lookup.media[id] = anilist.Media{ID: id, Episodes: total}
		}
	}
	for i := range shows {
		if shows[i].status == statusMapped {
			shows[i].assess(lookup.media)
		}
	}
	return unresolved
}

func (sy *syncer) storePlan(ctx context.Context, userID int64, plan SyncPlan, trigger syncTrigger, mode syncMode) error {
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return sy.db.UpsertSyncPlan(ctx, store.NewSyncPlan{
		UserID: userID, Plan: raw, ComputedAt: sy.now(), Trigger: string(trigger), Outcome: string(outcomeSucceeded), Mode: string(mode),
	})
}

func entryFactsOf(shows []show) []entryFacts {
	var out []entryFacts
	index := map[int64]int{}
	for _, show := range shows {
		if show.status != statusMapped {
			continue
		}
		for _, season := range show.seasons {
			covered := map[int64]*seasonRun{}
			for _, e := range season.Episodes {
				i := slices.IndexFunc(show.mappings, func(m mapping) bool { return m.covers(season.Number, e.Number) })
				if i < 0 {
					continue
				}
				id := show.mappings[i].anilistID
				at, seen := index[id]
				if !seen {
					at = len(out)
					index[id] = at
					out = append(out, entryFacts{anilistID: id, title: show.title})
				}
				if !slices.Contains(out[at].seasons, season.Number) {
					out[at].seasons = append(out[at].seasons, season.Number)
				}
				if run, ok := covered[id]; ok {
					run.Last = e.Number
				} else {
					out[at].runs = append(out[at].runs, seasonRun{Season: season.Number, First: e.Number, Last: e.Number})
					covered[id] = &out[at].runs[len(out[at].runs)-1]
				}
				if !e.Watched {
					continue
				}
				out[at].watched++
				if e.LastWatchedAt != nil && (out[at].lastWatched == nil || e.LastWatchedAt.After(*out[at].lastWatched)) {
					out[at].lastWatched = e.LastWatchedAt
				}
			}
			for _, run := range covered {
				run.Partial = run.First != season.Episodes[0].Number || run.Last != season.Episodes[len(season.Episodes)-1].Number
			}
		}
	}
	return out
}
