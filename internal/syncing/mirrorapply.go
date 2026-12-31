package syncing

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	maxConcurrentMarks = 4
	// Each unanswered write can take several seconds, and a plan can hold thousands.
	maxUnansweredMarks = 3

	mirrorSucceeded   = "succeeded"
	mirrorFailed      = "failed"
	mirrorUnconfirmed = "unconfirmed"

	failureUnreadable    = "Not tried, because this server could not be read"
	failureUnchecked     = "Not tried, because a server it may have been watched on could not be read"
	failureStopped       = "Not tried, because the server stopped answering"
	failureSignIn        = "The server rejected its sign-in. Sign in to it again"
	failureNoAccess      = "The server refused to mark it as played"
	failureItemGone      = "The server no longer has it"
	failureUnconfirmed   = "The server gave no answer, so it may or may not have been marked"
	failureServerError   = "The server answered with an error"
	failureNotRecordable = "Not tried, because it could not be recorded in the history"
	failureSharedFile    = "Not tried, because its file also holds an episode that was not approved. Make a new plan to see both"
)

var (
	// ErrChangesNotInPlan means a chosen change isn't in the stored plan, such as when a newer one replaced it.
	ErrChangesNotInPlan = errors.New("chosen changes are not in the stored mirror plan")
	// ErrMirrorKindUnsupported means a chosen change is for a kind of Media Source that Mirror can't write to yet.
	ErrMirrorKindUnsupported = errors.New("mirror cannot write to this kind of media source")
	// ErrSharedFileSplit means only some of the changes sharing a file were chosen, though writing them might mark the others.
	ErrSharedFileSplit = errors.New("changes sharing a file must be chosen together")
)

// MirrorChange names a change in the stored plan. Season and number aren't unique within a Show.
type MirrorChange struct {
	MediaSourceID int64    `json:"mediaSourceId"`
	ItemIDs       []string `json:"itemIds"`
}

// MirrorApplied counts Episodes, and has the plan as it is afterwards. Failed ones are still in it.
type MirrorApplied struct {
	Plan        MirrorPlan        `json:"plan"`
	Written     int               `json:"written"`
	NotNeeded   int               `json:"notNeeded"`
	Failed      int               `json:"failed"`
	Unavailable []unavailableJSON `json:"unavailableMediaSources"`
}

type approvedChange struct {
	tvdbID      int64
	mediaSource mirror.MediaSource
	change      *mirror.EpisodeChange
	copies      []*approvedCopy
}

type copyOutcome int

const (
	copyKept copyOutcome = iota
	copyWritten
	copyNotNeeded
)

type approvedCopy struct {
	itemID  string
	item    mirror.Item
	outcome copyOutcome
	failure string
}

// ApplyMirrorPlan marks the chosen changes as played, after checking each against a fresh read of the Media Sources. It returns ErrInvalidItems,
// ErrNoPlan, ErrChangesNotInPlan, ErrMirrorKindUnsupported, ErrSharedFileSplit, or ErrSyncInProgress while another run is active, and then writes nothing.
func (sy *syncer) ApplyMirrorPlan(userID int64, chosen []MirrorChange) (MirrorApplied, error) {
	if len(chosen) == 0 {
		return MirrorApplied{}, ErrInvalidItems
	}
	release, ok := sy.coordinator.exclusive(userID)
	if !ok {
		return MirrorApplied{}, ErrSyncInProgress
	}
	defer release()
	// A User who leaves the page midway still gets what they approved.
	ctx := sy.runCtx
	plan, err := sy.MirrorPlan(ctx, userID)
	if err != nil {
		return MirrorApplied{}, err
	}
	approved, err := findApproved(plan.Plan, chosen)
	if err != nil {
		return MirrorApplied{}, err
	}
	fresh, err := sy.rereadMirrorPool(ctx, userID)
	if err != nil {
		return MirrorApplied{}, err
	}
	sy.write(ctx, userID, fresh, fresh.check(approved))
	return sy.settle(context.WithoutCancel(ctx), userID, plan, approved, fresh.unavailable)
}

