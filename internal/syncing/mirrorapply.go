package syncing

import (
	"context"
	"errors"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	failureUnreadable    = "Not tried, because this server could not be read"
	failureStopped       = "Not tried, because the server stopped answering"
	failureSignIn        = "The server rejected its sign-in. Sign in to it again"
	failureNoAccess      = "The server refused to mark it"
	failureItemGone      = "The server no longer has it"
	failureUnconfirmed   = "The server gave no clear answer, so it may or may not have been marked"
	failureServerError   = "The server answered with an error"
	failureNotRecordable = "Not tried, because it could not be recorded in the history"
)

var (
	// ErrChangesNotInPlan means a chosen change isn't in the stored plan, such as when a newer one replaced it.
	ErrChangesNotInPlan = errors.New("chosen changes are not in the stored plan")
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
	showTitle   string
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
	itemID    string
	tvdbID    int64
	showTitle string
	mirror.EpisodeRef
	mirror.ItemDetails
	outcome copyOutcome
	failure string
}

// ApplyMirrorPlan marks the chosen changes as played, unless they have been since the plan was made. It returns ErrInvalidItems,
// ErrNoPlan, ErrChangesNotInPlan, ErrSharedFileSplit, or ErrSyncInProgress while another run is active, and then writes nothing.
func (sy *syncer) ApplyMirrorPlan(userID int64, chosen []MirrorChange) (MirrorApplied, error) {
	if len(chosen) == 0 {
		return MirrorApplied{}, ErrInvalidItems
	}
	release, ok := sy.coordinator.exclusive(userID, reportedRun{mirror: &MirrorRun{Kind: MirrorRunApply, StartedAt: sy.now()}})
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
	targets, err := sy.mirrorTargets(ctx, userID, approved)
	if err != nil {
		return MirrorApplied{}, err
	}
	sy.write(ctx, userID, targets, targets.writable(approved))
	return sy.settle(context.WithoutCancel(ctx), userID, plan, approved, targets.unavailable)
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
				a := &approvedChange{tvdbID: show.TVDBID, showTitle: show.Title, mediaSource: source.MediaSource, change: &source.Episodes[i]}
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
			a.copies = append(a.copies, &approvedCopy{itemID: id, tvdbID: a.tvdbID, showTitle: a.showTitle, EpisodeRef: a.change.EpisodeRef, ItemDetails: a.change.Details[id]})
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

type mirrorTargets struct {
	// servers are by the Media Source each is written through.
	servers map[int64]selection
	// writeThrough has that Media Source's ID, by the ID of any that reaches the same server.
	writeThrough map[int64]int64
	unavailable  []unavailableSource
}

// mirrorTargets leaves out a Media Source that no longer takes part in Mirror. Every other is identified, as it can be another address of a target.
func (sy *syncer) mirrorTargets(ctx context.Context, userID int64, approved []*approvedChange) (mirrorTargets, error) {
	pool, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return mirrorTargets{}, err
	}
	pool = slices.DeleteFunc(pool, func(s selection) bool { return len(s.keys) == 0 })
	servers, unidentified, err := sy.identifyServers(ctx, userID, pool)
	if err != nil {
		return mirrorTargets{}, err
	}
	isTarget := func(source store.MediaSource) bool {
		return slices.ContainsFunc(approved, func(a *approvedChange) bool { return a.mediaSource.ID == source.ID })
	}
	out := mirrorTargets{servers: map[int64]selection{}, writeThrough: map[int64]int64{}}
	for _, u := range unidentified {
		if isTarget(u.source) {
			out.unavailable = append(out.unavailable, u)
		}
	}
	for _, server := range servers {
		addresses := append([]store.MediaSource{server.source}, server.sameAs...)
		at := slices.IndexFunc(addresses, isTarget)
		if at < 0 {
			continue
		}
		server.source, server.sameAs = addresses[at], slices.Delete(slices.Clone(addresses), at, at+1)
		out.servers[server.source.ID] = server
		for _, source := range addresses {
			out.writeThrough[source.ID] = server.source.ID
		}
	}
	return out, nil
}

func (t mirrorTargets) writable(approved []*approvedChange) map[int64][]*approvedCopy {
	out := map[int64][]*approvedCopy{}
	for _, a := range approved {
		sourceID, isReachable := t.writeThrough[a.mediaSource.ID]
		for _, c := range a.copies {
			switch {
			case t.isUnavailable(a.mediaSource.ID):
				c.failure = failureUnreadable
			case !isReachable, slices.ContainsFunc(out[sourceID], func(other *approvedCopy) bool { return other.itemID == c.itemID }):
				c.outcome = copyNotNeeded
			default:
				out[sourceID] = append(out[sourceID], c)
			}
		}
	}
	return out
}

func (t mirrorTargets) isUnavailable(sourceID int64) bool {
	return slices.ContainsFunc(t.unavailable, func(u unavailableSource) bool { return u.source.ID == sourceID })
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
			TVDBID: e.ShowTVDBID, EpisodeRef: mirror.EpisodeRef{Season: e.Season, Number: e.Number, LastNumber: e.LastNumber, Title: r.EpisodeTitle},
			ExternalIDs:   media.ExternalIDs{TVDB: e.TVDBID, TMDB: e.TMDBID, IMDB: e.IMDBID},
			ShownPlayedAt: r.ShownPlayedAt, RealPlayedAt: r.RealPlayedAt, UnwatchedAt: r.UnwatchedAt,
		}
	}
	return mirror.NewFalsePlays(plays), nil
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
