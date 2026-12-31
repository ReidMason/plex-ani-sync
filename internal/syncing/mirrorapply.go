package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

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
)

var (
	// ErrChangesNotInPlan means a chosen change isn't in the stored plan, such as when a newer one replaced it.
	ErrChangesNotInPlan = errors.New("chosen changes are not in the stored mirror plan")
	// ErrMirrorKindUnsupported means a chosen change is for a kind of Media Source that Mirror can't write to yet.
	ErrMirrorKindUnsupported = errors.New("mirror cannot write to this kind of media source")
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
// ErrNoPlan, ErrChangesNotInPlan, ErrMirrorKindUnsupported, or ErrSyncInProgress while another run is active, and then writes nothing.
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
	return all, nil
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
	sources, err := sy.mirrorSources(ctx, reads)
	if err != nil {
		return freshPool{}, err
	}
	falsePlays, err := sy.falsePlays(ctx, userID)
	if err != nil {
		return freshPool{}, err
	}
	for _, source := range sources {
		for _, s := range source.Shows {
			falsePlays.Correct(s.TVDBID, s.Seasons)
		}
	}
	out := freshPool{readable: map[int64]selection{}, unavailable: unavailable, Comparison: mirror.Compare(sources)}
	for _, read := range reads {
		out.readable[read.source.ID] = read.selection
	}
	return out, nil
}

func (sy *syncer) falsePlays(ctx context.Context, userID int64) (mirror.FalsePlays, error) {
	rows, err := sy.db.ListFalsePlays(ctx, userID)
	if err != nil {
		return mirror.FalsePlays{}, err
	}
	plays := make([]mirror.FalsePlay, len(rows))
	for i, r := range rows {
		e := r.Episode
		plays[i] = mirror.FalsePlay{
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
	return writable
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
	for _, c := range copies {
		g.Go(func() error {
			server.write(ctx, c)
			return nil
		})
	}
	_ = g.Wait()
	sy.logger.Info("mirror wrote to media source", "user_id", userID, "media_source_id", target.source.ID, "approved", len(copies), "written", countWritten(copies))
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

func (w *serverWrites) write(ctx context.Context, c *approvedCopy) {
	if ctx.Err() != nil {
		return
	}
	if c.failure = w.whyStopped(); c.failure != "" {
		return
	}
	// Recorded first, so that no write goes unrecorded if the app stops midway.
	id, err := w.db.InsertMirrorRecord(ctx, w.recordOf(c))
	if err != nil {
		w.logger.Error("could not record mirror write", "user_id", w.userID, "error", err)
		c.failure = failureNotRecordable
		return
	}
	shownAt, err := w.marker.MarkPlayed(ctx, c.itemID, c.item.LastPlayedAt)
	w.noteAnswer(err)
	result := store.MirrorResult{Outcome: mirrorSucceeded, ShownPlayedAt: shownAt}
	if err != nil {
		w.logger.Warn("mirror write failed", "user_id", w.userID, "media_source_id", w.source.ID, "item_id", c.itemID, "error", err)
		result.Outcome, result.Failure = describeMarkFailure(err)
	}
	c.failure = result.Failure
	if err == nil {
		c.outcome = copyWritten
	}
	if err := w.db.FinishMirrorRecord(context.WithoutCancel(ctx), id, result); err != nil {
		w.logger.Error("could not record mirror write result", "user_id", w.userID, "mirror_record_id", id, "shown_played_at", shownAt, "error", err)
	}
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
		w.unanswered++
		if w.unanswered >= maxUnansweredMarks && w.stopped == "" {
			w.stopped = failureStopped
		}
	}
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