func findApproved(plan mirror.Plan, chosen []MirrorChange) ([]*approvedChange, error) {
	var all []*approvedChange
	byItem := map[int64]map[string]*approvedChange{}
	for _, show := range plan.Shows {
		for _, source := range show.MediaSources {
			if byItem[source.ID] == nil {
				byItem[source.ID] = map[string]*approvedChange{}
			}
			for i := range source.Episodes {
				a := &approvedChange{tvdbID: show.TVDBID, mediaSource: source.MediaSource, change: &source.Episodes[i]}
				for _, id := range a.change.ItemIDs {
					byItem[source.ID][id] = a
				}
			}
		}
	}
	for _, c := range chosen {
		if len(c.ItemIDs) == 0 {
			return nil, ErrInvalidItems
		}
		a := byItem[c.MediaSourceID][c.ItemIDs[0]]
		if a == nil || !slices.Equal(slices.Sorted(slices.Values(a.change.ItemIDs)), slices.Sorted(slices.Values(c.ItemIDs))) {
			return nil, ErrChangesNotInPlan
		}
		if !mediasource.CanMarkPlayed(a.mediaSource.Kind) {
			return nil, ErrMirrorKindUnsupported
		}
		if a.copies != nil {
			continue
		}
		for _, id := range a.change.ItemIDs {
			a.copies = append(a.copies, &approvedCopy{itemID: id})
		}
		all = append(all, a)
	}
	if splitsSharedFile(plan, func(sourceID int64, e mirror.EpisodeChange) bool { return byItem[sourceID][e.ItemIDs[0]].copies != nil }) {
		return nil, ErrSharedFileSplit
	}
	return all, nil
}

func splitsSharedFile(plan mirror.Plan, isChosen func(sourceID int64, e mirror.EpisodeChange) bool) bool {
	for _, show := range plan.Shows {
		for _, source := range show.MediaSources {
			chosenFiles := map[int]bool{}
			for _, e := range source.Episodes {
				if e.SharedFile == 0 {
					continue
				}
				chosen := isChosen(source.ID, e)
				if before, seen := chosenFiles[e.SharedFile]; seen && before != chosen {
					return true
				}
				chosenFiles[e.SharedFile] = chosen
			}
		}
	}
	return false
}

type freshPool struct {
	readable    map[int64]selection
	unavailable []unavailableSource
	mirror.Comparison
}

func (sy *syncer) rereadMirrorPool(ctx context.Context, userID int64) (freshPool, error) {
	pool, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return freshPool{}, err
	}
	reads, unavailable, err := sy.readSources(ctx, userID, pool, readFresh)
	if err != nil {
		return freshPool{}, err
	}
	sources, err := sy.mirrorSources(ctx, userID, reads)
	if err != nil {
		return freshPool{}, err
	}
	out := freshPool{readable: map[int64]selection{}, unavailable: unavailable, Comparison: mirror.Compare(sources)}
	for _, read := range reads {
		out.readable[read.source.ID] = read.selection
	}
	return out, nil
}

// falsePlays must be loaded after the Media Sources are read, so that it has every mark a read could see.
func (sy *syncer) falsePlays(ctx context.Context, userID int64) (mirror.FalsePlays, error) {
	rows, err := sy.db.ListFalsePlays(ctx, userID)
	if err != nil {
		return mirror.FalsePlays{}, err
	}
	plays := make([]mirror.FalsePlay, len(rows))
	for i, r := range rows {
		e := r.Episode
		plays[i] = mirror.FalsePlay{
			ItemID: r.ItemID, AttemptedAt: r.AttemptedAt,
			TVDBID: e.ShowTVDBID, EpisodeRef: mirror.EpisodeRef{Season: e.Season, Number: e.Number, LastNumber: e.LastNumber},
			ExternalIDs:   media.ExternalIDs{TVDB: e.TVDBID, TMDB: e.TMDBID, IMDB: e.IMDBID},
			ShownPlayedAt: r.ShownPlayedAt, RealPlayedAt: r.RealPlayedAt,
		}
	}
	return mirror.NewFalsePlays(plays), nil
}

// check settles the copies that must not be written, and returns the rest by Media Source.
func (f freshPool) check(approved []*approvedChange) map[int64][]*approvedCopy {
	writable := map[int64][]*approvedCopy{}
	for _, a := range approved {
		for _, c := range a.copies {
			c.item = f.Item(a.mediaSource.ID, c.itemID)
			isSameEpisode := c.item.TVDBID == a.tvdbID && c.item.IsSamePlace(a.change.EpisodeRef)
			switch {
			case f.isUnavailable(a.mediaSource.ID):
				c.failure = failureUnreadable
			case c.item.Standing == mirror.Proposed && isSameEpisode:
				writable[a.mediaSource.ID] = append(writable[a.mediaSource.ID], c)
			case c.item.Standing == mirror.NotWatched && isSameEpisode && len(f.unavailable) > 0:
				c.failure = failureUnchecked
			default:
				c.outcome = copyNotNeeded
			}
		}
	}
	for sourceID, copies := range writable {
		writable[sourceID] = slices.DeleteFunc(slices.Clone(copies), func(c *approvedCopy) bool {
			if f.isWholeFileWritable(sourceID, c, copies) {
				return false
			}
			c.failure = failureSharedFile
			return true
		})
	}
	return writable
}

