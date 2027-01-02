package httpadapter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const (
	// Jellyfin takes about as long to find 1000 items as 200, but far longer for 5000.
	jellyfinPageSize     = 1000
	jellyfinReadAttempts = 3
	maxJellyfinItems     = 1_000_000
	// Jellyfin takes the end of a range from the file name, where a year or resolution can look like one.
	maxEpisodesPerFile = 100
	// Keeps the URL of a request by IDs well under the 8 KB that servers and proxies accept.
	jellyfinIDsPerRequest = 100
	jellyfinTick          = 100 * time.Nanosecond
)

type jellyfinItem struct {
	ID                string
	Name              string
	Type              string
	CollectionType    string
	LocationType      string
	SeriesID          string
	SeriesName        string
	Path              string
	DateCreated       *time.Time
	MediaSourceCount  int
	MediaSources      []struct{ Path string }
	ParentIndexNumber *int
	IndexNumber       *int
	IndexNumberEnd    *int
	ProviderIDs       map[string]string
	UserData          *jellyfinUserData
	details           *media.CopyDetails
}

type jellyfinUserData struct {
	Played                *bool
	LastPlayedDate        *time.Time
	PlayCount             int
	PlaybackPositionTicks int64
}

func (d *jellyfinUserData) isPlayed() bool { return d != nil && d.Played != nil && *d.Played }

// isUnplayed is false when the server gave no state.
func (d *jellyfinUserData) isUnplayed() bool { return d != nil && d.Played != nil && !*d.Played }

func (d *jellyfinUserData) playedAt() *time.Time {
	if !d.isPlayed() {
		return nil
	}
	return d.lastPlayedAt()
}

func (d *jellyfinUserData) lastPlayedAt() *time.Time {
	if d.LastPlayedDate == nil || d.LastPlayedDate.IsZero() {
		return nil
	}
	return d.LastPlayedDate
}

func (i jellyfinItem) addedAt() *time.Time {
	if i.DateCreated == nil || i.DateCreated.IsZero() {
		return nil
	}
	return i.DateCreated
}

// files has the listed version's path first and the others sorted.
func (i jellyfinItem) files() []string {
	var others []string
	for _, source := range i.MediaSources {
		if source.Path != "" && source.Path != i.Path {
			others = append(others, source.Path)
		}
	}
	slices.Sort(others)
	others = slices.Compact(others)
	if i.Path == "" {
		return others
	}
	return append([]string{i.Path}, others...)
}

func (i jellyfinItem) copyDetails() *media.CopyDetails {
	out := &media.CopyDetails{Files: i.files()}
	if i.UserData != nil {
		out.LastPlayedAt, out.PlayCount = i.UserData.lastPlayedAt(), i.UserData.PlayCount
		out.ResumePosition = time.Duration(i.UserData.PlaybackPositionTicks) * jellyfinTick
	}
	return out
}

type jellyfinItems struct {
	Items            []jellyfinItem
	TotalRecordCount *int
}

func (c *JellyfinServer) Libraries(ctx context.Context, serverURL string, s jellyfin.SignIn) ([]media.Library, error) {
	views, err := c.items(ctx, serverURL, s, "/UserViews", url.Values{"includeHidden": {"true"}})
	if err != nil {
		return nil, err
	}
	if len(views.Items) < *views.TotalRecordCount {
		return nil, missingJellyfinItems(len(views.Items), *views.TotalRecordCount)
	}
	var out []media.Library
	for _, v := range views.Items {
		if v.CollectionType == "tvshows" {
			out = append(out, media.Library{Key: v.ID, Title: v.Name})
		}
	}
	return out, nil
}

func (c *JellyfinServer) Shows(ctx context.Context, serverURL string, s jellyfin.SignIn, libraryKey string) ([]media.Show, error) {
	return c.shows(ctx, serverURL, s, libraryKey, withoutFiles)
}

func (c *JellyfinServer) ShowsWithFiles(ctx context.Context, serverURL string, s jellyfin.SignIn, libraryKey string) ([]media.Show, error) {
	return c.shows(ctx, serverURL, s, libraryKey, withFiles)
}

