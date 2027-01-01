package syncing

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

// ErrAniListNotLinked means the User has no AniList account to restore to.
var ErrAniListNotLinked = errors.New("anilist is not linked")

// RestoreTrackerUnavailableError says why the Tracker to restore to couldn't be read or backed up.
type RestoreTrackerUnavailableError struct {
	Failed failedTrackerJSON
	cause  error
}

func (e RestoreTrackerUnavailableError) Error() string {
	return "the tracker to restore to could not be backed up"
}

// aniListRestoreJSON has an Account that isn't the same when the Backup came from another one than Username.
type aniListRestoreJSON struct {
	Username string         `json:"username"`
	Account  restoreAccount `json:"account"`
	// IncompleteReason is empty for a whole Backup.
	IncompleteReason string `json:"incompleteReason,omitempty"`
	restore.TrackerChanges
}

// aniListTarget is the list as it was read with token, which every write uses too, so linking another account midway can't redirect them.
type aniListTarget struct {
	// username is as the User linked it, which AniList can write differently.
	username string
	token    string
	list     anilist.DetailedList
	current  backup.Document
}

func (t aniListTarget) account() restore.Account {
	return restore.Account{CustomLists: t.list.CustomLists, AdvancedScores: t.list.AdvancedScores}
}

// readAniListToRestore needs the Tracker to be Authorised, as private Entries and notes would be missing otherwise. It returns ErrAniListNotLinked,
// trackers.ErrNotAuthorised or a RestoreTrackerUnavailableError.
func (sy *syncer) readAniListToRestore(ctx context.Context, userID int64) (aniListTarget, error) {
	username, err := sy.trackers.Username(ctx, userID)
	if err != nil {
		return aniListTarget{}, err
	}
	if username == nil {
		return aniListTarget{}, ErrAniListNotLinked
	}
	token, err := sy.trackers.Token(ctx, userID)
	if err != nil {
		return aniListTarget{}, err
	}
	readAt := sy.now()
	list, err := sy.aniListClient.DetailedList(ctx, token, *username)
	switch {
	case ctx.Err() != nil:
		return aniListTarget{}, ctx.Err()
	case errors.Is(err, anilist.ErrUnauthorised):
		return aniListTarget{}, trackers.ErrNotAuthorised
	case err != nil:
		sy.logger.Warn("anilist could not be read to restore to", "user_id", userID, "error", err)
		return aniListTarget{}, sy.aniListNotRestorable(*username, err)
	}
	return aniListTarget{username: *username, token: token, list: list, current: backup.OfAniList(readAt, list, "")}, nil
}

func (sy *syncer) aniListNotRestorable(username string, cause error) error {
	return RestoreTrackerUnavailableError{Failed: *failedAniList(username, aniListFailure(cause), sy.now()), cause: cause}
}

// makeAniListRestorePlan needs the caller to hold the User's run.
func (sy *syncer) makeAniListRestorePlan(ctx context.Context, userID, backupID int64, saved backup.Document) (RestorePlan, error) {
	target, err := sy.readAniListToRestore(ctx, userID)
	if err != nil {
		return RestorePlan{}, err
	}
	planned := &aniListRestoreJSON{
		Username: target.list.Username, Account: accountSame, IncompleteReason: whyIncomplete(saved.Incomplete),
		TrackerChanges: restore.CompareTrackers(saved, target.current, target.account()),
	}
	if saved.Origin.Identity != target.current.Origin.Identity {
		planned.Account = accountDifferent
	}
	content := restorePlanContent{
		Backup:  restoredBackupJSON{ID: backupID, MadeAt: saved.MadeAt, Origin: backupOriginJSON{Kind: saved.Origin.Kind, Address: saved.Origin.Address}},
		AniList: planned,
	}
	plan := RestorePlan{restorePlanContent: content, MadeAt: sy.now().UTC().Truncate(storedTimePrecision)}
	stored := storedRestorePlan{restorePlanContent: content, TargetIdentity: target.current.Origin.Identity}
	if err := sy.saveRestorePlan(ctx, userID, stored, plan.MadeAt); err != nil {
		return RestorePlan{}, err
	}
	sy.logger.Info("restore plan made", "user_id", userID, "backup_id", backupID, "tracker", backup.KindAniList, "account", planned.Account,
		"entries", len(planned.Entries), "skipped", len(planned.Skipped))
	return plan, nil
}

type approvedEntry struct {
	change *restore.EntryChange
	// before is what the Entry was when it was written, as a change left in the plan then starts from what AniList made of it.
	before  *restore.EntryValues
	outcome entryOutcome
}

type entryOutcome int

const (
	// entryKept means it stays in the plan, with its Failure.
	entryKept entryOutcome = iota
	entryWritten
	entryNotNeeded
)

