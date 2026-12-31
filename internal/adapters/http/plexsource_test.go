package httpadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

func TestSourceLibrariesReturnsOnlyShowLibraries(t *testing.T) {
	t.Parallel()
	srv := plexservertest.New(t)
	srv.Allow("tok")
	srv.AddLibrary("1", "movie", "Movies")
	srv.AddLibrary("2", "show", "Anime")

	got, err := httpadapter.NewPlexServer().Source("client-1").Libraries(context.Background(), media.Connection{URL: srv.URL, Token: "tok"})

	if err != nil || len(got) != 1 || got[0] != (media.Library{Key: "2", Title: "Anime"}) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestSourceShowsGroupsEpisodesIntoSeasonsAcrossPages(t *testing.T) {
	t.Parallel()
	srv := plexservertest.New(t)
	srv.Allow("tok")
	srv.AddLibrary("2", "show", "Anime")
	for n := 450; n >= 1; n-- {
		srv.AddEpisode("2", plexservertest.Episode{Show: "One Piece", Season: 1, Number: n, Title: "ep"})
	}
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "a", ViewCount: 1, LastViewedAt: 1700000000})
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "special"})

	got, err := httpadapter.NewPlexServer().Source("client-1").Shows(context.Background(), media.Connection{URL: srv.URL, Token: "tok"}, "2")

	if err != nil || len(got) != 2 {
		t.Fatalf("got %d shows, %v", len(got), err)
	}
	onePiece, frieren := got[0], got[1]
	if len(onePiece.Seasons) != 1 || len(onePiece.Seasons[0].Episodes) != 450 || onePiece.Seasons[0].Episodes[0].Number != 1 {
		t.Errorf("one piece = %d seasons, episodes not all returned in order", len(onePiece.Seasons))
	}
	if len(frieren.Seasons) != 2 || frieren.Seasons[0].Number != 0 || frieren.Seasons[1].Number != 1 {
		t.Fatalf("frieren seasons = %+v", frieren.Seasons)
	}
	watched := frieren.Seasons[1].Episodes[0]
	if !watched.Watched || watched.LastWatchedAt == nil || !watched.LastWatchedAt.Equal(time.Unix(1700000000, 0)) {
		t.Errorf("watched episode = %+v", watched)
	}
	if len(watched.Copies) != 1 || watched.Copies[0].ItemID != "2-episode-450" {
		t.Errorf("copies = %+v", watched.Copies)
	}
	if frieren.Seasons[0].Episodes[0].Watched {
		t.Error("unwatched episode reported as watched")
	}
}

func plexReplaying(t *testing.T, name string) media.Connection {
	t.Helper()
	rec := recordingOf(t, "plex", name)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/all") {
			_, _ = w.Write([]byte(emptyContainer))
			return
		}
		if !rec.matches(r.URL.Path, r.URL.Query()) {
			t.Errorf("request %s doesn't match recording %s", r.URL, name)
		}
		for header, want := range rec.Request.Headers {
			if got := r.Header.Get(header); got != want {
				t.Errorf("%s = %q, want %q", header, got, want)
			}
		}
		w.WriteHeader(rec.Status)
		_, _ = w.Write(rec.Body)
	}))
	t.Cleanup(srv.Close)
	return media.Connection{URL: srv.URL, Token: "tok"}
}

