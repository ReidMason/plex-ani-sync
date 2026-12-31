package server_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
)

const jellyfinAnime = "anime-library"

func newJellyfinWithAnime(t *testing.T) *jellyfinservertest.Server {
	t.Helper()
	srv := newJellyfin(t)
	srv.AddLibrary(jellyfinAnime, "tvshows", "Anime")
	return srv
}

func (b *browser) addJellyfinAnime(srv *jellyfinservertest.Server) mediaSource {
	b.t.Helper()
	src := b.mustAddJellyfin(srv)
	if status := b.selectAnimeLibraries(src.ID, []string{jellyfinAnime}); status != http.StatusNoContent {
		b.t.Fatalf("select status %d", status)
	}
	return src
}

func playedByAlice(daysAgo int) map[string]time.Time {
	return map[string]time.Time{"alice": testStart.AddDate(0, 0, -daysAgo)}
}

func addJellyfinEpisodes(srv *jellyfinservertest.Server, show, tvdbID string, from, to int, playedBy map[string]time.Time) {
	for n := from; n <= to; n++ {
		srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: show, Season: 1, Number: n, Title: "x", PlayedBy: playedBy})
	}
	srv.SetProviderIDs(jellyfinAnime, show, map[string]string{"Tvdb": tvdbID})
}

func jellyfinOnly(t *testing.T, opts ...appOption) (*app, *browser, *jellyfinservertest.Server) {
	t.Helper()
	p := startApp(t, opts...)
	return p, p.signedIn("sub-alice", "Alice"), newJellyfinWithAnime(t)
}

func TestOnlyJellyfinLibrariesOfShowsAreOfferedAndTheChoiceIsRemembered(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddLibrary("films", "movies", "Films")
	srv.AddLibrary("songs", "music", "Songs")
	srv.AddLibrary("mixed", "", "Mixed")
	srv.AddLibrary("tv", "tvshows", "TV Shows")
	srv.HideLibrary("tv")
	src := b.mustAddJellyfin(srv)

	_, offered := b.libraries(src.ID)
	selectStatus := b.selectAnimeLibraries(src.ID, []string{"tv"})
	filmsStatus := b.selectAnimeLibraries(src.ID, []string{"films"})
	_, remembered := b.libraries(src.ID)

	if want := []library{{Key: jellyfinAnime, Title: "Anime"}, {Key: "tv", Title: "TV Shows"}}; !slices.Equal(offered, want) {
		t.Errorf("offered %+v, want %+v", offered, want)
	}
	if selectStatus != http.StatusNoContent || filmsStatus != http.StatusUnprocessableEntity {
		t.Errorf("select status %d, selecting films %d", selectStatus, filmsStatus)
	}
	if want := []library{{Key: jellyfinAnime, Title: "Anime"}, {Key: "tv", Title: "TV Shows", Selected: true}}; !slices.Equal(remembered, want) {
		t.Errorf("remembered %+v, want %+v", remembered, want)
	}
}

func TestAnotherUserCannotReadOrChooseTheLibrariesOfAJellyfinSource(t *testing.T) {
	t.Parallel()
	p, alice, srv := jellyfinOnly(t)
	bob := p.signedIn("sub-bob", "Bob")
	src := alice.mustAddJellyfin(srv)

	listStatus, _ := bob.libraries(src.ID)
	selectStatus := bob.selectAnimeLibraries(src.ID, []string{jellyfinAnime})

	if listStatus != http.StatusNotFound || selectStatus != http.StatusNotFound {
		t.Errorf("list status %d, select status %d", listStatus, selectStatus)
	}
}

func TestJellyfinWatchedStateIsThatOfTheSignedInUserAndDatesOnlyCountWhenWatched(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddUser("mallory", "pw")
	mallory := map[string]time.Time{"mallory": testStart}
	for i, e := range []jellyfinservertest.Episode{
		{PlayedBy: playedByAlice(1)},
		{PlayedBy: mallory},
		{StartedBy: playedByAlice(1)},
		{PlayedBy: map[string]time.Time{"alice": {}}},
	} {
		e.Show, e.Season, e.Number = "Frieren", 1, i+1
		srv.AddEpisode(jellyfinAnime, e)
	}
	b.addJellyfinAnime(srv)

	_, shows := b.anime()

	if len(shows) != 1 || len(shows[0].Seasons) != 1 || len(shows[0].Seasons[0].Episodes) != 4 {
		t.Fatalf("shows %+v", shows)
	}
	for i, want := range []struct {
		watched bool
		date    string
	}{{true, "2025-12-31T00:00:00Z"}, {false, ""}, {false, ""}, {true, ""}} {
		e := shows[0].Seasons[0].Episodes[i]
		date := ""
		if e.LastWatchedAt != nil {
			date = *e.LastWatchedAt
		}
		if e.Watched != want.watched || date != want.date {
			t.Errorf("episode %d watched %v on %q, want %+v", e.Number, e.Watched, date, want)
		}
	}
}

