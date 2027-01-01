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

// unwatchAll marks whole items, so every Episode one holds. The items given together are copies of one Episode, and all are left alone once any was played again.
func (w *serverWrites) unwatchAll(ctx context.Context, opened mediasource.UnwatchingSource, episodes [][]*copyToMark) {
	var g errgroup.Group
	g.SetLimit(maxConcurrentMarks)
	for _, copies := range episodes {
		g.Go(func() error {
			for _, c := range w.playedAsBackedUp(ctx, opened, copies) {
				w.unwatch(ctx, opened, c)
			}
			return nil
		})
	}
	_ = g.Wait()
}

func (w *serverWrites) unwatch(ctx context.Context, opened mediasource.UnwatchingSource, c *copyToMark) {
	if c.failure = w.whyNotTried(ctx); c.failure != "" {
		return
	}
	if c.failure = w.stopUnlessAllowed(ctx); c.failure != "" {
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

// playedAsBackedUp settles the items that are unplayed, as marking one would clear its resume position, and all of them when the Backup lacks the last play
// of any.
func (w *serverWrites) playedAsBackedUp(ctx context.Context, opened mediasource.UnwatchingSource, copies []*copyToMark) []*copyToMark {
	var played []*copyToMark
	for _, c := range copies {
		if failure := w.whyNotTried(ctx); failure != "" {
			failAll(copies, failure)
			return nil
		}
		state, err := opened.PlayState(ctx, c.itemID)
		switch {
		case err != nil:
			w.log(ctx).Warn("could not check an item before unwatching it", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
			failAll(copies, w.noteUnreadable(ctx, err))
			return nil
		case !state.Played:
			c.outcome = copyNotNeeded
		case !isSameDate(state.LastPlayedAt, c.backedUpPlayedAt):
			leavePlayed(copies)
			return nil
		default:
			played = append(played, c)
		}
	}
	return played
}

func leavePlayed(copies []*copyToMark) {
	for _, c := range copies {
		c.outcome, c.failure = copyPlayedSince, failurePlayedSinceBackup
	}
}
