package mirror

import (
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// Outstanding is an unwatch that is done everywhere it could be, kept with an item that still shows the play because its server can't be copied to.
type Outstanding struct {
	// Since is when the Episode was last seen Watched where it was unwatched. An earlier play of the item doesn't count.
	Since time.Time
	// Episodes has all that the item, or a file of it, was known to hold.
	Episodes []WaitingEpisode
}

type OutstandingItem struct {
	MediaSourceID int64
	ItemID        string
	Outstanding
}

// leaveOutOutstanding keeps plays that an unwatch is outstanding for from counting, unless the Episode is Watched again or the item may be of another one.
func (p *pooledShow) leaveOutOutstanding(pool []Source) {
	kept := map[*item]Outstanding{}
	for _, i := range p.items {
		r := pool[i.source].Remembered[i.id]
		if r.Outstanding != nil && i.played && isSameAddedDate(i.addedAt, r.AddedAt) && r.Outstanding.isAbout(p.tvdbID, i.holds) {
			kept[i] = *r.Outstanding
		}
	}
	for _, i := range p.items {
		if o, isKept := kept[i]; isKept && !p.isWatchedAgain(pool, i, o, kept) {
			p.leaveOut(i, o)
		}
	}
}

// isAbout means every one of these was unwatched with it.
func (o Outstanding) isAbout(tvdbID int64, episodes []*heldEpisode) bool {
	return !slices.ContainsFunc(episodes, func(e *heldEpisode) bool {
		return !slices.ContainsFunc(o.Episodes, func(w WaitingEpisode) bool { return w.TVDBID == tvdbID && w.isStill(e) })
	})
}

func (w WaitingEpisode) isStill(e *heldEpisode) bool {
	then := &heldEpisode{at: position{w.Season, w.Number}, unnumbered: w.Unnumbered, title: w.Title, ids: w.ExternalIDs}
	isInPlace := e.at == then.at && e.unnumbered == then.unnumbered && (!e.unnumbered || e.title == then.title)
	compared := compareIDs(then, e)
	return compared == sameEpisode || compared == nothingInCommon && isInPlace
}

// clearedWith has each Episode that marking the item unwatched clears, or may clear.
func (c clearing) clearedWith(i *item) []*heldEpisode {
	return append(c.contentsOf(i), c.maybeIn(i)...)
}

func (p *pooledShow) isWatchedAgain(pool []Source, i *item, o Outstanding, kept map[*item]Outstanding) bool {
	var same []*heldEpisode
	for _, e := range (clearing{pooledShow: p, pool: pool}).clearedWith(i) {
		same = append(append(same, e), reachedFrom(e, p.matchesOf)...)
	}
	inFile := p.withFiles(same)
	return slices.ContainsFunc(same, func(e *heldEpisode) bool {
		_, isOutstanding := kept[p.holding[e]]
		return e.counts && !isOutstanding
	}) || slices.ContainsFunc(inFile, func(e *heldEpisode) bool { return isPlayedSince(e, o.Since) }) ||
		p.isRestoredSince(pool, inFile, o.Since) || p.isMarkedByUserSince(pool, inFile)
}

func (p *pooledShow) leaveOut(i *item, o Outstanding) {
	if known, isKnown := p.outstanding[i]; isKnown && known.Since.Before(o.Since) {
		o.Since = known.Since
	}
	p.outstanding[i] = o
}

// stopCounting is done once every unwatch is settled, as those go by which plays count.
func (p *pooledShow) stopCounting() []*heldEpisode {
	var out []*heldEpisode
	for i := range p.outstanding {
		for _, e := range i.holds {
			e.watched, e.counts, e.lastPlayedAt = false, false, nil
			out = append(out, e)
		}
	}
	return out
}

// finishWhereItCannotBeDone finishes what only servers that can't be copied to still show. Unwatches that such an item holds the Episodes of finish together,
// as it can only be unwatched later if all of them were.
func (c clearing) finishWhereItCannotBeDone(waiting []unwatched) (left []unwatched, finished map[*item]bool) {
	finished = map[*item]bool{}
	about := map[*item][]unwatched{}
	for _, u := range waiting {
		shown := c.shownBy(u)
		for _, i := range shown {
			about[i] = append(about[i], u)
		}
		finished[u.item] = c.isCertain(c.pool, u) && !slices.ContainsFunc(shown, func(i *item) bool { return !c.canStayShown(i) })
	}
	isLeft := func(u unwatched) bool { return !finished[u.item] }
	for changed := true; changed; {
		changed = false
		for _, unwatches := range about {
			if !slices.ContainsFunc(unwatches, isLeft) {
				continue
			}
			for _, u := range unwatches {
				changed = changed || finished[u.item]
				finished[u.item] = false
			}
		}
	}
	for _, u := range waiting {
		if isLeft(u) {
			left = append(left, u)
			continue
		}
		for _, i := range c.shownBy(u) {
			o := Outstanding{Since: u.seenAt}
			for _, e := range c.clearedWith(i) {
				if !o.isAbout(c.tvdbID, []*heldEpisode{e}) {
					o.Episodes = append(o.Episodes, c.waitingEpisode(e))
				}
			}
			c.leaveOut(i, o)
		}
	}
	return left, finished
}

// shownBy has the items still showing a play of what was unwatched.
func (c clearing) shownBy(u unwatched) []*item {
	var out []*item
	for _, e := range u.involved {
		if i := c.holding[e]; e.played && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	return out
}

// canStayShown needs what is remembered of the server, to know the item again.
func (c clearing) canStayShown(i *item) bool {
	server := c.pool[i.source]
	isCleared, _ := c.judgeUnwatch(i)
	return !server.CanCopyTo && server.Remembered != nil && i.addedAt != nil && isCleared
}

// proposeOutstanding is for servers that can be copied to by now.
func (p *pooledShow) proposeOutstanding(pool []Source) {
	c := clearing{pooledShow: p, pool: pool}
	for i, o := range p.outstanding {
		if !pool[i.source].CanCopyTo || p.skippedUnwatches[i] != "" {
			continue
		}
		if reason := c.whyNotCleared(i, o); reason != "" {
			p.skippedUnwatches[i] = reason
			continue
		}
		p.toUnwatch[i] = true
	}
}

func (c clearing) whyNotCleared(i *item, o Outstanding) string {
	if !o.isAbout(c.tvdbID, c.clearedWith(i)) {
		return reasonNotAllUnwatched
	}
	if c.mayHoldUnread(i) {
		return reasonMayHoldOthers
	}
	for _, e := range i.holds {
		if !c.areAllOneEpisode(append([]*heldEpisode{e}, reachedFrom(e, c.matchesOf)...)) {
			return reasonLinkedToAnother
		}
		if doubt := c.matcher.judge(e).doubt; doubt != "" {
			return doubt
		}
	}
	return ""
}

func (p *pooledShow) outstandingItems(pool []Source) []OutstandingItem {
	var out []OutstandingItem
	for _, i := range p.items {
		if o, isOutstanding := p.outstanding[i]; isOutstanding {
			out = append(out, OutstandingItem{MediaSourceID: pool[i.source].MediaSource.ID, ItemID: i.id, Outstanding: o})
		}
	}
	return out
}

// outstandingWithoutTVDBID keeps them, as the ID can be found later.
func outstandingWithoutTVDBID(source Source, s Show) []OutstandingItem {
	var out []OutstandingItem
	for _, season := range s.Seasons {
		for _, e := range season.Episodes {
			for _, held := range slices.DeleteFunc(slices.Clone(e.Copies), func(c media.Copy) bool { return !c.Watched }) {
				if o := source.Remembered[held.ItemID].Outstanding; o != nil {
					out = append(out, OutstandingItem{MediaSourceID: source.MediaSource.ID, ItemID: held.ItemID, Outstanding: *o})
				}
			}
		}
	}
	return out
}
