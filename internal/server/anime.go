package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const specialsSeason = 0

type episodeJSON struct {
	Number        int        `json:"number"`
	Title         string     `json:"title"`
	Watched       bool       `json:"watched"`
	LastWatchedAt *time.Time `json:"lastWatchedAt"`
}

type seasonJSON struct {
	Number   int           `json:"number"`
	Episodes []episodeJSON `json:"episodes"`
}

type mappingJSON struct {
	Season            int   `json:"season"`
	FirstEpisode      int   `json:"firstEpisode"`
	LastEpisode       *int  `json:"lastEpisode"`
	AniListID         int64 `json:"anilistId"`
	EntryFirstEpisode int   `json:"entryFirstEpisode"`
	EntryLastEpisode  *int  `json:"entryLastEpisode"`
}

type uncoveredJSON struct {
	Season   int   `json:"season"`
	Episodes []int `json:"episodes"`
}

type showJSON struct {
	MediaSourceID int64             `json:"mediaSourceId"`
	Title         string            `json:"title"`
	Status        mappingStatus     `json:"status"`
	Reason        string            `json:"reason"`
	ExternalIDs   map[string]string `json:"externalIds"`
	Mappings      []mappingJSON     `json:"mappings"`
	Seasons       []seasonJSON      `json:"seasons"`
	Uncovered     []uncoveredJSON   `json:"uncoveredEpisodes"`
}

func toShowsJSON(shows []show) []showJSON {
	out := make([]showJSON, len(shows))
	for i, s := range shows {
		out[i] = s.toJSON()
	}
	return out
}

func (s show) toJSON() showJSON {
	out := showJSON{
		MediaSourceID: s.sourceID, Title: s.title, Status: s.status, Reason: s.reason,
		ExternalIDs: map[string]string{}, Mappings: []mappingJSON{}, Seasons: []seasonJSON{}, Uncovered: []uncoveredJSON{},
	}
	for key, id := range map[string]string{"tvdb": s.externalIDs.TVDB, "tmdb": s.externalIDs.TMDB, "imdb": s.externalIDs.IMDB} {
		if id != "" {
			out.ExternalIDs[key] = id
		}
	}
	for _, season := range s.seasons {
		sj := seasonJSON{Number: season.Number, Episodes: []episodeJSON{}}
		for _, e := range season.Episodes {
			sj.Episodes = append(sj.Episodes, episodeJSON{Number: e.Number, Title: e.Title, Watched: e.Watched, LastWatchedAt: e.LastWatchedAt})
		}
		out.Seasons = append(out.Seasons, sj)
	}
	for _, m := range s.mappings {
		out.Mappings = append(out.Mappings, mappingJSON{
			Season: m.season, FirstEpisode: m.firstEpisode, LastEpisode: m.lastEpisode,
			AniListID: m.anilistID, EntryFirstEpisode: m.entryFirstEpisode, EntryLastEpisode: m.entryLastEpisode,
		})
	}
	for _, u := range s.uncovered {
		out.Uncovered = append(out.Uncovered, uncoveredJSON{Season: u.season, Episodes: u.episodes})
	}
	return out
}

func (sy *syncer) registerAnime(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/anime", a.authenticated(sy.anime))
}

func (sy *syncer) anime(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	shows, _, err := sy.userShows(r.Context(), s.UserID)
	if err != nil {
		sy.plex.writeMediaError(w, err)
		return
	}
	writeJSON(w, toShowsJSON(shows))
}

func (sy *syncer) userShows(ctx context.Context, userID int64) ([]show, mediaLookup, error) {
	rows, err := sy.queries.ListAnimeLibrariesForUser(ctx, userID)
	if err != nil {
		return nil, mediaLookup{}, err
	}
	out := []show{}
	if len(rows) > 0 {
		token, err := sy.plex.accountToken(ctx, userID)
		if err != nil {
			return nil, mediaLookup{}, err
		}
		selections := groupSelections(rows)
		perSource := make([][]media.Show, len(selections))
		g, gctx := errgroup.WithContext(ctx)
		for i, sel := range selections {
			g.Go(func() (err error) {
				perSource[i], err = sy.listShows(gctx, sel, token)
				return err
			})
		}
		if err := g.Wait(); err != nil {
			return nil, mediaLookup{}, err
		}
		for i, sel := range selections {
			for _, ms := range perSource[i] {
				out = append(out, newShow(sel.sourceID, ms))
			}
		}
	}
	lookup, err := sy.attachMappings(ctx, out)
	if err != nil {
		return nil, mediaLookup{}, err
	}
	slices.SortStableFunc(out, func(a, b show) int { return strings.Compare(strings.ToLower(a.title), strings.ToLower(b.title)) })
	return out, lookup, nil
}