// applyAniListRestorePlan backs AniList up, then makes the approved changes to Entries that are still as the plan says. It returns ErrInvalidItems, ErrNoPlan,
// ErrChangesNotInPlan, ErrAniListNotLinked, trackers.ErrNotAuthorised, ErrRestoreAccountChanged, a RestoreTrackerUnavailableError, or ErrSyncInProgress while
// another run is active, and then writes nothing.
func (sy *syncer) applyAniListRestorePlan(userID int64, approval RestoreApproval) (RestoreApplied, error) {
	if len(approval.Additions)+len(approval.Removals) > 0 {
		return RestoreApplied{}, ErrInvalidItems
	}
	release, ok := sy.coordinator.exclusive(userID, reportedRun{restore: &RestoreRun{Kind: RestoreRunApply, StartedAt: sy.now()}})
	if !ok {
		return RestoreApplied{}, ErrSyncInProgress
	}
	defer release()
	// A User who leaves the page midway still gets what they approved.
	ctx := sy.runCtx
	plan, madeAt, err := sy.openRestorePlan(ctx, userID)
	if err != nil {
		return RestoreApplied{}, err
	}
	if plan.AniList == nil || !approval.PlanMadeAt.Equal(madeAt) {
		return RestoreApplied{}, ErrChangesNotInPlan
	}
	approved, err := findApprovedEntries(plan.AniList.Entries, approval.Entries)
	if err != nil {
		return RestoreApplied{}, err
	}
	target, saved, err := sy.backUpAniListBeforeRestore(ctx, userID, plan.TargetIdentity)
	if err != nil {
		return RestoreApplied{}, err
	}
	sy.newEntryWrites(userID, target).writeAll(ctx, approved)
	out := RestoreApplied{Backup: saved}
	out.settleEntries(plan.AniList, approved)
	out.Plan = RestorePlan{restorePlanContent: plan.restorePlanContent, MadeAt: madeAt}
	if err := sy.saveRestorePlan(context.WithoutCancel(ctx), userID, plan, madeAt); err != nil {
		return RestoreApplied{}, err
	}
	sy.logger.Info("restore plan applied", "user_id", userID, "tracker", backup.KindAniList, "backup_before_id", saved.ID, "written", out.Written, "not_needed", out.NotNeeded, "failed", out.Failed)
	return out, nil
}

func findApprovedEntries(entries []restore.EntryChange, mediaIDs []int) ([]*approvedEntry, error) {
	var out []*approvedEntry
	seen := map[int]bool{}
	for _, id := range mediaIDs {
		at := slices.IndexFunc(entries, func(e restore.EntryChange) bool { return e.MediaID == id })
		if at < 0 {
			return nil, ErrChangesNotInPlan
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, &approvedEntry{change: &entries[at]})
		}
	}
	return out, nil
}

// backUpAniListBeforeRestore reads the list the plan was made for, and saves what it read as a Backup.
func (sy *syncer) backUpAniListBeforeRestore(ctx context.Context, userID int64, wanted string) (aniListTarget, Backup, error) {
	target, err := sy.readAniListToRestore(ctx, userID)
	if err != nil {
		return aniListTarget{}, Backup{}, sy.recordedAniListFailure(ctx, userID, err)
	}
	if target.current.Origin.Identity != wanted {
		return aniListTarget{}, Backup{}, ErrRestoreAccountChanged
	}
	saved, err := sy.saveBackup(ctx, userID, target.current, backupBeforeRestore)
	switch {
	case errors.Is(err, backup.ErrInvalid), errors.Is(err, backup.ErrTooLarge):
		return aniListTarget{}, Backup{}, sy.recordedAniListFailure(ctx, userID, sy.aniListNotRestorable(target.username, err))
	case err != nil:
		return aniListTarget{}, Backup{}, err
	}
	sy.logger.Info("backup made", "user_id", userID, "backup_id", saved.ID, "tracker", backup.KindAniList, "trigger", backupBeforeRestore, "items", saved.Items)
	return target, saved, sy.db.RecordTrackerBackedUp(ctx, userID, backup.KindAniList, target.username, saved.MadeAt)
}

// recordedAniListFailure is for a User who left the page before the Restore stopped.
func (sy *syncer) recordedAniListFailure(ctx context.Context, userID int64, err error) error {
	var unavailable RestoreTrackerUnavailableError
	if !errors.As(err, &unavailable) {
		return err
	}
	_, recordErr := sy.recordAniListFailure(ctx, userID, unavailable.Failed.Username, unavailable.cause, backupBeforeRestore)
	return errors.Join(err, recordErr)
}

// settleEntries counts the outcomes, and leaves only what failed or wasn't approved in the plan.
func (r *RestoreApplied) settleEntries(plan *aniListRestoreJSON, approved []*approvedEntry) {
	settled := map[int]bool{}
	for _, a := range approved {
		switch a.outcome {
		case entryKept:
			r.Failed++
			continue
		case entryWritten:
			r.Written++
		case entryNotNeeded:
			r.NotNeeded++
		}
		settled[a.change.MediaID] = true
	}
	plan.Entries = slices.DeleteFunc(plan.Entries, func(e restore.EntryChange) bool { return settled[e.MediaID] })
}

// entrySaveOf puts advanced scores in the account's order. They are only sent when they change, as AniList may work the score out from them.
func entrySaveOf(change restore.EntryChange, account restore.Account) *anilist.EntrySave {
	if change.Restored == nil {
		return nil
	}
	v := change.Restored
	out := &anilist.EntrySave{
		Status: v.Status, Progress: v.Progress, Score: int(v.Score), Rewatches: v.Rewatches, Priority: v.Priority, Private: v.Private,
		HiddenFromStatusLists: v.HiddenFromStatusLists, Notes: v.Notes, CustomLists: v.CustomLists, StartedAt: dateOf(v.StartedAt), CompletedAt: dateOf(v.CompletedAt),
	}
	if change.ChangesAdvancedScores() {
		out.AdvancedScores = make([]float64, len(account.AdvancedScores))
		for i, name := range account.AdvancedScores {
			out.AdvancedScores[i] = v.AdvancedScores[name]
		}
	}
	return out
}

func dateOf(d *backup.FuzzyDate) anilist.FuzzyDate {
	if d == nil {
		return anilist.FuzzyDate{}
	}
	return anilist.FuzzyDate(*d)
}

func entriesNow(entries map[int]anilist.DetailedEntry, readAt time.Time) map[int]*backup.Entry {
	out := make(map[int]*backup.Entry, len(entries))
	for id, e := range entries {
		out[id] = new(backup.EntryOf(e, readAt))
	}
	return out
}