// The files can have changed since the plan was made.
func (f freshPool) isWholeFileWritable(sourceID int64, c *approvedCopy, writable []*approvedCopy) bool {
	return !slices.ContainsFunc(c.item.SharesFileWith, func(id string) bool {
		isWritable := slices.ContainsFunc(writable, func(other *approvedCopy) bool { return other.itemID == id })
		return f.Item(sourceID, id).Standing == mirror.Proposed && !isWritable
	})
}

func (f freshPool) isUnavailable(sourceID int64) bool {
	return slices.ContainsFunc(f.unavailable, func(u unavailableSource) bool { return u.source.ID == sourceID })
}

func (sy *syncer) write(ctx context.Context, userID int64, fresh freshPool, writable map[int64][]*approvedCopy) {
	var servers sync.WaitGroup
	for sourceID, copies := range writable {
		servers.Go(func() { sy.writeToServer(ctx, userID, fresh.readable[sourceID], copies) })
	}
	servers.Wait()
}

func (sy *syncer) writeToServer(ctx context.Context, userID int64, target selection, copies []*approvedCopy) {
	opened, err := sy.mediaSources.Open(ctx, userID, target.source)
	marker, canMark := opened.(mediasource.PlayedMarker)
	if err != nil || !canMark {
		sy.logger.Warn("media source could not be opened to mark episodes", "user_id", userID, "media_source_id", target.source.ID, "error", err)
		for _, c := range copies {
			c.failure = failureUnreadable
		}
		return
	}
	defer sy.dropCachedShows(context.WithoutCancel(ctx), target, opened.SignInID())
	server := &serverWrites{syncer: sy, userID: userID, source: target.source, marker: marker}
	var g errgroup.Group
	g.SetLimit(maxConcurrentMarks)
	for _, file := range groupByFile(copies) {
		g.Go(func() error {
			server.writeFile(ctx, file)
			return nil
		})
	}
	_ = g.Wait()
	sy.logger.Info("mirror wrote to media source", "user_id", userID, "media_source_id", target.source.ID, "approved", len(copies), "written", countWritten(copies))
}

