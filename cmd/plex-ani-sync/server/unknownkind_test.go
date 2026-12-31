package server_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/postgres"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const newerKindURL = "http://newer-kind.test"

// storeMediaSourceOfANewerKind leaves what a later version would have saved before a rollback.
func (p *app) storeMediaSourceOfANewerKind(t *testing.T, subject string) {
	t.Helper()
	ctx := context.Background()
	db, err := postgres.Open(ctx, p.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	userID, err := db.UpsertUser(ctx, p.provider.URL, subject)
	if err != nil {
		t.Fatal(err)
	}
	src, err := db.InsertMediaSource(ctx, userID, newerKindURL, "newer")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddAnimeLibraries(ctx, src.ID, []store.SelectedLibrary{{Key: "2"}}); err != nil {
		t.Fatal(err)
	}
}

func assertOnlyTheNewerKindIsUnavailable(t *testing.T, got []unavailableMediaSource) {
	t.Helper()
	if len(got) != 1 || got[0].URL != newerKindURL || got[0].Kind != "newer" || got[0].NeedsSignIn {
		t.Errorf("unavailable %+v, want only the newer kind without a sign-in prompt", got)
	}
}

func TestAMediaSourceOfAnUnknownKindIsUnavailableWhileTheOthersAreRead(t *testing.T) {
	t.Parallel()
	p := startApp(t, withFourEntries)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	readable := plexservertest.New(t)
	readable.Allow("tok-a")
	readable.AddLibrary("2", "show", "Anime")
	addPlayedShow(readable, "Current", "tvdb://1", 1)
	selectAnime(b, readable)
	linkedToList(p, b)
	p.storeMediaSourceOfANewerKind(t, "sub-alice")

	syncStatus, plan := b.syncNow()
	listStatus, list := b.animeList()

	if syncStatus != http.StatusOK || plan.change(10) == nil {
		t.Errorf("sync status %d plan %+v", syncStatus, plan)
	}
	assertOnlyTheNewerKindIsUnavailable(t, plan.Unavailable)
	if got := titles(list.Shows); listStatus != http.StatusOK || !slices.Equal(got, []string{"Current"}) {
		t.Errorf("list status %d error %q shows %v", listStatus, list.Error, got)
	}
	assertOnlyTheNewerKindIsUnavailable(t, list.Unavailable)
}

func TestReadsFailAsUnavailableWhenTheOnlyMediaSourceIsOfAnUnknownKind(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	p := startApp(t, captured)
	b := p.signedIn("sub-alice", "Alice")
	linkedToList(p, b)
	p.storeMediaSourceOfANewerKind(t, "sub-alice")
	stream := b.activityStream()

	syncStatus, plan := b.syncNow()
	event := lastEventOfRun(stream)
	listStatus, list := b.animeList()

	if syncStatus != http.StatusInternalServerError || plan.Error != "internal_error" {
		t.Errorf("sync status %d plan %+v", syncStatus, plan)
	}
	if event.Type != "failed" || event.Reason != "media_source_unavailable" {
		t.Errorf("event %+v", event)
	}
	if listStatus != http.StatusInternalServerError || list.Error != "internal_error" {
		t.Errorf("list status %d error %q", listStatus, list.Error)
	}
	if got := strings.Count(logs.String(), "media source unavailable"); got != 2 {
		t.Errorf("%d unavailable warnings, want one per read", got)
	}
}
