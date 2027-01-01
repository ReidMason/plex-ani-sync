package syncing

import (
	"context"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	failureIdentifiedAnew    = "It has been identified differently since this plan was made. Make a new plan to see it"
	failurePlayedSincePlan   = "It has been played again since this plan was made. Make a new plan to see it"
	failurePlayedSinceBackup = "It was played again during the restore"
	failureStopping          = "Not tried, because the app was stopping"
)

func writesOf(approved []*approvedEpisode) []*copyToMark {
	out := make([]*copyToMark, len(approved))
	for i, a := range approved {
		out[i] = a.write
	}
	return out
}

// whyNotUnwatched says what the User didn't know when approving a removal. It is empty when nothing has changed.
func whyNotUnwatched(now restore.Found, planned restore.EpisodeChange) string {
	var plannedIDs media.ExternalIDs
	if planned.ExternalIDs != nil {
		plannedIDs = media.ExternalIDs(*planned.ExternalIDs)
	}
	switch {
	case now.ExternalIDs != plannedIDs:
		return failureIdentifiedAnew
	case !isSameDate(now.LastPlayedAt, planned.LastPlayedAt):
		return failurePlayedSincePlan
	}
	return ""
}

func isSameDate(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// unwatchAll marks whole items, so every Episode one holds. It takes the source apart from the one it reads, which a Mirror has too.
func (w *serverWrites) unwatchAll(ctx context.Context, opened mediasource.RestorableSource, approved []*approvedEpisode) {
	if len(approved) == 0 {
		return
	}
	var g errgroup.Group
	g.SetLimit(maxConcurrentMarks)
	for _, a := range approved {
		g.Go(func() error {
			w.unwatch(ctx, opened, a)
			return nil
		})
	}
	_ = g.Wait()
	w.log(ctx).Info("episodes marked as unwatched on media source", "user_id", w.userID, "media_source_id", w.source.ID, "approved", len(approved), "written", countWritten(writesOf(approved)))
}

func (w *serverWrites) unwatch(ctx context.Context, opened mediasource.RestorableSource, a *approvedEpisode) {
	c := a.write
	if c.failure = w.whyNotTried(ctx); c.failure != "" || !w.isPlayedAsBackedUp(ctx, a) {
		return
	}
	ids, err := w.record(ctx, []*copyToMark{c}, store.MarkedAsUnwatched)
	if err != nil {
		w.log(ctx).Error("could not record an unwatch", "user_id", w.userID, "error", err)
		c.failure = failureNotRecordable
		return
	}
	err = opened.MarkUnplayed(ctx, c.itemID)
	w.noteAnswer(err)
	result := store.MirrorResult{Outcome: store.MirrorSucceeded}
	if err != nil {
		w.log(ctx).Warn("unwatch failed", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
		result = resultOfFailedMark(err)
		c.failure = result.Failure
	} else {
		c.outcome = copyWritten
	}
	if err := w.db.FinishMirrorRecord(context.WithoutCancel(ctx), ids[0], result); err != nil {
		w.log(ctx).Error("could not record the result of an unwatch", "user_id", w.userID, "mirror_record_id", ids[0], "error", err)
	}
}

func (w *serverWrites) whyNotTried(ctx context.Context) string {
	if ctx.Err() != nil {
		return failureStopping
	}
	return w.whyStopped()
}

// isPlayedAsBackedUp settles an item that is unplayed, as marking it would clear its resume position, or whose last play the Backup doesn't have.
func (w *serverWrites) isPlayedAsBackedUp(ctx context.Context, a *approvedEpisode) bool {
	state, err := w.opened.PlayState(ctx, a.write.itemID)
	switch {
	case err != nil:
		w.log(ctx).Warn("could not check an item before unwatching it", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", a.write.itemID, "error", err)
		a.write.failure = w.noteUnreadable(ctx, err)
	case !state.Played:
		a.write.outcome = copyNotNeeded
	case !isSameDate(state.LastPlayedAt, a.shownPlayedAt):
		a.write.failure = failurePlayedSinceBackup
	default:
		return true
	}
	return false
}
