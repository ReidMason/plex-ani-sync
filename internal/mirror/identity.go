package mirror

import "github.com/ReidMason/plex-ani-sync/internal/media"

// CompareIDs says whether two descriptions of an item share an ID by the same rules as a Mirror. It isn't known when they have no provider in common.
func CompareIDs(a, b EpisodeRef, aIDs, bIDs media.ExternalIDs) (isSame, isKnown bool) {
	compared := compareIDs(a.identifiedBy(aIDs), b.identifiedBy(bIDs))
	return compared == sameEpisode, compared != nothingInCommon
}

func (r EpisodeRef) identifiedBy(ids media.ExternalIDs) *heldEpisode {
	out := &heldEpisode{at: position{season: r.Season}, unnumbered: r.Number == nil, ids: ids}
	if r.Number != nil {
		out.at.number = *r.Number
	}
	return out
}
