package server_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
)

type backup struct {
	ID      int64     `json:"id"`
	MadeAt  time.Time `json:"madeAt"`
	Trigger string    `json:"trigger"`
	Origin  struct {
		Kind    string `json:"kind"`
		Address string `json:"address"`
	} `json:"origin"`
	Items            int    `json:"items"`
	IncompleteReason string `json:"incompleteReason"`
}

type failedTracker struct {
	Kind     string `json:"kind"`
	Username string `json:"username"`
	Reason   string `json:"reason"`
}

type failedBackup struct {
	unavailableMediaSource
	Reason string `json:"reason"`
}

type madeBackups struct {
	Backups     []backup        `json:"backups"`
	Unavailable []failedBackup  `json:"unavailableMediaSources"`
	Trackers    []failedTracker `json:"failedTrackers"`
	Error       string          `json:"error"`
}

type backupStatus struct {
	Run *struct {
		StartedAt     time.Time `json:"startedAt"`
		MediaSourceID *int64    `json:"mediaSourceId"`
		Tracker       *string   `json:"tracker"`
	} `json:"run"`
	Unavailable []failedBackup  `json:"unavailableMediaSources"`
	Trackers    []failedTracker `json:"failedTrackers"`
}

// backUp passes the time AniList requests are spaced by.
func (b *browser) backUp(body map[string]any) (int, madeBackups) {
	b.t.Helper()
	answered := make(chan struct{})
	defer close(answered)
	go b.app.clock.RunUntil(answered)
	status, raw := b.postJSON("/api/backups", body)
	var out madeBackups
	_ = json.Unmarshal(raw, &out)
	return status, out
}

func (b *browser) mustBackUpAll() madeBackups {
	b.t.Helper()
	status, made := b.backUp(map[string]any{})
	if status != http.StatusOK || made.Backups == nil || made.Unavailable == nil || made.Trackers == nil {
		b.t.Fatalf("backing up: status %d %+v", status, made)
	}
	return made
}

func readJSON[T any](b *browser, path string) T {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+path)
	defer resp.Body.Close()
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
		b.t.Fatalf("GET %s: status %d, %v", path, resp.StatusCode, err)
	}
	return out
}

func (b *browser) backups() []backup { b.t.Helper(); return readJSON[[]backup](b, "/api/backups") }

func (b *browser) backupStatus() backupStatus {
	b.t.Helper()
	return readJSON[backupStatus](b, "/api/backups/status")
}

func (b *browser) deleteBackup(id int64) int {
	b.t.Helper()
	resp := b.do(http.MethodDelete, b.app.URL+"/api/backups/"+strconv.FormatInt(id, 10))
	resp.Body.Close()
	return resp.StatusCode
}

// backupContents decrypts every compressed document in the database, so it also finds any that no Backup in the list refers to.
func (p *app) backupContents(t *testing.T) []string {
	t.Helper()
	box, err := secretbox.New(p.key)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, p.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	rows, _ := conn.Query(ctx, `SELECT table_name, column_name FROM information_schema.columns WHERE table_schema = 'public' AND data_type = 'bytea'`)
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Table, Column string }])
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range columns {
		rows, _ := conn.Query(ctx, fmt.Sprintf("SELECT %s FROM %s ORDER BY ctid", pgx.Identifier{c.Column}.Sanitize(), pgx.Identifier{c.Table}.Sanitize()))
		values, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
		if err != nil {
			t.Fatal(err)
		}
		for _, sealed := range values {
			packed, err := box.Open(sealed)
			if err != nil {
				continue
			}
			if unpacked, err := gzip.NewReader(bytes.NewReader(packed)); err == nil {
				raw, err := io.ReadAll(unpacked)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, string(raw))
			}
		}
	}
	return out
}

func (p *app) onlyBackupContents(t *testing.T) string {
	t.Helper()
	contents := p.backupContents(t)
	if len(contents) != 1 {
		t.Fatalf("%d documents stored, want 1", len(contents))
	}
	return contents[0]
}

func assertDocument(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("document\n%s\nwant\n%s", got, want)
	}
}

