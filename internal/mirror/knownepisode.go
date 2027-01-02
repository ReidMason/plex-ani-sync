package mirror

import (
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// KnownEpisode is enough of an Episode to tell later whether an item still holds it.
type KnownEpisode struct {
	// TVDBID is the Show's, or 0 when none was found.
	TVDBID     int64 `json:"tvdbId,omitempty"`
	Season     int   `json:"season"`
	Number     int   `json:"number"`
	Unnumbered bool  `json:"unnumbered,omitempty"`
	// Title is only kept for an Episode without a number.
	Title       string             `json:"title,omitempty"`
	ExternalIDs *media.ExternalIDs `json:"externalIds,omitempty"`
}

func knownAs(tvdbID int64, e *heldEpisode) KnownEpisode {
	out := KnownEpisode{TVDBID: tvdbID, Season: e.at.season, Number: e.at.number, Unnumbered: e.unnumbered}
	if e.unnumbered {
		out.Title = e.title
	}
	if e.ids != (media.ExternalIDs{}) {
		out.ExternalIDs = &e.ids
	}
	return out
}

func (k KnownEpisode) held() *heldEpisode {
	out := &heldEpisode{at: position{k.Season, k.Number}, unnumbered: k.Unnumbered, title: k.Title}
	if k.ExternalIDs != nil {
		out.ids = *k.ExternalIDs
	}
	return out
}

// isStill goes by the place in the Show when there are no IDs to compare, as a server can find or lose them later.
func (k KnownEpisode) isStill(tvdbID int64, e *heldEpisode) bool {
	then := k.held()
	switch compareIDs(then, e) {
	case sameEpisode:
		return true
	case nothingInCommon:
		isSameShow := k.TVDBID == tvdbID || k.TVDBID == 0 || tvdbID == 0
		return isSameShow && e.at == then.at && e.unnumbered == then.unnumbered && (!e.unnumbered || e.title == then.title)
	}
	return false
}

// isOfAnother is false when it isn't known.
func (r Remembered) isOfAnother(tvdbID int64, holds []*heldEpisode) bool {
	isAnother, isKnown := r.isAnother(tvdbID, holds)
	return isAnother && isKnown
}

// isAnother says whether the item holds an Episode that it wasn't remembered with. Nothing is known of one remembered before this was kept.
func (r Remembered) isAnother(tvdbID int64, holds []*heldEpisode) (isAnother, isKnown bool) {
	known := r.Episodes
	if len(known) == 0 {
		for _, w := range r.Waiting {
			known = append(known, w.known())
		}
	}
	return slices.ContainsFunc(holds, func(e *heldEpisode) bool {
		return !slices.ContainsFunc(known, func(k KnownEpisode) bool { return k.isStill(tvdbID, e) })
	}), len(known) > 0
}

func (w WaitingEpisode) known() KnownEpisode {
	return KnownEpisode{TVDBID: w.TVDBID, Season: w.Season, Number: w.Number, Unnumbered: w.Unnumbered, Title: w.Title, ExternalIDs: &w.ExternalIDs}
}

// ItemMemory is what to remember of an item apart from whether it is Watched.
type ItemMemory struct {
	Episodes []KnownEpisode
	// PlayNoticedAt is as in Remembered.
	PlayNoticedAt *time.Time
}

// ToRemember is by item ID. While the Show's TVDB ID isn't found, the items keep the one they had.
func (s Source) ToRemember(show Show) map[string]ItemMemory {
	p := newPooledShow(show.TVDBID)
	p.add(0, show)
	out := make(map[string]ItemMemory, len(p.items))
	for _, i := range p.items {
		var memory ItemMemory
		memory.PlayNoticedAt, _ = p.noticePlay(s, i)
		r := s.Remembered[i.id]
		if show.TVDBID == 0 && len(r.Episodes) > 0 && !r.isOfAnother(show.TVDBID, i.holds) {
			memory.Episodes = r.Episodes
		} else {
			for _, e := range i.holds {
				memory.Episodes = append(memory.Episodes, knownAs(show.TVDBID, e))
			}
		}
		out[i.id] = memory
	}
	return out
}
