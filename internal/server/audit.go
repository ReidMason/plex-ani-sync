package server

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const (
	triggerManual = "manual"

	outcomeSucceeded    = "succeeded"
	outcomeFailed       = "failed"
	outcomeNotAttempted = "not_attempted"
)

type auditState struct {
	Status   string `json:"status"`
	Progress int    `json:"progress"`
}

// auditChange is one attempted write; Before is nil when the Entry was not on the list.
type auditChange struct {
	AniListID int64
	Before    *auditState
	After     auditState
	Outcome   string
}

type auditRecordJSON struct {
	ID        int64       `json:"id"`
	AniListID int64       `json:"anilistId"`
	Title     string      `json:"title"`
	Trigger   string      `json:"trigger"`
	CreatedAt time.Time   `json:"createdAt"`
	Before    *auditState `json:"before"`
	After     auditState  `json:"after"`
	Outcome   string      `json:"outcome"`
}

// recordAudit is the one path every Sync, manual or scheduled, logs its writes through.
func (p *plexLink) recordAudit(ctx context.Context, userID int64, trigger string, changes []auditChange) {
	now := pgtype.Timestamptz{Time: p.now(), Valid: true}
	for _, c := range changes {
		params := dbgen.InsertAuditRecordParams{
			UserID: userID, CreatedAt: now, Trigger: trigger, AnilistID: c.AniListID,
			AfterStatus: c.After.Status, AfterProgress: int32(c.After.Progress), Outcome: c.Outcome,
		}
		if c.Before != nil {
			params.BeforeStatus = pgtype.Text{String: c.Before.Status, Valid: true}
			params.BeforeProgress = pgtype.Int4{Int32: int32(c.Before.Progress), Valid: true}
		}
		if err := p.queries.InsertAuditRecord(ctx, params); err != nil {
			p.logger.Error("could not record audit record", "error", err, "user", userID, "anilist_id", c.AniListID)
		}
	}
}

func auditStatesBefore(list []anilist.ListEntry) map[int64]auditState {
	out := make(map[int64]auditState, len(list))
	for _, e := range list {
		out[int64(e.MediaID)] = auditState{Status: e.Status, Progress: e.Progress}
	}
	return out
}

func (p *plexLink) registerAudit(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/audit-records", a.authenticated(p.listAuditRecords))
}

func (p *plexLink) listAuditRecords(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	rows, err := p.queries.ListAuditRecords(r.Context(), s.UserID)
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	ids := make([]int, len(rows))
	for i, row := range rows {
		ids[i] = int(row.AnilistID)
	}
	titles, _ := p.anilist.cachedMedia(r.Context(), ids)
	out := make([]auditRecordJSON, len(rows))
	for i, row := range rows {
		out[i] = auditRecordJSON{
			ID: row.ID, AniListID: row.AnilistID, Title: mediaTitle(titles[int(row.AnilistID)]), Trigger: row.Trigger,
			CreatedAt: row.CreatedAt.Time.UTC(),
			After:     auditState{Status: row.AfterStatus, Progress: int(row.AfterProgress)}, Outcome: row.Outcome,
		}
		if row.BeforeStatus.Valid {
			out[i].Before = &auditState{Status: row.BeforeStatus.String, Progress: int(row.BeforeProgress.Int32)}
		}
	}
	writeJSON(w, out)
}

func mediaTitle(m anilist.Media) string {
	if m.TitleEnglish != "" {
		return m.TitleEnglish
	}
	return m.TitleRomaji
}
