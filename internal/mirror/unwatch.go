package mirror

import (
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const (
	reasonUnwatchesSeveral    = "Its file holds several episodes, and Mirror can't mark those unwatched yet"
	reasonSharedFileUnwatched = "It shares a file with an episode that was marked unwatched"
	reasonUnwatchedUnread     = "It was marked unwatched on a server that can't be compared now"

	reasonNewlyUnwatched  = "It was watched when last read, and isn't now"
	reasonStillWaiting    = "It is still waiting from an earlier run"
	reasonCopyWatched     = "Another copy on the server is still watched"
	reasonPlayedSince     = "It was played since it was last seen watched"
	reasonRestoredSince   = "A restore marked it as played since it was last seen watched"
	reasonMarkedSince     = "It was marked as played on another server since the last run"
	reasonDoneElsewhere   = "No other server that can be copied to has it watched"
	reasonAddedAgain      = "Its added date changed"
	reasonNoAddedDate     = "The server gave no added date"
	reasonNotSeenWatching = "Nothing was remembered about it"
)

// Remembered is what an earlier run saw of an item.
type Remembered struct {
	Watched bool
	// AddedAt is nil when the server gave none.
	AddedAt *time.Time
	// SeenWatchedAt is when it was last seen Watched. It is nil for an unplayed item, unless its unwatch is waiting.
	SeenWatchedAt *time.Time
	// Waiting has the Episodes of an item whose unwatch is waiting.
	Waiting []WaitingEpisode
	// Outstanding is nil unless an unwatch made elsewhere is outstanding for it.
	Outstanding *Outstanding
}

// WaitingEpisode is kept with a waiting unwatch, so that its Episode is still known while the server is Unavailable.
type WaitingEpisode struct {
	ShowTitle   string            `json:"showTitle"`
	TVDBID      int64             `json:"tvdbId"`
	Season      int               `json:"season"`
	Number      int               `json:"number"`
	Unnumbered  bool              `json:"unnumbered,omitempty"`
	Title       string            `json:"title"`
	ExternalIDs media.ExternalIDs `json:"externalIds"`
	Files       []string          `json:"files,omitempty"`
}

// WaitingOn makes an Unavailable Source of what is remembered about a server that can be copied from, so that no Episode with an unwatch waiting there is marked as played.
func WaitingOn(server MediaSource, remembered map[string]Remembered) Source {
	out := Source{MediaSource: server, Remembered: remembered, Unavailable: true, CanCopyFrom: true}
	for id, r := range remembered {
		for _, w := range r.Waiting {
			held := media.Copy{ItemID: id, Files: w.Files, ExternalIDs: w.ExternalIDs, AddedAt: r.AddedAt}
			e := media.Episode{Copies: []media.Copy{held}, Number: w.Number, Unnumbered: w.Unnumbered, Title: w.Title}
			out.Shows = append(out.Shows, Show{Title: w.ShowTitle, TVDBID: w.TVDBID, Seasons: []media.Season{{Number: w.Season, Episodes: []media.Episode{e}}}})
		}
	}
	return out
}

type UnwatchOutcome string

const (
	UnwatchWaiting   UnwatchOutcome = "waiting"
	UnwatchCancelled UnwatchOutcome = "cancelled"
	// UnwatchFinished means no other server that can be copied to has the Episode Watched.
	UnwatchFinished UnwatchOutcome = "finished"
	// UnwatchNotCounted means the Episode is still Watched in another copy on the server.
	UnwatchNotCounted UnwatchOutcome = "not_counted"
)

// Unwatch is an item that was seen Watched and no longer is.
type Unwatch struct {
	ReportedEpisode
	ItemID  string
	Outcome UnwatchOutcome
	Reason  string
	// IsNew means no earlier run noticed it.
	IsNew bool
	// ByUndatedPlay means it was cancelled by a play without a date, which a later comparison can't tell was made since.
	ByUndatedPlay bool
	SeenWatchedAt time.Time
	Episodes      []WaitingEpisode
}

// NewStart is an unplayed item that can't be told to be unwatched, as what was remembered isn't about it.
type NewStart struct {
	ReportedEpisode
	Reason string
}

// unwatching is what the unwatches of a Show mean for its items.
type unwatching struct {
	unwatches []Unwatch
	toUnwatch map[*item]bool
	// held has every item with an Episode that an unwatch is waiting for, none of which may be marked as played.
	held map[*item]bool
	// skippedUnwatches has why an item that an unwatch involves is left alone.
	skippedUnwatches map[*item]string
	holding          map[*heldEpisode]*item
	// outstanding has the items whose play doesn't count, as an unwatch is done everywhere else.
	outstanding map[*item]Outstanding
}

func (p *pooledShow) startUnwatching() {
	p.unwatching = unwatching{toUnwatch: map[*item]bool{}, held: map[*item]bool{}, skippedUnwatches: map[*item]string{}, holding: map[*heldEpisode]*item{}, outstanding: map[*item]Outstanding{}}
	for _, i := range p.items {
		for _, e := range i.holds {
			p.holding[e] = i
		}
	}
}

// unwatched is an item that was seen Watched and no longer is.
type unwatched struct {
	*item
	isNew  bool
	seenAt time.Time
	// linked has what each Episode it holds is matched with on every server, and involved also what is in one file with any of those.
	linked   map[*heldEpisode][]*heldEpisode
	involved []*heldEpisode
}

func (p *pooledShow) settleUnwatches(pool []Source) {
	found := p.findUnwatched(pool)
	if len(found) == 0 {
		return
	}
	var waiting []unwatched
	for _, u := range found {
		u.linked = map[*heldEpisode][]*heldEpisode{}
		for _, e := range u.holds {
			u.linked[e] = reachedFrom(e, p.matchesOf)
			u.involved = append(append(u.involved, e), reachedFrom(e, p.involvedWith)...)
		}
		outcome, reason := p.settle(pool, u)
		switch outcome {
		case UnwatchWaiting:
			waiting = append(waiting, u)
		case UnwatchFinished:
			p.leaveOutstanding(u)
		}
		p.unwatches = append(p.unwatches, p.unwatchOf(pool, u, outcome, reason))
	}
	p.propose(pool, waiting)
	p.hold(pool, waiting)
	for i := range p.skippedUnwatches {
		delete(p.toUnwatch, i)
	}
}

func (p *pooledShow) findUnwatched(pool []Source) []unwatched {
	var found []unwatched
	for _, i := range p.items {
		r, isKnown := pool[i.source].Remembered[i.id]
		if !pool[i.source].CanCopyFrom || pool[i.source].Unwatched[i.id] || i.played || !isKnown || r.SeenWatchedAt == nil || r.Outstanding != nil {
			continue
		}
		if !isSameAddedDate(i.addedAt, r.AddedAt) {
			p.reportNewStart(pool, i, whyNewStart(i))
			continue
		}
		found = append(found, unwatched{item: i, isNew: r.Watched, seenAt: *r.SeenWatchedAt})
	}
	return found
}

func isSameAddedDate(a, b *time.Time) bool {
	return a != nil && b != nil && dateKey(*a) == dateKey(*b)
}

func whyNewStart(i *item) string {
	if i.addedAt == nil {
		return reasonNoAddedDate
	}
	return reasonAddedAgain
}

// reachedFrom has every other Episode found from e, also through others.
func reachedFrom(e *heldEpisode, next func(*heldEpisode) []*heldEpisode) []*heldEpisode {
	seen := map[*heldEpisode]bool{e: true}
	var out []*heldEpisode
	for left := []*heldEpisode{e}; len(left) > 0; left = left[1:] {
		for _, c := range next(left[0]) {
			if !seen[c] {
				seen[c] = true
				out, left = append(out, c), append(left, c)
			}
		}
	}
	return out
}

func (p *pooledShow) matchesOf(e *heldEpisode) []*heldEpisode {
	return slices.DeleteFunc(p.matcher.candidates(e), func(c *heldEpisode) bool { return !p.matcher.isMatch(e, c) })
}

// involvedWith also has what other servers list for the same file, when that doesn't say which Episode is which.
func (p *pooledShow) involvedWith(e *heldEpisode) []*heldEpisode {
	out := p.matchesOf(e)
	for _, l := range p.matcher.otherListings(e) {
		out = append(out, l.holders...)
	}
	return out
}

// isComparedAsAWhole means marking the item says something about several Episodes.
func (p *pooledShow) isComparedAsAWhole(i *item) bool {
	return len(i.holds) > 1 || slices.ContainsFunc(i.holds, func(e *heldEpisode) bool { return len(p.matcher.otherListings(e)) > 0 })
}

func (p *pooledShow) settle(pool []Source, u unwatched) (UnwatchOutcome, string) {
	switch {
	case p.isWatchedInAnotherCopy(u):
		return UnwatchNotCounted, reasonCopyWatched
	case slices.ContainsFunc(u.involved, func(c *heldEpisode) bool { return isPlayedSince(c, u.seenAt) }):
		return UnwatchCancelled, reasonPlayedSince
	case p.isRestoredSince(pool, u.involved, u.seenAt):
		return UnwatchCancelled, reasonRestoredSince
	case p.isMarkedByUserSince(pool, u):
		return UnwatchCancelled, reasonMarkedSince
	case p.isDoneElsewhere(pool, u):
		return UnwatchFinished, reasonDoneElsewhere
	case pool[u.source].Unavailable:
		return UnwatchWaiting, reasonUnwatchedUnread
	case u.isNew:
		return UnwatchWaiting, reasonNewlyUnwatched
	}
	return UnwatchWaiting, reasonStillWaiting
}

func (p *pooledShow) isWatchedInAnotherCopy(u unwatched) bool {
	return !slices.ContainsFunc(u.holds, func(e *heldEpisode) bool {
		return !slices.ContainsFunc(u.linked[e], func(c *heldEpisode) bool { return c.played && c.source == u.source })
	})
}

// isPlayedSince compares whole seconds, as that is all Plex gives.
func isPlayedSince(e *heldEpisode, since time.Time) bool {
	return e.counts && e.lastPlayedAt != nil && !e.lastPlayedAt.Before(since.Truncate(time.Second))
}

func (p *pooledShow) isRestoredSince(pool []Source, involved []*heldEpisode, since time.Time) bool {
	return slices.ContainsFunc(p.restored, func(r RestoredPlay) bool {
		return !r.At.Before(since) && slices.ContainsFunc(involved, func(c *heldEpisode) bool {
			return r.isSameItem(pool[c.source].ServerIdentity, p.holding[c].id) || r.mayBe(p.tvdbID, c)
		})
	})
}

// isMarkedByUserSince is for a play without a date, which may be from since the unwatched item was last seen Watched.
func (p *pooledShow) isMarkedByUserSince(pool []Source, u unwatched) bool {
	return slices.ContainsFunc(u.involved, func(c *heldEpisode) bool {
		i := p.holding[c]
		r, isKnown := pool[i.source].Remembered[i.id]
		return c.counts && c.lastPlayedAt == nil && isKnown && !r.Watched && !i.mirrored && isSameAddedDate(i.addedAt, r.AddedAt)
	})
}

func (p *pooledShow) isDoneElsewhere(pool []Source, u unwatched) bool {
	isDoubtful := slices.ContainsFunc(u.holds, func(e *heldEpisode) bool { return p.matcher.judge(e).doubt != "" })
	return !isDoubtful && !isAnyWatchedOnUnavailable(pool) && !slices.ContainsFunc(u.involved, func(c *heldEpisode) bool { return c.played && !p.canStayShown(pool, u, c) })
}

func isAnyWatchedOnUnavailable(pool []Source) bool {
	return slices.ContainsFunc(pool, func(s Source) bool {
		if !s.Unavailable {
			return false
		}
		for _, r := range s.Remembered {
			if r.Watched {
				return true
			}
		}
		return false
	})
}

func (p *pooledShow) propose(pool []Source, waiting []unwatched) {
	for _, u := range waiting {
		if pool[u.source].Unavailable {
			continue
		}
		for _, c := range u.involved {
			if target := p.holding[c]; c.played && c.source != u.source && p.isComparedAsAWhole(target) {
				p.skippedUnwatches[target] = reasonUnwatchesSeveral
			}
		}
		for _, e := range u.holds {
			isCertain := p.areAllOneEpisode(append([]*heldEpisode{e}, u.linked[e]...))
			for _, c := range u.linked[e] {
				if target := p.holding[c]; c.played && c.source != u.source {
					p.proposeUnwatching(target, u, isCertain)
				}
			}
			if doubt := p.matcher.judge(e).doubt; doubt != "" && p.skippedUnwatches[u.item] == "" {
				p.skippedUnwatches[u.item] = doubt
			}
		}
	}
}

func (p *pooledShow) proposeUnwatching(target *item, u unwatched, isCertain bool) {
	switch {
	case p.isComparedAsAWhole(target):
		p.skippedUnwatches[target] = reasonUnwatchesSeveral
	case p.isComparedAsAWhole(u.item):
		p.skippedUnwatches[u.item] = reasonUnwatchesSeveral
	case !isCertain:
		p.skippedUnwatches[target] = reasonLinkedToAnother
	default:
		p.toUnwatch[target] = true
	}
}

func (p *pooledShow) areAllOneEpisode(episodes []*heldEpisode) bool {
	for i, a := range episodes {
		if slices.ContainsFunc(episodes[i+1:], func(b *heldEpisode) bool { return isDisagreement(p.matcher.compare(a, b)) }) {
			return false
		}
	}
	return true
}

// hold keeps the plays from being mirrored, as they are about to be cleared.
func (p *pooledShow) hold(pool []Source, waiting []unwatched) {
	isReadable := map[*item]bool{}
	var episodes []*heldEpisode
	for _, u := range waiting {
		for _, c := range u.involved {
			i := p.holding[c]
			episodes = append(episodes, c)
			p.held[i] = true
			isReadable[i] = isReadable[i] || !pool[u.source].Unavailable
		}
	}
	for i := range p.held {
		wouldBePlayed := !p.isUpToDate(i) && !slices.ContainsFunc(i.holds, func(e *heldEpisode) bool { return !p.matcher.judge(e).isWatched })
		switch {
		case !wouldBePlayed || pool[i.source].Unavailable || p.skippedUnwatches[i] != "":
		case !isReadable[i]:
			p.skippedUnwatches[i] = reasonUnwatchedUnread
		case p.isComparedAsAWhole(i):
			p.skippedUnwatches[i] = reasonUnwatchesSeveral
		}
	}
	for _, e := range episodes {
		e.watched = false
	}
}

func (p *pooledShow) unwatchesOn(source int) []EpisodeChange {
	var out []EpisodeChange
	for _, i := range p.items {
		if i.source == source && p.toUnwatch[i] {
			out = p.withChange(out, i)
		}
	}
	for n := range out {
		out[n].MarkAs = MarkAsUnwatched
	}
	return out
}

func (p *pooledShow) withSkippedUnwatches(pool []Source, source int, skipped []Skipped) []Skipped {
	for _, i := range p.items {
		if reason := p.skippedUnwatches[i]; reason != "" && i.source == source {
			var isNew bool
			if skipped, isNew = withSkipped(skipped, i.ref(), reason); isNew {
				p.reportSkipped(pool, i, reason)
			}
		}
	}
	return skipped
}

func (p *pooledShow) unwatchOf(pool []Source, u unwatched, outcome UnwatchOutcome, reason string) Unwatch {
	out := Unwatch{ReportedEpisode: p.reported(pool, u.item, u.ref()), ItemID: u.id, Outcome: outcome, Reason: reason, IsNew: u.isNew, ByUndatedPlay: reason == reasonMarkedSince, SeenWatchedAt: u.seenAt}
	for _, e := range u.holds {
		out.Episodes = append(out.Episodes, p.waitingEpisode(e))
	}
	return out
}

func (p *pooledShow) waitingEpisode(e *heldEpisode) WaitingEpisode {
	out := WaitingEpisode{ShowTitle: p.title, TVDBID: p.tvdbID, Season: e.at.season, Number: e.at.number, Unnumbered: e.unnumbered, Title: e.title, ExternalIDs: e.ids}
	for _, f := range e.files {
		out.Files = append(out.Files, f.path)
	}
	return out
}

// unwatchesWithoutTVDBID keeps them waiting, as the ID can be found later.
func unwatchesWithoutTVDBID(pool []Source, source int, s Show) []Unwatch {
	p := newPooledShow(s.TVDBID)
	p.add(source, s)
	var out []Unwatch
	for _, u := range p.findUnwatched(pool) {
		out = append(out, p.unwatchOf(pool, u, UnwatchWaiting, s.NoTVDBIDReason))
	}
	return out
}

func (p *pooledShow) reportNewStart(pool []Source, i *item, reason string) {
	p.report.NewStarts = append(p.report.NewStarts, NewStart{ReportedEpisode: p.reported(pool, i, i.ref()), Reason: reason})
}

func (p *pooledShow) reportNothingRemembered(pool []Source, i *item) {
	remembered := pool[i.source].Remembered
	if _, isKnown := remembered[i.id]; remembered != nil && !isKnown && pool[i.source].CanCopyFrom {
		p.reportNewStart(pool, i, reasonNotSeenWatching)
	}
}
