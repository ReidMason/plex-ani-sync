package httpadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

func replaying(t *testing.T, name string) http.HandlerFunc {
	t.Helper()
	rec := recordingOf(t, "plex", name)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != rec.Request.Method || r.URL.Path != rec.Request.Path || !reflect.DeepEqual(queryOf(r), rec.Request.Query) {
			t.Errorf("sent %s %s, recorded %+v", r.Method, r.URL, rec.Request)
		}
		body := []byte(rec.Body)
		if rec.ContentType == "text/html" {
			var html string
			_ = json.Unmarshal(rec.Body, &html)
			body = []byte(html)
		}
		w.Header().Set("Content-Type", rec.ContentType)
		w.WriteHeader(rec.Status)
		_, _ = w.Write(body)
	}
}

// plexMarking answers a mark as played or unplayed with one response and the read that follows with another.
func plexMarking(t *testing.T, mark, read http.HandlerFunc) media.Connection {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/:/scrobble" || r.URL.Path == "/:/unscrobble" {
			mark(w, r)
			return
		}
		read(w, r)
	}))
	t.Cleanup(srv.Close)
	return media.Connection{URL: srv.URL, Token: "tok"}
}

func TestMarkingAnEpisodePlayedOnPlexMatchesTheRecordingsAndReadsTheDateBack(t *testing.T) {
	t.Parallel()
	conn := plexMarking(t, replaying(t, "mark_played_again"), replaying(t, "mark_played_again_state"))

	shown, err := httpadapter.NewPlexServer().Source("client-1").MarkPlayed(context.Background(), conn, "1001")

	if err != nil || shown == nil || !shown.Equal(time.Unix(1767323077, 0)) {
		t.Errorf("shown %v, %v", shown, err)
	}
}

func TestMarkingOnPlexWithARecordedRejectedTokenIsNoAccess(t *testing.T) {
	t.Parallel()
	conn := plexMarking(t, replaying(t, "mark_played_without_access"), replaying(t, "mark_played_without_access_state"))

	_, err := httpadapter.NewPlexServer().Source("client-1").MarkPlayed(context.Background(), conn, "1001")

	if !errors.Is(err, media.ErrNoAccess) || errors.Is(err, media.ErrUnconfirmed) {
		t.Errorf("err = %v", err)
	}
}

