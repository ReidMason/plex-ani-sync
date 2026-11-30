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

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const (
	triggerScheduled = "scheduled"

	scheduleModeDryRun = "dry_run"
	scheduleModeApply  = "apply"

	scheduleCheckInterval = time.Hour
)

type scheduleJSON struct {
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"`
	Timezone string `json:"timezone"`
}

type scheduler struct {
	mu  sync.Mutex
	loc *time.Location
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
	writeJSON(w, out)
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
	writeJSON(w, scheduleJSON{Enabled: body.Enabled, Mode: body.Mode, Timezone: p.scheduler.loc.String()})
}

// runDueSyncs runs a Scheduled Sync for every enabled User who has not had a successful one since the most recent midnight.
func (p *plexLink) runDueSyncs(ctx context.Context) {
	p.scheduler.mu.Lock()
	defer p.scheduler.mu.Unlock()
	rows, err := p.queries.ListEnabledScheduledSyncs(ctx)
	if err != nil {
		p.logger.Error("list scheduled syncs failed", "error", err)
		return
	}
	now := p.now().In(p.scheduler.loc)
	year, month, day := now.Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, p.scheduler.loc)
	for _, row := range rows {
		enabledBefore := row.EnabledAt.Valid && row.EnabledAt.Time.Before(midnight)
		ranSince := row.LastSucceededAt.Valid && !row.LastSucceededAt.Time.Before(midnight)
		if enabledBefore && !ranSince && ctx.Err() == nil {
			p.runScheduled(ctx, row.UserID, row.Username)
		}
	}
}

func (p *plexLink) runScheduled(ctx context.Context, userID int64, username string) {
	ran := false
	_, ok, err := p.coordinator.compute(userID, func() (syncPlanJSON, error) {
		ran = true
		return p.runSync(ctx, userID, username, triggerScheduled)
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
	if err := p.queries.MarkScheduledSyncSucceeded(ctx, dbgen.MarkScheduledSyncSucceededParams{UserID: userID, LastSucceededAt: at}); err != nil {
		p.logger.Error("mark scheduled sync succeeded", "error", err)
	}
}
