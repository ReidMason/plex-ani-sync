package mirror

import (
	"slices"
	"time"
)

// MarkedPlay has the dates its server can show for it, each of which is nil when it isn't known.
type MarkedPlay struct{ ShownAt, RealAt *time.Time }

// isMarkedPlay says whether a play with the date its server shows may be one a Mirror or a Restore made.
func (r Remembered) isMarkedPlay(shownAt *time.Time) bool {
	return slices.ContainsFunc(r.MarkedPlays, func(p MarkedPlay) bool {
		return shownAt == nil || isSameDate(p.ShownAt, *shownAt) || isSameDate(p.RealAt, *shownAt)
	})
}

func isSameDate(a *time.Time, b time.Time) bool { return a != nil && dateKey(*a) == dateKey(b) }

// noticePlay returns when a run first read the item's play, if that was after the item was first remembered and nothing but the User explains it. Dates are only
// compared with others of the same server, as its clock can be off.
func (p *pooledShow) noticePlay(server Source, i *item) (at *time.Time, isNew bool) {
	r, isKnown := server.Remembered[i.id]
	if !i.played || !isKnown || !isSameAddedDate(i.addedAt, r.AddedAt) || r.isOfAnother(p.tvdbID, i.holds) {
		return nil, false
	}
	isChanged := i.shownPlayedAt != nil && r.ShownPlayedAt != nil && !isSameDate(r.ShownPlayedAt, *i.shownPlayedAt)
	switch {
	case r.Watched && !isChanged:
		return r.PlayNoticedAt, false
	case i.mirrored, r.isMarkedPlay(i.shownPlayedAt):
		return nil, false
	}
	return &server.ReadAt, true
}
