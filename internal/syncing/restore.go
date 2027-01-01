package syncing

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

var (
	// ErrBackupUnreadable means its contents are damaged, or were encrypted with another key.
	ErrBackupUnreadable = errors.New("backup could not be read")
	// ErrBackupNotRestorable means it can't be restored to what was chosen, as a list can't to a server.
	ErrBackupNotRestorable = errors.New("backup can't be restored to that")
	// ErrRestoreTargetMissing means the chosen Media Source isn't one of the User's or, when none was chosen, that none is the server, and on Jellyfin
	// the user, the Backup was made of.
	ErrRestoreTargetMissing = errors.New("the server to restore to is not a media source")
)

// RestoreTargetUnavailableError has the Media Source to restore to, or each that could be it, and why it couldn't be read.
type RestoreTargetUnavailableError struct{ Unavailable []failedBackupJSON }

func (e RestoreTargetUnavailableError) Error() string {
	return "the media source to restore to could not be read"
}

// storedTimePrecision is the database's, so that a plan just made can be told from another by its date.
const storedTimePrecision = time.Microsecond

type restoreAccount string

const (
	accountSame      restoreAccount = "same"
	accountDifferent restoreAccount = "different"
	accountUnknown   restoreAccount = "unknown"
	// accountSeparate means the servers have no accounts in common to compare, such as one of Plex and one of Jellyfin.
	accountSeparate restoreAccount = "separate"
)

type restoredBackupJSON struct {
	ID     int64            `json:"id"`
	MadeAt time.Time        `json:"madeAt"`
	Origin backupOriginJSON `json:"origin"`
}

// mediaSourceRestoreJSON has an Account that isn't the same when the changes could be another person's history. SameServer means the Backup was made of
// the target, at any address.
type mediaSourceRestoreJSON struct {
	Target     mediaSourceJSON `json:"target"`
	SameServer bool            `json:"sameServer"`
	Account    restoreAccount  `json:"account"`
	restore.MediaSourceChanges
}

type restorePlanContent struct {
	Backup      restoredBackupJSON      `json:"backup"`
	MediaSource *mediaSourceRestoreJSON `json:"mediaSource,omitempty"`
	AniList     *aniListRestoreJSON     `json:"anilist,omitempty"`
}

// storedRestorePlan also says what the target was, as another server or account can be behind it by the time the plan is applied.
type storedRestorePlan struct {
	restorePlanContent
	TargetIdentity  string `json:"targetIdentity"`
	TargetAccountID string `json:"targetAccountId,omitempty"`
	// SavedContents is the Backup's document when changes were found by matching, as it can be deleted before they are checked again.
	SavedContents []byte `json:"savedContents,omitempty"`
}

// RestorePlan has the changes that would bring a Media Source or Tracker back to a Backup, which may have been deleted since.
type RestorePlan struct {
	restorePlanContent
	MadeAt time.Time `json:"madeAt"`
}

// RestorePlan returns ErrNoPlan when the User has never made one, or it was encrypted with another key.
func (sy *syncer) RestorePlan(ctx context.Context, userID int64) (RestorePlan, error) {
	stored, madeAt, err := sy.openRestorePlan(ctx, userID)
	return RestorePlan{restorePlanContent: stored.restorePlanContent, MadeAt: madeAt}, err
}

func (sy *syncer) openRestorePlan(ctx context.Context, userID int64) (stored storedRestorePlan, madeAt time.Time, err error) {
	row, err := sy.db.RestorePlan(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return stored, madeAt, ErrNoPlan
	}
	if err != nil {
		return stored, madeAt, err
	}
	raw, err := sy.box.Open(row.PlanEncrypted)
	if err != nil {
		sy.logger.Warn("open restore plan failed", "user_id", userID, "error", err)
		return stored, madeAt, ErrNoPlan
	}
	err = json.Unmarshal(raw, &stored)
	return stored, row.MadeAt.UTC(), err
}

// RestoreRun returns nil when no Restore Plan is being made or applied for the User.
func (sy *syncer) RestoreRun(userID int64) *RestoreRun {
	return sy.coordinator.reported(userID).restore
}

