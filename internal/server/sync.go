package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/cache"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

type skippedJSON struct {
	Title  string        `json:"title"`
	Status mappingStatus `json:"status"`
	Reason string        `json:"reason"`
}

type syncPlanJSON struct {
	Changes []planChange  `json:"changes"`
	Skipped []skippedJSON `json:"skipped"`
}

type storedPlanJSON struct {
	syncPlanJSON
	ComputedAt time.Time         `json:"computedAt"`
	Trigger    syncTrigger       `json:"trigger"`
	Outcome    string            `json:"outcome"`
	Mode       syncMode          `json:"mode"`
	Written    int               `json:"written"`
	Failed     []failedEntryJSON `json:"failed"`
	Notice     string            `json:"notice,omitempty"`
}

type mediaError struct{ error }

type syncer struct {
	pool            *pgxpool.Pool
	plex            *plexAccount
	trackers        *trackers
	aniListMetadata *aniListCache
	aniListClient   *anilist.Client
	lists           *aniListListCache
	shows           *showsCache
	store           cache.Cache
	datasets        datasetSync
	coordinator     *runCoordinator
	activity        *activityPublisher
	runCtx          context.Context
	queries         *dbgen.Queries
	logger          *slog.Logger
	now             func() time.Time
}

func (sy *syncer) register(mux *http.ServeMux, a *auth) {
	sy.registerAnime(mux, a)
	sy.registerApply(mux, a)
	sy.registerActivity(mux, a)
	sy.registerAudit(mux, a)
	sy.registerMaintenance(mux, a)
	mux.HandleFunc("POST /api/sync", a.authenticated(sy.syncNow))
	mux.HandleFunc("GET /api/sync/plan", a.authenticated(sy.storedPlan))
}

func (sy *syncer) syncNow(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	username, err := sy.trackers.aniListUsername(r.Context(), s.UserID)
	if err != nil {
		internalError(w, sy.logger, err)
		return
	}
	if username == nil {
		writeError(w, http.StatusConflict, codeAniListNotLinked)
		return
	}
	plan, ok, err := sy.coordinator.compute(r.Context(), s.UserID, func() (syncPlanJSON, error) {
		return sy.runSync(sy.runCtx, s.UserID, *username, triggerManual)
	})
	var media mediaError
	switch {
	case !ok:
		sy.logger.Info("manual sync refused, another sync is running", "user_id", s.UserID)
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.As(err, &media):
		sy.plex.writeMediaError(w, media.error)
	case err != nil:
		sy.trackers.writeAniListError(w, err)
	default:
		writeJSON(w, plan)
	}
}

func (sy *syncer) storedPlan(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	row, err := sy.queries.GetSyncPlan(r.Context(), s.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, codeNoPlan)
		return
	}
	if err != nil {
		internalError(w, sy.logger, err)
		return
	}
	out := storedPlanJSON{
		ComputedAt: row.ComputedAt.Time, Trigger: syncTrigger(row.Trigger), Outcome: row.Outcome,
		Mode: syncMode(row.Mode), Written: int(row.Written), Notice: row.Notice.String,
	}
	err = json.Unmarshal(row.Plan, &out.syncPlanJSON)
	if err == nil {
		err = json.Unmarshal(row.Failed, &out.Failed)
	}
	if err != nil {
		internalError(w, sy.logger, err)
		return
	}
	writeJSON(w, out)
}

func (sy *syncer) runSync(ctx context.Context, userID int64, username string, trigger syncTrigger) (plan syncPlanJSON, err error) {
	run := sy.activity.begin(userID, trigger, scheduleModeDryRun)
	plan, err = sy.computeSyncPlan(ctx, run, userID, username, trigger, scheduleModeDryRun)
	if err != nil {
		run.failed(err)
		return plan, err
	}
	run.finished(len(plan.Changes), 0, 0)
	return plan, nil
}

func (sy *syncer) computeSyncPlan(ctx context.Context, run *runActivity, userID int64, username string, trigger syncTrigger, mode syncMode) (plan syncPlanJSON, err error) {
	run.readingPlex()
	shows, lookup, err := sy.userShows(ctx, userID)
	if err != nil {
		return syncPlanJSON{}, mediaError{err}
	}
	run.readingAniList()
	sy.lists.invalidate(ctx, aniListListKey(username))
	list, err := sy.lists.get(ctx, aniListListKey(username), func() ([]anilist.ListEntry, error) {
		return sy.aniListClient.UserList(ctx, username)
	})
	if err != nil {
		return syncPlanJSON{}, err
	}
	plan = sy.planFor(ctx, shows, lookup, list)
	if err := sy.storePlan(ctx, userID, plan, trigger, mode); err != nil {
		return syncPlanJSON{}, err
	}
	sy.logger.Info("sync plan computed", "user_id", userID, "trigger", trigger, "mode", mode, "plex_shows", len(shows), "anilist_entries", len(list), "changes", len(plan.Changes), "skipped", len(plan.Skipped))
	return plan, nil
}

func (sy *syncer) planFor(ctx context.Context, shows []show, lookup mediaLookup, list []anilist.ListEntry) syncPlanJSON {
	current := map[int64]listState{}
	totals := map[int64]*int{}
	for _, e := range list {
		current[int64(e.MediaID)] = listState{Status: e.Status, Progress: e.Progress}
		totals[int64(e.MediaID)] = e.Episodes
	}

	plan := syncPlanJSON{Changes: []planChange{}, Skipped: []skippedJSON{}}
	for _, show := range shows {
		if show.status != statusMapped {
			plan.Skipped = append(plan.Skipped, skippedJSON{Title: show.title, Status: show.status, Reason: show.reason})
		}
	}
	facts := entryFactsOf(shows)
	var needTotal []int
	for _, f := range facts {
		if totals[f.anilistID] == nil {
			needTotal = append(needTotal, int(f.anilistID))
		}
	}
	unresolved := sy.aniListMetadata.fetchAbsent(ctx, lookup, needTotal)
	for _, f := range facts {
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
		if change, ok := planEntry(f, cur); ok {
			plan.Changes = append(plan.Changes, change)
		}
	}
	return plan
}

func (sy *syncer) storePlan(ctx context.Context, userID int64, plan syncPlanJSON, trigger syncTrigger, mode syncMode) error {
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return sy.queries.UpsertSyncPlan(ctx, dbgen.UpsertSyncPlanParams{
		UserID: userID, Plan: raw, ComputedAt: pgtype.Timestamptz{Time: sy.now(), Valid: true}, Trigger: string(trigger), Outcome: string(outcomeSucceeded), Mode: string(mode),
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
