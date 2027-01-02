package httpadapter_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

func detailsByItem(shows []media.Show) map[string]media.CopyDetails {
	out := map[string]media.CopyDetails{}
	for _, show := range shows {
		for _, season := range show.Seasons {
			for _, e := range season.Episodes {
				for _, c := range e.Copies {
					out[c.ItemID] = *c.Details
				}
			}
		}
	}
	return out
}

func TestJellyfinPlayDetailsMatchTheRecordings(t *testing.T) {
	t.Parallel()
	sent := time.Date(2020, 5, 6, 7, 8, 9, 123456700, time.UTC)
	at := func(sec, nsec int) *time.Time {
		t := time.Date(2026, 1, 2, 3, 4, sec, nsec, time.UTC)
		return &t
	}
	const resume = 400 * time.Second
	for name, want := range map[string]map[string]media.CopyDetails{
		"episodes_with_paths": {
			"00000000000000000000000000000303": {Files: []string{"/media/Show 1/Season 01/Show 1 S01E01.mkv"}, PlayCount: 1, LastPlayedAt: &sent},
			"00000000000000000000000000000304": {Files: []string{"/media/Show 1/Season 01/Show 1 S01E02.mkv"}, PlayCount: 1, LastPlayedAt: at(5, 973474300), ResumePosition: resume},
		},
		"episodes_play_details": {
			"00000000000000000000000000000203": {},
			"00000000000000000000000000000205": {PlayCount: 1, LastPlayedAt: &sent},
			"00000000000000000000000000000206": {PlayCount: 1, LastPlayedAt: at(5, 973474300), ResumePosition: resume},
			"00000000000000000000000000000207": {PlayCount: 2, LastPlayedAt: at(7, 912481900), ResumePosition: resume},
			"00000000000000000000000000000208": {PlayCount: 1, LastPlayedAt: at(8, 246765400)},
			"0000000000000000000000000000020b": {PlayCount: 1, LastPlayedAt: &sent},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := jellyfinRecordingOf(t, name)
			rec.Request.Query["fields"] = "ProviderIds,Path,MediaSourceCount"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Query().Get("includeItemTypes") == "Series":
					_, _ = w.Write([]byte(jellyfinItems(0)))
				case r.URL.Query().Has("ids"):
					_, _ = w.Write([]byte(jellyfinItems(1, jellyfinItem{"Id": r.URL.Query().Get("ids"), "Name": "Show 1", "Type": "Series"})))
				case rec.matches(r.URL.Path, r.URL.Query()):
					_, _ = w.Write(rec.Body)
				default:
					t.Errorf("request %s doesn't match recording %s", r.URL, name)
				}
			}))
			t.Cleanup(srv.Close)

			shows, err := httpadapter.NewJellyfinServer("1.2.3").DetailedShows(context.Background(), srv.URL, recordedSignIn, recordedLibrary)

			got := detailsByItem(shows)
			if name == "episodes_play_details" {
				maps.DeleteFunc(got, func(id string, _ media.CopyDetails) bool { _, listed := want[id]; return !listed })
			}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func replayJellyfinVersions(t *testing.T) (serverURL string) {
	t.Helper()
	forMirror := jellyfinRecordingOf(t, "episodes_version_count")
	forBackup := jellyfinRecordingOf(t, "episodes_version_count")
	forBackup.Request.Query["fields"] = "ProviderIds,Path,MediaSourceCount"
	byID := jellyfinRecordingOf(t, "version_paths_by_id")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); {
		case q.Get("includeItemTypes") == "Series":
			_, _ = w.Write([]byte(jellyfinItems(0)))
		case forMirror.matches(r.URL.Path, q), forBackup.matches(r.URL.Path, q):
			_, _ = w.Write(forMirror.Body)
		case byID.matches(r.URL.Path, q):
			_, _ = w.Write(byID.Body)
		case q.Get("fields") == "ProviderIds":
			_, _ = w.Write([]byte(jellyfinItems(1, jellyfinItem{"Id": q.Get("ids"), "Name": "Show 1", "Type": "Series"})))
		default:
			t.Errorf("no recording for %s", r.URL)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func filesByItem(shows []media.Show, filesOf func(media.Copy) []string) map[string][]string {
	out := map[string][]string{}
	for _, show := range shows {
		for _, season := range show.Seasons {
			for _, e := range season.Episodes {
				for _, c := range e.Copies {
					out[c.ItemID] = filesOf(c)
				}
			}
		}
	}
	return out
}

func TestJellyfinFilesOfEveryVersionMatchTheRecordings(t *testing.T) {
	t.Parallel()
	season := "/media/Show 1/Season 01/Show 1 "
	want := map[string][]string{
		"00000000000000000000000000000403": {"/media/Show 1/Season 00/Show 1 S00E01.mkv"},
		"00000000000000000000000000000405": {season + "S01E01.mkv"},
		"00000000000000000000000000000406": {season + "S01E02 - 1080p.mkv", season + "S01E02 - 720p.mkv"},
		"00000000000000000000000000000408": {season + "S01E03-E04.mkv"},
		"00000000000000000000000000000409": {season + "S01E05 - Disc.mkv", season + "S01E05 - Web.mkv"},
		"0000000000000000000000000000040b": {season + "S01E06.mkv"},
	}
	client := httpadapter.NewJellyfinServer("1.2.3")
	for name, c := range map[string]struct {
		read    func(ctx context.Context, serverURL string, s jellyfin.SignIn, libraryKey string) ([]media.Show, error)
		filesOf func(media.Copy) []string
	}{
		"for a Mirror": {client.ShowsWithFiles, func(c media.Copy) []string { return c.Files }},
		"for a Backup": {client.DetailedShows, func(c media.Copy) []string { return c.Details.Files }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shows, err := c.read(context.Background(), replayJellyfinVersions(t), recordedSignIn, recordedLibrary)

			if got := filesByItem(shows, c.filesOf); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %q, %v, want %q", got, err, want)
			}
		})
	}
}

