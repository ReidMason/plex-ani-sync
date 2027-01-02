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
	// ErrChangesNotInPlan means a chosen change isn't in the stored plan, such as when a newer one replaced it.
	ErrChangesNotInPlan = errors.New("chosen changes are not in the stored plan")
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

type approvedEpisode struct {
	show   restore.ShowChanges
	change *restore.EpisodeChange
	write  *copyToMark
}

// ApplyRestorePlan backs the Media Source up, then marks the approved additions as played and the approved removals as unplayed, unless they already are.
// It returns ErrInvalidItems, ErrNoPlan, ErrChangesNotInPlan, ErrRestoreTargetMissing, ErrRestoreAccountChanged, a
// RestoreTargetUnavailableError, or ErrSyncInProgress while another run is active, and then writes nothing.
func (sy *syncer) ApplyRestorePlan(userID int64, approval RestoreApproval) (RestoreApplied, error) {
	if len(approval.Entries) > 0 {
		return sy.applyAniListRestorePlan(userID, approval)
	}
	if len(approval.Additions)+len(approval.Removals) == 0 {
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
	additions, err := findApprovedEpisodes(plan.MediaSource.Additions, approval.Additions)
	if err != nil {
		return RestoreApplied{}, err
	}
	removals, err := findApprovedEpisodes(plan.MediaSource.Removals, approval.Removals)
	if err != nil {
		return RestoreApplied{}, err
	}
	target, saved, err := sy.backUpBeforeRestore(ctx, userID, plan)
	if err != nil {
		return RestoreApplied{}, err
	}
	stillMatched, err := sy.matchAgain(ctx, plan, target)
	if err != nil {
		return RestoreApplied{}, err
	}
	toWatch, err := sy.recheck(ctx, target, stillMatched, additions, store.MarkedAsWatched)
	if err != nil {
		return RestoreApplied{}, err
	}
	toUnwatch, err := sy.recheck(ctx, target, stillMatched, removals, store.MarkedAsUnwatched)
	if err != nil {
		return RestoreApplied{}, err
	}
	sy.writeRestore(ctx, userID, target, toWatch, toUnwatch)
	out := RestoreApplied{Backup: saved}
	out.settle(plan.MediaSource, slices.Concat(additions, removals))
	out.Plan = RestorePlan{restorePlanContent: plan.restorePlanContent, MadeAt: madeAt}
	if err := sy.saveRestorePlan(context.WithoutCancel(ctx), userID, plan, madeAt); err != nil {
		return RestoreApplied{}, err
	}
	sy.logger.Info("restore plan applied", "user_id", userID, "media_source_id", target.source.ID, "backup_before_id", saved.ID, "written", out.Written, "not_needed", out.NotNeeded, "failed", out.Failed)
	return out, nil
}

func findApprovedEpisodes(shows []restore.ShowChanges, itemIDs []string) ([]*approvedEpisode, error) {
	byItem := map[string]*approvedEpisode{}
	for _, show := range shows {
		for i := range show.Episodes {
			byItem[show.Episodes[i].ItemID] = &approvedEpisode{show: show, change: &show.Episodes[i]}
		}
	}
	var out []*approvedEpisode
	for _, id := range itemIDs {
		a := byItem[id]
		if a == nil {
			return nil, ErrChangesNotInPlan
		}
		if a.write == nil {
			a.write = &copyToMark{itemID: id}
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
		return restoreTarget{}, Backup{}, errors.Join(err, sy.recordUnreadTarget(ctx, planned.ID, err))
	}
	if target.current.Origin.AccountID != plan.TargetAccountID {
		return restoreTarget{}, Backup{}, ErrRestoreAccountChanged
	}
	saved, unsaveable, err := sy.saveAndRecord(ctx, userID, sy.sourceSubject(target.source.ID), target.current, backupBeforeRestore)
	if unsaveable != nil {
		failed, err := sy.recordSourceFailure(ctx, userID, unavailableSource{source: target.source, cause: unsaveable}, backupBeforeRestore, store.BackupAttempts{})
		return restoreTarget{}, Backup{}, errors.Join(RestoreTargetUnavailableError{[]failedBackupJSON{failed}}, err)
	}
	if err != nil {
		return restoreTarget{}, Backup{}, err
	}
	return target, *saved, nil
}

// recordUnreadTarget is for a User who left the page before the Restore stopped. Reading the server already logged why.
func (sy *syncer) recordUnreadTarget(ctx context.Context, sourceID int64, err error) error {
	var unavailable RestoreTargetUnavailableError
	if !errors.As(err, &unavailable) {
		return nil
	}
	for _, failed := range unavailable.Unavailable {
		if failed.ID == sourceID {
			return sy.sourceSubject(sourceID).recordFailed(ctx, failed.failure, sy.now())
		}
	}
	return nil
}

// recheck settles the items that the Backup made just before shows are already as wanted or can't be trusted to be the same, and returns the rest.
func (sy *syncer) recheck(ctx context.Context, target restoreTarget, stillMatched matchRecheck, approved []*approvedEpisode, wanted store.MarkedAs) ([]*approvedEpisode, error) {
	items := restore.ItemsOf(*target.current.MediaSource)
	var writable []*approvedEpisode
	var shows []show
	for _, a := range approved {
		now, doubt := items.Recheck(a.show, *a.change)
		isNeeded, matchDoubt := stillMatched(a.change.ItemID)
		switch doubt = cmp.Or(doubt, matchDoubt); {
		case doubt != "":
			a.write.failure = doubt
		case now.Watched == (wanted == store.MarkedAsWatched), !isNeeded:
			a.write.outcome = copyNotNeeded
		case wanted == store.MarkedAsUnwatched && whyNotUnwatched(now, *a.change) != "":
			a.write.failure = whyNotUnwatched(now, *a.change)
		default:
			a.write.showTitle, a.write.EpisodeRef = now.ShowTitle, now.EpisodeRef
			a.write.ItemDetails = mirror.ItemDetails{ExternalIDs: now.ExternalIDs, LastPlayedAt: a.change.LastPlayedAt}
			a.write.backedUpPlayedAt = now.ShownPlayedAt
			writable, shows = append(writable, a), append(shows, newShow(target.source, media.Show{ExternalIDs: now.ShowExternalIDs}))
		}
	}
	if err := sy.resolveTVDBIDs(ctx, shows); err != nil {
		return nil, err
	}
	for i, s := range shows {
		writable[i].write.tvdbID = s.tvdbID
	}
	return writable, nil
}

func (sy *syncer) writeRestore(ctx context.Context, userID int64, target restoreTarget, toWatch, toUnwatch []*approvedEpisode) {
	defer sy.dropCachedShows(context.WithoutCancel(ctx), selection{source: target.source, sameAs: target.sameKind}, target.opened.SignInID())
	writes := sy.newServerWrites(userID, target.source, target.current.Origin.Identity, target.opened, store.WrittenByRestore, triggerManual)
	if len(toWatch) > 0 {
		writes.writeAll(ctx, writesOf(toWatch))
	}
	if len(toUnwatch) > 0 {
		writes.unwatchAll(ctx, target.opened, eachAlone(writesOf(toUnwatch)))
		sy.log(ctx).Info("episodes marked as unwatched on media source", "user_id", userID, "media_source_id", target.source.ID, "approved", len(toUnwatch), "written", countWritten(writesOf(toUnwatch)))
	}
}

func eachAlone(copies []*copyToMark) [][]*copyToMark {
	out := make([][]*copyToMark, len(copies))
	for i, c := range copies {
		out[i] = []*copyToMark{c}
	}
	return out
}

// settle counts the outcomes, and leaves only what failed or wasn't approved in the plan.
func (r *RestoreApplied) settle(plan *mediaSourceRestoreJSON, approved []*approvedEpisode) {
	settled := map[string]bool{}
	for _, a := range approved {
		a.change.Failure = a.write.failure
		switch a.write.outcome {
		case copyKept, copyPlayedSince:
			r.Failed += a.change.Count()
			continue
		case copyWritten:
			r.Written += a.change.Count()
		case copyNotNeeded:
			r.NotNeeded += a.change.Count()
		}
		settled[a.change.ItemID] = true
	}
	plan.Additions, plan.Removals = withoutItems(plan.Additions, settled), withoutItems(plan.Removals, settled)
}

func withoutItems(shows []restore.ShowChanges, itemIDs map[string]bool) []restore.ShowChanges {
	for i := range shows {
		shows[i].Episodes = slices.DeleteFunc(shows[i].Episodes, func(e restore.EpisodeChange) bool { return itemIDs[e.ItemID] })
	}
	return slices.DeleteFunc(shows, func(s restore.ShowChanges) bool { return len(s.Episodes) == 0 })
}