type selection struct {
	sourceID int64
	url      string
	kind     string
	keys     []string
}

func groupSelections(rows []dbgen.ListAnimeLibrariesForUserRow) []selection {
	var out []selection
	for _, row := range rows {
		if n := len(out); n == 0 || out[n-1].sourceID != row.MediaSourceID {
			out = append(out, selection{sourceID: row.MediaSourceID, url: row.Url, kind: row.Kind})
		}
		last := &out[len(out)-1]
		last.keys = append(last.keys, row.LibraryKey)
	}
	return out
}

// Selected libraries that no longer exist on the server are skipped.
func (sy *syncer) listShows(ctx context.Context, sel selection, token string) ([]media.Show, error) {
	conn := media.Connection{URL: sel.url, Token: token}
	existing, err := sy.plex.librariesOf(ctx, sel.kind, conn)
	if err != nil {
		return nil, err
	}
	keys := slices.DeleteFunc(slices.Clone(sel.keys), func(key string) bool {
		return !slices.ContainsFunc(existing, func(l media.Library) bool { return l.Key == key })
	})
	perLibrary := make([][]media.Show, len(keys))
	g, gctx := errgroup.WithContext(ctx)
	for i, key := range keys {
		g.Go(func() (err error) {
			perLibrary[i], err = sy.shows.get(gctx, showsKey(sel.sourceID, key), func() ([]media.Show, error) {
				return sy.plex.sources[mediaKind(sel.kind)].Shows(gctx, conn, key)
			})
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(perLibrary...), nil
}

func (sy *syncer) attachMappings(ctx context.Context, shows []show) (mediaLookup, error) {
	if err := sy.resolveTVDBIDs(ctx, shows); err != nil {
		return mediaLookup{}, err
	}
	var ids []int64
	for _, s := range shows {
		if s.tvdbID > 0 {
			ids = append(ids, s.tvdbID)
		}
	}
	if len(ids) == 0 {
		for i := range shows {
			shows[i].reason = shows[i].unmappedReason()
		}
		return emptyLookup(), nil
	}
	rows, err := sy.queries.ListMappingsForShows(ctx, ids)
	if err != nil {
		return mediaLookup{}, err
	}
	lookup := sy.aniListMetadata.mediaFor(ctx, entryIDs(rows))
	entries := lookup.media
	rowsByShow := map[int64][]dbgen.ListMappingsForShowsRow{}
	for _, row := range rows {
		rowsByShow[row.TvdbID] = append(rowsByShow[row.TvdbID], row)
	}
	for i := range shows {
		s := &shows[i]
		for _, row := range rowsByShow[s.tvdbID] {
			if !s.hasSeason(int(row.TvdbSeason)) {
				continue
			}
			s.mappings = append(s.mappings, mapping{
				season: int(row.TvdbSeason), firstEpisode: int(row.FirstEpisode), lastEpisode: optionalInt(row.LastEpisode),
				anilistID: row.AnilistID, entryFirstEpisode: int(row.EntryFirstEpisode), entryLastEpisode: optionalInt(row.EntryLastEpisode),
			})
		}
		if len(s.mappings) > 0 {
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
				s.reason = strings.Join(reasons, "; ")
			}
		}
		if s.status == statusUnmapped {
			s.reason = s.unmappedReason()
		}
	}
	return lookup, nil
}

func optionalInt(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int32)
	return &n
}

func entryIDs(rows []dbgen.ListMappingsForShowsRow) []int {
	var ids []int
	for _, r := range rows {
		ids = append(ids, int(r.AnilistID))
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (sy *syncer) resolveTVDBIDs(ctx context.Context, shows []show) error {
	var tmdbIDs []int64
	for _, s := range shows {
		if s.tvdbID == 0 && s.tmdbID > 0 {
			tmdbIDs = append(tmdbIDs, s.tmdbID)
		}
	}
	if len(tmdbIDs) == 0 {
		return nil
	}
	links, err := sy.queries.ListTVDBIDsForTMDB(ctx, tmdbIDs)
	if err != nil {
		return err
	}
	tvdbOf := map[int64]int64{}
	for _, l := range links {
		tvdbOf[l.TmdbID] = l.TvdbID
	}
	for i := range shows {
		if shows[i].tvdbID == 0 {
			shows[i].tvdbID = tvdbOf[shows[i].tmdbID]
		}
	}
	return nil
}
