package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
	_ "time/tzdata" // zones must resolve in minimal container images

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const (
	triggerScheduled = "scheduled"

	noticeNotAuthorised = "not_authorised"

	scheduleModeDryRun = "dry_run"
	scheduleModeApply  = "apply"

	scheduleCheckInterval = time.Hour
)

type scheduleJSON struct {
	Enabled  bool       `json:"enabled"`
	Mode     string     `json:"mode"`
	Timezone string     `json:"timezone"`
	NextRun  *time.Time `json:"nextRunAt,omitempty"`
}

type scheduler struct {
	loc      *time.Location
	mu       sync.Mutex
	inflight map[int64]struct{}
	runs     sync.WaitGroup
}

func (s *scheduler) claim(userID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.inflight[userID]; busy {
		return false
	}
	s.inflight[userID] = struct{}{}
	return true
}

func (s *scheduler) release(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.inflight, userID)
}

func (p *plexLink) registerSchedule(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/schedule", a.authenticated(p.getSchedule))
	mux.HandleFunc("PUT /api/schedule", a.authenticated(p.putSchedule))
}

func (p *plexLink) getSchedule(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	out := scheduleJSON{Mode: scheduleModeDryRun, Timezone: p.scheduler.loc.String()}
	row, err := p.queries.GetScheduledSync(r.Context(), s.UserID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		internalError(w, p.logger, err)
		return
	default:
		out.Enabled, out.Mode = row.Enabled, row.Mode
	}
	out.NextRun = p.nextScheduledRun(out.Enabled)
	writeJSON(w, out)
}

func (p *plexLink) nextScheduledRun(enabled bool) *time.Time {
	if !enabled {
		return nil
	}
	next := p.midnight(1)
	return &next
}

func (p *plexLink) midnight(daysAhead int) time.Time {
	year, month, day := p.now().In(p.scheduler.loc).Date()
	return time.Date(year, month, day+daysAhead, 0, 0, 0, 0, p.scheduler.loc)
}

func (p *plexLink) putSchedule(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	var body struct {
		Enabled bool   `json:"enabled"`
		Mode    string `json:"mode"`
	}
	if json.NewDecoder(r.Body).Decode(&body) != nil || (body.Mode != scheduleModeDryRun && body.Mode != scheduleModeApply) {
		writeError(w, http.StatusBadRequest, "invalid_schedule")
		return
	}
	err := p.queries.UpsertScheduledSync(r.Context(), dbgen.UpsertScheduledSyncParams{
		UserID: s.UserID, Enabled: body.Enabled, Mode: body.Mode, Now: pgtype.Timestamptz{Time: p.now(), Valid: true},
	})
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	writeJSON(w, scheduleJSON{Enabled: body.Enabled, Mode: body.Mode, Timezone: p.scheduler.loc.String(), NextRun: p.nextScheduledRun(body.Enabled)})
}

// runDueSyncs starts a Scheduled Sync for every enabled User who has not had a successful one since the most recent midnight.
// Runs are independent, so a hung one only holds up its own User.
func (p *plexLink) runDueSyncs(ctx context.Context) {
	rows, err := p.queries.ListEnabledScheduledSyncs(ctx)
	if err != nil {
		p.logger.Error("list scheduled syncs failed", "error", err)
		return
	}
	midnight := p.midnight(0)
	for _, row := range rows {
		enabledBefore := row.EnabledAt.Valid && row.EnabledAt.Time.Before(midnight)
		ranSince := row.LastSucceededAt.Valid && !row.LastSucceededAt.Time.Before(midnight)
		if enabledBefore && !ranSince && ctx.Err() == nil && p.scheduler.claim(row.UserID) {
			p.scheduler.runs.Go(func() {
				defer p.scheduler.release(row.UserID)
				p.runScheduled(ctx, row.UserID, row.Username, row.Mode)
			})
		}
	}
}