func TestPlexFilesOfEveryVersionMatchTheRecordings(t *testing.T) {
	t.Parallel()
	shows, err := httpadapter.NewPlexServer().Source("client-1").ShowsWithFiles(context.Background(), plexReplaying(t, "episodes_with_versions"), "1")

	want := map[string][]string{
		"1100": {"/media/Show 1/Season 00/Show 1 S00E01.mkv"},
		"1103": {"/media/Show 1/Season 01/Show 1 S01E01.mkv"},
		"1105": {"/media/Show 1/Season 01/Show 1 S01E02 - 1080p.mkv", "/media/Show 1/Season 01/Show 1 S01E02 - 720p.mkv"},
		"1106": {"/media/Show 1/Season 01/Show 1 S01E03-E04.mkv"},
		"1107": {"/media/Show 1/Season 01/Show 1 S01E03-E04.mkv"},
		"1108": {"/media/Show 1/Season 01/Show 1 S01E05 - Disc.mkv", "/media/Show 1/Season 01/Show 1 S01E05 - Web.mkv"},
		"1109": {"/media/Show 1/Season 01/Show 1 S01E06.mkv"},
	}
	if got := filesByItem(shows, func(c media.Copy) []string { return c.Files }); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
}

func TestJellyfinEpisodesAreReadWhenTheServerGivesNoPaths(t *testing.T) {
	t.Parallel()
	url := jellyfinWithEpisodes(t, func(int, int) string { return jellyfinItems(2, jellyfinEpisodes(1, 2)...) })

	shows, err := httpadapter.NewJellyfinServer("1.2.3").ShowsWithFiles(context.Background(), url, recordedSignIn, "1")

	want := map[string][]string{"episode-1": nil, "episode-2": nil}
	if got := filesByItem(shows, func(c media.Copy) []string { return c.Files }); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
}

