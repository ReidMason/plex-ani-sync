package server_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
)

func TestAnItemIdentifiedAsAnotherEpisodeUnwatchesNothing(t *testing.T) {
	t.Parallel()
	for name, isWaiting := range map[string]bool{"since it was watched": false, "while its unwatch waits": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, jellyfin := mirroredToJellyfin(t)
			jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 4, Title: "x", PlayedBy: playedByAlice(5), ProviderIDs: map[string]string{"Tvdb": "104"}})
			plex.Reidentify(plexItem(1), "tvdb://102")
			b.mustMirror()
			p.clock.Advance(time.Hour)
			if isWaiting {
				plex.Unwatch(plexItem(1))
				jellyfin.FailMarks(jellyfinItem(1))
				b.mustMirror()
				jellyfin.FailMarks()
			}
			p.clock.Advance(time.Hour)
			// Plex keeps plays by what an item is identified as.
			plex.Reidentify(plexItem(1), "tvdb://104")
			plex.Unwatch(plexItem(1))
			before := len(jellyfin.Unmarks())

			b.mustMirror()

			if got := jellyfin.Unmarks()[before:]; len(got) != 0 {
				t.Errorf("unwatched %q, want nothing", got)
			}
		})
	}
}

func TestAnItemMovedToAnotherShowUnwatchesNothing(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.clock.Advance(time.Hour)
	w.jellyfin.SetMissing(jellyfinID(32), true)
	w.jellyfin.MoveToShow(jellyfinID(22), "Mushishi", jellyfinID(mushishiShow))
	w.jellyfin.Unwatch(jellyfinID(22), "alice")

	w.b.mustMirror()

	assertUnmarks(t, w.plex)
}

func TestAnUnwatchOutlastsAMetadataRefresh(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	p.clock.Advance(time.Hour)
	plex.Reidentify(plexItem(1), "tvdb://102", "imdb://tt2")
	plex.Unwatch(plexItem(1))

	b.mustMirror()

	assertUnmarks(t, jellyfin, jellyfinItem(1))
}
