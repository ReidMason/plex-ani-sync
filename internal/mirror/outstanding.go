package mirror

import (
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// Outstanding is an unwatch that is done everywhere it could be, kept with an item that still shows the play because its server can't be copied to.
type Outstanding struct {
	// Since is when the Episode was last seen Watched where it was unwatched. An earlier play of the item doesn't count.
	Since   time.Time
	Episode WaitingEpisode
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
		if r.Outstanding != nil && i.played && isSameAddedDate(i.addedAt, r.AddedAt) && p.isStillOf(r.Outstanding.Episode, i) {
			kept[i] = *r.Outstanding
		}
	}
	for _, i := range p.items {
		if o, isKept := kept[i]; isKept && !p.isWatchedAgain(pool, i, o, kept) {
			p.leaveOut(i, o)
		}
	}
}

func (p *pooledShow) isStillOf(w WaitingEpisode, i *item) bool {
	e := i.holds[0]
	then := &heldEpisode{at: position{w.Season, w.Number}, unnumbered: w.Unnumbered, title: w.Title, ids: w.ExternalIDs}
	isInPlace := e.at == then.at && e.unnumbered == then.unnumbered && (!e.unnumbered || e.title == then.title)
	compared := compareIDs(then, e)
	return len(i.holds) == 1 && p.tvdbID == w.TVDBID && (compared == sameEpisode || compared == nothingInCommon && isInPlace)
}

func (p *pooledShow) isWatchedAgain(pool []Source, i *item, o Outstanding, kept map[*item]Outstanding) bool {
	involved := append([]*heldEpisode{i.holds[0]}, reachedFrom(i.holds[0], p.involvedWith)...)
	return p.isRestoredSince(pool, involved, o.Since) || slices.ContainsFunc(involved, func(c *heldEpisode) bool {
		_, isOutstanding := kept[p.holding[c]]
		return c.counts && (!isOutstanding || isPlayedSince(c, o.Since))
	})
}

func (p *pooledShow) leaveOut(i *item, o Outstanding) {
	if known, isKnown := p.outstanding[i]; isKnown && known.Since.After(o.Since) {
		o = known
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

// canStayShown says whether an unwatch can finish while c still shows the play. That needs what is remembered of its server, to know it again.
func (p *pooledShow) canStayShown(pool []Source, u unwatched, c *heldEpisode) bool {
	i := p.holding[c]
	server := pool[i.source]
	if server.CanCopyTo || server.Remembered == nil || i.addedAt == nil || p.isComparedAsAWhole(i) || p.isComparedAsAWhole(u.item) {
		return false
	}
	same := append([]*heldEpisode{u.holds[0]}, u.linked[u.holds[0]]...)
	return slices.Contains(same, c) && p.areAllOneEpisode(same)
}

func (p *pooledShow) leaveOutstanding(u unwatched) {
	for _, c := range u.involved {
		if c.played {
			p.leaveOut(p.holding[c], Outstanding{Since: u.seenAt, Episode: p.waitingEpisode(c)})
		}
	}
}

// proposeOutstanding is for servers that can be copied to by now.
func (p *pooledShow) proposeOutstanding(pool []Source) {
	for i := range p.outstanding {
		if !pool[i.source].CanCopyTo || p.skippedUnwatches[i] != "" {
			continue
		}
		e := i.holds[0]
		now := p.matcher.judge(e)
		switch {
		case p.isComparedAsAWhole(i):
			p.skippedUnwatches[i] = reasonUnwatchesSeveral
		case !p.areAllOneEpisode(append([]*heldEpisode{e}, reachedFrom(e, p.matchesOf)...)):
			p.skippedUnwatches[i] = reasonLinkedToAnother
		case now.doubt != "":
			p.skippedUnwatches[i] = now.doubt
		case !now.isWatched:
			p.toUnwatch[i] = true
		}
	}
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
