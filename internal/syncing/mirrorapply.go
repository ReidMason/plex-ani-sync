package syncing

import (
	"context"
	"errors"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const (
	failureUnreadable    = "Not tried, because this server could not be read"
	failureUnchecked     = "Not tried, because a server it may have been watched on could not be read"
	failureStopped       = "Not tried, because the server stopped answering"
	failureSignIn        = "The server rejected its sign-in. Sign in to it again"
	failureNoAccess      = "The server refused to mark it as played"
	failureItemGone      = "The server no longer has it"
	failureUnconfirmed   = "The server gave no clear answer, so it may or may not have been marked"
	failureServerError   = "The server answered with an error"
	failureNotRecordable = "Not tried, because it could not be recorded in the history"
	failureSharedFile    = "Not tried, because its file also holds an episode that was not approved. Make a new plan to see both"
)

var (
	// ErrChangesNotInPlan means a chosen change isn't in the stored plan, such as when a newer one replaced it.
	ErrChangesNotInPlan = errors.New("chosen changes are not in the stored mirror plan")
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
// ErrNoPlan, ErrChangesNotInPlan, ErrSharedFileSplit, or ErrSyncInProgress while another run is active, and then writes nothing.
func (sy *syncer) ApplyMirrorPlan(userID int64, chosen []MirrorChange) (MirrorApplied, error) {
	if len(chosen) == 0 {
		return MirrorApplied{}, ErrInvalidItems
	}
	release, ok := sy.coordinator.exclusive(userID, &MirrorRun{Kind: MirrorRunApply, StartedAt: sy.now()})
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
	readable map[int64]selection
	// readThrough has the Media Source each server was read through, by any of that server's.
	readThrough map[int64]int64
	unavailable []unavailableSource
	mirror.Comparison
}

func (sy *syncer) rereadMirrorPool(ctx context.Context, userID int64) (freshPool, error) {
	pool, err := sy.readMirrorPool(ctx, userID, 0)
	if err != nil {
		return freshPool{}, err
	}
	out := freshPool{readable: map[int64]selection{}, readThrough: map[int64]int64{}, unavailable: pool.unavailable, Comparison: mirror.Compare(pool.sources)}
	for _, read := range pool.reads {
		out.readable[read.source.ID] = read.selection
		out.readThrough[read.source.ID] = read.source.ID
		for _, source := range read.sameAs {
			out.readThrough[source.ID] = read.source.ID
		}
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
			ServerIdentity: r.MediaSourceIdentity, ItemID: r.ItemID, AttemptedAt: r.AttemptedAt,
			TVDBID: e.ShowTVDBID, EpisodeRef: mirror.EpisodeRef{Season: e.Season, Number: e.Number, LastNumber: e.LastNumber},
			ExternalIDs:   media.ExternalIDs{TVDB: e.TVDBID, TMDB: e.TMDBID, IMDB: e.IMDBID},
			ShownPlayedAt: r.ShownPlayedAt, RealPlayedAt: r.RealPlayedAt,
		}
	}
	return mirror.NewFalsePlays(plays), nil
}

func (f freshPool) check(approved []*approvedChange) map[int64][]*approvedCopy {
	writable := map[int64][]*approvedCopy{}
	for _, a := range approved {
		sourceID := f.readThrough[a.mediaSource.ID]
		for _, c := range a.copies {
			c.item = f.Item(sourceID, c.itemID)
			isSameEpisode := c.item.TVDBID == a.tvdbID && c.item.IsSamePlace(a.change.EpisodeRef)
			switch {
			case f.isUnavailable(a.mediaSource.ID):
				c.failure = failureUnreadable
			case slices.ContainsFunc(writable[sourceID], func(other *approvedCopy) bool { return other.itemID == c.itemID }):
				c.outcome = copyNotNeeded
			case c.item.Standing == mirror.Proposed && isSameEpisode:
				writable[sourceID] = append(writable[sourceID], c)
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
	if err := sy.saveMirrorPlan(ctx, userID, plan); err != nil {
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
