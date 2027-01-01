package syncing

import (
	"context"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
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

func toMediaSourceJSON(m store.MediaSource) mediaSourceJSON {
	return mediaSourceJSON{ID: m.ID, URL: m.URL, Kind: m.Kind}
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
		out.MediaSources = append(out.MediaSources, toMediaSourceJSON(source))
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
	return ShowList{Shows: toShowsJSON(read.shows), Unavailable: toUnavailableJSON(read.unavailable)}, nil
}

type mediaRead struct {
	shows       []show
	lookup      mediaLookup
	unavailable []unavailableSource
}

func (sy *syncer) userShows(ctx context.Context, userID int64) (mediaRead, error) {
	rows, err := sy.db.ListAnimeLibrariesForUser(ctx, userID)
	if err != nil {
		return mediaRead{}, err
	}
	reads, unavailable, err := sy.readSources(ctx, userID, groupSelections(rows), sy.readCached)
	if err != nil {
		return mediaRead{}, err
	}
	if len(reads) == 0 && len(unavailable) > 0 {
		return mediaRead{}, unavailable[0].cause
	}
	shows := []show{}
	var identities []string
	for _, read := range reads {
		for _, s := range countedShows(read) {
			identities = append(identities, read.identity)
			shows = append(shows, newShow(read.source, s))
		}
	}
	if err := sy.resolveTVDBIDs(ctx, shows); err != nil {
		return mediaRead{}, err
	}
	falsePlays, err := sy.falsePlays(ctx, userID)
	if err != nil {
		return mediaRead{}, err
	}
	for i, s := range shows {
		falsePlays.Correct(identities[i], s.tvdbID, s.seasons)
	}
	shows = combineCopies(shows)
	lookup, err := sy.attachMappings(ctx, shows)
	if err != nil {
		return mediaRead{}, err
	}
	slices.SortStableFunc(shows, func(a, b show) int { return strings.Compare(strings.ToLower(a.title), strings.ToLower(b.title)) })
	return mediaRead{shows: shows, lookup: lookup, unavailable: unavailable}, nil
}

func (sy *syncer) readSources(ctx context.Context, userID int64, selections []selection, read libraryReader) (readable []sourceRead, unavailable []unavailableSource, err error) {
	reads := make([]sourceRead, len(selections))
	g, gctx := errgroup.WithContext(ctx)
	for i, sel := range selections {
		g.Go(func() (err error) {
			reads[i], err = sy.readSource(gctx, userID, sel, read)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	return sy.splitUnavailable(ctx, userID, reads)
}

func (sy *syncer) splitUnavailable(ctx context.Context, userID int64, reads []sourceRead) (readable []sourceRead, unavailable []unavailableSource, err error) {
	for _, r := range reads {
		if r.unavailableCause != nil {
			sy.log(ctx).Warn("media source unavailable", "user_id", userID, "media_source_id", r.source.ID, "error", r.unavailableCause)
			unavailable = append(unavailable, unavailableSource{source: r.source, cause: r.unavailableCause})
			continue
		}
		readable = append(readable, r)
	}
	if err := sy.findExpiredSignIns(ctx, userID, unavailable); err != nil {
		return nil, nil, err
	}
	return readable, unavailable, nil
}

type sourceRead struct {
	selection
	// opened is what it was read with.
	opened mediasource.OpenSource
	// readAt is when reading it began.
	readAt           time.Time
	shows            []media.Show
	unavailableCause error
}

func (sy *syncer) readSource(ctx context.Context, userID int64, sel selection, read libraryReader) (sourceRead, error) {
	opened, unavailableCause, err := sy.openSource(ctx, userID, sel.source)
	if err != nil || unavailableCause != nil {
		return sourceRead{selection: sel, unavailableCause: unavailableCause}, err
	}
	started, readAt := time.Now(), sy.now()
	shows, err := listShows(ctx, sel, opened, read)
	// Adapters report a cancelled request as unreachable.
	if ctx.Err() != nil {
		return sourceRead{}, ctx.Err()
	}
	sy.log(ctx).Info("media source read", "user_id", userID, "media_source_id", sel.source.ID, "shows", len(shows), "episodes", countEpisodes(shows), "duration", time.Since(started).Round(time.Millisecond))
	if err == nil && sel.identity == "" {
		sel.identity = sy.identityIfKnown(ctx, userID, sel.source.ID, opened)
	}
	return sourceRead{selection: sel, opened: opened, readAt: readAt, shows: shows, unavailableCause: err}, nil
}

func countEpisodes(shows []media.Show) int {
	total := 0
	for _, s := range shows {
		for _, season := range s.Seasons {
			total += len(season.Episodes)
		}
	}
	return total
}

func (sy *syncer) identityIfKnown(ctx context.Context, userID, sourceID int64, opened mediasource.OpenSource) string {
	identity, err := opened.Identity(ctx)
	if err != nil {
		sy.log(ctx).Warn("media source could not be identified", "user_id", userID, "media_source_id", sourceID, "error", err)
		return ""
	}
	return identity
}

func (sy *syncer) openSource(ctx context.Context, userID int64, source store.MediaSource) (opened mediasource.OpenSource, unavailableCause, err error) {
	opened, err = sy.mediaSources.Open(ctx, userID, source)
	unavailableCause, err = splitOpenError(err)
	return opened, unavailableCause, err
}

func splitOpenError(openErr error) (unavailableCause, err error) {
	if lacksUsableSignIn(openErr) || isUnknownKind(openErr) {
		return openErr, nil
	}
	return nil, openErr
}

type selection struct {
	source store.MediaSource
	keys   []string
	// identity is empty when it couldn't be read, which only a Mirror treats as Unavailable.
	identity string
	// sameAs has the other Media Sources with this identity in a Mirror pool.
	sameAs []store.MediaSource
	// direction is what any of the Media Sources combined in a Mirror pool allows.
	direction store.MirrorDirection
}

func groupSelections(rows []store.AnimeLibrary) []selection {
	var out []selection
	for _, row := range rows {
		if n := len(out); n == 0 || out[n-1].source.ID != row.MediaSourceID {
			out = append(out, selection{source: store.MediaSource{ID: row.MediaSourceID, URL: row.URL, Kind: row.Kind}})
		}
		last := &out[len(out)-1]
		last.keys = append(last.keys, row.LibraryKey)
	}
	return out
}

type libraryReader func(ctx context.Context, sourceID int64, opened mediasource.OpenSource, key string) ([]media.Show, error)

func (sy *syncer) readCached(ctx context.Context, sourceID int64, opened mediasource.OpenSource, key string) ([]media.Show, error) {
	return sy.shows.get(ctx, sy.showsKey(sourceID, opened.SignInID(), key), func() ([]media.Show, error) {
		return opened.Shows(ctx, key)
	})
}

func readWithFiles(ctx context.Context, _ int64, opened mediasource.OpenSource, key string) ([]media.Show, error) {
	shows, err := opened.ShowsWithFiles(ctx, key)
	for i := range shows {
		shows[i].LibraryKey = key
	}
	return shows, err
}

// Selected libraries that no longer exist on the server are skipped.
func listShows(ctx context.Context, sel selection, opened mediasource.OpenSource, read libraryReader) ([]media.Show, error) {
	existing, err := opened.Libraries(ctx)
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
			perLibrary[i], err = read(gctx, sel.source.ID, opened, key)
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