func TestJellyfinShowsAreMappedByTVDBOrTMDBID(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t, withFribb(
		datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, TMDBID: 5, Season: tvdb(1), Type: "TV"},
		datasettest.FribbEntry{AniDBID: 2, AniListID: 20, TVDBID: 88, TMDBID: 6, Season: tvdb(1), Type: "TV"},
	))
	for show, ids := range map[string]map[string]string{"By TVDB": {"Tvdb": "77"}, "By TMDB": {"Tmdb": "6"}, "By neither": {"Imdb": "tt1"}} {
		srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: show, Season: 1, Number: 1})
		srv.SetProviderIDs(jellyfinAnime, show, ids)
	}
	src := b.addJellyfinAnime(srv)

	shows := b.mappedShows()

	for title, anilistID := range map[string]int{"By TVDB": 10, "By TMDB": 20} {
		got := shows[title]
		if got.Status != "mapped" || len(got.Mappings) != 1 || got.Mappings[0].AniListID != anilistID || !slices.Equal(got.Sources, []mediaSource{src}) {
			t.Errorf("%s: %+v", title, got)
		}
	}
	if got := shows["By neither"]; got.Status != "unmapped" {
		t.Errorf("without IDs: %+v", got)
	}
}

func TestJellyfinProgressCountsEveryEpisodeAFileHoldsAndNoneWithoutAFileOrNumber(t *testing.T) {
	t.Parallel()
	p, b, srv := jellyfinOnly(t, withFourEntries)
	addJellyfinEpisodes(srv, "Current", "1", 1, 4, playedByAlice(1))
	for _, e := range []jellyfinservertest.Episode{
		{Number: 5, NumberEnd: 7},
		{Number: 8, Virtual: true},
		{Number: 9, WithoutSeason: true},
		{WithoutNumber: true},
	} {
		e.Show, e.Season, e.PlayedBy = "Current", 1, playedByAlice(1)
		srv.AddEpisode(jellyfinAnime, e)
	}
	b.addJellyfinAnime(srv)
	linkedToList(p, b)

	_, plan := b.syncNow()

	got := plan.change(10)
	if got == nil || got.Proposed != (planState{"CURRENT", 7}) || !slices.Equal(got.Runs, []seasonRun{{Season: 1, First: 1, Last: 7}}) {
		t.Fatalf("plan %+v", plan)
	}
	if got.Reason != "Not on your AniList list; 7 episodes watched" {
		t.Errorf("reason %q", got.Reason)
	}
}

func TestJellyfinShowsAndSeasonsWithOnlyUnnumberedEpisodesAreLeftOutOfMappings(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	addJellyfinEpisodes(srv, "Numbered", "1", 1, 1, nil)
	for _, e := range []jellyfinservertest.Episode{
		{Show: "Numbered", Season: 1, WithoutNumber: true},
		{Show: "Numbered", Season: 2, WithoutNumber: true},
		{Show: "Unnumbered", Season: 1, WithoutNumber: true},
		{Show: "Without seasons", Number: 1, WithoutSeason: true},
	} {
		srv.AddEpisode(jellyfinAnime, e)
	}
	b.addJellyfinAnime(srv)

	_, shows := b.anime()

	if len(shows) != 1 || shows[0].Title != "Numbered" || len(shows[0].Seasons) != 1 || len(shows[0].Seasons[0].Episodes) != 1 {
		t.Errorf("shows %+v, want only the numbered Episode", shows)
	}
}

func TestEveryEpisodeOfALargeJellyfinLibraryIsRead(t *testing.T) {
	t.Parallel()
	p, b, srv := jellyfinOnly(t, withFourEntries)
	addJellyfinEpisodes(srv, "Current", "1", 1, 1050, playedByAlice(1))
	b.addJellyfinAnime(srv)
	linkedToList(p, b)

	_, plan := b.syncNow()

	if got := plan.change(10); got == nil || got.Proposed.Progress != 1050 {
		t.Errorf("plan %+v, want 1050 episodes", plan)
	}
}

