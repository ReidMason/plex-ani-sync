package httpadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const recordedLibrary = "00000000000000000000000000000007"

var recordedSignIn = jellyfin.SignIn{Token: "tok", UserID: "00000000000000000000000000000002", DeviceID: "device-1"}

func (r recording) matches(path string, query url.Values) bool {
	if path != r.Request.Path {
		return false
	}
	for name, value := range r.Request.Query {
		if query.Get(name) != value {
			return false
		}
	}
	return true
}

func replayJellyfinReads(t *testing.T, names ...string) string {
	t.Helper()
	recordings := make([]recording, len(names))
	for i, name := range names {
		recordings[i] = jellyfinRecordingOf(t, name)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); !strings.HasSuffix(got, `DeviceId="device-1", Version="1.2.3", Token="tok"`) {
			t.Errorf("authorization = %q", got)
		}
		for _, rec := range recordings {
			if !rec.matches(r.URL.Path, r.URL.Query()) {
				continue
			}
			w.WriteHeader(rec.Status)
			if rec.Status == http.StatusOK {
				_, _ = w.Write(rec.Body)
			}
			return
		}
		t.Errorf("no recording for %s", r.URL)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestJellyfinOffersOnlyTheRecordedLibraryOfShows(t *testing.T) {
	t.Parallel()

	got, err := httpadapter.NewJellyfinServer("1.2.3").Libraries(context.Background(), replayJellyfinReads(t, "libraries"), recordedSignIn)

	if want := []media.Library{{Key: recordedLibrary, Title: "Library 1"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestJellyfinShowsMatchTheRecordedLibrary(t *testing.T) {
	t.Parallel()

	got, err := httpadapter.NewJellyfinServer("1.2.3").Shows(context.Background(), replayJellyfinReads(t, "episodes_1", "shows_1"), recordedSignIn, recordedLibrary)

	playedAt := time.Date(2026, 1, 2, 3, 4, 5, 322580900, time.UTC)
	const twoInOne = "Phantoms of the Dead / The Hero of the Village"
	want := []media.Show{{
		Title:       "Frieren: Beyond Journey's End",
		ExternalIDs: media.ExternalIDs{TVDB: "424536", TMDB: "209867", IMDB: "tt22248376"},
		Seasons: []media.Season{
			{Number: 0, Episodes: []media.Episode{{Copies: []media.Copy{{ItemID: "00000000000000000000000000000009", ExternalIDs: media.ExternalIDs{TVDB: "10117637", TMDB: "4807632"}}}, Number: 1, Title: "OO Magic Episode 1: The Magic of Saying What You Are Thinking"}}},
			{Number: 1, Episodes: []media.Episode{
				{Copies: []media.Copy{{ItemID: "0000000000000000000000000000000c", ExternalIDs: media.ExternalIDs{TVDB: "9350138", TMDB: "3946240", IMDB: "tt23861604"}, Watched: true, LastWatchedAt: &playedAt}}, Number: 1, Title: "The Journey's End", Watched: true, LastWatchedAt: &playedAt},
				{Copies: []media.Copy{{ItemID: "0000000000000000000000000000000e", ExternalIDs: media.ExternalIDs{TVDB: "9993737", TMDB: "4698536", IMDB: "tt29277814"}}}, Number: 2, Title: "It Didn't Have to Be Magic..."},
				{Copies: []media.Copy{{ItemID: "0000000000000000000000000000000f", ExternalIDs: media.ExternalIDs{TVDB: "9993740", TMDB: "4698540", IMDB: "tt29277818"}}}, Number: 5, Title: twoInOne},
				{Copies: []media.Copy{{ItemID: "0000000000000000000000000000000f"}}, Number: 6, Title: twoInOne},
			}},
		},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestJellyfinCopiesOfAShowThatAreNotListedStillGetTheirIDs(t *testing.T) {
	t.Parallel()

	got, err := httpadapter.NewJellyfinServer("1.2.3").Shows(context.Background(), replayJellyfinReads(t, "split_show_episodes", "split_show_listed", "split_show_by_id"), recordedSignIn, recordedLibrary)

	ids := media.ExternalIDs{TVDB: "424536"}
	want := []media.Show{
		{Title: "Frieren", ExternalIDs: ids, Seasons: []media.Season{{Number: 1, Episodes: []media.Episode{{Copies: []media.Copy{{ItemID: "00000000000000000000000000000031"}}, Number: 1, Title: "Frieren S01E01"}}}}},
		{Title: "Frieren", ExternalIDs: ids, Seasons: []media.Season{{Number: 2, Episodes: []media.Episode{{Copies: []media.Copy{{ItemID: "00000000000000000000000000000032"}}, Number: 1, Title: "Frieren S02E01"}}}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestJellyfinReportsTheRecordedRevokedToken(t *testing.T) {
	t.Parallel()

	_, err := httpadapter.NewJellyfinServer("1.2.3").Libraries(context.Background(), replayJellyfinReads(t, "revoked_token_libraries"), recordedSignIn)

	if !errors.Is(err, jellyfin.ErrSignInRejected) || !errors.Is(err, media.ErrNoAccess) {
		t.Errorf("err = %v", err)
	}
}

func TestJellyfinReadFailures(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		url  string
		want error
	}{
		"rejected token":    {jellyfinAnswering(t, 401, ""), jellyfin.ErrSignInRejected},
		"refused user":      {jellyfinAnswering(t, 403, ""), media.ErrNoAccess},
		"server error":      {jellyfinAnswering(t, 500, "Error processing request."), jellyfin.ErrNotJellyfin},
		"still starting":    {jellyfinAnswering(t, 503, "starting"), media.ErrUnreachable},
		"nothing listening": {plexservertest.NewUnreachable(t), media.ErrUnreachable},
		"HTML":              {plexservertest.NewNotPlex(t), jellyfin.ErrNotJellyfin},
		"null":              {jellyfinAnswering(t, 200, `null`), jellyfin.ErrNotJellyfin},
		"other JSON":        {jellyfinAnswering(t, 200, `{}`), jellyfin.ErrNotJellyfin},
		"no items":          {jellyfinAnswering(t, 200, `{"TotalRecordCount":0}`), jellyfin.ErrNotJellyfin},
		"no total":          {jellyfinAnswering(t, 200, `{"Items":[]}`), jellyfin.ErrNotJellyfin},
		"fewer items":       {jellyfinAnswering(t, 200, `{"Items":[],"TotalRecordCount":3}`), jellyfin.ErrNotJellyfin},
		"shapeless items":   {jellyfinAnswering(t, 200, `{"Items":[{}],"TotalRecordCount":1}`), jellyfin.ErrNotJellyfin},
		"truncated JSON":    {jellyfinAnswering(t, 200, `{"Items":[`), jellyfin.ErrNotJellyfin},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client := httpadapter.NewJellyfinServer("1.2.3")

			libraries, librariesErr := client.Libraries(context.Background(), c.url, recordedSignIn)
			shows, showsErr := client.Shows(context.Background(), c.url, recordedSignIn, "1")

			if !errors.Is(librariesErr, c.want) || !errors.Is(showsErr, c.want) {
				t.Errorf("libraries %+v, %v; shows %+v, %v; want %v", libraries, librariesErr, shows, showsErr, c.want)
			}
			if c.want != jellyfin.ErrSignInRejected && (errors.Is(librariesErr, jellyfin.ErrSignInRejected) || errors.Is(showsErr, jellyfin.ErrSignInRejected)) {
				t.Error("reported as a rejected sign-in")
			}
		})
	}
}

type jellyfinItem = map[string]any

func jellyfinEpisode(n int, edits jellyfinItem) jellyfinItem {
	item := jellyfinItem{
		"Id": "episode-" + strconv.Itoa(n), "Type": "Episode", "SeriesId": "series-1", "SeriesName": "One Piece",
		"ParentIndexNumber": 1, "IndexNumber": n, "UserData": jellyfinItem{"Played": false}, "LocationType": "FileSystem",
	}
	for name, value := range edits {
		if value == nil {
			delete(item, name)
			continue
		}
		item[name] = value
	}
	return item
}

func jellyfinEpisodes(from, to int) []jellyfinItem {
	items := []jellyfinItem{}
	for n := from; n <= to; n++ {
		items = append(items, jellyfinEpisode(n, nil))
	}
	return items
}

func jellyfinItems(total int, items ...jellyfinItem) string {
	raw, _ := json.Marshal(jellyfinItem{"Items": append([]jellyfinItem{}, items...), "TotalRecordCount": total})
	return string(raw)
}

func jellyfinWithEpisodes(t *testing.T, answer func(start, limit int) string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("includeItemTypes") != "Episode" {
			_, _ = w.Write([]byte(jellyfinItems(1, jellyfinItem{"Id": "series-1", "Name": "One Piece", "Type": "Series"})))
			return
		}
		start, _ := strconv.Atoi(q.Get("startIndex"))
		limit, _ := strconv.Atoi(q.Get("limit"))
		_, _ = w.Write([]byte(answer(start, limit)))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func jellyfinEpisodesRead(t *testing.T, serverURL string) ([]media.Episode, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	shows, err := httpadapter.NewJellyfinServer("1.2.3").Shows(ctx, serverURL, recordedSignIn, "1")
	if len(shows) == 0 || err != nil {
		return nil, err
	}
	if len(shows) != 1 || len(shows[0].Seasons) != 1 {
		t.Fatalf("shows = %+v, want one with one season", shows)
	}
	return shows[0].Seasons[0].Episodes, nil
}

func numbersOf(episodes []media.Episode) string {
	out := make([]string, len(episodes))
	for i, e := range episodes {
		out[i] = strconv.Itoa(e.Number)
		if e.Unnumbered {
			out[i] = "?"
		}
	}
	return strings.Join(out, " ")
}

func TestJellyfinCountsEachEpisodeAFileHoldsOnce(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		items []jellyfinItem
		want  string
	}{
		"three in one file":       {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumberEnd": 7})}, "5 6 7"},
		"ending where it starts":  {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumberEnd": 5})}, "5"},
		"ending before it starts": {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumberEnd": 3})}, "5"},
		"ending at a year":        {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumberEnd": 1999})}, "5"},
		"ending at the limit":     {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumberEnd": 9223372036854775807})}, "5"},
		"overlapping files":       {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumberEnd": 7}), jellyfinEpisode(6, nil), jellyfinEpisode(8, nil)}, "5 6 7 8"},
		"without a number":        {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumber": nil}), jellyfinEpisode(6, nil)}, "? 6"},
		"with a negative number":  {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumber": -5, "IndexNumberEnd": 5}), jellyfinEpisode(6, nil)}, "? 6"},
		"several without numbers": {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"IndexNumber": nil}), jellyfinEpisode(6, jellyfinItem{"IndexNumber": nil})}, "? ?"},
		"without a show":          {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"SeriesId": nil}), jellyfinEpisode(6, nil)}, "6"},
		"virtual despite asking":  {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"LocationType": "Virtual"}), jellyfinEpisode(6, nil)}, "6"},
		"only ignored ones":       {[]jellyfinItem{jellyfinEpisode(5, jellyfinItem{"LocationType": "Virtual"})}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := jellyfinEpisodesRead(t, jellyfinWithEpisodes(t, func(int, int) string { return jellyfinItems(len(c.items), c.items...) }))

			if err != nil || numbersOf(got) != c.want {
				t.Errorf("got %q, %v, want %q", numbersOf(got), err, c.want)
			}
		})
	}
}

func TestAJellyfinEpisodeWithoutASeasonIsASpecialWithoutANumber(t *testing.T) {
	t.Parallel()
	item := jellyfinEpisode(5, jellyfinItem{"ParentIndexNumber": nil, "Name": "x", "ProviderIds": jellyfinItem{"Tvdb": "50"}})
	url := jellyfinWithEpisodes(t, func(int, int) string { return jellyfinItems(1, item) })

	got, err := httpadapter.NewJellyfinServer("1.2.3").Shows(context.Background(), url, recordedSignIn, "1")

	copies := []media.Copy{{ItemID: "episode-5", ExternalIDs: media.ExternalIDs{TVDB: "50"}}}
	want := []media.Show{{Title: "One Piece", Seasons: []media.Season{{Number: 0, Episodes: []media.Episode{{Copies: copies, Unnumbered: true, Title: "x"}}}}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
}

func TestAnUnnumberedEpisodeOfAShowJellyfinDoesNotKnowDoesNotHideTheOthers(t *testing.T) {
	t.Parallel()
	items := []jellyfinItem{jellyfinEpisode(1, nil), jellyfinEpisode(2, jellyfinItem{"SeriesId": "series-2", "IndexNumber": nil})}

	got, err := jellyfinEpisodesRead(t, jellyfinWithEpisodes(t, func(int, int) string { return jellyfinItems(len(items), items...) }))

	if err != nil || numbersOf(got) != "1" {
		t.Errorf("got %q, %v, want only the known show", numbersOf(got), err)
	}
}

func TestJellyfinEpisodeInSeveralFilesIsWatchedWhenAnyOfThemIs(t *testing.T) {
	t.Parallel()
	playedOn := func(day int) jellyfinItem {
		return jellyfinItem{"Played": true, "LastPlayedDate": fmt.Sprintf("2026-01-%02dT00:00:00.0000000Z", day)}
	}
	items := []jellyfinItem{
		jellyfinEpisode(1, jellyfinItem{"UserData": playedOn(3), "IndexNumberEnd": 2}),
		jellyfinEpisode(2, jellyfinItem{"UserData": playedOn(5)}),
		jellyfinEpisode(3, jellyfinItem{"IndexNumber": 1, "UserData": jellyfinItem{"Played": false, "LastPlayedDate": "2026-01-09T00:00:00.0000000Z"}}),
	}

	got, err := jellyfinEpisodesRead(t, jellyfinWithEpisodes(t, func(int, int) string { return jellyfinItems(len(items), items...) }))

	if err != nil || numbersOf(got) != "1 2" {
		t.Fatalf("got %+v, %v", got, err)
	}
	for i, day := range []int{3, 5} {
		if !got[i].Watched || got[i].LastWatchedAt == nil || got[i].LastWatchedAt.Day() != day {
			t.Errorf("episode %+v, want it watched on day %d", got[i], day)
		}
	}
}

func jellyfinPages(total int) func(start, limit int) string {
	return func(start, limit int) string {
		return jellyfinItems(total, jellyfinEpisodes(start+1, min(start+limit, total))...)
	}
}

func TestJellyfinReadsEveryPageOfALargeLibrary(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(start, limit int) string{
		"in pages":            jellyfinPages(2250),
		"with paging ignored": func(int, int) string { return jellyfinItems(2250, jellyfinEpisodes(1, 2250)...) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := jellyfinEpisodesRead(t, jellyfinWithEpisodes(t, answer))
			if err != nil || len(got) != 2250 {
				t.Errorf("got %d episodes, %v", len(got), err)
			}
		})
	}
}

func TestJellyfinStartsAgainWhenALibraryChangesWhileItIsRead(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ before, after int }{
		"episodes added":   {before: 1990, after: 2010},
		"episodes removed": {before: 2250, after: 2001},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var started atomic.Bool
			got, err := jellyfinEpisodesRead(t, jellyfinWithEpisodes(t, func(start, limit int) string {
				if start == 0 && !started.Swap(true) {
					return jellyfinPages(c.before)(start, limit)
				}
				return jellyfinPages(c.after)(start, limit)
			}))
			if err != nil || len(got) != c.after {
				t.Errorf("got %d episodes, %v, want %d", len(got), err, c.after)
			}
		})
	}
}

func TestJellyfinReportsAnIncompleteHistoryAsUnreadable(t *testing.T) {
	t.Parallel()
	var total atomic.Int64
	for name, answer := range map[string]func(start, limit int) string{
		"a short first page": func(int, int) string { return jellyfinItems(2250, jellyfinEpisodes(1, 750)...) },
		"a short last page": func(start, limit int) string {
			return jellyfinItems(2250, jellyfinEpisodes(start+1, min(start+limit, 2249))...)
		},
		"the same page repeated": func(int, int) string { return jellyfinItems(2000, jellyfinEpisodes(1, 1000)...) },
		"a total that never settles": func(start, limit int) string {
			return jellyfinPages(5000+int(total.Add(1)))(start, limit)
		},
		"an absurd total": func(start, limit int) string {
			return jellyfinItems(9223372036854775807, jellyfinEpisodes(start+1, start+limit)...)
		},
		"a negative total": func(int, int) string { return jellyfinItems(-1) },
		"no watched state": func(int, int) string { return jellyfinItems(1, jellyfinEpisode(1, jellyfinItem{"UserData": nil})) },
		"another type of item": func(int, int) string {
			return jellyfinItems(1, jellyfinEpisode(1, jellyfinItem{"Type": "Season"}))
		},
		"a show the server doesn't know": func(int, int) string {
			return jellyfinItems(1, jellyfinEpisode(1, jellyfinItem{"SeriesId": "series-2"}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := jellyfinEpisodesRead(t, jellyfinWithEpisodes(t, answer))
			if !errors.Is(err, jellyfin.ErrNotJellyfin) {
				t.Errorf("got %d episodes, %v", len(got), err)
			}
		})
	}
}

func TestALibraryPageThatTakesLongerThanOtherRequestsMayIsStillRead(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("includeItemTypes") == "Episode" {
			time.Sleep(5500 * time.Millisecond)
		}
		_, _ = w.Write([]byte(`{"Items":[],"TotalRecordCount":0}`))
	}))
	t.Cleanup(srv.Close)

	if _, err := httpadapter.NewJellyfinServer("1.2.3").Shows(context.Background(), srv.URL, recordedSignIn, "1"); err != nil {
		t.Error(err)
	}
}

func TestAnUnreachableServerSaysWhyWithoutItsQueryOrToken(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ url, reason string }{
		"proxy without its server": {jellyfinAnswering(t, 502, ""), "GET /UserViews: returned 502"},
		"nothing listening":        {plexservertest.NewUnreachable(t), "connection refused"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := httpadapter.NewJellyfinServer("1.2.3").Libraries(context.Background(), c.url, recordedSignIn)

			if err == nil || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("got %v, want the reason %q", err, c.reason)
			}
			for _, private := range []string{recordedSignIn.Token, recordedSignIn.UserID, "includeHidden"} {
				if strings.Contains(err.Error(), private) {
					t.Errorf("%v contains %q", err, private)
				}
			}
		})
	}
}
