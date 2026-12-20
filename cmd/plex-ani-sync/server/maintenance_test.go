package server_test

import (
	"net/http"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

func (b *browser) maintenance(method, path string) int {
	b.t.Helper()
	resp := b.do(method, b.app.URL+path)
	resp.Body.Close()
	return resp.StatusCode
}

func TestClearingAniListMetadataMakesTheNextReadRefetchIt(t *testing.T) {
	t.Parallel()
	p, b := mismatchSetup(t, 13)
	p.anilist.Set(anilisttest.Media{ID: 10, Episodes: ptr(12)})
	p.settledShows(t, b)
	p.anilist.Set(anilisttest.Media{ID: 10, Episodes: ptr(13)})

	status := b.maintenance(http.MethodDelete, "/api/maintenance/anilist-metadata")
	got := p.settledShows(t, b)["Counted"]

	if status != http.StatusNoContent || got.Status != "mapped" {
		t.Errorf("status %d, show status %q", status, got.Status)
	}
}

func TestClearingSyncCachesMakesTheNextReadReloadShows(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	srv := plexservertest.New(t)
	srv.Allow("tok-a")
	srv.AddLibrary("2", "show", "Anime")
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "One"})
	src := b.mustAdd(srv.URL)
	b.selectAnimeLibraries(src.ID, []string{"2"})
	b.anime()
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 2, Title: "Two"})

	status := b.maintenance(http.MethodDelete, "/api/maintenance/sync-caches")
	_, shows := b.anime()

	if status != http.StatusNoContent || len(shows[0].Seasons[0].Episodes) != 2 {
		t.Errorf("status %d, episodes %d", status, len(shows[0].Seasons[0].Episodes))
	}
}

func TestRefreshingTheMappingDatasetAppliesItImmediately(t *testing.T) {
	t.Parallel()
	host := datasettest.New(t)
	host.SetFribb(datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, Season: tvdb(1), Type: "TV"})
	p := startApp(t, withDatasets(host))
	b, srv := animeSetup(t, p)
	srv.AddEpisode("2", plexservertest.Episode{Show: "Moving", Season: 1, Number: 1, Title: "x"})
	srv.SetShowGUIDs("2", "Moving", "tvdb://77")
	selectAnime(b, srv)
	host.SetFribb(datasettest.FribbEntry{AniDBID: 1, AniListID: 99, TVDBID: 77, Season: tvdb(1), Type: "TV"})

	status := b.maintenance(http.MethodPost, "/api/maintenance/mapping-dataset/refresh")

	if status != http.StatusNoContent {
		t.Errorf("status %d", status)
	}
	assertMappings(t, b.mappedShows()["Moving"], "mapped", mappingJSON{Season: 1, FirstEpisode: 1, AniListID: 99, EntryFirst: 1})
}

func TestRefreshingTheMappingDatasetReportsAnUnreachableDataset(t *testing.T) {
	t.Parallel()
	host := datasettest.New(t)
	p := startApp(t, withDatasets(host))
	b := p.signedIn("sub-alice", "Alice")
	host.Fail()

	if status := b.maintenance(http.MethodPost, "/api/maintenance/mapping-dataset/refresh"); status != http.StatusBadGateway {
		t.Errorf("status %d, want 502", status)
	}
}

func TestClearingTheSyncPlanRemovesOnlyTheCallersPlan(t *testing.T) {
	t.Parallel()
	p, alice := scheduleSetup(t)
	alice.syncNow()
	bob := p.signedIn("sub-bob", "Bob")
	bob.maintenance(http.MethodDelete, "/api/sync/plan")
	survived, _ := alice.storedPlan()

	status := alice.maintenance(http.MethodDelete, "/api/sync/plan")
	cleared, _ := alice.storedPlan()

	if survived != http.StatusOK || status != http.StatusNoContent || cleared != http.StatusNotFound {
		t.Errorf("after bob clears %d, clear %d, after alice clears %d", survived, status, cleared)
	}
}

func TestMaintenanceActionsNeedASession(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	anonymous := p.browser()

	for _, route := range [][2]string{
		{http.MethodDelete, "/api/maintenance/anilist-metadata"},
		{http.MethodDelete, "/api/maintenance/sync-caches"},
		{http.MethodPost, "/api/maintenance/mapping-dataset/refresh"},
		{http.MethodDelete, "/api/sync/plan"},
	} {
		if status := anonymous.maintenance(route[0], route[1]); status != http.StatusUnauthorized {
			t.Errorf("%s %s = %d, want 401", route[0], route[1], status)
		}
	}
}