func (c *JellyfinServer) DetailedShows(ctx context.Context, serverURL string, s jellyfin.SignIn, libraryKey string) ([]media.Show, error) {
	return c.shows(ctx, serverURL, s, libraryKey, withDetails)
}

func (c *JellyfinServer) ListShows(ctx context.Context, serverURL string, s jellyfin.SignIn, libraryKey string) ([]media.Show, error) {
	listed, err := c.childrenOf(ctx, serverURL, s, libraryKey, "Series", "ProviderIds")
	if err != nil {
		return nil, err
	}
	out := make([]media.Show, len(listed))
	for i, item := range listed {
		out[i] = item.show()
	}
	return out, nil
}

func (c *JellyfinServer) UnlistedShow(ctx context.Context, serverURL string, s jellyfin.SignIn, showID string) (media.Show, error) {
	item, err := c.seriesByID(ctx, serverURL, s, showID)
	if err != nil {
		return media.Show{}, err
	}
	if item.ID == "" {
		return media.Show{}, media.ErrItemGone
	}
	return item.show(), nil
}

// ShowWithFiles needs only the listed copy, as Jellyfin gives the Episodes of every copy in the same Library for any one of them.
func (c *JellyfinServer) ShowWithFiles(ctx context.Context, serverURL string, s jellyfin.SignIn, listed media.Show) ([]media.Show, error) {
	episodes, err := c.childrenOf(ctx, serverURL, s, listed.ID, "Episode", episodeFields(withFiles))
	if err != nil {
		return nil, err
	}
	known := jellyfinItem{ID: listed.ID, Name: listed.Title, ProviderIDs: map[string]string{"Tvdb": listed.ExternalIDs.TVDB, "Tmdb": listed.ExternalIDs.TMDB, "Imdb": listed.ExternalIDs.IMDB}}
	shows, copies, err := c.showsOf(ctx, serverURL, s, episodes, []jellyfinItem{known}, withFiles)
	for i := range shows {
		shows[i].ID = copies[i].ID
	}
	return shows, err
}

func (i jellyfinItem) show() media.Show {
	return media.Show{ID: i.ID, Title: i.Name, ExternalIDs: jellyfinExternalIDs(i.ProviderIDs)}
}

type jellyfinExtent int

const (
	withoutFiles jellyfinExtent = iota
	// withFiles also has the added dates.
	withFiles
	// withDetails also has the files.
	withDetails
)

func episodeFields(extent jellyfinExtent) string {
	switch extent {
	case withFiles:
		return "ProviderIds,Path,DateCreated,MediaSourceCount"
	case withDetails:
		return "ProviderIds,Path,MediaSourceCount"
	}
	return "ProviderIds"
}