func TestJellyfinDetailsKeepEpisodesWhoseShowIsNotKnown(t *testing.T) {
	t.Parallel()
	items := []jellyfinItem{
		jellyfinEpisode(1, nil),
		jellyfinEpisode(2, jellyfinItem{"SeriesId": nil, "SeriesName": nil}),
		jellyfinEpisode(3, jellyfinItem{"SeriesId": "series-2", "SeriesName": "Lost"}),
		jellyfinEpisode(4, jellyfinItem{"SeriesId": "series-2", "SeriesName": "Lost", "IndexNumber": nil}),
	}
	url := jellyfinWithEpisodes(t, func(int, int) string { return jellyfinItems(len(items), items...) })

	shows, err := httpadapter.NewJellyfinServer("1.2.3").DetailedShows(context.Background(), url, recordedSignIn, "1")

	var got []string
	for _, show := range shows {
		got = append(got, fmt.Sprintf("%s: %s", show.Title, numbersOf(show.Seasons[0].Episodes)))
	}
	if want := []string{"One Piece: 1", ": 2", "Lost: ? 3"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
}

func TestPlexPlayDetailsMatchTheRecordings(t *testing.T) {
	t.Parallel()
	at := func(unix int64) *time.Time { t := time.Unix(unix, 0).UTC(); return &t }
	files := []string{"/media/file-1.mkv"}
	for name, want := range map[string]media.CopyDetails{
		"episodes_never_played": {Files: files},
		"episodes_part_watched": {Files: files, LastPlayedAt: at(1767323047), ResumePosition: 300 * time.Second},
		"episodes_played":       {Files: files, LastPlayedAt: at(1767323051), ResumePosition: 300 * time.Second, PlayCount: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shows, err := httpadapter.NewPlexServer().Source("client-1").DetailedShows(context.Background(), plexReplaying(t, name), "1")

			if got := detailsByItem(shows); err != nil || !reflect.DeepEqual(got, map[string]media.CopyDetails{"1001": want}) {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func plexLeaves(from, to, total int) string {
	items := make([]string, 0, to-from)
	for n := from; n < to; n++ {
		items = append(items, fmt.Sprintf(`{"ratingKey":"%d","grandparentRatingKey":"s","parentIndex":1,"index":%d}`, n, n))
	}
	return fmt.Sprintf(`{"MediaContainer":{"size":%d,"totalSize":%d,"Metadata":[%s]}}`, to-from, total, strings.Join(items, ","))
}

func TestPlexDetailsAreReadAgainWhenTheLibraryChangesBetweenPages(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		changed string
		settles bool
		want    error
	}{
		"an episode removed":                {plexLeaves(201, 250, 249), true, nil},
		"one removed and another added":     {plexLeaves(199, 249, 250), true, nil},
		"an episode removed, never settles": {plexLeaves(201, 250, 249), false, plex.ErrNotPlexServer},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var secondPages atomic.Int32
			conn := plexAnswering(t, func(path string, start int) string {
				switch {
				case strings.HasSuffix(path, "/all"):
					return emptyContainer
				case start == 0:
					return plexLeaves(0, 200, 250)
				case secondPages.Add(1) == 1 || !c.settles:
					return c.changed
				}
				return plexLeaves(200, 250, 250)
			})

			shows, err := httpadapter.NewPlexServer().Source("client-1").DetailedShows(context.Background(), conn, "1")

			if !errors.Is(err, c.want) || (err == nil && len(detailsByItem(shows)) != 250) {
				t.Errorf("got %d episodes, %v, want %v", len(detailsByItem(shows)), err, c.want)
			}
		})
	}
}

func TestJellyfinFilesAreRefusedWhenTheVersionsCannotBeRead(t *testing.T) {
	t.Parallel()
	versions := jellyfinItem{"MediaSources": []jellyfinItem{{"Path": "/a.mkv"}, {"Path": "/b.mkv"}}}
	first, second := jellyfinEpisode(1, versions), jellyfinEpisode(2, versions)
	for name, c := range map[string]struct {
		status int
		body   string
		want   error
	}{
		"rejected sign-in":     {401, "", jellyfin.ErrSignInRejected},
		"server error":         {500, "", jellyfin.ErrNotJellyfin},
		"an item left out":     {200, jellyfinItems(1, first), jellyfin.ErrNotJellyfin},
		"another item instead": {200, jellyfinItems(2, first, jellyfinEpisode(3, versions)), jellyfin.ErrNotJellyfin},
		"an extra item":        {200, jellyfinItems(3, first, second, jellyfinEpisode(3, versions)), jellyfin.ErrNotJellyfin},
		"one item twice":       {200, jellyfinItems(2, first, first), jellyfin.ErrNotJellyfin},
		"no versions":          {200, jellyfinItems(2, first, jellyfinEpisode(2, nil)), jellyfin.ErrNotJellyfin},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch q := r.URL.Query(); {
				case q.Has("ids") && q.Get("fields") == "Path,MediaSources":
					w.WriteHeader(c.status)
					_, _ = w.Write([]byte(c.body))
				case q.Get("includeItemTypes") == "Episode":
					counted := jellyfinItem{"MediaSourceCount": 2}
					_, _ = w.Write([]byte(jellyfinItems(2, jellyfinEpisode(1, counted), jellyfinEpisode(2, counted))))
				default:
					_, _ = w.Write([]byte(jellyfinItems(1, jellyfinItem{"Id": "series-1", "Name": "One Piece", "Type": "Series"})))
				}
			}))
			t.Cleanup(srv.Close)

			client := httpadapter.NewJellyfinServer("1.2.3")
			detailed, detailedErr := client.DetailedShows(context.Background(), srv.URL, recordedSignIn, "1")
			withFiles, withFilesErr := client.ShowsWithFiles(context.Background(), srv.URL, recordedSignIn, "1")

			if !errors.Is(detailedErr, c.want) || detailed != nil || !errors.Is(withFilesErr, c.want) || withFiles != nil {
				t.Errorf("got %+v, %v and %+v, %v, want %v", detailed, detailedErr, withFiles, withFilesErr, c.want)
			}
		})
	}
}