// lastPlayed has each item's last played date, or "" for none.
func lastPlayed(t *testing.T, document string) map[string]string {
	t.Helper()
	var doc struct {
		MediaSource struct {
			Libraries []struct {
				Shows []struct {
					Items []struct {
						ItemID       string
						LastPlayedAt string
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(document), &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, library := range doc.MediaSource.Libraries {
		for _, show := range library.Shows {
			for _, item := range show.Items {
				out[item.ItemID] = item.LastPlayedAt
			}
		}
	}
	return out
}

func TestABackupOfPlexHoldsTheWatchedStateOfEveryShowLibrary(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	srv.SetMachineIdentifier(func(string) string { return "machine-1" })
	srv.AddLibrary("1", "movie", "Films")
	srv.AddLibrary("9", "show", "Drama")
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77", "tmdb://5")
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "Mini Anime"})
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "The Journey's End", ViewCount: 2, LastViewedAt: 1767323051, ViewOffset: 300000, GUIDs: []string{"tvdb://1", "imdb://tt1"}, File: "/tv/two-in-one.mkv"})
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 2, Title: "Magic", LastViewedAt: 1767323047, ViewOffset: 1500, File: "/tv/two-in-one.mkv"})
	srv.AddEpisode("9", plexservertest.Episode{Show: "Lost", Season: 1, WithoutNumber: true, Title: "Recap", ViewCount: 1, WithoutFile: true})
	selectAnime(b, srv)

	made := b.mustBackUpAll()

	if len(made.Backups) != 1 || made.Backups[0].Items != 4 {
		t.Errorf("made %+v, want one of 4 episodes", made)
	}
	assertDocument(t, p.onlyBackupContents(t), `{
		"format": "plex-ani-sync-backup", "version": 1, "madeAt": "2026-01-01T00:00:00Z",
		"origin": {"kind": "plex", "address": "`+srv.URL+`", "identity": "plex:machine-1", "accountId": "5001"},
		"mediaSource": {"libraries": [
			{"key": "2", "title": "Anime", "shows": [{"title": "Frieren", "externalIds": {"tvdb": "77", "tmdb": "5"}, "items": [
				{"itemId": "2-episode-0", "season": 0, "number": 1, "title": "Mini Anime", "files": ["`+srv.DefaultFile("2-episode-0")+`"], "watched": false, "playCount": 0, "resumePositionMs": 0},
				{"itemId": "2-episode-1", "season": 1, "number": 1, "title": "The Journey's End", "externalIds": {"tvdb": "1", "imdb": "tt1"}, "files": ["/tv/two-in-one.mkv"],
					"watched": true, "lastPlayedAt": "2026-01-02T03:04:11Z", "playCount": 2, "resumePositionMs": 300000},
				{"itemId": "2-episode-2", "season": 1, "number": 2, "title": "Magic", "files": ["/tv/two-in-one.mkv"],
					"watched": false, "lastPlayedAt": "2026-01-02T03:04:07Z", "playCount": 0, "resumePositionMs": 1500}
			]}]},
			{"key": "9", "title": "Drama", "shows": [{"title": "Lost", "items": [
				{"itemId": "9-episode-0", "season": 1, "title": "Recap", "watched": true, "playCount": 1, "resumePositionMs": 0}
			]}]}
		]}
	}`)
}

