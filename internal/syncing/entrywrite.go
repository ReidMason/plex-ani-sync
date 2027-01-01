package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	entryNotRecordable    = "It couldn't be recorded in the audit log, so it wasn't changed"
	entryUnconfirmed      = "AniList gave no clear answer, so it may or may not have been changed. Make a new plan to see"
	entryNotSaved         = "AniList didn't save it"
	entryNotDeleted       = "AniList didn't delete it"
	entryStillThere       = "AniList said that it was deleted, but it is still on the list"
	entryOfAnother        = "AniList answered about another entry, so check this one on AniList"
	entrySavedDifferently = "AniList didn't save this as asked: "
	entryRefused          = "AniList refused it: "
)

// entryWrites is the one place that writes more to AniList than status and progress. It writes in turn, as requests to AniList are limited.
type entryWrites struct {
	*syncer
	userID int64
	target aniListTarget
}

func (sy *syncer) newEntryWrites(userID int64, target aniListTarget) *entryWrites {
	return &entryWrites{syncer: sy, userID: userID, target: target}
}

func (w *entryWrites) writeAll(ctx context.Context, approved []*approvedEntry) {
	defer w.lists.invalidate(context.WithoutCancel(ctx), aniListListKey(w.target.list.Username))
	var stopped string
	for chunk := range slices.Chunk(approved, anilist.MaxEntryChanges) {
		if stopped == "" {
			stopped = w.writeChunk(ctx, chunk)
			continue
		}
		failEntries(chunk, stopped)
	}
}

func failEntries(entries []*approvedEntry, failure string) {
	for _, a := range entries {
		a.change.Failure = failure
	}
}

// writeChunk returns why nothing more can be written, or nothing when it can.
func (w *entryWrites) writeChunk(ctx context.Context, chunk []*approvedEntry) (stopped string) {
	now, err := w.read(ctx, chunk)
	if err != nil {
		w.logger.Warn("could not check entries before restoring them", "user_id", w.userID, "error", err)
		stopped = whyEntriesNotWritten(err)
		failEntries(chunk, stopped)
		return stopped
	}
	var writable []*approvedEntry
	for _, a := range chunk {
		notNeeded, doubt := a.change.Recheck(now[a.change.MediaID])
		if doubt == "" && !notNeeded {
			doubt = a.change.CanStillBeWrittenTo(w.target.account())
		}
		a.change.Failure = doubt
		switch {
		case notNeeded:
			a.outcome = entryNotNeeded
		case doubt == "":
			writable = append(writable, a)
		}
	}
	if len(writable) == 0 {
		return ""
	}
	// Recorded first, so that no write goes unrecorded if the app stops midway.
	recordIDs, err := w.record(ctx, writable)
	if err != nil {
		w.logger.Error("could not record entries to restore", "user_id", w.userID, "error", err)
		failEntries(writable, entryNotRecordable)
		return ""
	}
	answers, err := w.aniListClient.ChangeEntries(ctx, w.target.token, w.changesOf(writable))
	if err != nil {
		w.logger.Warn("anilist took no changes", "user_id", w.userID, "entries", len(writable), "error", err)
		stopped = whyEntriesNotWritten(err)
		failEntries(writable, stopped)
		for i, a := range writable {
			w.finish(ctx, recordIDs[i], a, outcomeNotAttempted, a.change.Restored)
		}
		return stopped
	}
	w.settleAnswers(ctx, writable, recordIDs, answers)
	return ""
}

func (w *entryWrites) read(ctx context.Context, entries []*approvedEntry) (map[int]*backup.Entry, error) {
	mediaIDs := make([]int, len(entries))
	for i, a := range entries {
		mediaIDs[i] = a.change.MediaID
	}
	now, err := w.aniListClient.EntriesOf(ctx, w.target.token, w.target.list.UserID, mediaIDs)
	return entriesNow(now, w.now()), err
}

func (w *entryWrites) changesOf(entries []*approvedEntry) []anilist.EntryChange {
	out := make([]anilist.EntryChange, len(entries))
	for i, a := range entries {
		out[i] = anilist.EntryChange{ID: a.change.EntryID, MediaID: a.change.MediaID, Save: entrySaveOf(*a.change, w.target.account())}
	}
	return out
}

