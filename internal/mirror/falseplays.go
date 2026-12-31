package mirror

import (
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// A mark the server didn't confirm can have been carried out late, or by a clock that is off. An Episode started after it takes longer than this to play.
const undatedTolerance = 10 * time.Minute

// FalsePlay is a play a Mirror put on a server. ShownPlayedAt is nil when its date couldn't be read back, and then it may not exist.
// RealPlayedAt is when the Episode was really last played, or nil when that wasn't known.
type FalsePlay struct {
	TVDBID int64
	EpisodeRef
	ItemID        string
	ExternalIDs   media.ExternalIDs
	AttemptedAt   time.Time
	ShownPlayedAt *time.Time
	RealPlayedAt  *time.Time
}

// FalsePlays finds the plays that weren't real, on any server and whichever address it now has.
type FalsePlays struct {
	byDate  map[int64][]FalsePlay
	undated []FalsePlay
}

// NewFalsePlays takes the plays oldest first.
func NewFalsePlays(plays []FalsePlay) FalsePlays {
	out := FalsePlays{byDate: map[int64][]FalsePlay{}}
	for _, p := range slices.Backward(plays) {
		if p.ShownPlayedAt == nil {
			out.undated = append(out.undated, p)
			continue
		}
		at := dateKey(*p.ShownPlayedAt)
		out.byDate[at] = append(out.byDate[at], p)
	}
	return out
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
				if play, found := f.find(readCopy{tvdbID: tvdbID, season: season.Number, episode: *e, Copy: e.Copies[n]}); found {
					e.Copies[n].LastWatchedAt, e.Copies[n].Mirrored, corrected = play.RealPlayedAt, true, true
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

// readCopy is a copy with the Episode it was read as.
type readCopy struct {
	tvdbID  int64
	season  int
	episode media.Episode
	media.Copy
}

func (f FalsePlays) find(c readCopy) (FalsePlay, bool) {
	if c.LastWatchedAt == nil {
		return FalsePlay{}, false
	}
	for _, p := range f.byDate[dateKey(*c.LastWatchedAt)] {
		// The server may have identified the item as another Episode since.
		if p.ItemID == c.ItemID || p.isOf(c) {
			return p, true
		}
	}
	for _, p := range f.undated {
		if c.LastWatchedAt.Sub(p.AttemptedAt).Abs() <= undatedTolerance && p.isOf(c) {
			return p, true
		}
	}
	return FalsePlay{}, false
}

func (p FalsePlay) isOf(c readCopy) bool {
	if p.TVDBID != c.tvdbID {
		return false
	}
	switch compareIDs(&heldEpisode{ids: p.ExternalIDs}, &heldEpisode{ids: c.ExternalIDs}) {
	case sameIDs, conflictingIDs:
		return true
	case differentIDs:
		return false
	}
	return p.holds(c.season, c.episode)
}

func (r EpisodeRef) holds(season int, e media.Episode) bool {
	if r.Season != season || r.Number == nil || e.Unnumbered {
		return false
	}
	return e.Number >= *r.Number && e.Number < *r.Number+r.Count()
}