// MakeRestorePlan replaces the User's Restore Plan with one made from a fresh read of the chosen Media Source, or of the server the Backup was made of
// when targetID is 0. A Backup of AniList is compared with the account linked now. It returns store.ErrNotFound when the Backup is not the user's,
// ErrBackupUnreadable, ErrBackupNotRestorable, ErrRestoreTargetMissing, a RestoreTargetUnavailableError, ErrAniListNotLinked, trackers.ErrNotAuthorised, a
// RestoreTrackerUnavailableError, or ErrSyncInProgress while another run is active, and then keeps the earlier plan.
func (sy *syncer) MakeRestorePlan(userID, backupID, targetID int64) (RestorePlan, error) {
	release, ok := sy.coordinator.exclusive(userID, reportedRun{restore: &RestoreRun{Kind: RestoreRunPlan, StartedAt: sy.now()}})
	if !ok {
		return RestorePlan{}, ErrSyncInProgress
	}
	defer release()
	// A User who leaves the page midway still gets the plan.
	ctx := sy.runCtx
	saved, err := sy.openBackup(ctx, userID, backupID)
	if err != nil {
		return RestorePlan{}, err
	}
	if saved.Tracker != nil && targetID == 0 {
		return sy.makeAniListRestorePlan(ctx, userID, backupID, saved)
	}
	if saved.MediaSource == nil {
		return RestorePlan{}, ErrBackupNotRestorable
	}
	target, err := sy.readChosenTarget(ctx, userID, targetID, saved.Origin)
	if err != nil {
		return RestorePlan{}, err
	}
	isSameServer := isSameServer(saved.Origin, target.current.Origin)
	changes, err := sy.compareWithTarget(ctx, saved, target, isSameServer)
	if err != nil {
		return RestorePlan{}, err
	}
	content := restorePlanContent{
		Backup: restoredBackupJSON{ID: backupID, MadeAt: saved.MadeAt, Origin: backupOriginJSON{Kind: saved.Origin.Kind, Address: saved.Origin.Address}},
		MediaSource: &mediaSourceRestoreJSON{
			Target: toMediaSourceJSON(target.source), SameServer: isSameServer, Account: compareAccounts(saved.Origin, target.current.Origin), MediaSourceChanges: changes,
		},
	}
	if report := changes.Report(); !isSameServer || len(report.Matched)+len(report.Skipped) > 0 {
		logMatching(sy.logger.With("user_id", userID, "plan", "restore", "media_source_id", target.source.ID), report)
	}
	plan := RestorePlan{restorePlanContent: content, MadeAt: sy.now().UTC().Truncate(storedTimePrecision)}
	stored := storedRestorePlan{restorePlanContent: content, TargetIdentity: target.current.Origin.Identity, TargetAccountID: target.current.Origin.AccountID}
	if changes.IsMatched() {
		if stored.SavedContents, err = saved.Encode(); err != nil {
			return RestorePlan{}, err
		}
	}
	if err := sy.saveRestorePlan(ctx, userID, stored, plan.MadeAt); err != nil {
		return RestorePlan{}, err
	}
	sy.logger.Info("restore plan made", "user_id", userID, "backup_id", backupID, "media_source_id", target.source.ID, "same_server", isSameServer, "account", plan.MediaSource.Account,
		"shows_to_add", len(plan.MediaSource.Additions), "shows_to_remove", len(plan.MediaSource.Removals), "skipped", len(plan.MediaSource.Skipped))
	return plan, nil
}

func (sy *syncer) openBackup(ctx context.Context, userID, backupID int64) (backup.Document, error) {
	saved, err := sy.db.BackupContents(ctx, backupID, userID)
	if err != nil {
		return backup.Document{}, err
	}
	contents, err := sy.box.Open(saved.Encrypted)
	if err != nil {
		return backup.Document{}, fmt.Errorf("%w: %w", ErrBackupUnreadable, err)
	}
	document, err := backup.Decode(contents)
	if err != nil {
		return backup.Document{}, fmt.Errorf("%w: %w", ErrBackupUnreadable, err)
	}
	return document, nil
}

func (sy *syncer) saveRestorePlan(ctx context.Context, userID int64, plan storedRestorePlan, madeAt time.Time) error {
	raw, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	sealed, err := sy.box.Seal(raw)
	if err != nil {
		return err
	}
	return sy.db.SaveRestorePlan(ctx, userID, store.RestorePlan{PlanEncrypted: sealed, MadeAt: madeAt})
}

