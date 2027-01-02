package httpadapter

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"golang.org/x/sync/errgroup"
)

// PlexServer talks to one Plex Media Server at a time, given per call.
type PlexServer struct {
	http    *http.Client
	library *http.Client
	// sendOnce is for requests that must not be repeated.
	sendOnce *http.Client
	turns    readTurns
}

func NewPlexServer() *PlexServer {
	return &PlexServer{http: newMediaServerClient(), library: newLibraryClient(), sendOnce: newSendOnceClient()}
}

func (c *PlexServer) CheckAccess(ctx context.Context, clientID, serverURL, token string) error {
	serverURL, err := media.NormalizeServerURL(serverURL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serverURL+"/library/sections", nil)
	if err != nil {
		return media.ErrInvalidURL
	}
	setPlexHeaders(req, clientID, token)
	resp, err := c.http.Do(req)
	if err != nil {
		return plex.ErrUnreachable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return plex.ErrNoAccess
	case resp.StatusCode != http.StatusOK:
		return plex.ErrNotPlexServer
	}
	var body struct {
		MediaContainer *json.RawMessage `json:"MediaContainer"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil || body.MediaContainer == nil {
		return plex.ErrNotPlexServer
	}
	return nil
}

// Source adapts the client to media.Source for one install-wide client identifier.
type Source struct {
	client   *PlexServer
	clientID string
}

func (c *PlexServer) Source(clientID string) *Source {
	return &Source{client: c, clientID: clientID}
}

func (s *Source) ServerID(ctx context.Context, conn media.Connection) (string, error) {
	type identity struct {
		MachineIdentifier string `json:"machineIdentifier"`
	}
	const path = "/identity"
	found, err := getContainer[identity](ctx, s, conn, path, nil)
	if err == nil && found.MachineIdentifier == "" {
		err = fmt.Errorf("%w: GET %s returned no machineIdentifier", plex.ErrNotPlexServer, path)
	}
	return found.MachineIdentifier, err
}

func (s *Source) Libraries(ctx context.Context, conn media.Connection) ([]media.Library, error) {
	type directories struct {
		Size      int `json:"size"`
		Directory []struct {
			Key   string `json:"key"`
			Type  string `json:"type"`
			Title string `json:"title"`
		} `json:"Directory"`
	}
	const path = "/library/sections"
	sections, err := getContainer[directories](ctx, s, conn, path, nil)
	if err != nil {
		return nil, err
	}
	if len(sections.Directory) < sections.Size {
		return nil, missingItems(path, len(sections.Directory), sections.Size)
	}
	var out []media.Library
	for _, d := range sections.Directory {
		if d.Type == "show" {
			out = append(out, media.Library{Key: d.Key, Title: d.Title})
		}
	}
	return out, nil
}

const (
	leavesPageSize     = 200
	maxConcurrentPages = 8
	plexReadAttempts   = 3
)

type leaf struct {
	RatingKey            string `json:"ratingKey"`
	GrandparentRatingKey string `json:"grandparentRatingKey"`
	GrandparentTitle     string `json:"grandparentTitle"`
	ParentIndex          int    `json:"parentIndex"`
	Index                *int   `json:"index"`
	Title                string `json:"title"`
	ViewCount            int    `json:"viewCount"`
	LastViewedAt         int64  `json:"lastViewedAt"`
	ViewOffsetMs         int64  `json:"viewOffset"`
	AddedAt              int64  `json:"addedAt"`
	plexGUIDs
	Media []struct {
		Part []struct {
			File string `json:"file"`
		} `json:"Part"`
	} `json:"Media"`
	details *media.CopyDetails
}

type plexGUIDs struct {
	// Claims the lowercase "guid" string so encoding/json doesn't match it to Guid case-insensitively.
	PlexGUID string `json:"guid"`
	Guid     []struct {
		ID string `json:"id"`
	} `json:"Guid"`
}

func (l leaf) files() []string {
	var out []string
	for _, version := range l.Media {
		for _, part := range version.Part {
			if part.File != "" {
				out = append(out, part.File)
			}
		}
	}
	return out
}

func (l leaf) lastPlayedAt() *time.Time { return plexTime(l.LastViewedAt) }

func plexTime(unix int64) *time.Time {
	if unix <= 0 {
		return nil
	}
	t := time.Unix(unix, 0).UTC()
	return &t
}

func (l leaf) copyDetails() *media.CopyDetails {
	return &media.CopyDetails{Files: l.files(), LastPlayedAt: l.lastPlayedAt(), PlayCount: l.ViewCount, ResumePosition: time.Duration(l.ViewOffsetMs) * time.Millisecond}
}

func (l leaf) episode() media.Episode {
	held := media.Copy{ItemID: l.RatingKey, Files: l.files(), ExternalIDs: l.externalIDs(), AddedAt: plexTime(l.AddedAt), Watched: l.ViewCount > 0, Details: l.details}
	if held.Watched {
		held.LastWatchedAt = l.lastPlayedAt()
	}
	e := media.Episode{Copies: []media.Copy{held}, Unnumbered: l.Index == nil, Title: l.Title, Watched: held.Watched, LastWatchedAt: held.LastWatchedAt}
	if l.Index != nil {
		e.Number = *l.Index
	}
	return e
}

func (s *Source) Shows(ctx context.Context, conn media.Connection, libraryKey string) ([]media.Show, error) {
	return s.showsOf(ctx, conn, libraryKey, pageThrough[leaf])
}

// ShowsWithFiles is Shows, as Plex always returns the files and added dates.
func (s *Source) ShowsWithFiles(ctx context.Context, conn media.Connection, libraryKey string) ([]media.Show, error) {
	return s.Shows(ctx, conn, libraryKey)
}

func (s *Source) DetailedShows(ctx context.Context, conn media.Connection, libraryKey string) ([]media.Show, error) {
	return s.showsOf(ctx, conn, libraryKey, unchangedLeaves)
}

func (s *Source) ListShows(ctx context.Context, conn media.Connection, libraryKey string) ([]media.Show, error) {
	metas, err := unchangedItems[showMeta](ctx, s, conn, showsPath(libraryKey))
	if err != nil {
		return nil, err
	}
	out := make([]media.Show, len(metas))
	for i, m := range metas {
		out[i] = media.Show{ID: m.RatingKey, Title: m.Title, ExternalIDs: m.externalIDs()}
	}
	return out, nil
}

func (s *Source) ShowWithFiles(ctx context.Context, conn media.Connection, listed media.Show) ([]media.Show, error) {
	leaves, err := unchangedItems[leaf](ctx, s, conn, "/library/metadata/"+url.PathEscape(listed.ID)+"/allLeaves?includeGuids=1")
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(leaves, func(l leaf) bool { return l.GrandparentRatingKey != listed.ID }) {
		return nil, fmt.Errorf("%w: asked for the episodes of one show and got others", plex.ErrNotPlexServer)
	}
	shows := groupLeaves(leaves, map[string]media.ExternalIDs{listed.ID: listed.ExternalIDs})
	for i := range shows {
		shows[i].ID = listed.ID
	}
	return shows, nil
}

func showsPath(libraryKey string) string {
	return "/library/sections/" + url.PathEscape(libraryKey) + "/all?type=2&includeGuids=1"
}

type leavesReader func(ctx context.Context, s *Source, conn media.Connection, path string) ([]leaf, error)

var errPlexItemsChanged = errors.New("items changed while they were read")

// unchangedLeaves also gives the details of each.
func unchangedLeaves(ctx context.Context, s *Source, conn media.Connection, path string) ([]leaf, error) {
	leaves, err := unchangedItems[leaf](ctx, s, conn, path)
	for i := range leaves {
		leaves[i].details = leaves[i].copyDetails()
	}
	return leaves, err
}

// unchangedItems reads again when a Library changes midway, as items can then move to a page that was already read.
func unchangedItems[T interface{ ratingKey() string }](ctx context.Context, s *Source, conn media.Connection, path string) ([]T, error) {
	for range plexReadAttempts {
		items, err := pagesOf[T](ctx, s, conn, path, true)
		if errors.Is(err, errPlexItemsChanged) {
			continue
		}
		if err != nil {
			return nil, err
		}
		seen := map[string]bool{}
		for _, item := range items {
			seen[item.ratingKey()] = true
		}
		if len(seen) == len(items) {
			return items, nil
		}
	}
	return nil, fmt.Errorf("%w: %w", plex.ErrNotPlexServer, errPlexItemsChanged)
}

func (s *Source) showsOf(ctx context.Context, conn media.Connection, libraryKey string, readLeaves leavesReader) ([]media.Show, error) {
	done, err := s.client.turns.take(ctx, conn.URL)
	if err != nil {
		return nil, err
	}
	defer done()
	path := "/library/sections/" + url.PathEscape(libraryKey)
	var leaves []leaf
	var metas []showMeta
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) {
		leaves, err = readLeaves(gctx, s, conn, path+"/allLeaves?includeGuids=1")
		return err
	})
	g.Go(func() (err error) {
		metas, err = pageThrough[showMeta](gctx, s, conn, showsPath(libraryKey))
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	ids := map[string]media.ExternalIDs{}
	for _, m := range metas {
		ids[m.RatingKey] = m.externalIDs()
	}
	return groupLeaves(leaves, ids), nil
}

func (l leaf) ratingKey() string { return l.RatingKey }

func (m showMeta) ratingKey() string { return m.RatingKey }

type showMeta struct {
	RatingKey string `json:"ratingKey"`
	Title     string `json:"title"`
	plexGUIDs
}

type itemsPage[T any] struct {
	Size      int  `json:"size"`
	TotalSize *int `json:"totalSize"`
	Metadata  []T  `json:"Metadata"`
}

func pageThrough[T any](ctx context.Context, s *Source, conn media.Connection, path string) ([]T, error) {
	return pagesOf[T](ctx, s, conn, path, false)
}

func pagesOf[T any](ctx context.Context, s *Source, conn media.Connection, path string, mustNotChange bool) ([]T, error) {
	first, err := fetchPage[T](ctx, s, conn, path, 0, nil)
	if err != nil {
		return nil, err
	}
	if first.TotalSize == nil {
		return pageUntilShort(ctx, s, conn, path, first.Metadata)
	}
	var starts []int
	for start := max(len(first.Metadata), leavesPageSize); start < *first.TotalSize; start += leavesPageSize {
		starts = append(starts, start)
	}
	pages := make([][]T, len(starts))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(maxConcurrentPages)
	for i, start := range starts {
		g.Go(func() error {
			page, err := fetchPage[T](gctx, s, conn, path, start, first.TotalSize)
			if mustNotChange && page.TotalSize != nil && *page.TotalSize != *first.TotalSize {
				return errPlexItemsChanged
			}
			pages[i] = page.Metadata
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(append([][]T{first.Metadata}, pages...)...), nil
}

func pageUntilShort[T any](ctx context.Context, s *Source, conn media.Connection, path string, first []T) ([]T, error) {
	all, last := first, first
	for len(last) == leavesPageSize {
		page, err := fetchPage[T](ctx, s, conn, path, len(all), nil)
		if err != nil {
			return nil, err
		}
		// A server that ignores paging repeats the same page forever.
		if reflect.DeepEqual(page.Metadata, last) {
			break
		}
		last = page.Metadata
		all = slices.Concat(all, last)
	}
	return all, nil
}

func fetchPage[T any](ctx context.Context, s *Source, conn media.Connection, path string, start int, knownTotal *int) (itemsPage[T], error) {
	header := http.Header{
		"X-Plex-Container-Start": {strconv.Itoa(start)},
		"X-Plex-Container-Size":  {strconv.Itoa(leavesPageSize)},
	}
	page, err := getContainer[itemsPage[T]](ctx, s, conn, path, header)
	if err != nil {
		return itemsPage[T]{}, err
	}
	want := page.Size
	// Each page is held to its own total, as items can come and go between requests.
	if total := cmp.Or(page.TotalSize, knownTotal); total != nil {
		want = min(leavesPageSize, *total-start)
	}
	if len(page.Metadata) < want {
		return itemsPage[T]{}, missingItems(path, len(page.Metadata), want)
	}
	return page, nil
}

func missingItems(path string, got, want int) error {
	return fmt.Errorf("%w: GET %s returned %d of %d items", plex.ErrNotPlexServer, path, got, want)
}

func getContainer[T any](ctx context.Context, s *Source, conn media.Connection, path string, header http.Header) (T, error) {
	var body struct {
		MediaContainer *T `json:"MediaContainer"`
	}
	if err := s.getJSON(ctx, conn, path, header, &body); err != nil {
		return *new(T), err
	}
	if body.MediaContainer == nil {
		return *new(T), fmt.Errorf("%w: GET %s returned no MediaContainer", plex.ErrNotPlexServer, path)
	}
	return *body.MediaContainer, nil
}

func (p plexGUIDs) externalIDs() media.ExternalIDs {
	var out media.ExternalIDs
	for _, g := range p.Guid {
		scheme, id, ok := strings.Cut(g.ID, "://")
		if !ok {
			continue
		}
		switch scheme {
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

func (s *Source) getJSON(ctx context.Context, conn media.Connection, path string, header http.Header, into any) error {
	resp, err := s.get(ctx, s.client.library, conn, path, header)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return fmt.Errorf("%w: GET %s: %w", plex.ErrNotPlexServer, path, err)
	}
	return nil
}

// get returns only a response with status 200, whose body the caller closes.
func (s *Source) get(ctx context.Context, client *http.Client, conn media.Connection, path string, header http.Header) (*http.Response, error) {
	serverURL, err := media.NormalizeServerURL(conn.URL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serverURL+path, nil)
	if err != nil {
		return nil, media.ErrInvalidURL
	}
	setPlexHeaders(req, s.clientID, conn.Token)
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, unreachable(req, err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, media.ErrNoAccess
	case http.StatusNotFound:
		return nil, fmt.Errorf("%w: %w: %w: GET %s", plex.ErrNotPlexServer, media.ErrItemGone, errRefused, path)
	}
	err = fmt.Errorf("%w: GET %s returned %d", plex.ErrNotPlexServer, path, resp.StatusCode)
	if isRefusal(resp.StatusCode) {
		return nil, fmt.Errorf("%w: %w", errRefused, err)
	}
	return nil, err
}

func groupLeaves(leaves []leaf, ids map[string]media.ExternalIDs) []media.Show {
	var shows []media.Show
	showAt := map[string]int{}
	for _, l := range leaves {
		i, ok := showAt[l.GrandparentRatingKey]
		if !ok {
			i = len(shows)
			showAt[l.GrandparentRatingKey] = i
			shows = append(shows, media.Show{Title: l.GrandparentTitle, ExternalIDs: ids[l.GrandparentRatingKey]})
		}
		show := &shows[i]
		j := slices.IndexFunc(show.Seasons, func(s media.Season) bool { return s.Number == l.ParentIndex })
		if j < 0 {
			show.Seasons = append(show.Seasons, media.Season{Number: l.ParentIndex})
			j = len(show.Seasons) - 1
		}
		show.Seasons[j].Episodes = append(show.Seasons[j].Episodes, l.episode())
	}
	for i := range shows {
		slices.SortFunc(shows[i].Seasons, func(a, b media.Season) int { return a.Number - b.Number })
		for j := range shows[i].Seasons {
			slices.SortFunc(shows[i].Seasons[j].Episodes, func(a, b media.Episode) int { return a.Number - b.Number })
		}
	}
	return shows
}