func TestABackupOfJellyfinHoldsTheWatchedStateOfEveryShowLibrary(t *testing.T) {
	t.Parallel()
	p, b, srv := jellyfinOnly(t)
	srv.AddLibrary("films", "movies", "Films")
	srv.AddLibrary("drama", "tvshows", "Drama")
	srv.HideLibrary("drama")
	srv.AddLibraryOver("again", "Anime again", jellyfinAnime)
	by := func(at time.Time) map[string]time.Time { return map[string]time.Time{"alice": at} }
	started := time.Date(2026, 1, 2, 3, 4, 5, 973474300, time.UTC)
	srv.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "Mini Anime"})
	srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 5, NumberEnd: 6, Title: "Phantoms / Hero", PlayedBy: playedByAlice(3), PlayCounts: map[string]int{"alice": 2}, ProviderIDs: map[string]string{"Tvdb": "5", "Tmdb": "50"}})
	srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 7, Title: "Magic", StartedBy: by(started), ResumePositions: map[string]time.Duration{"alice": 400 * time.Second}})
	srv.AddEpisode("drama", jellyfinservertest.Episode{Show: "Lost", WithoutSeason: true, WithoutNumber: true, Title: "Recap", PlayedBy: by(time.Time{}), WithoutPath: true})
	b.mustAddJellyfin(srv)

	made := b.mustBackUpAll()

	if len(made.Backups) != 1 || made.Backups[0].Items != 5 {
		t.Errorf("made %+v, want one of 5 episodes", made)
	}
	document := p.onlyBackupContents(t)
	identity := jellyfinIdentity(t, document)
	assertDocument(t, document, `{
		"format": "plex-ani-sync-backup", "version": 1, "madeAt": "2026-01-01T00:00:00Z",
		"origin": {"kind": "jellyfin", "address": "`+srv.URL+`", "identity": "`+identity+`"},
		"mediaSource": {"libraries": [
			{"key": "anime-library", "title": "Anime", "shows": [{"title": "Frieren", "externalIds": {"tvdb": "77"}, "items": [
				{"itemId": "anime-library-episode-0", "season": 0, "number": 1, "title": "Mini Anime", "files": ["`+srv.DefaultPath("anime-library-episode-0")+`"], "watched": false, "playCount": 0, "resumePositionMs": 0},
				{"itemId": "anime-library-episode-1", "season": 1, "number": 5, "lastNumber": 6, "title": "Phantoms / Hero", "externalIds": {"tvdb": "5", "tmdb": "50"}, "files": ["`+srv.DefaultPath("anime-library-episode-1")+`"],
					"watched": true, "lastPlayedAt": "2025-12-29T00:00:00Z", "playCount": 2, "resumePositionMs": 0},
				{"itemId": "anime-library-episode-2", "season": 1, "number": 7, "title": "Magic", "files": ["`+srv.DefaultPath("anime-library-episode-2")+`"],
					"watched": false, "lastPlayedAt": "2026-01-02T03:04:05.9734743Z", "playCount": 1, "resumePositionMs": 400000}
			]}]},
			{"key": "drama", "title": "Drama", "shows": [{"title": "Lost", "items": [
				{"itemId": "drama-episode-0", "season": 0, "title": "Recap", "watched": true, "playCount": 1, "resumePositionMs": 0}
			]}]},
			{"key": "again", "title": "Anime again", "shows": []}
		]}
	}`)
}

