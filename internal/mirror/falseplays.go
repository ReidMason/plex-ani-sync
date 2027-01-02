package mirror

import (
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// A mark the server didn't confirm can have been carried out late, or by a clock that is off. An Episode started there after it takes longer than this to play.
const undatedTolerance = 10 * time.Minute

// FalsePlay is a play a Mirror or a Restore put on a server. ShownPlayedAt is nil when its date couldn't be read back, and then it may not exist.
// RealPlayedAt is when the Episode was really last played, or nil when that wasn't known.
type FalsePlay struct {
	// TVDBID is the Show's, or 0 when it has none.
	TVDBID int64
	EpisodeRef
	// ServerIdentity names the server and account, or is empty when that wasn't known.
	ServerIdentity string
	ItemID         string
	ExternalIDs    media.ExternalIDs
	AttemptedAt    time.Time
	ShownPlayedAt  *time.Time
	RealPlayedAt   *time.Time
	// UnwatchedAt is when the item was next marked as unwatched, which ended this play. A later one is real.
	UnwatchedAt *time.Time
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

// Correct replaces the false play dates of one Show in place with the real ones, or with none when that wasn't known or the Episode may be another one now.
// The server's identity can be empty.
func (f FalsePlays) Correct(serverIdentity string, tvdbID int64, seasons []media.Season) {
	for _, season := range seasons {
		for i := range season.Episodes {
			e := &season.Episodes[i]
			corrected := false
			for n := range e.Copies {
				if realPlayedAt, found := f.find(readCopy{serverIdentity: serverIdentity, tvdbID: tvdbID, season: season.Number, episode: *e, Copy: e.Copies[n]}); found {
					e.Copies[n].FalseWatchedAt, e.Copies[n].LastWatchedAt, e.Copies[n].Mirrored, corrected = e.Copies[n].LastWatchedAt, realPlayedAt, true, true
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

type readCopy struct {
	serverIdentity string
	tvdbID         int64
	season         int
	episode        media.Episode
	media.Copy
}

// likeness says how sure it is that a false play is of the Episode a copy was read as.
type likeness int

const (
	unrelated likeness = iota
	// doubtful means its date is false, but the real one can be another Episode's.
	doubtful
	samePlace
	sameID
)

func (f FalsePlays) find(c readCopy) (realPlayedAt *time.Time, found bool) {
	if c.LastWatchedAt == nil {
		return nil, false
	}
	best := unrelated
	consider := func(p FalsePlay) {
		if p.UnwatchedAt != nil && !c.LastWatchedAt.Before(*p.UnwatchedAt) {
			return
		}
		if l := p.likenessTo(c); l > best {
			best, realPlayedAt = l, p.RealPlayedAt
		}
	}
	for _, p := range f.byDate[dateKey(*c.LastWatchedAt)] {
		consider(p)
	}
	if best == unrelated {
		for _, p := range f.undated {
			if p.mayBeOn(c.serverIdentity) && c.LastWatchedAt.Sub(p.AttemptedAt).Abs() <= undatedTolerance {
				consider(p)
			}
		}
	}
	if best <= doubtful {
		realPlayedAt = nil
	}
	return realPlayedAt, best != unrelated
}

// mayBeOn is also true when either server isn't known.
func (p FalsePlay) mayBeOn(serverIdentity string) bool {
	return p.ServerIdentity == serverIdentity || p.ServerIdentity == "" || serverIdentity == ""
}

func (p FalsePlay) likenessTo(c readCopy) likeness {
	isSameServer := p.ServerIdentity != "" && p.ServerIdentity == c.serverIdentity
	// Item IDs repeat across servers.
	isSameItem := p.ItemID == c.ItemID && p.mayBeOn(c.serverIdentity)
	isSameShow := p.TVDBID == c.tvdbID
	if p.TVDBID == 0 || c.tvdbID == 0 {
		isSameShow = isSameItem && isSameServer
	}
	if isSameShow {
		switch compareIDs(&heldEpisode{ids: p.ExternalIDs}, &heldEpisode{ids: c.ExternalIDs}) {
		case sameEpisode:
			return sameID
		case conflictingIDs:
			return doubtful
		case nothingInCommon:
			if isSameItem && isSameServer && p.isSameWithoutNumber(c.season, c.episode) {
				return samePlace
			}
			if !p.holds(c.season, c.episode) {
				break
			}
			// Another server can number the Show differently.
			if isSameServer || isSameItem {
				return samePlace
			}
			return doubtful
		}
	}
	if isSameItem {
		return doubtful
	}
	return unrelated
}

func (r EpisodeRef) holds(season int, e media.Episode) bool {
	if r.Season != season || r.Number == nil || e.Unnumbered {
		return false
	}
	return e.Number >= *r.Number && e.Number < *r.Number+r.Count()
}

// isSameWithoutNumber is for an item with the same ID, which can have been identified as another Episode since.
func (r EpisodeRef) isSameWithoutNumber(season int, e media.Episode) bool {
	return r.Season == season && r.Number == nil && e.Unnumbered && r.Title != "" && r.Title == e.Title
}
