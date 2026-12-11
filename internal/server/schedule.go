package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"
	_ "time/tzdata" // zones must resolve in minimal container images

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const (
	triggerScheduled syncTrigger = "scheduled"

	noticeNotAuthorised = "not_authorised"

	scheduleModeDryRun syncMode = "dry_run"
	scheduleModeApply  syncMode = "apply"

	scheduleCheckInterval = time.Hour
)

type syncTrigger string

type syncMode string

type scheduleJSON struct {
	Enabled  bool       `json:"enabled"`
	Mode     syncMode   `json:"mode"`
	Timezone string     `json:"timezone"`
	NextRun  *time.Time `json:"nextRunAt,omitempty"`
}

type scheduler struct {
	loc  *time.Location
	runs sync.WaitGroup
}

type schedule struct {
	sync        *syncer
	trackers    *trackers
	scheduler   *scheduler
	coordinator *runCoordinator
	activity    *activityPublisher
	lists       *aniListListCache
	queries     *dbgen.Queries
	logger      *slog.Logger
	now         func() time.Time
}

func (sc *schedule) register(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/schedule", a.authenticated(sc.getSchedule))
	mux.HandleFunc("PUT /api/schedule", a.authenticated(sc.putSchedule))
}

func (sc *schedule) getSchedule(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	out := scheduleJSON{Mode: scheduleModeDryRun, Timezone: sc.scheduler.loc.String()}
	row, err := sc.queries.GetScheduledSync(r.Context(), s.UserID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		internalError(w, sc.logger, err)
		return
	default:
		out.Enabled, out.Mode = row.Enabled, syncMode(row.Mode)
	}
	out.NextRun = sc.nextScheduledRun(out.Enabled)
	writeJSON(w, out)
}

func (sc *schedule) nextScheduledRun(enabled bool) *time.Time {
	if !enabled {
		return nil
	}
	next := sc.midnight(1)
	return &next
}

func (sc *schedule) midnight(daysAhead int) time.Time {
	year, month, day := sc.now().In(sc.scheduler.loc).Date()
	return time.Date(year, month, day+daysAhead, 0, 0, 0, 0, sc.scheduler.loc)
}

func (sc *schedule) putSchedule(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	var body struct {
		Enabled bool     `json:"enabled"`
		Mode    syncMode `json:"mode"`
	}
	if !decodeJSON(w, r, &body, maxSmallBodyBytes, codeInvalidSchedule) {
		return
	}
	if body.Mode != scheduleModeDryRun && body.Mode != scheduleModeApply {
		writeError(w, http.StatusBadRequest, codeInvalidSchedule)
		return
	}
	err := sc.queries.UpsertScheduledSync(r.Context(), dbgen.UpsertScheduledSyncParams{
		UserID: s.UserID, Enabled: body.Enabled, Mode: string(body.Mode), Now: pgtype.Timestamptz{Time: sc.now(), Valid: true},
	})
	if err != nil {
		internalError(w, sc.logger, err)
		return
	}
	sc.logger.Info("schedule updated", "user_id", s.UserID, "enabled", body.Enabled, "mode", body.Mode)
	writeJSON(w, scheduleJSON{Enabled: body.Enabled, Mode: body.Mode, Timezone: sc.scheduler.loc.String(), NextRun: sc.nextScheduledRun(body.Enabled)})
}

func (sc *schedule) runDueSyncs(ctx context.Context) {
	rows, err := sc.queries.ListEnabledScheduledSyncs(ctx)
	if err != nil {
		sc.logger.Error("list scheduled syncs failed", "error", err)
		return
	}
	midnight := sc.midnight(0)
	for _, row := range rows {
		enabledBefore := row.EnabledAt.Valid && row.EnabledAt.Time.Before(midnight)
		ranSince := row.LastSucceededAt.Valid && !row.LastSucceededAt.Time.Before(midnight)
		if enabledBefore && !ranSince && ctx.Err() == nil {
			sc.scheduler.runs.Go(func() {
				sc.runScheduled(ctx, row.UserID, row.Username, syncMode(row.Mode))
			})
		}
	}
}

