package mirror

import (
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// FalsePlay is a play date a Mirror put on a server. RealPlayedAt is when the Episode was really last played, or nil when that wasn't known.
type FalsePlay struct {
	TVDBID int64
	EpisodeRef
	ExternalIDs   media.ExternalIDs
	ShownPlayedAt time.Time
	RealPlayedAt  *time.Time
}

// FalsePlays finds the plays that weren't real, on any server and whichever address it now has.
type FalsePlays struct{ byDate map[int64][]FalsePlay }

// NewFalsePlays takes the plays oldest first.
func NewFalsePlays(plays []FalsePlay) FalsePlays {
	byDate := map[int64][]FalsePlay{}
	for _, p := range plays {
		at := dateKey(p.ShownPlayedAt)
		byDate[at] = append(byDate[at], p)
	}
	return FalsePlays{byDate}
}

// The database keeps microseconds, while Jellyfin gives a tenth of one.
func dateKey(at time.Time) int64 { return at.UnixMicro() }

// Correct replaces the false play dates of one Show in place with the real ones, or with none.
func (f FalsePlays) Correct(tvdbID int64, seasons []media.Season) {
	for _, season := range seasons {
		for i := range season.Episodes {
			e := &season.Episodes[i]
			corrected := false
			for n := range e.Copies {
				if play, found := f.find(tvdbID, season.Number, *e, e.Copies[n]); found {
					e.Copies[n].LastWatchedAt, corrected = play.RealPlayedAt, true
				}
			}
			if !corrected {
				continue
			}
			e.LastWatchedAt = nil
			for _, c := range e.Copies {
				e.LastWatchedAt = media.Later(e.LastWatchedAt, c.LastWatchedAt)
			}
		}
	}
}

func (f FalsePlays) find(tvdbID int64, season int, e media.Episode, c media.Copy) (FalsePlay, bool) {
	if c.LastWatchedAt == nil {
		return FalsePlay{}, false
	}
	sameDate := f.byDate[dateKey(*c.LastWatchedAt)]
	for i := len(sameDate) - 1; i >= 0; i-- {
		if p := sameDate[i]; p.TVDBID == tvdbID && p.isOf(season, e, c) {
			return p, true
		}
	}
	return FalsePlay{}, false
}

func (p FalsePlay) isOf(season int, e media.Episode, c media.Copy) bool {
	switch compareIDs(&heldEpisode{ids: p.ExternalIDs}, &heldEpisode{ids: c.ExternalIDs}) {
	case sameIDs, conflictingIDs:
		return true
	case differentIDs:
		return false
	}
	return p.holds(season, e)
}

func (r EpisodeRef) holds(season int, e media.Episode) bool {
	if r.Season != season || r.Number == nil || e.Unnumbered {
		return false
	}
	return e.Number >= *r.Number && e.Number < *r.Number+r.Count()
}