func TestSourceReadsTheIDsAndFilesOfRecordedEpisodes(t *testing.T) {
	t.Parallel()
	playedAt := time.Unix(1735787045, 0).UTC()
	copyOf := func(itemID, file string, ids media.ExternalIDs) []media.Copy {
		return []media.Copy{{ItemID: itemID, Files: []string{file}, ExternalIDs: ids}}
	}
	played := copyOf("1004", "/media/file-2.mkv", media.ExternalIDs{TVDB: "9000002", TMDB: "9000002", IMDB: "tt9000002"})
	played[0].Watched, played[0].LastWatchedAt = true, &playedAt
	for name, want := range map[string][]media.Show{
		"episodes": {
			{Title: "Show 1", Seasons: []media.Season{{Number: 1, Episodes: []media.Episode{
				{Copies: played, Number: 1, Title: "Episode 2", Watched: true, LastWatchedAt: &playedAt},
				{Copies: copyOf("1001", "/media/file-1.mkv", media.ExternalIDs{TVDB: "9000001", TMDB: "9000001", IMDB: "tt9000001"}), Number: 2, Title: "Episode 1"},
			}}}},
			{Title: "Show 2", Seasons: []media.Season{{Number: 1, Episodes: []media.Episode{
				{Copies: copyOf("1005", "/media/file-3.mkv", media.ExternalIDs{}), Number: 1, Title: "Episode 3"},
			}}}},
		},
		"episodes_several_in_a_file": {
			{Title: "Show 3", Seasons: []media.Season{{Number: 0, Episodes: []media.Episode{
				{Copies: copyOf("1008", "/media/file-4.mkv", media.ExternalIDs{TVDB: "9000003"}), Number: 1, Title: "Episode 4"},
				{Copies: copyOf("1011", "/media/file-4.mkv", media.ExternalIDs{TVDB: "9000004"}), Number: 2, Title: "Episode 5"},
				{Copies: copyOf("1012", "/media/file-4.mkv", media.ExternalIDs{TVDB: "9000005"}), Number: 3, Title: "Episode 6"},
			}}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := httpadapter.NewPlexServer().Source("client-1").Shows(context.Background(), plexReplaying(t, name), "1")

			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func TestSourceTellsAnEpisodeWithoutANumberFromEpisodeZero(t *testing.T) {
	t.Parallel()
	conn := plexAnswering(t, func(path string, _ int) string {
		if strings.HasSuffix(path, "/all") {
			return emptyContainer
		}
		return `{"MediaContainer":{"size":2,"Metadata":[{"ratingKey":"1","parentIndex":1,"index":0},{"ratingKey":"2","parentIndex":1}]}}`
	})

	shows, err := httpadapter.NewPlexServer().Source("client-1").Shows(context.Background(), conn, "2")

	if err != nil || len(shows) != 1 || len(shows[0].Seasons) != 1 || len(shows[0].Seasons[0].Episodes) != 2 {
		t.Fatalf("got %+v, %v", shows, err)
	}
	for _, e := range shows[0].Seasons[0].Episodes {
		if want := e.Copies[0].ItemID == "2"; e.Number != 0 || e.Unnumbered != want {
			t.Errorf("episode %+v, want unnumbered = %v", e, want)
		}
	}
}

func TestSourceReportsAccessAndReachabilityFailures(t *testing.T) {
	t.Parallel()
	srv := plexservertest.New(t)
	src := httpadapter.NewPlexServer().Source("client-1")

	_, err := src.Shows(context.Background(), media.Connection{URL: srv.URL, Token: "bad"}, "2")
	if !errors.Is(err, media.ErrNoAccess) {
		t.Errorf("rejected token err = %v", err)
	}
	_, err = src.Libraries(context.Background(), media.Connection{URL: plexservertest.NewUnreachable(t), Token: "tok"})
	if !errors.Is(err, media.ErrUnreachable) {
		t.Errorf("unreachable err = %v", err)
	}
}

const emptyContainer = `{"MediaContainer":{"size":0,"totalSize":0}}`

func plexAnswering(t *testing.T, answer func(path string, start int) string) media.Connection {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.Atoi(r.Header.Get("X-Plex-Container-Start"))
		_, _ = w.Write([]byte(answer(r.URL.Path, start)))
	}))
	t.Cleanup(srv.Close)
	return media.Connection{URL: srv.URL, Token: "tok"}
}

func leavesPage(from, to int, counts map[string]int) string {
	container := map[string]any{}
	for name, n := range counts {
		container[name] = n
	}
	items := []map[string]any{}
	for n := from; n < to; n++ {
		items = append(items, map[string]any{"grandparentRatingKey": "1", "grandparentTitle": "One Piece", "parentIndex": 1, "index": n + 1})
	}
	if len(items) > 0 {
		container["Metadata"] = items
	}
	raw, _ := json.Marshal(map[string]any{"MediaContainer": container})
	return string(raw)
}

func TestSourceReportsAnUnreadableAnswerInsteadOfAnEmptyOne(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"no MediaContainer":   `{}`,
		"null MediaContainer": `{"MediaContainer":null}`,
		"null":                `null`,
		"HTML":                `<html><body>Sign in to this network</body></html>`,
		"truncated JSON":      `{"MediaContainer":{"size":1,`,
		"missing items":       `{"MediaContainer":{"size":3,"totalSize":3}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := httpadapter.NewPlexServer().Source("client-1")
			everything := plexAnswering(t, func(string, int) string { return body })
			onlyShowDetails := plexAnswering(t, func(path string, _ int) string {
				if strings.HasSuffix(path, "/all") {
					return body
				}
				return emptyContainer
			})

			if got, err := src.Libraries(context.Background(), everything); !errors.Is(err, plex.ErrNotPlexServer) {
				t.Errorf("libraries %+v, err = %v", got, err)
			}
			if got, err := src.Shows(context.Background(), everything, "2"); !errors.Is(err, plex.ErrNotPlexServer) {
				t.Errorf("shows %+v, err = %v", got, err)
			}
			if got, err := src.Shows(context.Background(), onlyShowDetails, "2"); !errors.Is(err, plex.ErrNotPlexServer) {
				t.Errorf("shows without details %+v, err = %v", got, err)
			}
		})
	}
}

func TestSourceReportsAnIncompleteHistoryAsUnreadable(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(start int) string{
		"short first page": func(int) string { return leavesPage(0, 150, map[string]int{"size": 150, "totalSize": 450}) },
		"short middle page": func(start int) string {
			if start == 200 {
				return leavesPage(200, 210, map[string]int{"size": 10, "totalSize": 450})
			}
			return leavesPage(start, min(start+200, 450), map[string]int{"totalSize": 450})
		},
		"empty last page": func(start int) string {
			if start == 400 {
				return leavesPage(0, 0, map[string]int{"size": 0, "totalSize": 450})
			}
			return leavesPage(start, start+200, map[string]int{"totalSize": 450})
		},
		"last page without items or a total": func(start int) string {
			if start == 400 {
				return leavesPage(0, 0, nil)
			}
			return leavesPage(start, start+200, map[string]int{"totalSize": 450})
		},
		"fewer items than the size of a page without a total": func(int) string { return leavesPage(0, 2, map[string]int{"size": 5}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conn := plexAnswering(t, func(path string, start int) string {
				if strings.HasSuffix(path, "/allLeaves") {
					return answer(start)
				}
				return emptyContainer
			})

			got, err := httpadapter.NewPlexServer().Source("client-1").Shows(context.Background(), conn, "2")

			if !errors.Is(err, plex.ErrNotPlexServer) {
				t.Errorf("got %d shows, err = %v", len(got), err)
			}
		})
	}
}

func TestSourceReadsACompleteHistoryHoweverItsTotalIsReported(t *testing.T) {
	t.Parallel()
	paged := func(total int, counts func(start int) map[string]int) func(start int) string {
		return func(start int) string { return leavesPage(start, max(start, min(start+200, total)), counts(start)) }
	}
	withoutTotal := func(int) map[string]int { return nil }
	for name, c := range map[string]struct {
		answer func(start int) string
		want   int
	}{
		"empty Library":                          {func(int) string { return emptyContainer }, 0},
		"no total":                               {paged(450, withoutTotal), 450},
		"no total and a full last page":          {paged(400, withoutTotal), 400},
		"no total and paging ignored":            {func(int) string { return leavesPage(0, 450, nil) }, 450},
		"no total, paging ignored, one page big": {func(int) string { return leavesPage(0, 200, nil) }, 200},
		"paging ignored":                         {func(int) string { return leavesPage(0, 450, map[string]int{"totalSize": 450}) }, 450},
		"episodes removed between pages": {func(start int) string {
			if start == 0 {
				return leavesPage(0, 200, map[string]int{"totalSize": 405})
			}
			return leavesPage(start, max(start, min(start+200, 398)), map[string]int{"totalSize": 398})
		}, 398},
		"episodes added between pages": {func(start int) string {
			if start == 0 {
				return leavesPage(0, 200, map[string]int{"totalSize": 390})
			}
			return leavesPage(start, min(start+200, 395), map[string]int{"totalSize": 395})
		}, 395},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conn := plexAnswering(t, func(path string, start int) string {
				if strings.HasSuffix(path, "/allLeaves") {
					return c.answer(start)
				}
				return emptyContainer
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			shows, err := httpadapter.NewPlexServer().Source("client-1").Shows(ctx, conn, "2")

			got := 0
			for _, show := range shows {
				for _, season := range show.Seasons {
					got += len(season.Episodes)
				}
			}
			if err != nil || got != c.want {
				t.Errorf("got %d episodes, err = %v, want %d", got, err, c.want)
			}
		})
	}
}

func TestAPlexServerIsKnownByItsMachineIdentifier(t *testing.T) {
	t.Parallel()
	// The example at https://developer.plex.tv/pms/ for GET /identity, which wasn't recorded.
	const documented = `{"MediaContainer":{"size":1,"claimed":true,"machineIdentifier":"0123456789abcdef0123456789abcdef","version":"1.40.2.8395-c67dce28e"}}`
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		id     string
		want   error
	}{
		"documented":   {answering(200, documented), "0123456789abcdef0123456789abcdef", nil},
		"left out":     {answering(200, `{"MediaContainer":{"size":0}}`), "", plex.ErrNotPlexServer},
		"garbled":      {answering(200, "<html>"), "", plex.ErrNotPlexServer},
		"server error": {answering(500, ""), "", plex.ErrNotPlexServer},
		"hung up":      {hangingUp, "", media.ErrUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/identity" {
					t.Errorf("asked for %s", r.URL)
				}
				c.answer(w, r)
			}))
			t.Cleanup(srv.Close)

			id, err := httpadapter.NewPlexServer().Source("client-1").ServerID(context.Background(), media.Connection{URL: srv.URL, Token: "tok"})

			if id != c.id || !errors.Is(err, c.want) {
				t.Errorf("got %q, %v, want %q, %v", id, err, c.id, c.want)
			}
		})
	}
}
