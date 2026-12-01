package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

type skippedJSON struct {
	Title  string `json:"title"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type syncPlanJSON struct {
	Changes []planChange  `json:"changes"`
	Skipped []skippedJSON `json:"skipped"`
}

type storedPlanJSON struct {
	syncPlanJSON
	ComputedAt time.Time         `json:"computedAt"`
	Trigger    string            `json:"trigger"`
	Outcome    string            `json:"outcome"`
	Mode       string            `json:"mode"`
	Written    int               `json:"written"`
	Failed     []failedEntryJSON `json:"failed"`
	Notice     string            `json:"notice,omitempty"`
}

type mediaError struct{ error }

func (p *plexLink) registerSync(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("POST /api/sync", a.authenticated(p.syncNow))
	mux.HandleFunc("GET /api/sync/plan", a.authenticated(p.storedPlan))
}

func (p *plexLink) syncNow(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	username, err := p.aniListUsername(r.Context(), s.UserID)
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	if username == nil {
		writeError(w, http.StatusConflict, "anilist_not_linked")
		return
	}
	plan, ok, err := p.coordinator.compute(r.Context(), s.UserID, func() (syncPlanJSON, error) {
		return p.runSync(p.runCtx, s.UserID, *username, triggerManual)
	})
	var media mediaError
	switch {
	case !ok:
		writeError(w, http.StatusConflict, "sync_in_progress")
	case errors.As(err, &media):
		p.writeMediaError(w, media.error)
	case err != nil:
		p.writeAniListError(w, err)
	default:
		writeJSON(w, plan)
	}
}

func (p *plexLink) storedPlan(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	row, err := p.queries.GetSyncPlan(r.Context(), s.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no_plan")
		return
	}
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	out := storedPlanJSON{
		ComputedAt: row.ComputedAt.Time, Trigger: row.Trigger, Outcome: row.Outcome,
		Mode: row.Mode, Written: int(row.Written), Notice: row.Notice.String,
	}
	err = json.Unmarshal(row.Plan, &out.syncPlanJSON)
	if err == nil {
		err = json.Unmarshal(row.Failed, &out.Failed)
	}
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	writeJSON(w, out)
}

func (p *plexLink) runSync(ctx context.Context, userID int64, username, trigger string) (plan syncPlanJSON, err error) {
	run := p.activity.begin(userID, trigger, scheduleModeDryRun)
	plan, err = p.computeSyncPlan(ctx, run, userID, username, trigger, scheduleModeDryRun)
	if err != nil {
		run.failed(err)
		return plan, err
	}
	run.finished(len(plan.Changes), 0, 0)
	return plan, nil
}

func (p *plexLink) computeSyncPlan(ctx context.Context, run *runActivity, userID int64, username, trigger, mode string) (plan syncPlanJSON, err error) {
	run.readingPlex()
	shows, lookup, err := p.userShows(ctx, userID)
	if err != nil {
		return syncPlanJSON{}, mediaError{err}
	}
	run.readingAniList()
	p.lists.invalidate(ctx, username)
	list, err := p.lists.get(ctx, username, func() ([]anilist.ListEntry, error) {
		return p.anilistClient.UserList(ctx, username)
	})
	if err != nil {
		return syncPlanJSON{}, err
	}
	plan = p.planFor(ctx, shows, lookup, list)
	if err := p.storePlan(ctx, userID, plan, trigger, mode); err != nil {
		return syncPlanJSON{}, err
	}
	return plan, nil
}

func (p *plexLink) planFor(ctx context.Context, shows []showJSON, lookup mediaLookup, list []anilist.ListEntry) syncPlanJSON {
	current := map[int64]listState{}
	totals := map[int64]*int{}
	for _, e := range list {
		current[int64(e.MediaID)] = listState{Status: e.Status, Progress: e.Progress}
		totals[int64(e.MediaID)] = e.Episodes
	}

	plan := syncPlanJSON{Changes: []planChange{}, Skipped: []skippedJSON{}}
	for _, show := range shows {
		if show.Status != statusMapped {
			plan.Skipped = append(plan.Skipped, skippedJSON{Title: show.Title, Status: show.Status, Reason: show.Reason})
		}
	}
	facts := entryFactsOf(shows)
	var needTotal []int
	for _, f := range facts {
		if totals[f.anilistID] == nil {
			needTotal = append(needTotal, int(f.anilistID))
		}
	}
	unresolved := p.anilist.fetchAbsent(ctx, lookup, needTotal)
	for _, f := range facts {
		f.total = totals[f.anilistID]
		if f.total == nil {
			if unresolved[int(f.anilistID)] {
				plan.Skipped = append(plan.Skipped, skippedJSON{Title: f.title, Status: statusMapped, Reason: "AniList episode count unavailable, will retry on the next sync"})
				continue
			}
			f.total = lookup.media[int(f.anilistID)].Episodes
		}
		f.now = p.now()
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

func (p *plexLink) storePlan(ctx context.Context, userID int64, plan syncPlanJSON, trigger, mode string) error {
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	return p.queries.UpsertSyncPlan(ctx, dbgen.UpsertSyncPlanParams{
		UserID: userID, Plan: raw, ComputedAt: pgtype.Timestamptz{Time: p.now(), Valid: true}, Trigger: trigger, Outcome: outcomeSucceeded, Mode: mode,
	})
}

func entryFactsOf(shows []showJSON) []entryFacts {
	var out []entryFacts
	index := map[int64]int{}
	for _, show := range shows {
		if show.Status != statusMapped {
			continue
		}
		for _, season := range show.Seasons {
			for _, e := range season.Episodes {
				i := slices.IndexFunc(show.Mappings, func(m mappingJSON) bool { return m.covers(season.Number, e.Number) })
				if i < 0 {
					continue
				}
				id := show.Mappings[i].AniListID
				at, seen := index[id]
				if !seen {
					at = len(out)
					index[id] = at
					out = append(out, entryFacts{anilistID: id, title: show.Title})
				}
				if !slices.Contains(out[at].seasons, season.Number) {
					out[at].seasons = append(out[at].seasons, season.Number)
				}
				if !e.Watched {
					continue
				}
				out[at].watched++
				if e.LastWatchedAt != nil && (out[at].lastWatched == nil || e.LastWatchedAt.After(*out[at].lastWatched)) {
					out[at].lastWatched = e.LastWatchedAt
				}
			}
		}
	}
	return out
}