func (sc *schedule) runScheduled(ctx context.Context, userID int64, username string, mode syncMode) {
	var applied appliedRun
	log := sc.logger.With("user_id", userID, "mode", mode)
	plan, ok, err := sc.coordinator.tryCompute(userID, func() (syncPlanJSON, error) {
		log.Info("scheduled sync started")
		run := sc.activity.begin(userID, triggerScheduled, mode)
		plan, err := sc.sync.computeSyncPlan(ctx, run, userID, username, triggerScheduled, mode)
		switch {
		case err != nil:
			run.failed(err)
		case mode == scheduleModeApply:
			applied = sc.applyPlan(ctx, run, userID, username, plan)
		default:
			run.finished(len(plan.Changes), 0, 0)
		}
		return plan, err
	})
	if !ok {
		log.Info("scheduled sync skipped, another sync is running")
		return
	}
	if ctx.Err() != nil {
		log.Warn("scheduled sync interrupted", "error", ctx.Err())
		return
	}
	at := pgtype.Timestamptz{Time: sc.now(), Valid: true}
	if err != nil {
		sc.logger.Warn("scheduled sync failed", "user_id", userID, "mode", mode, "error", err)
		if err := sc.queries.RecordFailedSyncPlan(ctx, dbgen.RecordFailedSyncPlanParams{UserID: userID, ComputedAt: at, Trigger: string(triggerScheduled)}); err != nil {
			sc.logger.Error("record failed scheduled sync", "error", err)
		}
		return
	}
	if mode == scheduleModeApply {
		sc.recordApplied(ctx, userID, plan, applied)
	}
	log.Info("scheduled sync finished", "changes", len(plan.Changes), "written", applied.written, "failed", len(applied.failed), "will_retry", applied.retry, "notice", applied.notice)
	if applied.retry {
		return
	}
	if err := sc.queries.MarkScheduledSyncSucceeded(ctx, dbgen.MarkScheduledSyncSucceededParams{UserID: userID, LastSucceededAt: at}); err != nil {
		sc.logger.Error("mark scheduled sync succeeded", "error", err)
	}
}

type failedEntryJSON struct {
	AniListID int64  `json:"anilistId"`
	Title     string `json:"title"`
	Reason    string `json:"reason"`
}

type appliedRun struct {
	written int
	synced  map[int64]bool
	failed  []failedEntryJSON
	notice  string
	retry   bool
}

func (sc *schedule) applyPlan(ctx context.Context, run *runActivity, userID int64, username string, plan syncPlanJSON) appliedRun {
	out := appliedRun{failed: []failedEntryJSON{}, synced: map[int64]bool{}}
	token, err := sc.trackers.trackerToken(ctx, userID)
	if err != nil {
		if errors.Is(err, errNotAuthorised) {
			out.notice = noticeNotAuthorised
			run.finished(len(plan.Changes), 0, 0)
		} else {
			sc.logger.Error("read tracker token for scheduled sync", "error", err)
			out.retry = true
			run.failed(err)
		}
		return out
	}
	if len(plan.Changes) == 0 {
		run.finished(0, 0, 0)
		return out
	}
	entries := make([]anilist.SaveEntry, len(plan.Changes))
	titles := make(map[int64]string, len(plan.Changes))
	for i, c := range plan.Changes {
		entries[i] = anilist.SaveEntry{MediaID: int(c.AniListID), Status: c.Proposed.Status, Progress: c.Proposed.Progress}
		titles[c.AniListID] = c.Title
	}
	list, _ := sc.lists.get(ctx, aniListListKey(username), func() ([]anilist.ListEntry, error) { return nil, errListNotCached })
	written, err := sc.sync.writeEntries(ctx, writeBatch{run: run, userID: userID, trigger: triggerScheduled, token: token, username: username, list: list, entries: entries, titles: titles})
	if errors.Is(err, anilist.ErrUnauthorised) {
		out.notice = noticeNotAuthorised
		run.finished(len(plan.Changes), 0, 0)
		return out
	}
	if err != nil {
		sc.logger.Warn("scheduled sync write failed", "error", err)
		run.failed(err)
		out.retry = true
		return out
	}
	for _, r := range written.results {
		switch r.Result {
		case resultSynced:
			out.written++
			out.synced[r.AniListID] = true
		case resultFailed:
			out.failed = append(out.failed, failedEntryJSON{AniListID: r.AniListID, Title: titles[r.AniListID], Reason: r.Reason})
		case resultNotAttempted:
			out.retry = true
		}
	}
	out.retry = out.retry || written.throttled != nil
	return out
}

func (sc *schedule) recordApplied(ctx context.Context, userID int64, plan syncPlanJSON, run appliedRun) {
	plan.Changes = slices.DeleteFunc(slices.Clone(plan.Changes), func(c planChange) bool { return run.synced[c.AniListID] })
	rawPlan, _ := json.Marshal(plan)
	mode, outcome := scheduleModeApply, outcomeSucceeded
	if run.notice != "" {
		mode = scheduleModeDryRun
	}
	if run.retry {
		outcome = outcomeFailed
	}
	failed, _ := json.Marshal(run.failed)
	err := sc.queries.RecordSyncPlanApplied(ctx, dbgen.RecordSyncPlanAppliedParams{
		UserID: userID, Mode: string(mode), Written: int32(run.written), Failed: failed,
		Notice: pgtype.Text{String: run.notice, Valid: run.notice != ""}, Outcome: string(outcome), Plan: rawPlan,
	})
	if err != nil {
		sc.logger.Error("record applied scheduled sync", "error", err)
	}
}
