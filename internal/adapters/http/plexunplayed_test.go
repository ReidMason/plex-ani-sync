package httpadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

// plexUnmarking answers a mark as unplayed with one response and the read that follows with another.
func plexUnmarking(t *testing.T, unmark, read http.HandlerFunc) media.Connection {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/:/unscrobble" {
			unmark(w, r)
			return
		}
		read(w, r)
	}))
	t.Cleanup(srv.Close)
	return media.Connection{URL: srv.URL, Token: "tok"}
}

func TestMarkingAnEpisodeUnplayedOnPlexMatchesTheRecordings(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		recording, state, item string
		want                   error
	}{
		"played":        {"mark_unplayed", "mark_unplayed_state", "1001", nil},
		"shared file":   {"shared_file_mark_unplayed", "shared_file_mark_unplayed_state", "1005", nil},
		"refused token": {"mark_unplayed_refused_token", "mark_unplayed_refused_token_state", "1001", media.ErrNoAccess},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conn := plexUnmarking(t, replaying(t, c.recording), replaying(t, c.state))

			err := httpadapter.NewPlexServer().Source("client-1").MarkUnplayed(context.Background(), conn, c.item)

			if !errors.Is(err, c.want) || errors.Is(err, media.ErrUnconfirmed) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestMarkingAnEpisodeUnplayedThatPlexNoLongerHasSaysSo(t *testing.T) {
	t.Parallel()
	conn := plexUnmarking(t, replaying(t, "mark_unplayed_missing_item"), answering(404, ""))

	err := httpadapter.NewPlexServer().Source("client-1").MarkUnplayed(context.Background(), conn, "1004")

	if !errors.Is(err, media.ErrItemGone) || errors.Is(err, media.ErrUnconfirmed) {
		t.Errorf("err = %v", err)
	}
}

func TestPlexIsOnlyTakenToHaveMarkedAnEpisodeUnplayedWhenReadingItBackShowsSo(t *testing.T) {
	t.Parallel()
	accepted := answering(200, "")
	played, unplayed := replaying(t, "mark_unplayed_before_state"), replaying(t, "mark_unplayed_state")
	for name, c := range map[string]struct {
		unmark, read http.HandlerFunc
		want         error
	}{
		"hung up but unplayed":      {hangingUp, unplayed, nil},
		"error page but unplayed":   {answering(500, "oops"), unplayed, nil},
		"accepted but still played": {accepted, played, media.ErrUnconfirmed},
		"accepted and unreadable":   {accepted, hangingUp, media.ErrUnconfirmed},
		"accepted and garbled":      {accepted, answering(200, "{}"), media.ErrUnconfirmed},
		"accepted and gone":         {accepted, answering(404, ""), media.ErrUnconfirmed},
		"hung up and played":        {hangingUp, played, media.ErrUnconfirmed},
		"error page and played":     {answering(500, ""), played, media.ErrUnconfirmed},
		"refused and played":        {answering(400, ""), played, plex.ErrNotPlexServer},
		"refused and unreadable":    {answering(400, ""), hangingUp, media.ErrUnconfirmed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := httpadapter.NewPlexServer().Source("client-1").MarkUnplayed(context.Background(), plexUnmarking(t, c.unmark, c.read), "1001")

			if !errors.Is(err, c.want) || (c.want != media.ErrUnconfirmed && errors.Is(err, media.ErrUnconfirmed)) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestMarkingUnplayedThatPlexNeverAnswersIsNotSentAgainOnAConnectionInUse(t *testing.T) {
	t.Parallel()
	var sent atomic.Int32
	conn := plexUnmarking(t, func(http.ResponseWriter, *http.Request) {
		sent.Add(1)
		panic(http.ErrAbortHandler)
	}, replaying(t, "mark_unplayed_before_state"))
	source := httpadapter.NewPlexServer().Source("client-1")
	if _, err := source.PlayState(context.Background(), conn, "1001"); err != nil {
		t.Fatal(err)
	}

	err := source.MarkUnplayed(context.Background(), conn, "1001")

	if !errors.Is(err, media.ErrUnconfirmed) || sent.Load() != 1 {
		t.Errorf("err = %v after %d requests, want 1", err, sent.Load())
	}
}

func TestTheFakePlexMarksAsUnplayedLikeTheRecordings(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		before  plexservertest.Episode
		allowed bool
	}{
		"mark_unplayed":                  {plexservertest.Episode{ViewCount: 2, LastViewedAt: 1767323051, ViewOffset: 300000}, true},
		"mark_unplayed_part_watched":     {plexservertest.Episode{LastViewedAt: 1767323051, ViewOffset: 300000}, true},
		"mark_unplayed_already_unplayed": {plexservertest.Episode{}, true},
		"mark_unplayed_refused_token":    {plexservertest.Episode{ViewCount: 2, LastViewedAt: 1767323051, ViewOffset: 300000}, false},
		"shared_file_mark_unplayed":      {plexservertest.Episode{ViewCount: 1, LastViewedAt: 1767323059, File: "/media/shared.mkv"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := plexservertest.New(t)
			srv.AddLibrary("2", "show", "Anime")
			srv.AddEpisode("2", c.before)
			srv.AddEpisode("2", c.before)
			if c.allowed {
				srv.Allow("tok")
			}

			status, contentType := sendRecorded(t, srv.URL, "plex", name, "2-episode-0")

			rec := recordingOf(t, "plex", name)
			if status != rec.Status || contentType != rec.ContentType {
				t.Errorf("status %d %s, recorded %d %s", status, contentType, rec.Status, rec.ContentType)
			}
			if got, want := srv.DetailsOf("2-episode-0"), recordedPlexDetails(t, name+"_state"); got != want {
				t.Errorf("left with %+v, recorded %+v", got, want)
			}
			other := plexservertest.Details{ViewCount: c.before.ViewCount, LastViewedAt: c.before.LastViewedAt, ViewOffset: c.before.ViewOffset}
			if got := srv.DetailsOf("2-episode-1"); got != other {
				t.Errorf("the other episode has %+v, want %+v", got, other)
			}
		})
	}
}

func sendRecorded(t *testing.T, serverURL, server, name, item string) (status int, contentType string) {
	t.Helper()
	rec := recordingOf(t, server, name)
	query := url.Values{}
	for name, value := range rec.Request.Query {
		query.Set(name, value)
	}
	query.Set("key", item)
	req, _ := http.NewRequest(rec.Request.Method, serverURL+rec.Request.Path+"?"+query.Encode(), nil)
	req.Header.Set("X-Plex-Token", "tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("Content-Type")
}

func recordedPlexDetails(t *testing.T, name string) plexservertest.Details {
	t.Helper()
	var state struct {
		MediaContainer struct{ Metadata []plexservertest.Details }
	}
	if err := json.Unmarshal(recordingOf(t, "plex", name).Body, &state); err != nil || len(state.MediaContainer.Metadata) != 1 {
		t.Fatalf("recording %s: %v", name, err)
	}
	return state.MediaContainer.Metadata[0]
}