// restoreTarget has what was read through opened, which keeps the sign-in it was read with.
type restoreTarget struct {
	source  store.MediaSource
	opened  mediasource.RestorableSource
	current backup.Document
	// sameKind has every Media Source that could be the same server.
	sameKind []store.MediaSource
}

// readRestoreTarget finds the server by its own ID, as its address can have changed or now be another server's.
func (sy *syncer) readRestoreTarget(ctx context.Context, userID int64, origin backup.Origin) (restoreTarget, error) {
	sources, err := sy.db.ListMediaSources(ctx, userID)
	if err != nil {
		return restoreTarget{}, err
	}
	sources = slices.DeleteFunc(sources, func(s store.MediaSource) bool { return s.Kind != origin.Kind })
	slices.SortStableFunc(sources, func(a, b store.MediaSource) int {
		return cmp.Compare(rankOf(a, origin), rankOf(b, origin))
	})
	var unavailable []unavailableSource
	for _, source := range sources {
		target, unavailableCause, err := sy.readIfIdentifiedAs(ctx, userID, source, origin.Identity)
		switch {
		case err != nil:
			return restoreTarget{}, err
		case unavailableCause != nil:
			sy.logger.Warn("media source could not be read to restore to", "user_id", userID, "media_source_id", source.ID, "error", unavailableCause)
			unavailable = append(unavailable, unavailableSource{source: source, cause: unavailableCause})
		case target != nil:
			target.sameKind = sources
			return *target, nil
		}
	}
	if len(unavailable) == 0 {
		return restoreTarget{}, ErrRestoreTargetMissing
	}
	return restoreTarget{}, sy.restoreTargetUnavailable(ctx, userID, unavailable)
}

func (sy *syncer) restoreTargetUnavailable(ctx context.Context, userID int64, unavailable []unavailableSource) error {
	if err := sy.findExpiredSignIns(ctx, userID, unavailable); err != nil {
		return err
	}
	return RestoreTargetUnavailableError{whyNotRestorable(unavailable)}
}

// readIfIdentifiedAs returns nil for another server than the one wanted, if any.
func (sy *syncer) readIfIdentifiedAs(ctx context.Context, userID int64, source store.MediaSource, wanted string) (target *restoreTarget, unavailableCause, err error) {
	opened, openErr := sy.mediaSources.OpenToRestore(ctx, userID, source)
	unavailableCause, err = splitOpenError(openErr)
	if err != nil || unavailableCause != nil {
		return nil, unavailableCause, err
	}
	identity, unavailableCause := opened.Identity(ctx)
	// Adapters report a cancelled request as unreachable.
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if unavailableCause != nil || wanted != "" && identity != wanted {
		return nil, unavailableCause, nil
	}
	current, unavailableCause, err := sy.readDocument(ctx, userID, source, opened, sy.now())
	if err != nil || unavailableCause != nil || current.Origin.Identity != identity {
		return nil, unavailableCause, err
	}
	return &restoreTarget{source: source, opened: opened, current: current}, nil, nil
}

func rankOf(source store.MediaSource, origin backup.Origin) int {
	if source.URL == origin.Address {
		return 0
	}
	return 1
}

func whyNotRestorable(unavailable []unavailableSource) []failedBackupJSON {
	described := toUnavailableJSON(unavailable)
	out := make([]failedBackupJSON, len(unavailable))
	for i, u := range unavailable {
		failure := sourceFailure(u)
		if failure == failedEmpty {
			failure = failedLibrariesMissing
		}
		out[i] = failedBackupJSON{unavailableJSON: described[i], Reason: failure.reason(), failure: failure}
	}
	return out
}

func compareAccounts(saved, current backup.Origin) restoreAccount {
	switch {
	case saved.Kind != current.Kind:
		return accountSeparate
	case saved.Identity == current.Identity && mediasource.Kind(current.Kind).IdentityNamesUser():
		return accountSame
	case mediasource.Kind(current.Kind).IdentityNamesUser():
		if isSameServer(saved, current) {
			return accountDifferent
		}
		return accountSeparate
	case saved.AccountID == "" || current.AccountID == "":
		return accountUnknown
	case saved.AccountID == current.AccountID:
		return accountSame
	}
	return accountDifferent
}
