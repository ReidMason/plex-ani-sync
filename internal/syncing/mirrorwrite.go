package syncing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	maxConcurrentMarks = 4
	// Each unanswered write can take several seconds, and a plan can hold thousands.
	maxUnansweredMarks = 3
)

func (w *serverWrites) writeAll(ctx context.Context, copies []*copyToMark) {
	var g errgroup.Group
	g.SetLimit(maxConcurrentMarks)
	for _, file := range groupByFile(copies) {
		g.Go(func() error {
			w.writeFile(ctx, file)
			return nil
		})
	}
	_ = g.Wait()
	w.log(ctx).Info("episodes marked on media source", "user_id", w.userID, "media_source_id", w.source.ID, "written_by", w.writtenBy, "items", len(copies), "written", countWritten(copies))
}

func groupByFile(copies []*copyToMark) [][]*copyToMark {
	var files [][]*copyToMark
	fileOf := map[string]int{}
	for _, c := range copies {
		if at, seen := fileOf[c.itemID]; seen {
			files[at] = append(files[at], c)
			continue
		}
		for _, id := range c.SharesFileWith {
			fileOf[id] = len(files)
		}
		files = append(files, []*copyToMark{c})
	}
	return files
}

func countWritten(copies []*copyToMark) int {
	written := 0
	for _, c := range copies {
		if c.outcome == copyWritten {
			written++
		}
	}
	return written
}

type serverWrites struct {
	*syncer
	userID   int64
	source   store.MediaSource
	identity string
	opened   mediasource.OpenSource
	// writtenBy and trigger are kept in each record.
	writtenBy store.MirrorWriter
	trigger   syncTrigger
	// whyNotAllowed is asked just before each write, unless it is nil. An answer stops the rest.
	whyNotAllowed func(context.Context) string

	mu         sync.Mutex
	unanswered int
	stopped    string
}

func (sy *syncer) newServerWrites(userID int64, source store.MediaSource, identity string, opened mediasource.OpenSource, writtenBy store.MirrorWriter, trigger syncTrigger) *serverWrites {
	return &serverWrites{syncer: sy, userID: userID, source: source, identity: identity, opened: opened, writtenBy: writtenBy, trigger: trigger}
}

// writeFile marks the copies in one file, in turn. Whether Plex marks the others along with the first is unknown, so all are recorded before any is sent.
func (w *serverWrites) writeFile(ctx context.Context, copies []*copyToMark) {
	if !w.isStillUnplayed(ctx, copies) {
		return
	}
	if failure := w.stopUnlessAllowed(ctx); failure != "" {
		failAll(copies, failure)
		return
	}
	// Recorded first, so that no write goes unrecorded if the app stops midway.
	ids, err := w.record(ctx, copies, store.MarkedAsWatched)
	if err != nil {
		w.log(ctx).Error("could not record mirror write", "user_id", w.userID, "error", err)
		failAll(copies, failureNotRecordable)
		return
	}
	for i, c := range copies {
		err := w.markOnce(ctx, ids[i], c, i > 0)
		w.noteAnswer(err)
		if errors.Is(err, media.ErrUnconfirmed) {
			// The rest may have been marked with it, so their records stay unconfirmed too.
			failAll(copies[i:], failureUnconfirmed)
			return
		}
	}
}

