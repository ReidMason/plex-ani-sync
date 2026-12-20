package syncing

import (
	"context"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type auditOutcome string

const (
	triggerManual syncTrigger = "manual"

	outcomeSucceeded    auditOutcome = "succeeded"
	outcomeFailed       auditOutcome = "failed"
	outcomeNotAttempted auditOutcome = "not_attempted"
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
	Outcome   auditOutcome
}

type AuditRecord struct {
	ID        int64        `json:"id"`
	AniListID int64        `json:"anilistId"`
	Title     string       `json:"title"`
	Trigger   string       `json:"trigger"`
	CreatedAt time.Time    `json:"createdAt"`
	Before    *auditState  `json:"before"`
	After     auditState   `json:"after"`
	Outcome   auditOutcome `json:"outcome"`
}

func (sy *syncer) recordAudit(ctx context.Context, userID int64, trigger syncTrigger, changes []auditChange) {
	if err := sy.insertAuditRecords(ctx, userID, trigger, changes); err != nil {
		sy.logger.Error("could not record audit records", "error", err, "user", userID)
	}
}

func (sy *syncer) insertAuditRecords(ctx context.Context, userID int64, trigger syncTrigger, changes []auditChange) error {
	now := sy.now()
	return sy.db.InTx(ctx, func(tx store.Store) error {
		for _, c := range changes {
			record := store.AuditRecord{
				UserID: userID, CreatedAt: now, Trigger: string(trigger), AniListID: c.AniListID,
				AfterStatus: c.After.Status, AfterProgress: c.After.Progress, Outcome: string(c.Outcome),
			}
			if c.Before != nil {
				record.BeforeStatus = &c.Before.Status
				record.BeforeProgress = &c.Before.Progress
			}
			if err := tx.InsertAuditRecord(ctx, record); err != nil {
				return err
			}
		}
		return nil
	})
}

func auditStatesBefore(list []anilist.ListEntry) map[int64]auditState {
	out := make(map[int64]auditState, len(list))
	for _, e := range list {
		out[int64(e.MediaID)] = auditState{Status: e.Status, Progress: e.Progress}
	}
	return out
}

func (sy *syncer) AuditRecords(ctx context.Context, userID int64) ([]AuditRecord, error) {
	rows, err := sy.db.ListAuditRecords(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(rows))
	for i, row := range rows {
		ids[i] = int(row.AniListID)
	}
	titles, _, _ := sy.aniListMetadata.cachedMedia(ctx, ids)
	out := make([]AuditRecord, len(rows))
	for i, row := range rows {
		out[i] = AuditRecord{
			ID: row.ID, AniListID: row.AniListID, Title: mediaTitle(titles[int(row.AniListID)]), Trigger: row.Trigger,
			CreatedAt: row.CreatedAt.UTC(),
			After:     auditState{Status: row.AfterStatus, Progress: row.AfterProgress}, Outcome: auditOutcome(row.Outcome),
		}
		if row.BeforeStatus != nil && row.BeforeProgress != nil {
			out[i].Before = &auditState{Status: *row.BeforeStatus, Progress: *row.BeforeProgress}
		}
	}
	return out, nil
}

func mediaTitle(m anilist.Media) string {
	if m.TitleEnglish != "" {
		return m.TitleEnglish
	}
	return m.TitleRomaji
}