func TestABackupOfJellyfinHoldsTheFileOfEveryVersion(t *testing.T) {
	t.Parallel()
	p, b, srv := jellyfinOnly(t)
	const episodes = 150
	for n := 1; n <= episodes; n++ {
		srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: n, Title: "x",
			Path: fmt.Sprintf("/tv/%d - b.mkv", n), OtherVersions: []string{fmt.Sprintf("/tv/%d - c.mkv", n), fmt.Sprintf("/tv/%d - a.mkv", n)}})
	}
	b.mustAddJellyfin(srv)

	b.mustBackUpAll()

	var doc struct {
		MediaSource struct {
			Libraries []struct {
				Shows []struct {
					Items []struct {
						Number int
						Files  []string
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(p.onlyBackupContents(t)), &doc); err != nil {
		t.Fatal(err)
	}
	items := doc.MediaSource.Libraries[0].Shows[0].Items
	if len(items) != episodes {
		t.Fatalf("%d items, want %d", len(items), episodes)
	}
	for _, item := range items {
		n := item.Number
		want := []string{fmt.Sprintf("/tv/%d - b.mkv", n), fmt.Sprintf("/tv/%d - a.mkv", n), fmt.Sprintf("/tv/%d - c.mkv", n)}
		if !slices.Equal(item.Files, want) {
			t.Errorf("files = %q, want %q", item.Files, want)
		}
	}
	for _, r := range srv.Requests() {
		if len(r.URL) > 4096 {
			t.Errorf("a URL of %d bytes", len(r.URL))
		}
	}
}

func jellyfinIdentity(t *testing.T, document string) string {
	t.Helper()
	var doc struct{ Origin struct{ Identity string } }
	_ = json.Unmarshal([]byte(document), &doc)
	if !strings.HasPrefix(doc.Origin.Identity, "jellyfin:server-") || !strings.HasSuffix(doc.Origin.Identity, ":jellyfin-user-1") {
		t.Errorf("identity %q, want the server's and the user's own IDs", doc.Origin.Identity)
	}
	return doc.Origin.Identity
}

func TestABackupHoldsTheRealDatesOfFalsePlaysOrNoneWhenNotKnown(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		playedBy map[string]time.Time
		want     string
	}{
		"known":     {playedByAlice(60), "2025-11-02T00:00:00Z"},
		"not known": {map[string]time.Time{"alice": {}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, jellyfin, plex := droppedToPlex(t, c.playedBy)
			b.mustMirror().assertCounts(t, 2, 0, 0)
			b.removeServer(jellyfin.URL)
			p.clock.Advance(time.Hour)
			playedAgain := p.clock.Now()
			plex.PlayAt(plexItem(1), playedAgain)

			b.backUp(map[string]any{"mediaSourceId": b.mediaSources()[0].ID})

			want := map[string]string{plexItem(0): c.want, plexItem(1): playedAgain.Format(time.RFC3339), plexItem(2): ""}
			if got := lastPlayed(t, p.onlyBackupContents(t)); !maps.Equal(got, want) {
				t.Errorf("last played %v, want %v", got, want)
			}
		})
	}
}

func TestABackupReadsTheServerAfreshRatherThanCachedShows(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, nil)
	selectFrierenOn(b, srv)
	b.anime()
	srv.PlayAt(plexItem(0), playedDaysAgo(1))

	b.mustBackUpAll()

	if got := lastPlayed(t, p.onlyBackupContents(t))[plexItem(0)]; got != "2025-12-31T00:00:00Z" {
		t.Errorf("last played %q, want the play made since the Shows were cached", got)
	}
	if _, shows := b.anime(); shows[0].Seasons[0].Episodes[0].Watched {
		t.Error("the Backup changed the cached Shows")
	}
}

func TestAnUnavailableMediaSourceIsReportedWithItsReasonAndDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail        func(*app, *plexservertest.Server)
		reason      string
		needsSignIn bool
	}{
		"down":              {func(_ *app, s *plexservertest.Server) { s.SetDown(true) }, "It could not be reached", false},
		"one Library fails": {func(_ *app, s *plexservertest.Server) { s.AddLibrary("9", "show", "Drama"); s.FailLibrary("9") }, "Its answer could not be read", false},
		"garbled":           {func(_ *app, s *plexservertest.Server) { s.Garble() }, "Its answer could not be read", false},
		"without an ID":     {func(_ *app, s *plexservertest.Server) { forgetIdentity(s) }, "Its answer could not be read", false},
		"no access":         {func(_ *app, s *plexservertest.Server) { s.Forbid("tok-a") }, "It refused access to its libraries", false},
		"no episodes":       {func(_ *app, s *plexservertest.Server) { s.RemoveLibrary("2") }, "It has no episodes to back up", false},
		"sign-in expired": {func(p *app, s *plexservertest.Server) {
			p.tv.RevokeToken("tok-a")
			s.Reject("tok-a")
		}, "Its sign-in no longer works", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startApp(t)
			b, failing := animeSetup(t, p)
			addEpisodes(failing, "Frieren", 1, 1, 2, played(1))
			failingSource := b.mustAdd(failing.URL)
			working := newJellyfinWithAnime(t)
			addJellyfinEpisodes(working, "Frieren", "77", 1, 3, playedByAlice(1))
			b.mustAddJellyfin(working)
			c.fail(p, failing)

			made := b.mustBackUpAll()

			if len(made.Backups) != 1 || made.Backups[0].Origin.Address != working.URL {
				t.Errorf("made %+v, want only the working server's", made.Backups)
			}
			failingSource.NeedsSignIn = c.needsSignIn
			want := []failedBackup{{failingSource, c.reason}}
			if !reflect.DeepEqual(made.Unavailable, want) {
				t.Errorf("unavailable %+v, want %+v", made.Unavailable, want)
			}
			if got := b.backupStatus().Unavailable; !reflect.DeepEqual(got, want) {
				t.Errorf("unavailable after a reload %+v, want %+v", got, want)
			}
			if listed := b.backups(); len(listed) != 1 || len(p.backupContents(t)) != 1 {
				t.Errorf("listed %+v, want nothing saved for the unavailable server", listed)
			}
		})
	}
}

