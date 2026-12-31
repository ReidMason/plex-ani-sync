// Package mirror works out which Episodes to mark as played so that every Media Source in a pool agrees on what is Watched.
package mirror

import (
	"cmp"
	"slices"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const specialsSeason = 0

type MediaSource struct {
	ID   int64  `json:"id"`
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

// Source is a Media Source in the pool with the Shows read from its Anime Libraries.
type Source struct {
	MediaSource MediaSource
	Shows       []Show
}

// Show has no TVDBID when none could be found, and then NoTVDBIDReason says why.
type Show struct {
	Title          string
	TVDBID         int64
	NoTVDBIDReason string
	Seasons        []media.Season
}

type Plan struct {
	Shows   []ShowChanges `json:"shows"`
	Skipped []SkippedShow `json:"skipped"`
}

type ShowChanges struct {
	TVDBID       int64           `json:"tvdbId"`
	Title        string          `json:"title"`
	MediaSources []SourceChanges `json:"mediaSources"`
}

type SourceChanges struct {
	MediaSource
	Episodes []EpisodeChange `json:"episodes"`
}

// EpisodeChange is an Episode to mark as played.
type EpisodeChange struct {
	Season int    `json:"season"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	// ItemIDs are the server's own IDs of every copy it holds.
	ItemIDs []string `json:"itemIds"`
}

type SkippedShow struct {
	Title       string      `json:"title"`
	MediaSource MediaSource `json:"mediaSource"`
	Reason      string      `json:"reason"`
}

type position struct{ season, number int }

type heldEpisode struct {
	itemIDs []string
	title   string
	watched bool
}

type pooledShow struct {
	tvdbID   int64
	title    string
	watched  map[position]bool
	bySource map[int64]map[position]heldEpisode
}

// NewPlan proposes each Episode Watched on any Source for the others that have it unplayed.
func NewPlan(pool []Source) Plan {
	plan := Plan{Shows: []ShowChanges{}, Skipped: []SkippedShow{}}
	shows := map[int64]*pooledShow{}
	for _, source := range pool {
		for _, s := range source.Shows {
			if s.TVDBID <= 0 {
				if s.hasWatched() {
					plan.Skipped = append(plan.Skipped, SkippedShow{Title: s.Title, MediaSource: source.MediaSource, Reason: s.NoTVDBIDReason})
				}
				continue
			}
			if shows[s.TVDBID] == nil {
				shows[s.TVDBID] = &pooledShow{tvdbID: s.TVDBID, watched: map[position]bool{}, bySource: map[int64]map[position]heldEpisode{}}
			}
			shows[s.TVDBID].add(source.MediaSource.ID, s)
		}
	}
	for _, s := range shows {
		if changes := s.changes(pool); len(changes) > 0 {
			plan.Shows = append(plan.Shows, ShowChanges{TVDBID: s.tvdbID, Title: s.title, MediaSources: changes})
		}
	}
	slices.SortFunc(plan.Shows, func(a, b ShowChanges) int {
		return cmp.Or(compareTitles(a.Title, b.Title), cmp.Compare(a.TVDBID, b.TVDBID))
	})
	slices.SortStableFunc(plan.Skipped, func(a, b SkippedShow) int { return compareTitles(a.Title, b.Title) })
	return plan
}

func compareTitles(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }

func (s Show) hasWatched() bool {
	return slices.ContainsFunc(s.Seasons, func(season media.Season) bool {
		return season.Number != specialsSeason && slices.ContainsFunc(season.Episodes, func(e media.Episode) bool { return e.Watched })
	})
}

func (p *pooledShow) add(sourceID int64, s Show) {
	p.title = cmp.Or(p.title, s.Title)
	held := p.bySource[sourceID]
	if held == nil {
		held = map[position]heldEpisode{}
		p.bySource[sourceID] = held
	}
	for _, season := range s.Seasons {
		if season.Number == specialsSeason {
			continue
		}
		for _, e := range season.Episodes {
			at := position{season.Number, e.Number}
			copies := held[at]
			held[at] = heldEpisode{
				itemIDs: slices.Concat(copies.itemIDs, e.ItemIDs),
				title:   cmp.Or(copies.title, e.Title),
				watched: copies.watched || e.Watched,
			}
			p.watched[at] = p.watched[at] || e.Watched
		}
	}
}

func (p *pooledShow) changes(pool []Source) []SourceChanges {
	var out []SourceChanges
	for _, source := range pool {
		var episodes []EpisodeChange
		for at, e := range p.bySource[source.MediaSource.ID] {
			if p.watched[at] && !e.watched {
				episodes = append(episodes, EpisodeChange{Season: at.season, Number: at.number, Title: e.title, ItemIDs: e.itemIDs})
			}
		}
		if len(episodes) == 0 {
			continue
		}
		slices.SortFunc(episodes, func(a, b EpisodeChange) int {
			return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Number, b.Number))
		})
		out = append(out, SourceChanges{MediaSource: source.MediaSource, Episodes: episodes})
	}
	return out
}