func (w *serverWrites) stopUnlessAllowed(ctx context.Context) string {
	if w.whyNotAllowed == nil {
		return ""
	}
	failure := w.whyNotAllowed(ctx)
	if failure == "" {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stopped = cmp.Or(w.stopped, failure)
	return failure
}

func failAll(copies []*copyToMark, failure string) {
	for _, c := range copies {
		c.failure = failure
	}
}

// isStillUnplayed settles the copies when any is played or can't be read, as reading a server and marking everything on it can take minutes.
func (w *serverWrites) isStillUnplayed(ctx context.Context, copies []*copyToMark) bool {
	for _, c := range copies {
		if failure := w.whyNotTried(ctx); failure != "" {
			failAll(copies, failure)
			return false
		}
		state, err := w.opened.PlayState(ctx, c.itemID)
		if err != nil {
			w.log(ctx).Warn("could not check an item before marking it", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
			failAll(copies, w.noteUnreadable(ctx, err))
			return false
		}
		if state.Played {
			c.markedPlayedAt, c.isPlayedMeanwhile = state.LastPlayedAt, true
			for _, c := range copies {
				c.outcome = copyNotNeeded
			}
			return false
		}
	}
	return true
}

func (w *serverWrites) record(ctx context.Context, copies []*copyToMark, as store.MarkedAs) ([]int64, error) {
	ids := make([]int64, len(copies))
	err := w.db.InTx(ctx, func(tx store.Store) (err error) {
		for i, c := range copies {
			if ids[i], err = tx.InsertMirrorRecord(ctx, w.recordOf(c, as)); err != nil {
				return err
			}
		}
		return nil
	})
	return ids, err
}

func (w *serverWrites) markOnce(ctx context.Context, recordID int64, c *copyToMark, mayBeMarked bool) error {
	shownAt, err := w.markUnlessMarked(ctx, c, mayBeMarked)
	result := store.MirrorResult{Outcome: store.MirrorSucceeded, ShownPlayedAt: shownAt}
	if err != nil {
		w.log(ctx).Warn("mirror write failed", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
		result = resultOfFailedMark(err)
	}
	c.failure = result.Failure
	if err == nil {
		c.outcome, c.markedPlayedAt = copyWritten, shownAt
	}
	if err := w.db.FinishMirrorRecord(context.WithoutCancel(ctx), recordID, result); err != nil {
		w.log(ctx).Error("could not record mirror write result", "user_id", w.userID, "mirror_record_id", recordID, "shown_played_at", shownAt, "error", err)
	}
	return err
}

func (w *serverWrites) markUnlessMarked(ctx context.Context, c *copyToMark, mayBeMarked bool) (*time.Time, error) {
	if mayBeMarked {
		state, err := w.opened.PlayState(ctx, c.itemID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", media.ErrUnconfirmed, err)
		}
		if state.Played {
			return state.LastPlayedAt, nil
		}
	}
	return w.opened.MarkPlayed(ctx, c.itemID, c.LastPlayedAt)
}

func (w *serverWrites) whyStopped() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stopped
}

func (w *serverWrites) noteAnswer(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case lacksUsableSignIn(err):
		w.stopped = failureSignIn
	case errors.Is(err, media.ErrUnreachable):
		w.countUnanswered()
	default:
		w.unanswered = 0
	}
}

func (w *serverWrites) countUnanswered() {
	w.unanswered++
	if w.unanswered >= maxUnansweredMarks {
		w.stopped = cmp.Or(w.stopped, failureStopped)
	}
}

// noteUnreadable returns why an item wasn't tried. A server that refuses to read one item to the User refuses them all.
func (w *serverWrites) noteUnreadable(ctx context.Context, err error) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case errors.Is(err, media.ErrItemGone):
		return failureItemGone
	case lacksUsableSignIn(err):
		w.stopped = failureSignIn
	case errors.Is(err, media.ErrNoAccess):
		if w.stopped == "" {
			w.stopped = w.whyRefused(ctx)
		}
	default:
		w.countUnanswered()
		return cmp.Or(w.stopped, failureUnreadable)
	}
	return w.stopped
}

func (w *serverWrites) whyRefused(ctx context.Context) string {
	needed, err := w.mediaSources.RecheckSignIns(ctx, w.userID, []store.MediaSource{w.source})
	if err != nil {
		w.log(ctx).Warn("could not check the sign-in", "user_id", w.userID, "media_source_id", w.source.ID, "error", err)
	}
	if needed[w.source.ID] {
		return failureSignIn
	}
	return failureNoAccess
}

func (w *serverWrites) recordOf(c *copyToMark, as store.MarkedAs) store.MirrorRecord {
	ids := c.ExternalIDs
	return store.MirrorRecord{
		UserID: w.userID, WrittenBy: w.writtenBy, Trigger: string(w.trigger), MarkedAs: as, AttemptedAt: w.now(), MediaSourceURL: w.source.URL, MediaSourceKind: w.source.Kind, MediaSourceIdentity: w.identity, ItemID: c.itemID,
		ShowTitle: c.showTitle, EpisodeTitle: c.Title, RealPlayedAt: c.LastPlayedAt,
		Episode: store.MirroredEpisode{
			ShowTVDBID: c.tvdbID, Season: c.Season, Number: c.Number, LastNumber: c.LastNumber, TVDBID: ids.TVDB, TMDBID: ids.TMDB, IMDBID: ids.IMDB,
		},
		Result: store.MirrorResult{Outcome: store.MirrorUnconfirmed, Failure: failureUnconfirmed},
	}
}

func resultOfFailedMark(err error) store.MirrorResult {
	failure := failureServerError
	switch {
	case errors.Is(err, media.ErrUnconfirmed):
		return store.MirrorResult{Outcome: store.MirrorUnconfirmed, Failure: failureUnconfirmed}
	case lacksUsableSignIn(err):
		failure = failureSignIn
	case errors.Is(err, media.ErrNoAccess):
		failure = failureNoAccess
	case errors.Is(err, media.ErrItemGone):
		failure = failureItemGone
	}
	return store.MirrorResult{Outcome: store.MirrorFailed, Failure: failure}
}