func (p *plexLink) runScheduled(ctx context.Context, userID int64, username, mode string) {
	ran := false
	var applied appliedRun
	_, ok, err := p.coordinator.compute(ctx, userID, func() (syncPlanJSON, error) {
		ran = true
		run := p.activity.begin(userID, triggerScheduled, mode)
		plan, err := p.computeSyncPlan(ctx, run, userID, username, triggerScheduled, mode)
		switch {
		case err != nil:
			run.failed(err)
		case mode == scheduleModeApply:
			applied = p.applyPlan(ctx, run, userID, username, plan)
		default:
			run.finished(len(plan.Changes), 0, 0)
		}
		return plan, err
	})
	if !ok || !ran || ctx.Err() != nil {
		return
	}
	at := pgtype.Timestamptz{Time: p.now(), Valid: true}
	if err != nil {
		p.logger.Warn("scheduled sync failed", "error", err)
		if err := p.queries.RecordFailedSyncPlan(ctx, dbgen.RecordFailedSyncPlanParams{UserID: userID, ComputedAt: at, Trigger: triggerScheduled}); err != nil {
			p.logger.Error("record failed scheduled sync", "error", err)
		}
		return
	}
	if mode == scheduleModeApply {
		p.recordApplied(ctx, userID, applied)
	}
	if applied.retry {
		return
	}
	if err := p.queries.MarkScheduledSyncSucceeded(ctx, dbgen.MarkScheduledSyncSucceededParams{UserID: userID, LastSucceededAt: at}); err != nil {
		p.logger.Error("mark scheduled sync succeeded", "error", err)
	}
}

type failedEntryJSON struct {
	AniListID int64  `json:"anilistId"`
	Title     string `json:"title"`
	Reason    string `json:"reason"`
}

type appliedRun struct {
	written int
	failed  []failedEntryJSON
	notice  string
	retry   bool
}

// applyPlan Syncs every change in the plan; without a usable Authorisation it writes nothing and says so in the notice.
func (p *plexLink) applyPlan(ctx context.Context, run *runActivity, userID int64, username string, plan syncPlanJSON) appliedRun {
	out := appliedRun{failed: []failedEntryJSON{}}
	token, err := p.trackerToken(ctx, userID)
	if err != nil {
		if errors.Is(err, errNotAuthorised) {
			out.notice = noticeNotAuthorised
			run.finished(len(plan.Changes), 0, 0)
		} else {
			p.logger.Error("read tracker token for scheduled sync", "error", err)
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
	list, _ := p.lists.get(ctx, username, func() ([]anilist.ListEntry, error) { return nil, errListNotCached })
	results, throttled, err := p.writeEntries(ctx, writeBatch{run: run, userID: userID, trigger: triggerScheduled, token: token, username: username, list: list, entries: entries})
	if errors.Is(err, anilist.ErrUnauthorised) {
		out.notice = noticeNotAuthorised
		run.finished(len(plan.Changes), 0, 0)
		return out
	}
	if err != nil {
		p.logger.Warn("scheduled sync write failed", "error", err)
		run.failed(err)
		out.retry = true
		return out
	}
	for _, r := range results {
		switch r.Result {
		case resultSynced:
			out.written++
		case resultFailed:
			out.failed = append(out.failed, failedEntryJSON{AniListID: r.AniListID, Title: titles[r.AniListID], Reason: r.Reason})
		case resultNotAttempted:
			out.retry = true
		}
	}
	out.retry = out.retry || throttled != nil
	return out
}

func (p *plexLink) recordApplied(ctx context.Context, userID int64, run appliedRun) {
	mode, outcome := scheduleModeApply, outcomeSucceeded
	if run.notice != "" {
		mode = scheduleModeDryRun
	}
	if run.retry {
		outcome = outcomeFailed
	}
	failed, _ := json.Marshal(run.failed)
	err := p.queries.RecordSyncPlanApplied(ctx, dbgen.RecordSyncPlanAppliedParams{
		UserID: userID, Mode: mode, Written: int32(run.written), Failed: failed,
		Notice: pgtype.Text{String: run.notice, Valid: run.notice != ""}, Outcome: outcome,
	})
	if err != nil {
		p.logger.Error("record applied scheduled sync", "error", err)
	}
}
