package httpadapter_test

import (
	"context"
	"maps"
	"net/url"
	"strings"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// addedDates reads an item without one as "none".
func addedDates(shows []media.Show) map[string]string {
	out := map[string]string{}
	for _, show := range shows {
		for _, season := range show.Seasons {
			for _, e := range season.Episodes {
				for _, c := range e.Copies {
					out[c.ItemID] = "none"
					if c.AddedAt != nil {
						out[c.ItemID] = c.AddedAt.UTC().Format(time.RFC3339Nano)
					}
				}
			}
		}
	}
	return out
}

func assertAddedDates(t *testing.T, shows []media.Show, err error, want map[string]string) {
	t.Helper()
	if got := addedDates(shows); err != nil || !maps.Equal(got, want) {
		t.Errorf("added dates %q, %v, want %q", got, err, want)
	}
}

func TestPlexAddedDatesMatchTheRecordings(t *testing.T) {
	t.Parallel()
	shows, err := httpadapter.NewPlexServer().Source("client-1").ShowsWithFiles(context.Background(), plexReplaying(t, "episodes_with_versions"), "1")

	assertAddedDates(t, shows, err, map[string]string{
		"1100": "2021-01-10T10:20:30Z", "1103": "2021-02-10T10:20:30Z", "1105": "2021-03-10T10:20:30Z", "1106": "2021-05-10T10:20:30Z",
		"1107": "2021-05-10T10:20:30Z", "1108": "2021-06-10T10:20:30Z", "1109": "2021-08-10T10:20:30Z",
	})
}

func TestJellyfinAddedDatesMatchTheRecordings(t *testing.T) {
	t.Parallel()
	shows, err := httpadapter.NewJellyfinServer("1.2.3").ShowsWithFiles(context.Background(), replayJellyfinVersions(t), recordedSignIn, recordedLibrary)

	const item = "000000000000000000000000000004"
	assertAddedDates(t, shows, err, map[string]string{
		item + "03": "2021-01-10T10:20:30.1234567Z", item + "05": "2021-02-10T10:20:30.1234567Z", item + "06": "2021-03-10T10:20:30.1234567Z",
		item + "08": "2021-05-10T10:20:30.1234567Z", item + "09": "2021-06-10T10:20:30.1234567Z", item + "0b": "2021-08-10T10:20:30.1234567Z",
	})
}

func TestAnAddedDateTheServerDoesNotGiveIsUnknown(t *testing.T) {
	t.Parallel()
	plexConn := plexAnswering(t, func(path string, _ int) string {
		if strings.HasSuffix(path, "/all") {
			return emptyContainer
		}
		return plexLeaves(1, 3, 2)
	})
	jellyfinURL := jellyfinWithEpisodes(t, func(int, int) string {
		return jellyfinItems(2, jellyfinEpisode(1, nil), jellyfinEpisode(2, jellyfinItem{"DateCreated": "0001-01-01T00:00:00.0000000Z"}))
	})

	onPlex, plexErr := httpadapter.NewPlexServer().Source("client-1").ShowsWithFiles(context.Background(), plexConn, "1")
	onJellyfin, jellyfinErr := httpadapter.NewJellyfinServer("1.2.3").ShowsWithFiles(context.Background(), jellyfinURL, recordedSignIn, "1")

	assertAddedDates(t, onPlex, plexErr, map[string]string{"1": "none", "2": "none"})
	assertAddedDates(t, onJellyfin, jellyfinErr, map[string]string{"episode-1": "none", "episode-2": "none"})
}

func TestOnlyAMirrorAsksJellyfinForAddedDates(t *testing.T) {
	t.Parallel()
	fake := jellyfinservertest.New(t)
	fake.AddUser("test-user", "fake-password")
	fake.AddLibrary("1", "tvshows", "Anime")
	client := httpadapter.NewJellyfinServer("1.2.3")
	signIn, err := client.SignInWithPassword(context.Background(), fake.URL, "device-1", "test-user", "fake-password")
	if err != nil {
		t.Fatal(err)
	}
	asked := func() bool {
		for _, r := range fake.Requests() {
			if parsed, _ := url.Parse(r.URL); strings.Contains(parsed.Query().Get("fields"), "DateCreated") {
				return true
			}
		}
		return false
	}

	_, showsErr := client.Shows(context.Background(), fake.URL, signIn, "1")
	_, detailedErr := client.DetailedShows(context.Background(), fake.URL, signIn, "1")
	if showsErr != nil || detailedErr != nil || asked() {
		t.Errorf("reading for a Sync or a Backup: %v, %v, asked %v", showsErr, detailedErr, asked())
	}
	if _, err := client.ShowsWithFiles(context.Background(), fake.URL, signIn, "1"); err != nil || !asked() {
		t.Errorf("reading for a Mirror: %v, asked %v", err, asked())
	}
}