func TestAFailedBackupIsReportedUntilThatMediaSourceIsBackedUpOrRemoved(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 1, nil)
	addEpisodes(second, "Frieren", 1, 1, 1, nil)
	firstSource, secondSource := b.mustAdd(first.URL), b.mustAdd(second.URL)
	first.SetDown(true)
	second.SetDown(true)
	b.mustBackUpAll()
	reported := func() []string {
		var urls []string
		for _, u := range b.backupStatus().Unavailable {
			urls = append(urls, u.URL)
		}
		return urls
	}
	if got := reported(); !slices.Equal(got, []string{first.URL, second.URL}) {
		t.Errorf("reported %v, want both", got)
	}
	first.SetDown(false)

	b.backUp(map[string]any{"mediaSourceId": firstSource.ID})
	if got := reported(); !slices.Equal(got, []string{second.URL}) {
		t.Errorf("reported %v once the first was backed up, want the second", got)
	}
	b.removeMediaSource(secondSource.ID)
	if got := reported(); got != nil {
		t.Errorf("reported %v once the second was removed", got)
	}
}

func TestBackupsAreListedNewestFirstAndKeptOnceTheirMediaSourceIsRemoved(t *testing.T) {
	t.Parallel()
	p, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 2, played(1))
	addEpisodes(second, "Bleach", 1, 1, 3, nil)
	firstSource, secondSource := b.mustAdd(first.URL), b.mustAdd(second.URL)
	if got := b.backups(); got == nil || len(got) != 0 {
		t.Errorf("listed %+v before any was made, want an empty list", got)
	}

	b.backUp(map[string]any{"mediaSourceId": secondSource.ID})
	p.clock.Advance(time.Hour)
	_, made := b.backUp(map[string]any{"mediaSourceId": firstSource.ID})
	b.removeMediaSource(firstSource.ID)
	b.removeMediaSource(secondSource.ID)

	listed := b.backups()
	if len(listed) != 2 || !reflect.DeepEqual(listed[:1], made.Backups) {
		t.Fatalf("listed %+v, want the one just made first: %+v", listed, made)
	}
	for i, want := range []struct {
		url    string
		items  int
		madeAt time.Time
	}{{first.URL, 2, testStart.Add(time.Hour)}, {second.URL, 3, testStart}} {
		got := listed[i]
		if got.Origin.Address != want.url || got.Origin.Kind != "plex" || got.Items != want.items || !got.MadeAt.Equal(want.madeAt) || got.Trigger != "manual" {
			t.Errorf("backup %d is %+v, want %+v made by hand", i, got, want)
		}
	}
}

func TestADeletedBackupIsGoneAndTheOthersStay(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, nil)
	b.mustAdd(srv.URL)
	deleted := b.mustBackUpAll().Backups[0]
	kept := b.mustBackUpAll().Backups[0]

	first, again := b.deleteBackup(deleted.ID), b.deleteBackup(deleted.ID)

	if first != http.StatusNoContent || again != http.StatusNotFound {
		t.Errorf("deleting: status %d, then %d", first, again)
	}
	if listed := b.backups(); len(listed) != 1 || listed[0].ID != kept.ID {
		t.Errorf("listed %+v, want only %d", listed, kept.ID)
	}
	if got := len(p.backupContents(t)); got != 1 {
		t.Errorf("%d documents still stored, want 1", got)
	}
}