func groupByFile(copies []*approvedCopy) [][]*approvedCopy {
	var files [][]*approvedCopy
	fileOf := map[string]int{}
	for _, c := range copies {
		if at, seen := fileOf[c.itemID]; seen {
			files[at] = append(files[at], c)
			continue
		}
		for _, id := range c.item.SharesFileWith {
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
	userID int64
	source store.MediaSource
	marker mediasource.PlayedMarker

	mu         sync.Mutex
	unanswered int
	stopped    string
}

// writeFile marks the copies in one file, in turn. Whether Plex marks the others along with the first is unknown, so all are recorded before any is sent.
func (w *serverWrites) writeFile(ctx context.Context, copies []*approvedCopy) {
	if ctx.Err() != nil || !w.isStillUnplayed(ctx, copies) {
		return
	}
	// Recorded first, so that no write goes unrecorded if the app stops midway.
	ids, err := w.record(ctx, copies)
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

// isStillUnplayed settles the copies when any is played or can't be read, as the pool can have been read long before their turn.
func (w *serverWrites) isStillUnplayed(ctx context.Context, copies []*approvedCopy) bool {
	for _, c := range copies {
		if failure := w.whyStopped(); failure != "" {
			failAll(copies, failure)
			return false
		}
		state, err := w.marker.PlayState(ctx, c.itemID)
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

func (w *serverWrites) record(ctx context.Context, copies []*approvedCopy) ([]int64, error) {
	ids := make([]int64, len(copies))
	err := w.db.InTx(ctx, func(tx store.Store) (err error) {
		for i, c := range copies {
			if ids[i], err = tx.InsertMirrorRecord(ctx, w.recordOf(c)); err != nil {
				return err
			}
		}
		return nil
	})
	return ids, err
}

func (w *serverWrites) markOnce(ctx context.Context, recordID int64, c *approvedCopy, mayBeMarked bool) error {
	shownAt, err := w.markUnlessMarked(ctx, c, mayBeMarked)
	result := store.MirrorResult{Outcome: mirrorSucceeded, ShownPlayedAt: shownAt}
	if err != nil {
		w.logger.Warn("mirror write failed", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
		result.Outcome, result.Failure = describeMarkFailure(err)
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
		state, err := w.marker.PlayState(ctx, c.itemID)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", media.ErrUnconfirmed, err)
		}
		if state.Played {
			return state.LastPlayedAt, nil
		}
	}
	return w.marker.MarkPlayed(ctx, c.itemID, c.item.LastPlayedAt)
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
	case !errors.Is(err, media.ErrUnconfirmed):
		w.unanswered = 0
	default:
		w.countUnanswered()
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

func (w *serverWrites) recordOf(c *approvedCopy) store.MirrorRecord {
	ids := c.item.ExternalIDs
	return store.MirrorRecord{
		UserID: w.userID, AttemptedAt: w.now(), MediaSourceURL: w.source.URL, MediaSourceKind: w.source.Kind, ItemID: c.itemID,
		ShowTitle: c.item.ShowTitle, EpisodeTitle: c.item.Title, RealPlayedAt: c.item.LastPlayedAt,
		Episode: store.MirroredEpisode{
			ShowTVDBID: c.item.TVDBID, Season: c.item.Season, Number: c.item.Number, LastNumber: c.item.LastNumber, TVDBID: ids.TVDB, TMDBID: ids.TMDB, IMDBID: ids.IMDB,
		},
		Result: store.MirrorResult{Outcome: mirrorUnconfirmed, Failure: failureUnconfirmed},
	}
}

func describeMarkFailure(err error) (outcome, failure string) {
	switch {
	case errors.Is(err, media.ErrUnconfirmed):
		return mirrorUnconfirmed, failureUnconfirmed
	case lacksUsableSignIn(err):
		return mirrorFailed, failureSignIn
	case errors.Is(err, media.ErrNoAccess):
		return mirrorFailed, failureNoAccess
	case errors.Is(err, media.ErrItemGone):
		return mirrorFailed, failureItemGone
	}
	return mirrorFailed, failureServerError
}

// settle takes what was written or not needed out of the plan and saves it.
func (sy *syncer) settle(ctx context.Context, userID int64, plan MirrorPlan, approved []*approvedChange, unavailable []unavailableSource) (MirrorApplied, error) {
	out := MirrorApplied{Unavailable: toUnavailableJSON(unavailable)}
	for _, a := range approved {
		var kept []string
		outcome := copyNotNeeded
		a.change.Failure = ""
		for _, c := range a.copies {
			switch c.outcome {
			case copyKept:
				kept = append(kept, c.itemID)
				a.change.Failure = c.failure
			case copyWritten:
				outcome = copyWritten
			}
		}
		a.change.ItemIDs = kept
		switch {
		case len(kept) > 0:
			out.Failed += a.change.Count()
		case outcome == copyWritten:
			out.Written += a.change.Count()
		default:
			out.NotNeeded += a.change.Count()
		}
	}
	plan.Plan = withoutSettled(plan.Plan)
	out.Plan = plan
	raw, err := json.Marshal(plan.mirrorPlanContent)
	if err != nil {
		return MirrorApplied{}, err
	}
	if err := sy.db.SaveMirrorPlan(ctx, userID, store.MirrorPlan{Plan: raw, MadeAt: plan.MadeAt}); err != nil {
		return MirrorApplied{}, err
	}
	sy.logger.Info("mirror plan applied", "user_id", userID, "written", out.Written, "not_needed", out.NotNeeded, "failed", out.Failed, "unavailable_media_sources", len(unavailable))
	return out, nil
}

func withoutSettled(plan mirror.Plan) mirror.Plan {
	for i := range plan.Shows {
		show := &plan.Shows[i]
		for j := range show.MediaSources {
			source := &show.MediaSources[j]
			source.Episodes = slices.DeleteFunc(source.Episodes, func(e mirror.EpisodeChange) bool { return len(e.ItemIDs) == 0 })
		}
		show.MediaSources = slices.DeleteFunc(show.MediaSources, func(s mirror.SourceChanges) bool { return len(s.Episodes) == 0 })
	}
	plan.Shows = slices.DeleteFunc(plan.Shows, func(s mirror.ShowChanges) bool { return len(s.MediaSources) == 0 })
	return plan
}
