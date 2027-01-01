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

func (sy *syncer) write(ctx context.Context, userID int64, targets mirrorTargets, writable map[int64][]*approvedCopy) {
	var servers sync.WaitGroup
	for sourceID, copies := range writable {
		servers.Go(func() { sy.writeToServer(ctx, userID, targets.servers[sourceID], copies) })
	}
	servers.Wait()
}

func (sy *syncer) writeToServer(ctx context.Context, userID int64, target selection, copies []*approvedCopy) {
	opened, err := sy.mediaSources.Open(ctx, userID, target.source)
	if err != nil {
		sy.logger.Warn("media source could not be opened to mark episodes", "user_id", userID, "media_source_id", target.source.ID, "error", err)
		for _, c := range copies {
			c.failure = failureUnreadable
		}
		return
	}
	defer sy.dropCachedShows(context.WithoutCancel(ctx), target, opened.SignInID())
	sy.newServerWrites(userID, target.source, target.identity, opened, store.WrittenByMirror).writeAll(ctx, copies)
}

func (w *serverWrites) writeAll(ctx context.Context, copies []*approvedCopy) {
	var g errgroup.Group
	g.SetLimit(maxConcurrentMarks)
	for _, file := range groupByFile(copies) {
		g.Go(func() error {
			w.writeFile(ctx, file)
			return nil
		})
	}
	_ = g.Wait()
	w.logger.Info("episodes marked on media source", "user_id", w.userID, "media_source_id", w.source.ID, "written_by", w.writtenBy, "approved", len(copies), "written", countWritten(copies))
}

func groupByFile(copies []*approvedCopy) [][]*approvedCopy {
	var files [][]*approvedCopy
	fileOf := map[string]int{}
	for _, c := range copies {
		if at, seen := fileOf[c.itemID]; seen {
			files[at] = append(files[at], c)
			continue
		}
		for _, id := range c.SharesFileWith {
			fileOf[id] = len(files)
		}
		files = append(files, []*approvedCopy{c})
	}
	return files
}

func countWritten(copies []*approvedCopy) int {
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
	// writtenBy is kept in each record.
	writtenBy store.MirrorWriter

	mu         sync.Mutex
	unanswered int
	stopped    string
}

func (sy *syncer) newServerWrites(userID int64, source store.MediaSource, identity string, opened mediasource.OpenSource, writtenBy store.MirrorWriter) *serverWrites {
	return &serverWrites{syncer: sy, userID: userID, source: source, identity: identity, opened: opened, writtenBy: writtenBy}
}

// writeFile marks the copies in one file, in turn. Whether Plex marks the others along with the first is unknown, so all are recorded before any is sent.
func (w *serverWrites) writeFile(ctx context.Context, copies []*approvedCopy) {
	if ctx.Err() != nil || !w.isStillUnplayed(ctx, copies) {
		return
	}
	// Recorded first, so that no write goes unrecorded if the app stops midway.
	ids, err := w.record(ctx, copies, store.MarkedAsWatched)
	if err != nil {
		w.logger.Error("could not record mirror write", "user_id", w.userID, "error", err)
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

func failAll(copies []*approvedCopy, failure string) {
	for _, c := range copies {
		c.failure = failure
	}
}

// isStillUnplayed settles the copies when any is played or can't be read, as the plan can have been made long before.
func (w *serverWrites) isStillUnplayed(ctx context.Context, copies []*approvedCopy) bool {
	for _, c := range copies {
		if failure := w.whyStopped(); failure != "" {
			failAll(copies, failure)
			return false
		}
		state, err := w.opened.PlayState(ctx, c.itemID)
		if err != nil {
			w.logger.Warn("could not check an item before marking it", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
			failAll(copies, w.noteUnreadable(ctx, err))
			return false
		}
		if state.Played {
			for _, c := range copies {
				c.outcome = copyNotNeeded
			}
			return false
		}
	}
	return true
}

func (w *serverWrites) record(ctx context.Context, copies []*approvedCopy, as store.MarkedAs) ([]int64, error) {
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

func (w *serverWrites) markOnce(ctx context.Context, recordID int64, c *approvedCopy, mayBeMarked bool) error {
	shownAt, err := w.markUnlessMarked(ctx, c, mayBeMarked)
	result := store.MirrorResult{Outcome: store.MirrorSucceeded, ShownPlayedAt: shownAt}
	if err != nil {
		w.logger.Warn("mirror write failed", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
		result = resultOfFailedMark(err)
	}
	c.failure = result.Failure
	if err == nil {
		c.outcome = copyWritten
	}
	if err := w.db.FinishMirrorRecord(context.WithoutCancel(ctx), recordID, result); err != nil {
		w.logger.Error("could not record mirror write result", "user_id", w.userID, "mirror_record_id", recordID, "shown_played_at", shownAt, "error", err)
	}
	return err
}

func (w *serverWrites) markUnlessMarked(ctx context.Context, c *approvedCopy, mayBeMarked bool) (*time.Time, error) {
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
		w.logger.Warn("could not check the sign-in", "user_id", w.userID, "media_source_id", w.source.ID, "error", err)
	}
	if needed[w.source.ID] {
		return failureSignIn
	}
	return failureNoAccess
}

func (w *serverWrites) recordOf(c *approvedCopy, as store.MarkedAs) store.MirrorRecord {
	ids := c.ExternalIDs
	return store.MirrorRecord{
		UserID: w.userID, WrittenBy: w.writtenBy, MarkedAs: as, AttemptedAt: w.now(), MediaSourceURL: w.source.URL, MediaSourceKind: w.source.Kind, MediaSourceIdentity: w.identity, ItemID: c.itemID,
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