// settleAnswers looks up what AniList didn't say clearly, and everything it says it deleted.
func (w *entryWrites) settleAnswers(ctx context.Context, entries []*approvedEntry, recordIDs []int64, answers []anilist.EntryAnswer) {
	var after map[int]*backup.Entry
	var unreadable error
	if slices.ContainsFunc(answers, func(a anilist.EntryAnswer) bool { return a.Saved == nil && a.Refusal == "" }) {
		if after, unreadable = w.read(ctx, entries); unreadable != nil {
			w.logger.Warn("could not check entries after restoring them", "user_id", w.userID, "error", unreadable)
		}
	}
	for i, a := range entries {
		found := after[a.change.MediaID]
		if saved := answers[i].Saved; saved != nil {
			found = new(backup.EntryOf(*saved, w.now()))
		}
		outcome := a.judge(answers[i], found, unreadable != nil)
		result := a.change.Restored
		if outcome == outcomeFailed && result != nil && found != nil {
			result = a.change.Current
		}
		w.finish(ctx, recordIDs[i], a, outcome, result)
	}
}

// judge compares the Entry as it is after the change, or nil when it isn't on the list, with what was asked for.
func (a *approvedEntry) judge(answer anilist.EntryAnswer, found *backup.Entry, unreadable bool) auditOutcome {
	change := a.change
	isDeletion := change.Restored == nil
	switch {
	case answer.Refusal != "":
		change.Failure = entryRefused + answer.Refusal
	case answer.Saved == nil && unreadable:
		change.Failure = entryUnconfirmed
		return outcomeUnconfirmed
	case isDeletion && found == nil:
		a.outcome = entryWritten
		return outcomeSucceeded
	case isDeletion && answer.Deleted:
		change.Failure = entryStillThere
	case isDeletion:
		change.Failure = entryNotDeleted
	case found == nil:
		change.Failure = entryNotSaved
	case found.MediaID != change.MediaID, change.EntryID != 0 && found.EntryID != change.EntryID:
		change.Failure = entryOfAnother
	default:
		missing := change.Missing(*found)
		if len(missing) == 0 {
			a.outcome = entryWritten
			return outcomeSucceeded
		}
		change.Failure = entrySavedDifferently + restore.NamesOf(missing)
		change.StartFrom(*found)
	}
	return outcomeFailed
}

func (w *entryWrites) record(ctx context.Context, entries []*approvedEntry) ([]int64, error) {
	ids := make([]int64, len(entries))
	for _, a := range entries {
		a.before = a.change.Current
	}
	err := w.db.InTx(ctx, func(tx store.Store) error {
		for i, a := range entries {
			result, err := w.resultOf(a, outcomeUnconfirmed, a.change.Restored)
			if err != nil {
				return err
			}
			record := store.AuditRecord{
				UserID: w.userID, CreatedAt: w.now(), Trigger: string(triggerRestore), AniListID: int64(a.change.MediaID),
				AfterStatus: result.AfterStatus, AfterProgress: result.AfterProgress, Outcome: result.Outcome, DetailsEncrypted: result.DetailsEncrypted,
			}
			if before := a.before; before != nil {
				record.BeforeStatus, record.BeforeProgress = &before.Status, &before.Progress
			}
			if ids[i], err = tx.InsertAuditRecord(ctx, record); err != nil {
				return err
			}
		}
		return nil
	})
	return ids, err
}

func (w *entryWrites) resultOf(a *approvedEntry, outcome auditOutcome, after *restore.EntryValues) (store.AuditResult, error) {
	out := store.AuditResult{Outcome: string(outcome)}
	if after != nil {
		out.AfterStatus, out.AfterProgress = &after.Status, &after.Progress
	}
	raw, err := json.Marshal(auditDetails{Title: a.change.Title, Before: a.before, After: after, Failure: a.change.Failure})
	if err == nil {
		out.DetailsEncrypted, err = w.box.Seal(raw)
	}
	return out, err
}

func (w *entryWrites) finish(ctx context.Context, recordID int64, a *approvedEntry, outcome auditOutcome, after *restore.EntryValues) {
	result, err := w.resultOf(a, outcome, after)
	if err == nil {
		err = w.db.FinishAuditRecord(context.WithoutCancel(ctx), recordID, result)
	}
	if err != nil {
		w.logger.Error("could not record the result of restoring an entry", "user_id", w.userID, "audit_record_id", recordID, "outcome", outcome, "error", err)
	}
}

func whyEntriesNotWritten(cause error) string {
	switch {
	case errors.Is(cause, context.Canceled):
		return "The app stopped before it was written"
	case errors.Is(cause, anilist.ErrUnauthorised):
		return "AniList no longer accepts its authorisation. Authorise it again"
	default:
		return whyAniListNotBackedUp(cause)
	}
}
