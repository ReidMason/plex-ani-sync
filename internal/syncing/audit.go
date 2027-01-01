package syncing

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type auditOutcome string

const (
	triggerManual  syncTrigger = "manual"
	triggerRestore syncTrigger = "restore"

	outcomeSucceeded    auditOutcome = "succeeded"
	outcomeFailed       auditOutcome = "failed"
	outcomeNotAttempted auditOutcome = "not_attempted"
	// outcomeUnconfirmed means a Restore may or may not have changed the Entry.
	outcomeUnconfirmed auditOutcome = "unconfirmed"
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

// auditDetails is what a Restore did to everything on an Entry. Before is nil when it was added, and After when it was deleted.
type auditDetails struct {
	Title   string               `json:"title,omitempty"`
	Before  *restore.EntryValues `json:"before"`
	After   *restore.EntryValues `json:"after"`
	Failure string               `json:"failure,omitempty"`
}

// AuditRecord has no After when the Entry was deleted, and Details only for a Restore.
type AuditRecord struct {
	ID        int64         `json:"id"`
	AniListID int64         `json:"anilistId"`
	Title     string        `json:"title"`
	Trigger   string        `json:"trigger"`
	CreatedAt time.Time     `json:"createdAt"`
	Before    *auditState   `json:"before"`
	After     *auditState   `json:"after"`
	Outcome   auditOutcome  `json:"outcome"`
	Details   *auditDetails `json:"details,omitempty"`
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
				AfterStatus: &c.After.Status, AfterProgress: &c.After.Progress, Outcome: string(c.Outcome),
			}
			if c.Before != nil {
				record.BeforeStatus = &c.Before.Status
				record.BeforeProgress = &c.Before.Progress
			}
			if _, err := tx.InsertAuditRecord(ctx, record); err != nil {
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
			CreatedAt: row.CreatedAt.UTC(), Before: auditStateOf(row.BeforeStatus, row.BeforeProgress), After: auditStateOf(row.AfterStatus, row.AfterProgress),
			Outcome: auditOutcome(row.Outcome), Details: sy.openAuditDetails(row),
		}
		if out[i].Title == "" && out[i].Details != nil {
			out[i].Title = out[i].Details.Title
		}
	}
	return out, nil
}

func auditStateOf(status *string, progress *int) *auditState {
	if status == nil || progress == nil {
		return nil
	}
	return &auditState{Status: *status, Progress: *progress}
}

// openAuditDetails gives nil for a Sync, and for details encrypted with another key.
func (sy *syncer) openAuditDetails(row store.AuditRecord) *auditDetails {
	if row.DetailsEncrypted == nil {
		return nil
	}
	raw, err := sy.box.Open(row.DetailsEncrypted)
	var out auditDetails
	if err == nil {
		err = json.Unmarshal(raw, &out)
	}
	if err != nil {
		sy.logger.Warn("open audit record details failed", "user_id", row.UserID, "audit_record_id", row.ID, "error", err)
		return nil
	}
	return &out
}

func mediaTitle(m anilist.Media) string {
	if m.TitleEnglish != "" {
		return m.TitleEnglish
	}
	return m.TitleRomaji
}
