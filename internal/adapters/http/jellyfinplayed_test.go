package httpadapter_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

func queryOf(r *http.Request) map[string]string {
	out := map[string]string{}
	for name := range r.URL.Query() {
		out[name] = r.URL.Query().Get(name)
	}
	return out
}

func TestMarkingAnEpisodePlayedOnJellyfinMatchesTheRecordings(t *testing.T) {
	t.Parallel()
	recordedDate := time.Date(2020, 5, 6, 7, 8, 9, 123456700, time.UTC)
	inAnotherZone := recordedDate.In(time.FixedZone("", 2*60*60))
	for name, c := range map[string]struct {
		item string
		date *time.Time
		want time.Time
	}{
		"mark_played_past_date":        {"0000000000000000000000000000000e", &inAnotherZone, recordedDate},
		"mark_played_several_episodes": {"0000000000000000000000000000000f", &recordedDate, recordedDate},
		"mark_played_no_date":          {"00000000000000000000000000000103", nil, time.Date(2026, 1, 2, 3, 4, 5, 200594900, time.UTC)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := jellyfinRecordingOf(t, name)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != rec.Request.Method || r.URL.Path != rec.Request.Path || !reflect.DeepEqual(queryOf(r), rec.Request.Query) {
					t.Errorf("sent %s %s, recorded %+v", r.Method, r.URL, rec.Request)
				}
				_, _ = w.Write(rec.Body)
			}))
			t.Cleanup(srv.Close)

			shown, err := httpadapter.NewJellyfinServer("1.2.3").MarkPlayed(context.Background(), srv.URL, recordedSignIn, c.item, c.date)

			if err != nil || shown == nil || !shown.Equal(c.want) {
				t.Errorf("shown %v, %v, want %s", shown, err, c.want)
			}
		})
	}
}

func TestMarkingWithTheRecordedRevokedTokenIsARejectedSignIn(t *testing.T) {
	t.Parallel()
	url := replayJellyfinReads(t, "mark_played_revoked_token")
	date := time.Date(2020, 5, 6, 7, 8, 9, 123456700, time.UTC)

	_, err := httpadapter.NewJellyfinServer("1.2.3").MarkPlayed(context.Background(), url, recordedSignIn, "00000000000000000000000000000104", &date)

	if !errors.Is(err, jellyfin.ErrSignInRejected) {
		t.Errorf("err = %v", err)
	}
}

// jellyfinMarking answers a mark with one response and the read that follows with another.
func jellyfinMarking(t *testing.T, mark, read http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mark(w, r)
			return
		}
		if (r.URL.Path != "/Items" || !reflect.DeepEqual(r.URL.Query(), url.Values{"userId": {recordedSignIn.UserID}, "ids": {"item-1"}, "enableUserData": {"true"}})) {
			t.Errorf("read back with %s", r.URL)
		}
		read(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func answering(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func hangingUp(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }

func TestAMarkJellyfinGaveNoClearAnswerToIsSettledByReadingTheEpisodeBack(t *testing.T) {
	t.Parallel()
	recorded := func(name string) http.HandlerFunc {
		body := string(jellyfinRecordingOf(t, name).Body)
		return answering(200, strings.ReplaceAll(body, "0000000000000000000000000000000e", "item-1"))
	}
	played := recorded("mark_played_past_date_state")
	unplayed := answering(200, `{"Items":[{"Id":"item-1","Type":"Episode","UserData":{"Played":false}}],"TotalRecordCount":1}`)
	gone := answering(200, `{"Items":[],"TotalRecordCount":0}`)
	shown := time.Date(2020, 5, 6, 7, 8, 9, 123456700, time.UTC)
	for name, c := range map[string]struct {
		mark, read http.HandlerFunc
		want       error
	}{
		"hung up but played":          {hangingUp, played, nil},
		"error page but played":       {answering(500, "Error processing request."), played, nil},
		"unreadable but played":       {answering(200, "<html>"), played, nil},
		"not marked but played":       {answering(200, `{"Played":false}`), played, nil},
		"hung up and unplayed":        {hangingUp, unplayed, media.ErrUnconfirmed},
		"hung up and unreadable":      {hangingUp, hangingUp, media.ErrUnconfirmed},
		"error page and unreadable":   {answering(500, ""), answering(500, ""), media.ErrUnconfirmed},
		"error page and unplayed":     {answering(500, ""), unplayed, media.ErrUnconfirmed},
		"timed out and unplayed":      {answering(408, ""), unplayed, media.ErrUnconfirmed},
		"redirected and unplayed":     {answering(302, ""), unplayed, media.ErrUnconfirmed},
		"answered 200 but unplayed":   {answering(200, `{"Played":false}`), unplayed, media.ErrUnconfirmed},
		"unreadable and unplayed":     {answering(200, "<html>"), unplayed, media.ErrUnconfirmed},
		"hung up and gone":            {hangingUp, gone, media.ErrUnconfirmed},
		"error page and gone":         {answering(500, ""), gone, media.ErrUnconfirmed},
		"refused and unplayed":        {answering(400, ""), unplayed, jellyfin.ErrNotJellyfin},
		"refused and unreadable":      {answering(400, ""), hangingUp, media.ErrUnconfirmed},
		"unknown to the server":       {answering(404, ""), gone, media.ErrItemGone},
		"refused, so never read back": {answering(403, ""), hangingUp, media.ErrNoAccess},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := httpadapter.NewJellyfinServer("1.2.3").MarkPlayed(context.Background(), jellyfinMarking(t, c.mark, c.read), recordedSignIn, "item-1", nil)

			if !errors.Is(err, c.want) || (c.want != media.ErrUnconfirmed && errors.Is(err, media.ErrUnconfirmed)) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			if c.want == nil && (got == nil || !got.Equal(shown)) {
				t.Errorf("shown %v, want %s", got, shown)
			}
		})
	}
}

func TestMarkingOnAServerNothingListensOnIsUnconfirmed(t *testing.T) {
	t.Parallel()

	_, err := httpadapter.NewJellyfinServer("1.2.3").MarkPlayed(context.Background(), plexservertest.NewUnreachable(t), recordedSignIn, "item-1", nil)

	if !errors.Is(err, media.ErrUnconfirmed) || !errors.Is(err, media.ErrUnreachable) {
		t.Errorf("err = %v", err)
	}
}
