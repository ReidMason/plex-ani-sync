package syncing

import (
	"context"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/store"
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

type mediaSourceJSON struct {
	ID   int64  `json:"id"`
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

func (m mediaSource) toJSON() mediaSourceJSON {
	return mediaSourceJSON{ID: m.id, URL: m.url, Kind: m.kind}
}

type ShowView struct {
	MediaSources []mediaSourceJSON `json:"mediaSources"`
	Title        string            `json:"title"`
	Status       mappingStatus     `json:"status"`
	Reason       string            `json:"reason"`
	ExternalIDs  map[string]string `json:"externalIds"`
	Mappings     []mappingJSON     `json:"mappings"`
	Seasons      []seasonJSON      `json:"seasons"`
	Uncovered    []uncoveredJSON   `json:"uncoveredEpisodes"`
}

type ShowList struct {
	Shows       []ShowView        `json:"shows"`
	Unavailable []unavailableJSON `json:"unavailableMediaSources"`
}

func toShowsJSON(shows []show) []ShowView {
	out := make([]ShowView, len(shows))
	for i, s := range shows {
		out[i] = s.toJSON()
	}
	return out
}

func (s show) toJSON() ShowView {
	out := ShowView{
		MediaSources: []mediaSourceJSON{}, Title: s.title, Status: s.status, Reason: s.reason,
		ExternalIDs: map[string]string{}, Mappings: []mappingJSON{}, Seasons: []seasonJSON{}, Uncovered: []uncoveredJSON{},
	}
	for _, source := range s.sources {
		out.MediaSources = append(out.MediaSources, source.toJSON())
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

// Anime lists the readable shows in the user's anime Libraries with their mapping status, and the Media Sources that were Unavailable.
func (sy *syncer) Anime(ctx context.Context, userID int64) (ShowList, error) {
	read, err := sy.userShows(ctx, userID)
	if err != nil {
		return ShowList{}, err
	}
	return ShowList{Shows: toShowsJSON(read.shows), Unavailable: toUnavailableJSON(read.outages)}, nil
}

type userShows struct {
	shows   []show
	lookup  mediaLookup
	outages []outage
}

// userShows leaves out Unavailable Media Sources, and fails with the first one's error when none can be read.
func (sy *syncer) userShows(ctx context.Context, userID int64) (userShows, error) {
	rows, err := sy.db.ListAnimeLibrariesForUser(ctx, userID)
	if err != nil {
		return userShows{}, err
	}
	shows, outages, err := sy.readSources(ctx, userID, groupSelections(rows))
	if err != nil {
		return userShows{}, err
	}
	if err := sy.resolveTVDBIDs(ctx, shows); err != nil {
		return userShows{}, err
	}
	shows = combineCopies(shows)
	lookup, err := sy.attachMappings(ctx, shows)
	if err != nil {
		return userShows{}, err
	}
	slices.SortStableFunc(shows, func(a, b show) int { return strings.Compare(strings.ToLower(a.title), strings.ToLower(b.title)) })
	return userShows{shows: shows, lookup: lookup, outages: outages}, nil
}

func (sy *syncer) readSources(ctx context.Context, userID int64, selections []selection) ([]show, []outage, error) {
	perSource := make([][]media.Show, len(selections))
	outageErrs := make([]error, len(selections))
	g, gctx := errgroup.WithContext(ctx)
	for i, sel := range selections {
		g.Go(func() (err error) {
			perSource[i], outageErrs[i], err = sy.readSource(gctx, userID, sel)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	shows := []show{}
	var outages []outage
	for i, sel := range selections {
		if outageErrs[i] != nil {
			sy.logger.Warn("media source unavailable", "user_id", userID, "media_source_id", sel.source.id, "error", outageErrs[i])
			outages = append(outages, outage{source: sel.source, err: outageErrs[i]})
			continue
		}
		for _, ms := range perSource[i] {
			shows = append(shows, newShow(sel.source, ms))
		}
	}
	if err := sy.findExpiredSignIns(ctx, userID, outages); err != nil {
		return nil, nil, err
	}
	if len(outages) > 0 && len(outages) == len(selections) {
		return nil, nil, outages[0].err
	}
	return shows, outages, nil
}

// readSource returns outageErr when the Media Source is Unavailable, and err when the run itself can't go on.
func (sy *syncer) readSource(ctx context.Context, userID int64, sel selection) (shows []media.Show, outageErr, err error) {
	token, err := sy.plex.AccountToken(ctx, userID)
	if lacksUsableSignIn(err) {
		return nil, err, nil
	}
	if err != nil {
		return nil, nil, err
	}
	shows, outageErr = sy.listShows(ctx, sel, token)
	// Adapters report a cancelled request as unreachable.
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	return shows, outageErr, nil
}

type selection struct {
	source mediaSource
	keys   []string
}

func groupSelections(rows []store.AnimeLibrary) []selection {
	var out []selection
	for _, row := range rows {
		if n := len(out); n == 0 || out[n-1].source.id != row.MediaSourceID {
			out = append(out, selection{source: mediaSource{id: row.MediaSourceID, url: row.URL, kind: row.Kind}})
		}
		last := &out[len(out)-1]
		last.keys = append(last.keys, row.LibraryKey)
	}
	return out
}

// Selected libraries that no longer exist on the server are skipped.
func (sy *syncer) listShows(ctx context.Context, sel selection, token string) ([]media.Show, error) {
	conn := media.Connection{URL: sel.source.url, Token: token}
	existing, err := sy.plex.LibrariesOf(ctx, sel.source.kind, conn)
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
			perLibrary[i], err = sy.shows.get(gctx, showsKey(sel.source.id, key), func() ([]media.Show, error) {
				return sy.plex.Shows(gctx, sel.source.kind, conn, key)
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
	rows, err := sy.db.ListMappingsForShows(ctx, ids)
	if err != nil {
		return mediaLookup{}, err
	}
	lookup := sy.aniListMetadata.mediaFor(ctx, entryIDs(rows))
	entries := lookup.media
	rowsByShow := map[int64][]store.Mapping{}
	for _, row := range rows {
		rowsByShow[row.TVDBID] = append(rowsByShow[row.TVDBID], row)
	}
	for i := range shows {
		s := &shows[i]
		for _, row := range rowsByShow[s.tvdbID] {
			if !s.hasSeason(row.TVDBSeason) {
				continue
			}
			s.mappings = append(s.mappings, mapping{
				season: row.TVDBSeason, firstEpisode: row.FirstEpisode, lastEpisode: row.LastEpisode,
				anilistID: row.AniListID, entryFirstEpisode: row.EntryFirstEpisode, entryLastEpisode: row.EntryLastEpisode,
			})
		}
		s.assess(entries)
	}
	return lookup, nil
}

func entryIDs(rows []store.Mapping) []int {
	var ids []int
	for _, r := range rows {
		ids = append(ids, int(r.AniListID))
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
	links, err := sy.db.ListTVDBIDsForTMDB(ctx, tmdbIDs)
	if err != nil {
		return err
	}
	tvdbOf := map[int64]int64{}
	for _, l := range links {
		tvdbOf[l.TMDBID] = l.TVDBID
	}
	for i := range shows {
		if shows[i].tvdbID == 0 {
			shows[i].tvdbID = tvdbOf[shows[i].tmdbID]
		}
	}
	return nil
}
