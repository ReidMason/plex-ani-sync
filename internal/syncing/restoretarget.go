package syncing

import (
	"context"
	"fmt"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// readChosenTarget reads the server of origin when targetID is 0.
func (sy *syncer) readChosenTarget(ctx context.Context, userID, targetID int64, origin backup.Origin) (restoreTarget, error) {
	if targetID == 0 {
		return sy.readRestoreTarget(ctx, userID, origin)
	}
	sources, err := sy.db.ListMediaSources(ctx, userID)
	if err != nil {
		return restoreTarget{}, err
	}
	at := slices.IndexFunc(sources, func(s store.MediaSource) bool { return s.ID == targetID })
	if at < 0 {
		return restoreTarget{}, ErrRestoreTargetMissing
	}
	target, unavailableCause, err := sy.readIfIdentifiedAs(ctx, userID, sources[at], "")
	switch {
	case err != nil:
		return restoreTarget{}, err
	case unavailableCause != nil:
		sy.logger.Warn("media source could not be read to restore to", "user_id", userID, "media_source_id", targetID, "error", unavailableCause)
		return restoreTarget{}, sy.restoreTargetUnavailable(ctx, userID, []unavailableSource{{source: sources[at], cause: unavailableCause}})
	case target == nil:
		// It became another server while it was read.
		return restoreTarget{}, ErrRestoreTargetMissing
	}
	return *target, nil
}

func isSameServer(a, b backup.Origin) bool {
	return a.Kind == b.Kind && mediasource.Kind(a.Kind).IsSameServer(a.Identity, b.Identity)
}

func (sy *syncer) compareWithTarget(ctx context.Context, saved backup.Document, target restoreTarget, isSameServer bool) (restore.MediaSourceChanges, error) {
	ids, err := sy.showIDs(ctx, *saved.MediaSource, *target.current.MediaSource)
	if err != nil {
		return restore.MediaSourceChanges{}, err
	}
	return restore.CompareMediaSources(*saved.MediaSource, *target.current.MediaSource, restore.Matching{IsSameServer: isSameServer, ShowIDs: ids}), nil
}

func (sy *syncer) showIDs(ctx context.Context, servers ...backup.MediaSource) (restore.ShowIDs, error) {
	out := restore.ShowIDs{}
	var keys []backup.ExternalIDs
	var shows []show
	for _, server := range servers {
		for _, library := range server.Libraries {
			for _, s := range library.Shows {
				key := restore.KeyOf(s)
				if _, seen := out[key]; seen {
					continue
				}
				out[key] = restore.ShowID{}
				keys, shows = append(keys, key), append(shows, newShow(store.MediaSource{}, media.Show{ExternalIDs: media.ExternalIDs(key)}))
			}
		}
	}
	if err := sy.resolveTVDBIDs(ctx, shows); err != nil {
		return nil, err
	}
	for i, s := range shows {
		out[keys[i]] = restore.ShowID{TVDB: s.tvdbID, MissingReason: s.missingTVDBReason()}
	}
	return out, nil
}

// matchRecheck says whether an item is still to be changed, or why that is in doubt.
type matchRecheck func(itemID string) (isNeeded bool, doubt string)

// matchAgain compares the whole Backup with the server as it is now, if the plan was made by matching. An item can still hold the Episode it did, and no
// longer be the only or certain match for the one in the Backup.
func (sy *syncer) matchAgain(ctx context.Context, plan storedRestorePlan, target restoreTarget) (matchRecheck, error) {
	if len(plan.SavedContents) == 0 {
		return func(string) (bool, string) { return true, "" }, nil
	}
	saved, err := backup.Decode(plan.SavedContents)
	if err != nil {
		return nil, fmt.Errorf("reading the backup kept with the plan: %w", err)
	}
	changes, err := sy.compareWithTarget(ctx, saved, target, plan.MediaSource.SameServer)
	return changes.Recheck, err
}
