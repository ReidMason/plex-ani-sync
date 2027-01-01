package syncing

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

var (
	// ErrRemovalsNotSupported means a change that removes history was approved.
	ErrRemovalsNotSupported = errors.New("removing history is not supported yet")
	// ErrRestoreAccountChanged means the server isn't certainly read with the account the plan was made for.
	ErrRestoreAccountChanged = errors.New("the account the restore plan was made for could not be confirmed")
)

// RestoreApproval names changes in the stored plan by their item IDs. PlanMadeAt says which plan the User saw, as an item can be in another one too.
type RestoreApproval struct {
	PlanMadeAt time.Time `json:"planMadeAt"`
	Additions  []string  `json:"additions"`
	Removals   []string  `json:"removals"`
	// Entries are the AniList IDs of the anime whose changes to approve, in a plan for AniList.
	Entries []int `json:"entries"`
}

// RestoreApplied counts Episodes, or Entries on AniList, and has the plan as it is afterwards. Failed ones are still in it. Backup is the one made just before.
type RestoreApplied struct {
	Plan      RestorePlan `json:"plan"`
	Backup    Backup      `json:"backup"`
	Written   int         `json:"written"`
	NotNeeded int         `json:"notNeeded"`
	Failed    int         `json:"failed"`
}

type approvedAddition struct {
	show   restore.ShowChanges
	change *restore.EpisodeChange
	write  *approvedCopy
}

