package mirror

import (
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// RestoredPlay is a play a Restore put on any server, or may have.
type RestoredPlay struct {
	// TVDBID is the Show's, or 0 when it has none.
	TVDBID int64
	EpisodeRef
	// ExternalIDs are those of the first Episode it holds.
	ExternalIDs    media.ExternalIDs
	ServerIdentity string
	ItemID         string
	At             time.Time
}

func (r RestoredPlay) isSameItem(serverIdentity, itemID string) bool {
	return r.ServerIdentity != "" && r.ServerIdentity == serverIdentity && r.ItemID == itemID
}

// mayBe takes a likely match too, as keeping an Episode Watched by mistake is easier to fix than clearing it.
func (r RestoredPlay) mayBe(tvdbID int64, e *heldEpisode) bool {
	isInPlace := r.TVDBID == tvdbID && r.holds(e.at.season, media.Episode{Number: e.at.number, Unnumbered: e.unnumbered})
	switch compareIDs(r.identifiedBy(r.ExternalIDs), e) {
	case sameEpisode, conflictingIDs:
		return true
	case nothingInCommon:
		return isInPlace
	}
	return isInPlace && r.LastNumber != nil
}

// without has these items unplayed.
func (s Show) without(unwatched map[string]bool) Show {
	if len(unwatched) == 0 {
		return s
	}
	s.Seasons = slices.Clone(s.Seasons)
	for i := range s.Seasons {
		s.Seasons[i].Episodes = slices.Clone(s.Seasons[i].Episodes)
		for n := range s.Seasons[i].Episodes {
			e := &s.Seasons[i].Episodes[n]
			e.Copies = slices.Clone(e.Copies)
			for c := range e.Copies {
				if held := &e.Copies[c]; unwatched[held.ItemID] {
					held.Watched, held.LastWatchedAt, held.Mirrored, held.FalseWatchedAt = false, nil, false, nil
				}
			}
		}
	}
	return s
}
