package httpadapter_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

func plexReplayingAll(t *testing.T, names ...string) media.Connection {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, name := range names {
			if rec := recordingOf(t, "plex", name); rec.matches(r.URL.Path, r.URL.Query()) {
				_, _ = w.Write(rec.Body)
				return
			}
		}
		t.Errorf("no recording for %s", r.URL)
	}))
	t.Cleanup(srv.Close)
	return media.Connection{URL: srv.URL, Token: "tok"}
}

func addedOn(month time.Month, day, nanos int) *time.Time {
	t := time.Date(2021, month, day, 10, 20, 30, nanos, time.UTC)
	return &t
}

func TestPlexReadsOneRecordedShow(t *testing.T) {
	t.Parallel()
	source, conn := httpadapter.NewPlexServer().Source("client-1"), plexReplayingAll(t, "one_show_listed", "one_show_episodes")

	listed, err := source.ListShows(context.Background(), conn, "1")

	ids := media.ExternalIDs{TVDB: "9000001", TMDB: "9000001"}
	if want := []media.Show{{ID: "1200", Title: "Show 1", ExternalIDs: ids}, {ID: "1206", Title: "Show 2", ExternalIDs: media.ExternalIDs{TVDB: "9000002", TMDB: "9000002"}}}; err != nil || !reflect.DeepEqual(listed, want) {
		t.Fatalf("listed %+v, %v, want %+v", listed, err, want)
	}

	got, err := source.ShowWithFiles(context.Background(), conn, listed[0])

	episode := func(number int, itemID, id, file string) media.Episode {
		held := media.Copy{ItemID: itemID, Files: []string{"/media/Show 1/Season 01/Show 1 " + file}, ExternalIDs: media.ExternalIDs{TVDB: id, TMDB: id}, AddedAt: addedOn(time.January, 9+number, 0)}
		return media.Episode{Copies: []media.Copy{held}, Number: number, Title: "Episode " + string(rune('0'+number))}
	}
	want := []media.Show{{ID: "1200", Title: "Show 1", ExternalIDs: ids, Seasons: []media.Season{{Number: 1, Episodes: []media.Episode{
		episode(1, "1203", "9000210", "S01E01.mkv"), episode(2, "1204", "9000211", "S01E02-E03.mkv"), episode(3, "1205", "9000212", "S01E02-E03.mkv"),
	}}}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestJellyfinReadsEveryCopyOfOneRecordedShow(t *testing.T) {
	t.Parallel()
	server, url := httpadapter.NewJellyfinServer("1.2.3"), replayJellyfinReads(t, "one_show_listed", "one_show_episodes", "one_show_copy_by_id")
	const id = "000000000000000000000000000000"

	listed, err := server.ListShows(context.Background(), url, recordedSignIn, recordedLibrary)
	unlisted, unlistedErr := server.UnlistedShow(context.Background(), url, recordedSignIn, id+"51")

	ids := media.ExternalIDs{TVDB: "9000001"}
	if want := []media.Show{{ID: id + "52", Title: "Example Show", ExternalIDs: ids}, {ID: id + "56", Title: "Other Show", ExternalIDs: media.ExternalIDs{TVDB: "9000002"}}, {ID: id + "57", Title: "Plain Show"}}; err != nil || !reflect.DeepEqual(listed, want) {
		t.Fatalf("listed %+v, %v, want %+v", listed, err, want)
	}
	if want := (media.Show{ID: id + "51", Title: "Example Show", ExternalIDs: ids}); unlistedErr != nil || !reflect.DeepEqual(unlisted, want) {
		t.Errorf("unlisted %+v, %v, want %+v", unlisted, unlistedErr, want)
	}

	got, err := server.ShowWithFiles(context.Background(), url, recordedSignIn, listed[0])

	held := func(item, file string, month time.Month) []media.Copy {
		return []media.Copy{{ItemID: id + item, Files: []string{file}, AddedAt: addedOn(month, 10, 123456700)}}
	}
	first, double := held("53", "/media/a/Example Show/Season 01/Example Show S01E01.mkv", 1), held("54", "/media/a/Example Show/Season 01/Example Show S01E02-E03.mkv", 2)
	want := []media.Show{
		{ID: id + "51", Title: "Example Show", ExternalIDs: ids, Seasons: []media.Season{{Number: 1, Episodes: []media.Episode{
			{Copies: first, Number: 1, Title: "Example Show S01E01"}, {Copies: double, Number: 2, Title: "Example Show S01E02-E03"}, {Copies: double, Number: 3, Title: "Example Show S01E02-E03"},
		}}}},
		{ID: id + "52", Title: "Example Show", ExternalIDs: ids, Seasons: []media.Season{{Number: 2, Episodes: []media.Episode{
			{Copies: held("55", "/media/b/Example Show/Season 02/Example Show S02E01.mkv", 3), Number: 1, Title: "Example Show S02E01"},
		}}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestReadingOneShowGivesWhatReadingItsLibraryDoes(t *testing.T) {
	t.Parallel()
	const watchedAt = 1700000000
	plexSrv, jellyfinSrv := plexservertest.New(t), jellyfinservertest.New(t)
	plexSrv.Allow("tok")
	plexSrv.AddLibrary("2", "show", "Anime")
	jellyfinSrv.AddUser("alice", "pw")
	jellyfinSrv.AddLibrary("anime", "tvshows", "Anime")
	for _, show := range []string{"Frieren", "Mushishi"} {
		for n := 1; n <= 3; n++ {
			plexSrv.AddEpisode("2", plexservertest.Episode{Show: show, Season: 1, Number: n, Title: "x", ViewCount: n % 2, LastViewedAt: watchedAt})
			jellyfinSrv.AddEpisode("anime", jellyfinservertest.Episode{Show: show, ShowID: show + "-" + string(rune('a'+n%2)), Season: 1, Number: n, Title: "x", OtherVersions: []string{"/media/other.mkv"}, PlayedBy: map[string]time.Time{"alice": time.Unix(watchedAt, 0)}})
		}
		plexSrv.SetShowGUIDs("2", show, "tvdb://"+map[string]string{"Frieren": "77", "Mushishi": "78"}[show])
		jellyfinSrv.SetProviderIDs("anime", show, map[string]string{"Tvdb": map[string]string{"Frieren": "77", "Mushishi": "78"}[show], "Tmdb": "5"})
	}
	source, conn := httpadapter.NewPlexServer().Source("client-1"), media.Connection{URL: plexSrv.URL, Token: "tok"}
	server := httpadapter.NewJellyfinServer("1.2.3")
	signIn, err := server.SignInWithPassword(context.Background(), jellyfinSrv.URL, "device-1", "alice", "pw")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for name, read := range map[string]struct {
		all, listed func() ([]media.Show, error)
		one         func(media.Show) ([]media.Show, error)
	}{
		"plex": {
			func() ([]media.Show, error) { return source.ShowsWithFiles(ctx, conn, "2") },
			func() ([]media.Show, error) { return source.ListShows(ctx, conn, "2") },
			func(s media.Show) ([]media.Show, error) { return source.ShowWithFiles(ctx, conn, s) },
		},
		"jellyfin": {
			func() ([]media.Show, error) { return server.ShowsWithFiles(ctx, jellyfinSrv.URL, signIn, "anime") },
			func() ([]media.Show, error) { return server.ListShows(ctx, jellyfinSrv.URL, signIn, "anime") },
			func(s media.Show) ([]media.Show, error) { return server.ShowWithFiles(ctx, jellyfinSrv.URL, signIn, s) },
		},
	} {
		all, allErr := read.all()
		listed, listErr := read.listed()
		var got []media.Show
		for _, s := range listed {
			shows, err := read.one(s)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, show := range shows {
				if show.ID == "" {
					t.Errorf("%s: a show without an ID", name)
				}
				show.ID = ""
				got = append(got, show)
			}
		}
		if allErr != nil || listErr != nil || len(listed) != 2 || !reflect.DeepEqual(got, all) {
			t.Errorf("%s: read one at a time %+v\nwant %+v, %v, %v", name, got, all, allErr, listErr)
		}
	}
}

func TestAShowThatIsGoneOrIncompleteIsNotReadAsEmpty(t *testing.T) {
	t.Parallel()
	gone := media.Show{ID: "gone"}
	srv := plexservertest.New(t)
	srv.Allow("tok")
	conn := media.Connection{URL: srv.URL, Token: "tok"}
	if got, err := httpadapter.NewPlexServer().Source("client-1").ShowWithFiles(context.Background(), conn, gone); !errors.Is(err, media.ErrItemGone) {
		t.Errorf("plex: %+v, %v", got, err)
	}
	for name, url := range map[string]string{
		"gone":          jellyfinAnswering(t, 400, "Error processing request."),
		"fewer than it": jellyfinAnswering(t, 200, `{"Items":[],"TotalRecordCount":3}`),
	} {
		if got, err := httpadapter.NewJellyfinServer("1.2.3").ShowWithFiles(context.Background(), url, recordedSignIn, gone); err == nil {
			t.Errorf("jellyfin, %s: %+v", name, got)
		}
	}
	empty := jellyfinAnswering(t, 200, `{"Items":[],"TotalRecordCount":0}`)
	if _, err := httpadapter.NewJellyfinServer("1.2.3").UnlistedShow(context.Background(), empty, recordedSignIn, "gone"); !errors.Is(err, media.ErrItemGone) {
		t.Errorf("unlisted: %v", err)
	}
	others := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.Replace(r.URL.Path, "gone", "1200", 1)
		_, _ = w.Write(recordingOf(t, "plex", "one_show_episodes").Body)
	}))
	t.Cleanup(others.Close)
	if got, err := httpadapter.NewPlexServer().Source("client-1").ShowWithFiles(context.Background(), media.Connection{URL: others.URL, Token: "tok"}, gone); err == nil {
		t.Errorf("plex gave another show: %+v", got)
	}
}