func (c *JellyfinServer) shows(ctx context.Context, serverURL string, s jellyfin.SignIn, libraryKey string, extent jellyfinExtent) ([]media.Show, error) {
	done, err := c.turns.take(ctx, serverURL)
	if err != nil {
		return nil, err
	}
	defer done()
	var episodes, listed []jellyfinItem
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		episodes, err = c.childrenOf(gctx, serverURL, s, libraryKey, "Episode", episodeFields(extent))
		return err
	})
	g.Go(func() (err error) {
		listed, err = c.childrenOf(gctx, serverURL, s, libraryKey, "Series", "ProviderIds")
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	out, _, err := c.showsOf(ctx, serverURL, s, episodes, listed, extent)
	return out, err
}

// showsOf also returns what each Show is on the server.
func (c *JellyfinServer) showsOf(ctx context.Context, serverURL string, s jellyfin.SignIn, episodes, listed []jellyfinItem, extent jellyfinExtent) (out []media.Show, found []jellyfinItem, err error) {
	if extent != withoutFiles {
		if err := c.readVersions(ctx, serverURL, s, episodes); err != nil {
			return nil, nil, err
		}
	}
	if extent == withDetails {
		for i := range episodes {
			episodes[i].details = episodes[i].copyDetails()
		}
	}
	shows, err := groupJellyfinEpisodes(episodes)
	if err != nil {
		return nil, nil, err
	}
	series, err := c.seriesOf(ctx, serverURL, s, shows, listed, extent == withDetails)
	if err != nil {
		return nil, nil, err
	}
	for i, show := range shows {
		if series[i].ID != "" || extent == withDetails {
			out = append(out, media.Show{Title: cmp.Or(series[i].Name, show.title), ExternalIDs: jellyfinExternalIDs(series[i].ProviderIDs), Seasons: show.sortedSeasons()})
			found = append(found, series[i])
		}
	}
	return out, found, nil
}

// A bulk read with MediaSources is several times slower, so only items with several versions are asked for them.
func (c *JellyfinServer) readVersions(ctx context.Context, serverURL string, s jellyfin.SignIn, items []jellyfinItem) error {
	var ids []string
	at := map[string][]int{}
	for i, item := range items {
		if item.MediaSourceCount > 1 {
			if at[item.ID] == nil {
				ids = append(ids, item.ID)
			}
			at[item.ID] = append(at[item.ID], i)
		}
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(maxConcurrentPages)
	for batch := range slices.Chunk(ids, jellyfinIDsPerRequest) {
		g.Go(func() error {
			found, err := c.items(gctx, serverURL, s, "/Items", url.Values{"ids": {strings.Join(batch, ",")}, "fields": {"Path,MediaSources"}})
			if err != nil {
				return err
			}
			returned := make([]string, len(found.Items))
			for i, item := range found.Items {
				returned[i] = item.ID
			}
			asked := slices.Sorted(slices.Values(batch))
			slices.Sort(returned)
			returned = slices.Compact(returned)
			if !slices.Equal(asked, returned) {
				return fmt.Errorf("%w: asked for %d items by ID and got %d, or others", jellyfin.ErrNotJellyfin, len(asked), len(returned))
			}
			for _, item := range found.Items {
				if len(item.MediaSources) == 0 {
					return fmt.Errorf("%w: an item with several versions was returned without them", jellyfin.ErrNotJellyfin)
				}
				for _, i := range at[item.ID] {
					items[i].MediaSources = item.MediaSources
				}
			}
			return nil
		})
	}
	return g.Wait()
}

// Jellyfin lists only one of a show's copies in a Library, so the others are looked up by ID. One that isn't found is left empty if allowed to be.
func (c *JellyfinServer) seriesOf(ctx context.Context, serverURL string, s jellyfin.SignIn, shows []jellyfinShow, listed []jellyfinItem, mayBeUnknown bool) ([]jellyfinItem, error) {
	byID := make(map[string]jellyfinItem, len(listed))
	for _, item := range listed {
		byID[item.ID] = item
	}
	out := make([]jellyfinItem, len(shows))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(maxConcurrentPages)
	for i, show := range shows {
		if show.seriesID == "" {
			continue
		}
		if item, ok := byID[show.seriesID]; ok {
			out[i] = item
			continue
		}
		g.Go(func() error {
			found, err := c.seriesByID(gctx, serverURL, s, show.seriesID)
			if err != nil {
				return err
			}
			if found.ID == "" {
				// Nothing is known about these, so they aren't worth losing the rest of the Library for.
				if len(show.seasons) == 0 || mayBeUnknown {
					return nil
				}
				return fmt.Errorf("%w: an episode belongs to a series that can't be found", jellyfin.ErrNotJellyfin)
			}
			out[i] = found
			return nil
		})
	}
	return out, g.Wait()
}

// seriesByID returns an empty item when there is none. Asking for several at once would leave out copies.
func (c *JellyfinServer) seriesByID(ctx context.Context, serverURL string, s jellyfin.SignIn, id string) (jellyfinItem, error) {
	found, err := c.items(ctx, serverURL, s, "/Items", url.Values{"ids": {id}, "fields": {"ProviderIds"}})
	if err != nil || len(found.Items) != 1 || found.Items[0].ID != id {
		return jellyfinItem{}, err
	}
	return found.Items[0], nil
}

var errJellyfinItemsChanged = errors.New("items changed while they were read")

// When a Library changes midway, items can move to a page that was already read.
func (c *JellyfinServer) childrenOf(ctx context.Context, serverURL string, s jellyfin.SignIn, parentID, itemType, fields string) ([]jellyfinItem, error) {
	query := url.Values{
		"parentId": {parentID}, "includeItemTypes": {itemType}, "recursive": {"true"}, "isMissing": {"false"},
		"fields": {fields}, "enableUserData": {"true"}, "sortBy": {"SortName,DateCreated"},
	}
	for range jellyfinReadAttempts {
		items, err := c.allPages(ctx, serverURL, s, query)
		if errors.Is(err, errJellyfinItemsChanged) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(items, func(i jellyfinItem) bool { return i.Type != itemType }) {
			return nil, fmt.Errorf("%w: asked for %s items and got others", jellyfin.ErrNotJellyfin, itemType)
		}
		return items, nil
	}
	return nil, fmt.Errorf("%w: %w", jellyfin.ErrNotJellyfin, errJellyfinItemsChanged)
}

func (c *JellyfinServer) allPages(ctx context.Context, serverURL string, s jellyfin.SignIn, query url.Values) ([]jellyfinItem, error) {
	first, err := c.page(ctx, serverURL, s, query, 0)
	if err != nil {
		return nil, err
	}
	total := *first.TotalRecordCount
	if total < 0 || total > maxJellyfinItems {
		return nil, fmt.Errorf("%w: implausible total of %d items", jellyfin.ErrNotJellyfin, total)
	}
	var starts []int
	for start := max(len(first.Items), jellyfinPageSize); start < total; start += jellyfinPageSize {
		starts = append(starts, start)
	}
	pages := make([][]jellyfinItem, len(starts))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(maxConcurrentPages)
	for i, start := range starts {
		g.Go(func() error {
			page, err := c.page(gctx, serverURL, s, query, start)
			if err != nil {
				return err
			}
			if *page.TotalRecordCount != total {
				return errJellyfinItemsChanged
			}
			pages[i] = page.Items
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var all []jellyfinItem
	for _, item := range slices.Concat(append([][]jellyfinItem{first.Items}, pages...)...) {
		if !seen[item.ID] {
			seen[item.ID] = true
			all = append(all, item)
		}
	}
	if len(all) < total {
		return nil, errJellyfinItemsChanged
	}
	return all, nil
}

func (c *JellyfinServer) page(ctx context.Context, serverURL string, s jellyfin.SignIn, query url.Values, start int) (jellyfinItems, error) {
	paged := maps.Clone(query)
	paged.Set("startIndex", strconv.Itoa(start))
	paged.Set("limit", strconv.Itoa(jellyfinPageSize))
	page, err := c.items(ctx, serverURL, s, "/Items", paged)
	if err != nil {
		return jellyfinItems{}, err
	}
	if want := min(jellyfinPageSize, *page.TotalRecordCount-start); len(page.Items) < want {
		return jellyfinItems{}, missingJellyfinItems(len(page.Items), want)
	}
	return page, nil
}

func (c *JellyfinServer) items(ctx context.Context, serverURL string, s jellyfin.SignIn, path string, query url.Values) (jellyfinItems, error) {
	query.Set("userId", s.UserID)
	resp, err := sendJellyfin(ctx, c.library, http.MethodGet, serverURL, path+"?"+query.Encode(), c.authorization(s.DeviceID, s.Token), nil)
	if err != nil {
		return jellyfinItems{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return jellyfinItems{}, jellyfin.ErrSignInRejected
	case http.StatusForbidden:
		return jellyfinItems{}, media.ErrNoAccess
	}
	var body jellyfinItems
	if err := decodeJellyfin(resp, &body); err != nil {
		return jellyfinItems{}, fmt.Errorf("GET %s: %w", path, err)
	}
	if body.Items == nil || body.TotalRecordCount == nil {
		return jellyfinItems{}, fmt.Errorf("%w: GET %s returned no items or total", jellyfin.ErrNotJellyfin, path)
	}
	if slices.ContainsFunc(body.Items, func(i jellyfinItem) bool { return i.ID == "" }) {
		return jellyfinItems{}, fmt.Errorf("%w: GET %s returned an item without an ID", jellyfin.ErrNotJellyfin, path)
	}
	return body, nil
}

func missingJellyfinItems(got, want int) error {
	return fmt.Errorf("%w: returned %d of %d items", jellyfin.ErrNotJellyfin, got, want)
}

type jellyfinShow struct {
	seriesID string
	title    string
	// seasons only has numbered Episodes.
	seasons    map[int]map[int]media.Episode
	unnumbered map[int][]media.Episode
}

func groupJellyfinEpisodes(items []jellyfinItem) ([]jellyfinShow, error) {
	var shows []jellyfinShow
	index := map[string]int{}
	for _, item := range items {
		if item.UserData == nil || item.UserData.Played == nil {
			return nil, fmt.Errorf("%w: an episode has no watched state", jellyfin.ErrNotJellyfin)
		}
		if item.LocationType == "Virtual" || item.SeriesID == "" && item.details == nil {
			continue
		}
		at, seen := index[item.SeriesID]
		if !seen {
			at = len(shows)
			index[item.SeriesID] = at
			shows = append(shows, jellyfinShow{seriesID: item.SeriesID, title: item.SeriesName, seasons: map[int]map[int]media.Episode{}, unnumbered: map[int][]media.Episode{}})
		}
		shows[at].add(item)
	}
	return shows, nil
}

func (i jellyfinItem) hasSeason() bool {
	return i.ParentIndexNumber != nil && *i.ParentIndexNumber >= 0
}

func (i jellyfinItem) isNumbered() bool {
	return i.hasSeason() && i.IndexNumber != nil && *i.IndexNumber >= 0
}

func (s jellyfinShow) add(item jellyfinItem) {
	if !item.isNumbered() {
		season := 0
		if item.hasSeason() {
			season = *item.ParentIndexNumber
		}
		e := withJellyfinFile(media.Episode{}, item, 0, true)
		e.Unnumbered = true
		s.unnumbered[season] = append(s.unnumbered[season], e)
		return
	}
	season := s.seasons[*item.ParentIndexNumber]
	if season == nil {
		season = map[int]media.Episode{}
		s.seasons[*item.ParentIndexNumber] = season
	}
	first := *item.IndexNumber
	last := first
	if end := item.IndexNumberEnd; end != nil && *end > first && *end-first < maxEpisodesPerFile {
		last = *end
	}
	for n := first; n <= last; n++ {
		// Jellyfin gives a file holding several Episodes the IDs of the first.
		season[n] = withJellyfinFile(season[n], item, n, n == first)
	}
}

func withJellyfinFile(e media.Episode, item jellyfinItem, number int, hasIDs bool) media.Episode {
	held := media.Copy{ItemID: item.ID, Files: item.files(), AddedAt: item.addedAt(), Watched: item.UserData.isPlayed(), LastWatchedAt: item.UserData.playedAt(), Details: item.details}
	if hasIDs {
		held.ExternalIDs = jellyfinExternalIDs(item.ProviderIDs)
	}
	e.Copies = append(e.Copies, held)
	e.Number = number
	e.Title = cmp.Or(e.Title, item.Name)
	e.Watched = e.Watched || held.Watched
	e.LastWatchedAt = media.Later(e.LastWatchedAt, held.LastWatchedAt)
	return e
}

func (s jellyfinShow) sortedSeasons() []media.Season {
	var out []media.Season
	numbers := slices.AppendSeq(slices.Collect(maps.Keys(s.seasons)), maps.Keys(s.unnumbered))
	slices.Sort(numbers)
	for _, number := range slices.Compact(numbers) {
		season := media.Season{Number: number, Episodes: s.unnumbered[number]}
		for _, n := range slices.Sorted(maps.Keys(s.seasons[number])) {
			season.Episodes = append(season.Episodes, s.seasons[number][n])
		}
		out = append(out, season)
	}
	return out
}

func jellyfinExternalIDs(ids map[string]string) media.ExternalIDs {
	var out media.ExternalIDs
	for name, id := range ids {
		switch strings.ToLower(name) {
		case "tvdb":
			out.TVDB = id
		case "tmdb":
			out.TMDB = id
		case "imdb":
			out.IMDB = id
		}
	}
	return out
}