func TestBackupContentsAreEncryptedAndHoldNoCredentials(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, plex := animeSetup(t, p)
	const private = "An Episode Nobody Should See"
	addEpisodes(plex, "Frieren", 1, 1, 1, titled(private))
	b.mustAdd(plex.URL)
	jellyfin := newJellyfinWithAnime(t)
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: private})
	b.mustAddJellyfin(jellyfin)
	b.mustBackUpAll()

	assertNotStored(t, p.dbURL, []byte(private))
	assertNotStored(t, p.dbURL, []byte(`"format"`))
	secrets := append(jellyfin.IssuedTokens(), "tok-a", jellyfinPassword)
	for _, s := range jellyfin.Sessions() {
		secrets = append(secrets, s.DeviceID)
	}
	contents := p.backupContents(t)
	if len(contents) != 2 {
		t.Fatalf("%d documents, want 2", len(contents))
	}
	for _, secret := range secrets {
		for _, document := range contents {
			if !strings.Contains(document, private) || strings.Contains(document, secret) {
				t.Errorf("document %s holds %q or lacks the episode", document, secret)
			}
		}
	}
	for _, token := range append(jellyfin.IssuedTokens(), "tok-a") {
		assertNotStored(t, p.dbURL, []byte(token))
	}
}

func TestAnotherUserCanNeitherSeeMakeNorDeleteAUsersBackups(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, nil)
	src := alice.mustAdd(srv.URL)
	made := alice.mustBackUpAll().Backups[0]
	srv.SetDown(true)
	alice.mustBackUpAll()
	bob := p.signedIn("sub-bob", "Bob")

	madeStatus, _ := bob.backUp(map[string]any{"mediaSourceId": src.ID})
	deleted := bob.deleteBackup(made.ID)

	if seen := bob.backups(); len(seen) != 0 || madeStatus != http.StatusNotFound || deleted != http.StatusNotFound {
		t.Errorf("bob sees %+v, making: status %d, deleting: status %d", seen, madeStatus, deleted)
	}
	if got := bob.backupStatus(); got.Run != nil || len(got.Unavailable) != 0 {
		t.Errorf("bob sees %+v", got)
	}
	if listed := alice.backups(); len(listed) != 1 {
		t.Errorf("alice has %+v, want her own kept", listed)
	}
}

func TestBackupsRequireASession(t *testing.T) {
	t.Parallel()
	b := startApp(t).browser()
	for path, method := range map[string]string{"/api/backups": http.MethodGet, "/api/backups/status": http.MethodGet, "/api/backups/1": http.MethodDelete} {
		resp := b.do(method, b.app.URL+path)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s %s: status %d, want 401", method, path, resp.StatusCode)
		}
	}
	if status, _ := b.backUp(map[string]any{}); status != http.StatusUnauthorized {
		t.Errorf("making: status %d, want 401", status)
	}
}

func TestBackingUpNeedsAMediaSource(t *testing.T) {
	t.Parallel()
	b := startApp(t).signedIn("sub-alice", "Alice")

	all, allMade := b.backUp(map[string]any{})
	unknown, _ := b.backUp(map[string]any{"mediaSourceId": 99})
	invalid, _ := b.backUp(map[string]any{"mediaSourceId": "first"})

	if all != http.StatusConflict || allMade.Error != "no_media_sources" || unknown != http.StatusNotFound || invalid != http.StatusBadRequest {
		t.Errorf("without any: status %d %+v, an unknown one: %d, an invalid one: %d", all, allMade, unknown, invalid)
	}
}

