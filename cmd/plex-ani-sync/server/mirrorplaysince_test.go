package server_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
)

func TestAPlayWithAnOlderDateCancelsAWaitingUnwatch(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	third := b.addMirrored(t, bothWays, playedByAlice(70))
	b.mustMirror()
	p.clock.Advance(time.Hour)
	third.SetDown(true)
	plex.Unwatch(plexItem(0))
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	p.clock.Advance(time.Hour)
	jellyfin.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(40))

	b.mustMirror()

	assertUnmarks(t, jellyfin, jellyfinItem(0))
	if plex.PlaysOf(plexItem(0)).Count == 0 {
		t.Error("unplayed on plex, want the play of jellyfin")
	}
}

func TestAMarkOfMirrorsOwnDoesNotCancelAnUnwatch(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 4, 4, played(3))
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 4, Title: "x"})
	// Jellyfin keeps the real date a mark gives it, so it looks like a play of the User's.
	jellyfin.GoDownOnMark(true)
	b.mustMirror().assertCounts(t, 0, 0, 1)
	jellyfin.SetDown(false)
	p.clock.Advance(time.Hour)
	plex.Unwatch(plexItem(3))

	b.mustMirror()

	assertUnmarks(t, jellyfin, jellyfinItem(3))
}

func TestAPlayWithAnOlderDateDecidesNothingOnAServerThatIsOnlyCopiedTo(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	b.setDirectionOf(jellyfin.URL, copyTo)
	third := b.addMirrored(t, bothWays, playedByAlice(70))
	b.mustMirror()
	p.clock.Advance(time.Hour)
	third.SetDown(true)
	plex.Unwatch(plexItem(0))
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	jellyfin.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(40))
	p.clock.Advance(time.Hour)
	third.SetDown(false)

	b.mustMirror()

	assertUnmarks(t, third, jellyfinItem(0))
	if plex.PlaysOf(plexItem(0)).Count != 0 {
		t.Error("played on plex again")
	}
}