func TestTheSameShowOnPlexAndJellyfinIsOneRowAndOneChange(t *testing.T) {
	t.Parallel()
	p := startApp(t, withFribb(frierenSeasonOne))
	b, plexServer := animeSetup(t, p)
	addEpisodes(plexServer, "Frieren", 1, 1, 6, played(40))
	addEpisodes(plexServer, "Frieren", 1, 7, 8, nil)
	selectFrierenOn(b, plexServer)
	srv := newJellyfinWithAnime(t)
	addJellyfinEpisodes(srv, "Sousou no Frieren", "77", 5, 8, playedByAlice(1))
	b.addJellyfinAnime(srv)
	linkedToList(p, b)

	shows := b.mappedShows()
	_, plan := b.syncNow()

	if len(shows) != 1 || !slices.Equal(shows["Frieren"].Sources, b.mediaSources()) || len(shows["Frieren"].Sources) != 2 {
		t.Errorf("shows %+v, want one from both sources", shows)
	}
	if len(plan.Changes) != 1 || plan.Changes[0].Proposed != (planState{"CURRENT", 8}) {
		t.Errorf("changes %+v, want one with 8 episodes", plan.Changes)
	}
}

func TestAScheduledSyncAppliesJellyfinProgressWithoutAPlexAccount(t *testing.T) {
	t.Parallel()
	p, b, srv := jellyfinOnly(t, withFourEntries, withAniListCredentials())
	addJellyfinEpisodes(srv, "Current", "1", 1, 2, map[string]time.Time{"alice": testStart.Add(12 * time.Hour)})
	b.addJellyfinAnime(srv)
	authorisedOnList(p, b)
	b.setSchedule(true, "apply")

	p.advance(24 * time.Hour)
	stored := b.awaitApplied()

	list := p.anilist.List("alice_anime")
	if stored.Written != 1 || len(stored.Unavailable) != 0 || len(list) != 1 || list[0].MediaID != 10 || list[0].Progress != 2 {
		t.Errorf("stored %+v list %+v", stored, list)
	}
	if b.plexLinked() {
		t.Error("a Plex Account is linked")
	}
}

func assertOnlyUnavailable(t *testing.T, got []unavailableMediaSource, src mediaSource, needsSignIn bool) {
	t.Helper()
	src.NeedsSignIn = needsSignIn
	if !slices.Equal(got, []unavailableMediaSource{src}) {
		t.Errorf("unavailable %+v, want only %+v", got, src)
	}
}

func TestAJellyfinServerThatCannotBeReadIsUnavailableAndHoldsBackChanges(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail        func(*jellyfinservertest.Server)
		needsSignIn bool
	}{
		"down":                              {fail: func(s *jellyfinservertest.Server) { s.SetDown(true) }},
		"rejecting a revoked token":         {fail: func(s *jellyfinservertest.Server) { s.RevokeTokens() }, needsSignIn: true},
		"answering with something else":     {fail: (*jellyfinservertest.Server).Garble},
		"failing to load a Library":         {fail: func(s *jellyfinservertest.Server) { s.FailLibrary(jellyfinAnime) }},
		"returning fewer items than it has": {fail: (*jellyfinservertest.Server).LoseEpisodes},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, readable := jellyfinOnly(t, withFourEntries)
			addJellyfinEpisodes(readable, "Current", "1", 1, 2, playedByAlice(1))
			addJellyfinEpisodes(readable, "Abandoned", "3", 1, 2, playedByAlice(60))
			b.addJellyfinAnime(readable)
			failing := newJellyfinWithAnime(t)
			addJellyfinEpisodes(failing, "Abandoned", "3", 1, 2, playedByAlice(1))
			src := b.addJellyfinAnime(failing)
			linkedToList(p, b, anilisttest.ListEntry{MediaID: 30, Status: "CURRENT", Progress: 1})
			c.fail(failing)

			syncStatus, plan := b.syncNow()
			_, stored := b.storedPlan()
			listStatus, list := b.animeList()

			if syncStatus != http.StatusOK || len(plan.Changes) != 1 || plan.change(10) == nil {
				t.Errorf("sync status %d changes %+v, want only the current Show", syncStatus, plan.Changes)
			}
			if got := plan.skipped("Abandoned"); got == nil || got.Reason != "Would be marked dropped, held back until every media source can be read" {
				t.Errorf("skipped %+v", plan.Skipped)
			}
			assertOnlyUnavailable(t, plan.Unavailable, src, c.needsSignIn)
			assertOnlyUnavailable(t, stored.Unavailable, src, c.needsSignIn)
			if listStatus != http.StatusOK || !slices.Equal(titles(list.Shows), []string{"Abandoned", "Current"}) {
				t.Errorf("list status %d shows %+v", listStatus, list.Shows)
			}
			assertOnlyUnavailable(t, list.Unavailable, src, c.needsSignIn)
		})
	}
}