func TestJellyfinVersionsAreReadWhenAnItemIsReturnedTwice(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); {
		case q.Has("ids") && q.Get("fields") == "Path,MediaSources":
			item := jellyfinEpisode(1, jellyfinItem{"MediaSources": []jellyfinItem{{"Path": "/a.mkv"}, {"Path": "/b.mkv"}}})
			_, _ = w.Write([]byte(jellyfinItems(2, item, item)))
		case q.Get("includeItemTypes") == "Episode":
			_, _ = w.Write([]byte(jellyfinItems(1, jellyfinEpisode(1, jellyfinItem{"MediaSourceCount": 2}))))
		default:
			_, _ = w.Write([]byte(jellyfinItems(1, jellyfinItem{"Id": "series-1", "Name": "One Piece", "Type": "Series"})))
		}
	}))
	t.Cleanup(srv.Close)

	shows, err := httpadapter.NewJellyfinServer("1.2.3").DetailedShows(context.Background(), srv.URL, recordedSignIn, "1")

	if err != nil {
		t.Fatal(err)
	}
	var files [][]string
	for _, details := range detailsByItem(shows) {
		files = append(files, details.Files)
	}
	if want := [][]string{{"/a.mkv", "/b.mkv"}}; !reflect.DeepEqual(files, want) {
		t.Errorf("files %v, want %v", files, want)
	}
}

func TestDetailedReadsFailLikeOtherReads(t *testing.T) {
	t.Parallel()
	client := httpadapter.NewJellyfinServer("1.2.3")
	if _, err := client.DetailedShows(context.Background(), jellyfinAnswering(t, 401, ""), recordedSignIn, "1"); !errors.Is(err, jellyfin.ErrSignInRejected) {
		t.Errorf("jellyfin err = %v", err)
	}
	conn := plexAnswering(t, func(string, int) string { return `{"MediaContainer":{"size":3,"totalSize":3}}` })
	if _, err := httpadapter.NewPlexServer().Source("client-1").DetailedShows(context.Background(), conn, "1"); !errors.Is(err, plex.ErrNotPlexServer) {
		t.Errorf("plex err = %v", err)
	}
}