// ApplyRestorePlan backs the Media Source up, then marks the approved additions as played, unless they have been since the plan was made. It returns
// ErrInvalidItems, ErrRemovalsNotSupported, ErrNoPlan, ErrChangesNotInPlan, ErrRestoreTargetMissing, ErrRestoreAccountChanged, a
// RestoreTargetUnavailableError, or ErrSyncInProgress while another run is active, and then writes nothing.
func (sy *syncer) ApplyRestorePlan(userID int64, approval RestoreApproval) (RestoreApplied, error) {
	if len(approval.Entries) > 0 {
		return sy.applyAniListRestorePlan(userID, approval)
	}
	switch {
	case len(approval.Removals) > 0:
		return RestoreApplied{}, ErrRemovalsNotSupported
	case len(approval.Additions) == 0:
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
	if plan.MediaSource == nil || !approval.PlanMadeAt.Equal(madeAt) {
		return RestoreApplied{}, ErrChangesNotInPlan
	}
	additions, err := findApprovedAdditions(plan.MediaSource.Additions, approval.Additions)
	if err != nil {
		return RestoreApplied{}, err
	}
	target, saved, err := sy.backUpBeforeRestore(ctx, userID, plan)
	if err != nil {
		return RestoreApplied{}, err
	}
	writable, err := sy.recheckAdditions(ctx, plan, target, additions)
	if err != nil {
		return RestoreApplied{}, err
	}
	sy.writeAdditions(ctx, userID, target, writable)
	out := RestoreApplied{Backup: saved}
	out.settle(plan.MediaSource, additions)
	out.Plan = RestorePlan{restorePlanContent: plan.restorePlanContent, MadeAt: madeAt}
	if err := sy.saveRestorePlan(context.WithoutCancel(ctx), userID, plan, madeAt); err != nil {
		return RestoreApplied{}, err
	}
	sy.logger.Info("restore plan applied", "user_id", userID, "media_source_id", target.source.ID, "backup_before_id", saved.ID, "written", out.Written, "not_needed", out.NotNeeded, "failed", out.Failed)
	return out, nil
}

func findApprovedAdditions(shows []restore.ShowChanges, itemIDs []string) ([]*approvedAddition, error) {
	byItem := map[string]*approvedAddition{}
	for _, show := range shows {
		for i := range show.Episodes {
			byItem[show.Episodes[i].ItemID] = &approvedAddition{show: show, change: &show.Episodes[i]}
		}
	}
	var out []*approvedAddition
	for _, id := range itemIDs {
		a := byItem[id]
		if a == nil {
			return nil, ErrChangesNotInPlan
		}
		if a.write == nil {
			a.write = &approvedCopy{itemID: id}
			out = append(out, a)
		}
	}
	return out, nil
}

// backUpBeforeRestore reads the server the plan was made for, and saves what it read as a Backup.
func (sy *syncer) backUpBeforeRestore(ctx context.Context, userID int64, plan storedRestorePlan) (restoreTarget, Backup, error) {
	planned := plan.MediaSource.Target
	target, err := sy.readRestoreTarget(ctx, userID, backup.Origin{Kind: planned.Kind, Address: planned.URL, Identity: plan.TargetIdentity})
	if err != nil {
		return restoreTarget{}, Backup{}, errors.Join(err, sy.recordFailedBackup(ctx, planned.ID, err))
	}
	if target.current.Origin.AccountID != plan.TargetAccountID {
		return restoreTarget{}, Backup{}, ErrRestoreAccountChanged
	}
	saved, unavailableCause, err := sy.saveSourceBackup(ctx, userID, target.source, target.current, backupBeforeRestore)
	if err != nil {
		return restoreTarget{}, Backup{}, err
	}
	if unavailableCause != nil {
		err := sy.restoreTargetUnavailable(ctx, userID, []unavailableSource{{source: target.source, cause: unavailableCause}})
		return restoreTarget{}, Backup{}, errors.Join(err, sy.recordFailedBackup(ctx, target.source.ID, err))
	}
	return target, *saved, sy.db.RecordMediaSourceBackedUp(ctx, target.source.ID, saved.MadeAt)
}

// recordFailedBackup is for a User who left the page before the Restore stopped.
func (sy *syncer) recordFailedBackup(ctx context.Context, sourceID int64, err error) error {
	var unavailable RestoreTargetUnavailableError
	if !errors.As(err, &unavailable) {
		return nil
	}
	for _, failed := range unavailable.Unavailable {
		if failed.ID == sourceID {
			return sy.db.RecordMediaSourceBackupFailed(ctx, sourceID, string(failed.failure), sy.now())
		}
	}
	return nil
}

// recheckAdditions settles the items that the Backup made just before shows are played or can't be trusted to be the same, and returns the rest.
func (sy *syncer) recheckAdditions(ctx context.Context, plan storedRestorePlan, target restoreTarget, additions []*approvedAddition) ([]*approvedCopy, error) {
	stillMatched, err := sy.matchAgain(ctx, plan, target)
	if err != nil {
		return nil, err
	}
	items := restore.ItemsOf(*target.current.MediaSource)
	var writable []*approvedCopy
	var shows []show
	for _, a := range additions {
		now, doubt := items.Recheck(a.show, *a.change)
		isNeeded, matchDoubt := stillMatched(a.change.ItemID)
		switch doubt = cmp.Or(doubt, matchDoubt); {
		case doubt != "":
			a.write.failure = doubt
		case now.Watched, !isNeeded:
			a.write.outcome = copyNotNeeded
		default:
			a.write.showTitle, a.write.EpisodeRef = now.ShowTitle, now.EpisodeRef
			a.write.ItemDetails = mirror.ItemDetails{ExternalIDs: now.ExternalIDs, LastPlayedAt: a.change.LastPlayedAt}
			writable, shows = append(writable, a.write), append(shows, newShow(target.source, media.Show{ExternalIDs: now.ShowExternalIDs}))
		}
	}
	if err := sy.resolveTVDBIDs(ctx, shows); err != nil {
		return nil, err
	}
	for i, s := range shows {
		writable[i].tvdbID = s.tvdbID
	}
	return writable, nil
}

func (sy *syncer) writeAdditions(ctx context.Context, userID int64, target restoreTarget, writable []*approvedCopy) {
	defer sy.dropCachedShows(context.WithoutCancel(ctx), selection{source: target.source, sameAs: target.sameKind}, target.opened.SignInID())
	sy.newServerWrites(userID, target.source, target.current.Origin.Identity, target.opened, store.WrittenByRestore).writeAll(ctx, writable)
}

// settle counts the outcomes, and leaves only what failed or wasn't approved in the plan.
func (r *RestoreApplied) settle(plan *mediaSourceRestoreJSON, additions []*approvedAddition) {
	settled := map[string]bool{}
	for _, a := range additions {
		a.change.Failure = a.write.failure
		switch a.write.outcome {
		case copyKept:
			r.Failed += a.change.Count()
			continue
		case copyWritten:
			r.Written += a.change.Count()
		case copyNotNeeded:
			r.NotNeeded += a.change.Count()
		}
		settled[a.change.ItemID] = true
	}
	for i := range plan.Additions {
		show := &plan.Additions[i]
		show.Episodes = slices.DeleteFunc(show.Episodes, func(e restore.EpisodeChange) bool { return settled[e.ItemID] })
	}
	plan.Additions = slices.DeleteFunc(plan.Additions, func(s restore.ShowChanges) bool { return len(s.Episodes) == 0 })
}
