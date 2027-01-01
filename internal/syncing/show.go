package syncing

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type mappingStatus string

const (
	statusMapped      mappingStatus = "mapped"
	statusNeedsReview mappingStatus = "needs_review"
	statusUnmapped    mappingStatus = "unmapped"
)

type mapping struct {
	season            int
	firstEpisode      int
	lastEpisode       *int
	anilistID         int64
	entryFirstEpisode int
	entryLastEpisode  *int
}

func (m mapping) covers(season, episode int) bool {
	return m.season == season && episode >= m.firstEpisode && (m.lastEpisode == nil || episode <= *m.lastEpisode)
}

type uncovered struct {
	season   int
	episodes []int
}

type show struct {
	sources     []store.MediaSource
	title       string
	status      mappingStatus
	reason      string
	externalIDs media.ExternalIDs
	tvdbID      int64
	tmdbID      int64
	seasons     []media.Season
	mappings    []mapping
	uncovered   []uncovered
}

func newShow(source store.MediaSource, m media.Show) show {
	out := show{sources: []store.MediaSource{source}, title: m.Title, status: statusUnmapped, externalIDs: m.ExternalIDs}
	out.tvdbID, _ = strconv.ParseInt(m.ExternalIDs.TVDB, 10, 64)
	out.tmdbID, _ = strconv.ParseInt(m.ExternalIDs.TMDB, 10, 64)
	for _, season := range m.Seasons {
		if season.Number != specialsSeason {
			out.seasons = append(out.seasons, season)
		}
	}
	return out
}

// countedShows leaves out Jellyfin Episodes without a number, which can't be Mapped. Plex ones count as Episode 0.
func countedShows(read sourceRead) []media.Show {
	if mediasource.Kind(read.source.Kind) != mediasource.KindJellyfin {
		return read.shows
	}
	var out []media.Show
	for _, s := range read.shows {
		var seasons []media.Season
		for _, season := range s.Seasons {
			numbered := slices.DeleteFunc(slices.Clone(season.Episodes), func(e media.Episode) bool { return e.Unnumbered })
			if len(numbered) > 0 {
				seasons = append(seasons, media.Season{Number: season.Number, Episodes: numbered})
			}
		}
		if len(seasons) > 0 {
			s.Seasons = seasons
			out = append(out, s)
		}
	}
	return out
}

func (s show) hasSeason(number int) bool {
	return slices.ContainsFunc(s.seasons, func(se media.Season) bool { return se.Number == number })
}

func (s show) uncoveredEpisodes() []uncovered {
	var out []uncovered
	for _, season := range s.seasons {
		var missing []int
		for _, e := range season.Episodes {
			if !slices.ContainsFunc(s.mappings, func(m mapping) bool { return m.covers(season.Number, e.Number) }) {
				missing = append(missing, e.Number)
			}
		}
		if len(missing) > 0 {
			out = append(out, uncovered{season: season.Number, episodes: missing})
		}
	}
	return out
}

func describeUncovered(u []uncovered) string {
	parts := make([]string, 0, len(u))
	for _, s := range u {
		nums := make([]string, len(s.episodes))
		for i, n := range s.episodes {
			nums[i] = strconv.Itoa(n)
		}
		parts = append(parts, "season "+strconv.Itoa(s.season)+" episodes "+strings.Join(nums, ", "))
	}
	return strings.Join(parts, "; ")
}

func (s *show) assess(entries map[int]anilist.Media) {
	if len(s.mappings) == 0 {
		s.status = statusUnmapped
		s.reason = s.unmappedReason()
		return
	}
	s.status = statusMapped
	s.uncovered = s.uncoveredEpisodes()
	reasons := s.countMismatches(entries)
	if len(s.uncovered) > 0 {
		reasons = append(reasons, "episodes not covered by any mapping: "+describeUncovered(s.uncovered))
	}
	if s.titleMismatch(entries) {
		reasons = append(reasons, "title looks very different from the mapped AniList entry's titles")
	}
	if len(reasons) > 0 {
		s.status = statusNeedsReview
	}
	s.reason = strings.Join(reasons, "; ")
}

func (s show) countMismatches(entries map[int]anilist.Media) []string {
	var out []string
	var seen []int64
	for _, m := range s.mappings {
		if slices.Contains(seen, m.anilistID) {
			continue
		}
		seen = append(seen, m.anilistID)
		info, ok := entries[int(m.anilistID)]
		if !ok || info.Episodes == nil {
			continue
		}
		covered := 0
		for _, season := range s.seasons {
			for _, e := range season.Episodes {
				if slices.ContainsFunc(s.mappings, func(o mapping) bool {
					return o.anilistID == m.anilistID && o.covers(season.Number, e.Number)
				}) {
					covered++
				}
			}
		}
		if covered != *info.Episodes {
			out = append(out, fmt.Sprintf("episode count mismatch: AniList entry %d has %d episodes but %d mapped episodes exist", m.anilistID, *info.Episodes, covered))
		}
	}
	return out
}

func (s show) titleMismatch(entries map[int]anilist.Media) bool {
	var mapped []anilist.Media
	for _, m := range s.mappings {
		if info, ok := entries[int(m.anilistID)]; ok {
			mapped = append(mapped, info)
		}
	}
	return titlesDiffer(s.title, mapped)
}

func (s show) unmappedReason() string {
	if s.status != statusUnmapped {
		return ""
	}
	return cmp.Or(s.missingTVDBReason(), "No mappings found for TVDB ID "+strconv.FormatInt(s.tvdbID, 10))
}

func (s show) missingTVDBReason() string {
	switch {
	case s.tvdbID > 0:
		return ""
	case s.tmdbID > 0:
		return "No TVDB ID found for TMDB ID " + strconv.FormatInt(s.tmdbID, 10)
	default:
		return "No TVDB ID found for this show"
	}
}
