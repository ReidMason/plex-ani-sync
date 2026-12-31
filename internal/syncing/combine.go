package syncing

import (
	"cmp"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// combineCopies expects TVDB IDs to be resolved and copies ordered by when their Media Source was added.
func combineCopies(copies []show) []show {
	out := []show{}
	index := map[int64]int{}
	for _, c := range copies {
		at, seen := index[c.tvdbID]
		if c.tvdbID > 0 && seen {
			out[at] = out[at].combinedWith(c)
			continue
		}
		if c.tvdbID > 0 {
			index[c.tvdbID] = len(out)
		}
		out = append(out, c)
	}
	return out
}

func (s show) combinedWith(other show) show {
	for _, source := range other.sources {
		if !slices.Contains(s.sources, source) {
			s.sources = append(s.sources, source)
		}
	}
	s.title = cmp.Or(s.title, other.title)
	s.externalIDs = media.ExternalIDs{
		TVDB: cmp.Or(s.externalIDs.TVDB, other.externalIDs.TVDB),
		TMDB: cmp.Or(s.externalIDs.TMDB, other.externalIDs.TMDB),
		IMDB: cmp.Or(s.externalIDs.IMDB, other.externalIDs.IMDB),
	}
	s.seasons = combineSeasons(s.seasons, other.seasons)
	return s
}

func combineSeasons(a, b []media.Season) []media.Season {
	out := slices.Clone(a)
	for _, season := range b {
		i := slices.IndexFunc(out, func(s media.Season) bool { return s.Number == season.Number })
		if i < 0 {
			out = append(out, season)
			continue
		}
		out[i].Episodes = combineEpisodes(out[i].Episodes, season.Episodes)
	}
	slices.SortFunc(out, func(a, b media.Season) int { return a.Number - b.Number })
	return out
}

func combineEpisodes(a, b []media.Episode) []media.Episode {
	all := slices.Concat(a, b)
	slices.SortStableFunc(all, func(a, b media.Episode) int { return a.Number - b.Number })
	var out []media.Episode
	for _, e := range all {
		if last := len(out) - 1; last >= 0 && out[last].Number == e.Number {
			out[last] = combineEpisode(out[last], e)
			continue
		}
		out = append(out, e)
	}
	return out
}

func combineEpisode(a, b media.Episode) media.Episode {
	a.Title = cmp.Or(a.Title, b.Title)
	a.Watched = a.Watched || b.Watched
	if a.LastWatchedAt == nil || (b.LastWatchedAt != nil && b.LastWatchedAt.After(*a.LastWatchedAt)) {
		a.LastWatchedAt = b.LastWatchedAt
	}
	return a
}