func TestABackupCannotOverlapASyncOrMirrorAndIsReportedToItsUserUntilItEnds(t *testing.T) {
	t.Parallel()
	p, b, first, _ := frierenToMirror(t)
	linkedToList(p, b)
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)
	bob := p.signedIn("sub-bob", "Bob")
	assertRefused := func(during string) {
		t.Helper()
		if status, refused := b.backUp(map[string]any{}); status != http.StatusConflict || refused.Error != "sync_in_progress" {
			t.Errorf("backing up during %s: status %d %+v", during, status, refused)
		}
	}

	listArrived, releaseList := p.anilist.HoldUserLists()
	syncDone := b.syncNowInBackground(context.Background())
	<-listArrived
	assertRefused("a sync")
	releaseList()
	<-syncDone

	arrived, release := first.HoldRequests()
	planDone := make(chan int, 1)
	go func() { status, _ := b.makeMirrorPlan(); planDone <- status }()
	<-arrived
	assertRefused("a mirror")
	if got := b.backupStatus().Run; got != nil {
		t.Errorf("a mirror is reported as a backup: %+v", got)
	}
	release()
	<-planDone

	source := b.mediaSources()[0]
	arrived, release = first.HoldRequests()
	backedUp := make(chan int, 1)
	go func() { status, _ := b.backUp(map[string]any{"mediaSourceId": source.ID}); backedUp <- status }()
	<-arrived
	assertRefused("another backup")
	if run := b.backupStatus().Run; run == nil || run.MediaSourceID == nil || *run.MediaSourceID != source.ID || run.StartedAt.IsZero() {
		t.Errorf("reported %+v, want a backup of %d", run, source.ID)
	}
	bobs, mirrors := bob.backupStatus().Run, b.mirrorRunKind()
	syncStatus := <-b.syncNowInBackground(context.Background())
	planStatus, _ := b.makeMirrorPlan()
	mirrorStatus, _ := b.mirrorNow()
	release()
	if status := <-backedUp; status != http.StatusOK || syncStatus != http.StatusConflict || planStatus != http.StatusConflict || mirrorStatus != http.StatusConflict {
		t.Errorf("backup status %d, sync during it %d, mirror plan during it %d, mirror during it %d", status, syncStatus, planStatus, mirrorStatus)
	}
	if after := b.backupStatus().Run; bobs != nil || mirrors != "" || after != nil {
		t.Errorf("reported %+v to another user, %q as a mirror and %+v afterwards", bobs, mirrors, after)
	}
}

func TestLeavingThePageDoesNotStopABackup(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, nil)
	b.mustAdd(srv.URL)
	arrived, release := srv.HoldRequests()
	ctx, leave := context.WithCancel(context.Background())
	left := make(chan struct{})
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/backups", []byte(`{}`)).WithContext(ctx)); err == nil {
			resp.Body.Close()
		}
	}()
	<-arrived
	leave()
	<-left
	release()

	deadline := time.Now().Add(5 * time.Second)
	for len(b.backups()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no backup was made")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestABackupLeavesOutImpossibleValuesAServerGives(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: -1, Number: 4, Title: "Lost", ViewCount: -1, ViewOffset: -5})
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: -1, Title: "Recap", ViewCount: 1, LastViewedAt: 7258118400})
	b.mustAdd(srv.URL)

	b.mustBackUpAll()

	var doc struct {
		MediaSource struct {
			Libraries []struct {
				Shows []struct{ Items []map[string]any }
			}
		}
	}
	if err := json.Unmarshal([]byte(p.onlyBackupContents(t)), &doc); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"itemId": plexItem(0), "season": 0.0, "title": "Lost", "files": []any{srv.DefaultFile(plexItem(0))}, "watched": false, "playCount": 0.0, "resumePositionMs": 0.0},
		{"itemId": plexItem(1), "season": 1.0, "title": "Recap", "files": []any{srv.DefaultFile(plexItem(1))}, "watched": true, "playCount": 1.0, "resumePositionMs": 0.0},
	}
	if got := doc.MediaSource.Libraries[0].Shows[0].Items; !reflect.DeepEqual(got, want) {
		t.Errorf("items %v, want %v", got, want)
	}
}

func TestABackupThatCouldNotBeReadBackIsReportedRatherThanSaved(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, titled("Magic\x00"))
	b.mustAdd(srv.URL)

	made := b.mustBackUpAll()

	if len(made.Backups) != 0 || len(made.Unavailable) != 1 || made.Unavailable[0].Reason != "Its answer could not be read" {
		t.Errorf("made %+v, want it reported", made)
	}
	if got := len(p.backupContents(t)); got != 0 {
		t.Errorf("%d documents stored, want none", got)
	}
}
