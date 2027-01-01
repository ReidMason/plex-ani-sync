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
	failurePlayedAgain       = "Not tried, because it was played again"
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

// unwatchAll marks whole items, so every Episode one holds. The items given together are of one Episode or file, and are all left alone once any was played again.
func (w *serverWrites) unwatchAll(ctx context.Context, opened mediasource.UnwatchingSource, together [][]*copyToMark) {
	var g errgroup.Group
	g.SetLimit(maxConcurrentMarks)
	for _, copies := range together {
		g.Go(func() error {
			w.unwatchTogether(ctx, opened, w.playedAsBackedUp(ctx, opened, copies))
			return nil
		})
	}
	_ = g.Wait()
}

func (w *serverWrites) unwatchTogether(ctx context.Context, opened mediasource.UnwatchingSource, copies []*copyToMark) {
	if len(copies) == 0 {
		return
	}
	if failure := w.whyNotUnwatchedNow(ctx); failure != "" {
		failAll(copies, failure)
		return
	}
	ids, err := w.record(ctx, copies, store.MarkedAsUnwatched)
	if err != nil {
		w.log(ctx).Error("could not record an unwatch", "user_id", w.userID, "error", err)
		failAll(copies, failureNotRecordable)
		return
	}
	for i, c := range copies {
		// Marking the ones before it can take a while.
		if i > 0 {
			played := w.playedAsBackedUp(ctx, opened, []*copyToMark{c})
			if c.outcome == copyNotNeeded {
				w.finishUnwatch(ctx, ids[i], store.MirrorResult{Outcome: store.MirrorSucceeded})
				continue
			}
			if len(played) > 0 {
				c.failure = w.whyNotUnwatchedNow(ctx)
			}
			if c.outcome == copyPlayedSince {
				c.failure = failurePlayedAgain
			}
			if c.failure != "" {
				for n, left := range copies[i:] {
					left.outcome, left.failure = c.outcome, c.failure
					w.finishUnwatch(ctx, ids[i+n], store.MirrorResult{Outcome: store.MirrorFailed, Failure: c.failure})
				}
				return
			}
		}
		w.unwatch(ctx, opened, ids[i], c)
	}
}

func (w *serverWrites) whyNotUnwatchedNow(ctx context.Context) string {
	if failure := w.whyNotTried(ctx); failure != "" {
		return failure
	}
	return w.stopUnlessAllowed(ctx)
}

func (w *serverWrites) unwatch(ctx context.Context, opened mediasource.UnwatchingSource, recordID int64, c *copyToMark) {
	err := opened.MarkUnplayed(ctx, c.itemID)
	w.noteAnswer(err)
	result := store.MirrorResult{Outcome: store.MirrorSucceeded}
	if err != nil {
		w.log(ctx).Warn("unwatch failed", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
		result = resultOfFailedMark(err)
		c.failure = result.Failure
	} else {
		c.outcome = copyWritten
	}
	w.finishUnwatch(ctx, recordID, result)
}

func (w *serverWrites) finishUnwatch(ctx context.Context, recordID int64, result store.MirrorResult) {
	if err := w.db.FinishMirrorRecord(context.WithoutCancel(ctx), recordID, result); err != nil {
		w.log(ctx).Error("could not record the result of an unwatch", "user_id", w.userID, "mirror_record_id", recordID, "error", err)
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
