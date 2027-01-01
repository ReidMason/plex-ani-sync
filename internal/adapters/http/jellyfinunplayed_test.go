package httpadapter_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

func TestMarkingAnEpisodeUnplayedOnJellyfinMatchesTheRecordings(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		item string
		want error
	}{
		"mark_unplayed":                  {"00000000000000000000000000000207", nil},
		"mark_unplayed_several_episodes": {"0000000000000000000000000000020b", nil},
		"mark_unplayed_revoked_token":    {"00000000000000000000000000000205", jellyfin.ErrSignInRejected},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			url, _ := replayJellyfin(t, name)

			err := httpadapter.NewJellyfinServer("1.2.3").MarkUnplayed(context.Background(), url, recordedSignIn, c.item)

			if !errors.Is(err, c.want) || errors.Is(err, media.ErrUnconfirmed) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

// jellyfinUnmarking answers a mark as unplayed with one response and the read that follows with another.
func jellyfinUnmarking(t *testing.T, unmark, read http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			unmark(w, r)
			return
		}
		read(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestJellyfinIsOnlyTakenToHaveMarkedAnEpisodeUnplayedWhenItSaysSo(t *testing.T) {
	t.Parallel()
	const item = "00000000000000000000000000000207"
	recorded := func(name string) http.HandlerFunc {
		rec := jellyfinRecordingOf(t, name)
		return answering(rec.Status, string(rec.Body))
	}
	played, unplayed := recorded("mark_unplayed_before_state"), recorded("mark_unplayed_state")
	missing, gone := recorded("mark_unplayed_missing_item"), recorded("mark_unplayed_missing_item_state")
	withoutState := answering(200, strings.ReplaceAll(string(jellyfinRecordingOf(t, "mark_unplayed_state").Body), `"Played"`, `"Other"`))
	for name, c := range map[string]struct {
		unmark, read http.HandlerFunc
		want         error
	}{
		"hung up but unplayed":            {hangingUp, unplayed, nil},
		"error page but unplayed":         {answering(500, "Error processing request."), unplayed, nil},
		"unreadable but unplayed":         {answering(200, "<html>"), unplayed, nil},
		"without a state but unplayed":    {answering(200, "{}"), unplayed, nil},
		"without a state, read or marked": {answering(200, "{}"), withoutState, media.ErrUnconfirmed},
		"still played":                    {answering(200, `{"Played":true}`), played, media.ErrUnconfirmed},
		"hung up and played":              {hangingUp, played, media.ErrUnconfirmed},
		"hung up and unreadable":          {hangingUp, hangingUp, media.ErrUnconfirmed},
		"hung up and gone":                {hangingUp, gone, media.ErrUnconfirmed},
		"error page and played":           {answering(500, ""), played, media.ErrUnconfirmed},
		"refused and played":              {answering(400, ""), played, jellyfin.ErrNotJellyfin},
		"refused and unreadable":          {answering(400, ""), hangingUp, media.ErrUnconfirmed},
		"unknown to the server":           {missing, gone, media.ErrItemGone},
		"refused, so never read back":     {answering(403, ""), hangingUp, media.ErrNoAccess},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := httpadapter.NewJellyfinServer("1.2.3").MarkUnplayed(context.Background(), jellyfinUnmarking(t, c.unmark, c.read), recordedSignIn, item)

			if !errors.Is(err, c.want) || (c.want != media.ErrUnconfirmed && errors.Is(err, media.ErrUnconfirmed)) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestTheFakeJellyfinMarksAsUnplayedLikeTheRecordings(t *testing.T) {
	t.Parallel()
	at := map[string]time.Time{"alice": time.Date(2026, 1, 2, 3, 4, 5, 973474300, time.UTC)}
	position := map[string]time.Duration{"alice": 400 * time.Second}
	for name, before := range map[string]jellyfinservertest.Episode{
		"mark_unplayed":                  {PlayedBy: at, PlayCounts: map[string]int{"alice": 2}, ResumePositions: position},
		"mark_unplayed_again":            {},
		"mark_unplayed_part_watched":     {StartedBy: at, ResumePositions: position},
		"mark_unplayed_several_episodes": {NumberEnd: 8, PlayedBy: at},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := jellyfinRecordingOf(t, name)
			srv := jellyfinservertest.New(t)
			srv.AddUser("alice", "pw")
			srv.AddLibrary("anime", "tvshows", "Anime")
			srv.AddEpisode("anime", before)
			signIn, err := httpadapter.NewJellyfinServer("1.2.3").SignInWithPassword(context.Background(), srv.URL, "device-1", "alice", "pw")
			if err != nil {
				t.Fatal(err)
			}
			req, _ := http.NewRequest(rec.Request.Method, srv.URL+"/UserPlayedItems/anime-episode-0?userId="+signIn.UserID, nil)
			req.Header.Set("Authorization", `MediaBrowser Token="`+signIn.Token+`"`)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()

			var got, recorded map[string]any
			_ = json.NewDecoder(resp.Body).Decode(&got)
			_ = json.Unmarshal(rec.Body, &recorded)
			maps.DeleteFunc(recorded, func(field string, _ any) bool { return field == "IsFavorite" || field == "ItemId" })
			if resp.StatusCode != rec.Status || !maps.Equal(got, recorded) {
				t.Errorf("status %d %v, recorded %d %v", resp.StatusCode, got, rec.Status, recorded)
			}
		})
	}
}