func TestThePlayStateOfARecordedPlexEpisode(t *testing.T) {
	t.Parallel()
	playedAt := time.Unix(1767323074, 0).UTC()
	for name, want := range map[string]media.PlayState{
		"mark_played_before_state":    {},
		"mark_played_with_date_state": {Played: true, LastPlayedAt: &playedAt},
		"marked_unwatched_state":      {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conn := plexMarking(t, hangingUp, replaying(t, name))

			got, err := httpadapter.NewPlexServer().Source("client-1").PlayState(context.Background(), conn, "1001")

			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("got %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func TestAMarkPlexDidNotClearlyCarryOutIsSettledByReadingTheEpisodeBack(t *testing.T) {
	t.Parallel()
	accepted := answering(200, "")
	played, unplayed := replaying(t, "mark_played_with_date_state"), replaying(t, "mark_played_before_state")
	for name, c := range map[string]struct {
		mark, read http.HandlerFunc
		want       error
	}{
		"hung up but played":        {hangingUp, played, nil},
		"error page but played":     {answering(500, "oops"), played, nil},
		"accepted and unreadable":   {accepted, hangingUp, media.ErrUnconfirmed},
		"accepted and garbled":      {accepted, answering(200, "<html>"), media.ErrUnconfirmed},
		"accepted and refused":      {accepted, answering(401, ""), media.ErrUnconfirmed},
		"accepted and gone":         {accepted, answering(404, ""), media.ErrUnconfirmed},
		"accepted but unplayed":     {accepted, unplayed, media.ErrUnconfirmed},
		"accepted, another episode": {accepted, answering(200, `{"MediaContainer":{"size":1,"Metadata":[{"ratingKey":"7","viewCount":1}]}}`), media.ErrUnconfirmed},
		"hung up and unplayed":      {hangingUp, unplayed, media.ErrUnconfirmed},
		"hung up and unreadable":    {hangingUp, hangingUp, media.ErrUnconfirmed},
		"error page and unreadable": {answering(500, ""), answering(500, ""), media.ErrUnconfirmed},
		"error page and unplayed":   {answering(500, ""), unplayed, media.ErrUnconfirmed},
		"timed out and unplayed":    {answering(408, ""), unplayed, media.ErrUnconfirmed},
		"redirected and unplayed":   {answering(302, ""), unplayed, media.ErrUnconfirmed},
		"hung up and gone":          {hangingUp, answering(404, ""), media.ErrUnconfirmed},
		"error page and gone":       {answering(500, ""), answering(404, ""), media.ErrUnconfirmed},
		"refused and unplayed":      {answering(400, ""), unplayed, plex.ErrNotPlexServer},
		"refused and unreadable":    {answering(400, ""), hangingUp, media.ErrUnconfirmed},
		"unknown to the server":     {answering(404, ""), answering(404, ""), media.ErrItemGone},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := httpadapter.NewPlexServer().Source("client-1").MarkPlayed(context.Background(), plexMarking(t, c.mark, c.read), "1001")

			if !errors.Is(err, c.want) || (c.want != media.ErrUnconfirmed && errors.Is(err, media.ErrUnconfirmed)) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			if c.want == nil && (got == nil || !got.Equal(time.Unix(1767323074, 0))) {
				t.Errorf("shown %v", got)
			}
		})
	}
}

func TestAMarkPlexNeverAnswersIsNotSentAgainOnAConnectionInUse(t *testing.T) {
	t.Parallel()
	var marks atomic.Int32
	conn := plexMarking(t, func(http.ResponseWriter, *http.Request) {
		marks.Add(1)
		panic(http.ErrAbortHandler)
	}, replaying(t, "mark_played_before_state"))
	source := httpadapter.NewPlexServer().Source("client-1")
	if _, err := source.PlayState(context.Background(), conn, "1001"); err != nil {
		t.Fatal(err)
	}

	_, err := source.MarkPlayed(context.Background(), conn, "1001")

	if !errors.Is(err, media.ErrUnconfirmed) || marks.Load() != 1 {
		t.Errorf("err = %v after %d marks, want 1", err, marks.Load())
	}
}

func TestTheFakePlexAnswersTheRecordedMarksLikeTheRealOne(t *testing.T) {
	t.Parallel()
	srv := plexservertest.New(t)
	srv.AddLibrary("2", "show", "Anime")
	srv.AddEpisode("2", plexservertest.Episode{Show: "Show 1", Season: 1, Number: 2, Title: "Episode 1"})
	clock := time.Unix(1767323074, 0)
	srv.SetClock(func() time.Time { return clock })
	const key = "2-episode-0"
	for _, step := range []struct {
		recording string
		allowed   bool
	}{{"mark_played_without_access", false}, {"mark_played_with_date", true}, {"mark_played_again", true}} {
		if step.allowed {
			srv.Allow("tok")
		}
		rec, state := recordingOf(t, "plex", step.recording), recordingOf(t, "plex", step.recording+"_state")
		query := url.Values{}
		for name, value := range rec.Request.Query {
			query.Set(name, value)
		}
		query.Set("key", key)
		req, _ := http.NewRequest(rec.Request.Method, srv.URL+rec.Request.Path+"?"+query.Encode(), nil)
		req.Header.Set("X-Plex-Token", "tok")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()

		var want struct {
			MediaContainer struct {
				Metadata []struct {
					ViewCount    int   `json:"viewCount"`
					LastViewedAt int64 `json:"lastViewedAt"`
				}
			}
		}
		if err := json.Unmarshal(state.Body, &want); err != nil {
			t.Fatal(err)
		}
		recorded := want.MediaContainer.Metadata[0]
		got := srv.PlaysOf(key)
		if resp.StatusCode != rec.Status || resp.Header.Get("Content-Type") != rec.ContentType || got.Count != recorded.ViewCount || (got.Count > 0 && got.Last.Unix() != recorded.LastViewedAt) {
			t.Errorf("%s: status %d, plays %+v, recorded %d, %+v", step.recording, resp.StatusCode, got, rec.Status, recorded)
		}
		if step.recording == "mark_played_with_date" {
			clock = clock.Add(3 * time.Second)
		}
	}
}
