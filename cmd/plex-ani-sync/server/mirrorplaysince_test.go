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

const clockBehind = -2 * time.Minute

func TestAPlayOnAServerWhoseClockIsBehindCancelsAnUnwatch(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.clock.Advance(time.Hour)
	w.playOnPlex(22)
	w.quiet()
	w.clock.Advance(20 * time.Second)
	w.plex.Unwatch(plexID(22))
	w.clock.Advance(20 * time.Second)
	w.jellyfin.PlayAt(jellyfinID(22), "alice", w.clock.Now().Add(clockBehind))

	w.b.mustMirror()

	assertUnmarks(t, w.jellyfin)
	if w.plex.PlaysOf(plexID(22)).Count == 0 {
		t.Error("unplayed on plex, want the play of jellyfin")
	}
}

func TestAPlayNoticedWhileTheUnwatchedServerWasUnavailableStillCancelsIt(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	third := b.addMirrored(t, bothWays, playedByAlice(70))
	b.mustMirror()
	p.clock.Advance(time.Minute)
	plex.Unwatch(plexItem(0))
	plex.SetDown(true)
	p.clock.Advance(20 * time.Second)
	jellyfin.PlayAt(jellyfinItem(0), "alice", p.clock.Now().Add(clockBehind))
	b.mustMirror()
	p.clock.Advance(time.Hour)
	plex.SetDown(false)

	b.mustMirror()

	assertUnmarks(t, jellyfin)
	assertUnmarks(t, third)
}

func TestAPlayThatWasThereWhenTheUnwatchedOneWasLastSeenDoesNotCancelIt(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	p.clock.Advance(time.Hour)
	jellyfin.PlayAt(jellyfinItem(0), "alice", p.clock.Now().Add(clockBehind))
	b.mustMirror()
	p.clock.Advance(time.Hour)
	b.mustMirror()
	plex.Unwatch(plexItem(0))

	b.mustMirror()

	assertUnmarks(t, jellyfin, jellyfinItem(0))
}

func TestTheDateOfAMarkOfMirrorsOwnDoesNotCancelAnUnwatch(t *testing.T) {
	t.Parallel()
	for name, off := range map[string]time.Duration{"a clock that is right": 0, "one that is behind": clockBehind, "one that is ahead": time.Hour} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := startWebhookMirror(t)
			w.plex.SetClock(func() time.Time { return w.clock.Now().Add(off) })
			w.clock.Advance(time.Hour)
			w.playOnJellyfin(21)
			w.quiet()
			w.clock.Advance(time.Minute)
			w.jellyfin.Unwatch(jellyfinID(21), "alice")

			w.b.mustMirror()

			assertUnmarks(t, w.plex, plexID(21))
		})
	}
}

func TestAPlayAfterAMarkOfMirrorsOwnCancelsAnUnwatchWhateverTheClock(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.clock.Advance(time.Hour)
	w.playOnPlex(21)
	w.quiet()
	w.clock.Advance(time.Minute)
	w.plex.Unwatch(plexID(21))
	w.clock.Advance(time.Minute)
	w.jellyfin.PlayAt(jellyfinID(21), "alice", w.clock.Now().Add(clockBehind-10*time.Second))

	w.b.mustMirror()

	assertUnmarks(t, w.jellyfin)
}

func TestPlaysReadInTheSameRunAreNotLaterThanEachOther(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	p.clock.Advance(time.Hour)
	jellyfin.PlayAt(jellyfinItem(0), "alice", p.clock.Now())
	plex.PlayAt(plexItem(1), p.clock.Now())
	p.clock.Advance(time.Hour)
	p.clock.setTick(time.Millisecond)
	b.mustMirror()
	p.clock.Advance(time.Hour)
	plex.Unwatch(plexItem(0))
	jellyfin.Unwatch(jellyfinItem(1), "alice")

	b.mustMirror()

	assertUnmarks(t, jellyfin, jellyfinItem(0))
	assertUnmarks(t, plex, plexItem(1))
}