func TestARevokedJellyfinTokenIsNoticedEvenWhenItsShowsAreCached(t *testing.T) {
	t.Parallel()
	p, b, revoked := jellyfinOnly(t, withFourEntries)
	addJellyfinEpisodes(revoked, "Current", "1", 1, 2, playedByAlice(1))
	src := b.addJellyfinAnime(revoked)
	other := newJellyfinWithAnime(t)
	addJellyfinEpisodes(other, "Elsewhere", "4", 1, 2, playedByAlice(1))
	b.addJellyfinAnime(other)
	linkedToList(p, b)
	b.syncNow()

	revoked.RevokeTokens()
	_, plan := b.syncNow()

	assertOnlyUnavailable(t, plan.Unavailable, src, true)
	if len(plan.Changes) != 1 || plan.change(40) == nil {
		t.Errorf("changes %+v, want only those from the other server", plan.Changes)
	}
}

func TestASyncFailsWhenTheOnlyJellyfinServerIsUnavailable(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail   func(*jellyfinservertest.Server)
		status int
		code   string
	}{
		"down":                          {func(s *jellyfinservertest.Server) { s.SetDown(true) }, http.StatusBadGateway, "unreachable"},
		"rejecting a revoked token":     {func(s *jellyfinservertest.Server) { s.RevokeTokens() }, http.StatusForbidden, "no_access"},
		"answering with something else": {(*jellyfinservertest.Server).Garble, http.StatusUnprocessableEntity, "not_jellyfin_server"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, srv := jellyfinOnly(t, withFourEntries)
			addJellyfinEpisodes(srv, "Current", "1", 1, 2, playedByAlice(1))
			b.addJellyfinAnime(srv)
			linkedToList(p, b)
			b.syncNow()
			_, good := b.storedPlan()
			c.fail(srv)

			status, plan := b.syncNow()
			_, stored := b.storedPlan()
			librariesStatus, _ := b.libraries(b.mediaSources()[0].ID)

			if status != c.status || plan.Error != c.code || librariesStatus != c.status {
				t.Errorf("sync %d %q, libraries %d, want %d %q", status, plan.Error, librariesStatus, c.status, c.code)
			}
			if !stored.ComputedAt.Equal(good.ComputedAt) || stored.change(10) == nil {
				t.Errorf("stored %+v, want the last good plan", stored)
			}
		})
	}
}

func TestAJellyfinLibraryRemovedFromAHealthyServerDoesNotMakeItUnavailable(t *testing.T) {
	t.Parallel()
	p, b, srv := jellyfinOnly(t, withFourEntries)
	addJellyfinEpisodes(srv, "Current", "1", 1, 2, playedByAlice(1))
	b.addJellyfinAnime(srv)
	linkedToList(p, b)
	srv.RemoveLibrary(jellyfinAnime)

	status, plan := b.syncNow()

	if status != http.StatusOK || len(plan.Unavailable) != 0 || len(plan.Changes) != 0 {
		t.Errorf("status %d plan %+v", status, plan)
	}
}

func TestReadingJellyfinKeepsItsTokenInTheAuthorizationHeaderAndOutOfLogsAndStorage(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	p, b, srv := jellyfinOnly(t, withFourEntries, captured)
	addJellyfinEpisodes(srv, "Current", "1", 1, 2, playedByAlice(1))
	src := b.addJellyfinAnime(srv)
	linkedToList(p, b)
	token := srv.IssuedTokens()[0]

	b.syncNow()
	srv.FailLibrary(jellyfinAnime)
	b.maintenance(http.MethodDelete, "/api/maintenance/sync-caches")
	b.syncNow()
	srv.Garble()
	b.syncNow()
	b.libraries(src.ID)
	srv.SetDown(true)
	b.syncNow()

	for _, r := range srv.Requests() {
		if r.Method == http.MethodGet && r.Header.Get("Authorization") != "" && !strings.Contains(r.Header.Get("Authorization"), token) {
			t.Errorf("%s was sent another token", r.URL)
		}
		if strings.Contains(r.URL, token) || strings.Contains(r.Body, token) {
			t.Errorf("%s %s exposes the token", r.Method, r.URL)
		}
	}
	if got := strings.Count(logs.String(), "media source unavailable"); got != 3 {
		t.Errorf("%d unavailable warnings, want one per failed read:\n%s", got, logs)
	}
	if strings.Contains(logs.String(), token) {
		t.Errorf("logs hold the token:\n%s", logs)
	}
	assertNotStored(t, p.dbURL, []byte(token))
}
