package server_test

import (
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

func TestAPlayOnAServerThatIsOnlyCopiedToDoesNotCancelAnUnwatch(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	b.setDirectionOf(jellyfin.URL, copyTo)
	plex.Unwatch(plexItem(1))
	later := p.clock.Now()
	jellyfin.PlayAt(jellyfinItem(1), "alice", later)
	p.clock.Advance(time.Hour)

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x2")
	b.mustMirror().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, jellyfin, jellyfinItem(1))
	b.assertBackedUpPlay(jellyfin, later)
}

// assertBackedUpPlay checks that the newest Backup made before a Mirror has the play of Episode 2, by restoring it.
func (b *browser) assertBackedUpPlay(jellyfin *jellyfinservertest.Server, at time.Time) {
	b.t.Helper()
	b.mustRestore(b.mustMakeRestorePlan(b.newestBeforeAMirror().ID))
	if got := jellyfin.PlaysOf(jellyfinItem(1), "alice"); !got.Last.Equal(at.Truncate(100 * time.Nanosecond)) {
		b.t.Errorf("restored %+v, want the play of %s", got, at)
	}
}

func TestAPlayDuringTheRunOnAServerThatIsOnlyCopiedToIsClearedOnceABackupHasIt(t *testing.T) {
	t.Parallel()
	later := testStart.Add(25 * time.Hour)
	_, b, _, jellyfin := withPlayAndUnwatch(t, func(_ *app, _ *browser, _ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
		jellyfin.PlayAt(jellyfinItem(1), "alice", later)
	})
	b.setDirectionOf(jellyfin.URL, copyTo)

	b.mustMirror().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, jellyfin, jellyfinItem(1))
	b.assertBackedUpPlay(jellyfin, later)
}

func TestAPlayTheBackupMissedIsLeftForTheNextRunToBackUpAndClear(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := manyToUnwatch(t, 12)
	b.setDirectionOf(jellyfin.URL, copyTo)
	later := p.clock.Now()
	var once sync.Once
	jellyfin.OnMark(func() { once.Do(func() { jellyfin.PlayAt(jellyfinItem(10), "alice", later) }) })

	b.mustMirror().assertUnwatched(t, 11, 0, 1)

	if got := jellyfin.PlaysOf(jellyfinItem(10), "alice"); got.Count == 0 || !got.Last.Equal(later.Truncate(100*time.Nanosecond)) {
		t.Errorf("plays %+v, want the one no backup has", got)
	}
	p.clock.Advance(time.Hour)
	next := b.mustMirror()
	next.assertCounts(t, 0, 0, 0)
	next.assertUnwatched(t, 1, 0, 0)
	if got := plex.PlaysOf(plexItem(10)); got.Count != 0 {
		t.Errorf("plays on plex %+v, want none", got)
	}
	b.mustRestore(b.mustMakeRestorePlan(b.newestBeforeAMirror().ID))
	if got := jellyfin.PlaysOf(jellyfinItem(10), "alice"); !got.Last.Equal(later.Truncate(100 * time.Nanosecond)) {
		t.Errorf("restored %+v, want the play of %s", got, later)
	}
}

func TestAPlayDuringTheRunIsKeptOnceTheServerCanBeCopiedFromAgain(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := withPlayAndUnwatch(t, func(_ *app, b *browser, _ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
		b.setDirectionOf(jellyfin.URL, bothWays)
		jellyfin.PlayAt(jellyfinItem(1), "alice", testStart.Add(25*time.Hour))
	})
	b.setDirectionOf(jellyfin.URL, copyTo)

	b.mustMirror().assertUnwatched(t, 0, 0, 1)

	assertUnmarks(t, jellyfin)
	p.clock.Advance(2 * time.Hour)
	b.mustMirror().assertCounts(t, 1, 0, 0)
	if got := plex.PlaysOf(plexItem(1)); got.Count != 1 {
		t.Errorf("plays on plex %+v, want the later one", got)
	}
}

func TestAPlayDuringTheRunIsKeptWhenTheServerCouldBeCopiedFromAsItWasRead(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := withPlayAndUnwatch(t, func(_ *app, b *browser, _ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
		jellyfin.PlayAt(jellyfinItem(1), "alice", testStart.Add(25*time.Hour))
		b.setDirectionOf(jellyfin.URL, copyTo)
	})

	b.mustMirror().assertUnwatched(t, 0, 0, 1)

	assertUnmarks(t, jellyfin)
}

func TestAPlayOfAnotherEpisodeInTheFileOnAServerThatIsOnlyCopiedToDoesNotCancelAnUnwatch(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		p, b, plex, jellyfin := doubleFileMirrored(t, listed)
		b.setDirectionOf(plex.URL, copyTo)
		jellyfin.Unwatch(jellyfinItem(0), "alice")
		plex.PlayAt(plexItem(1), p.clock.Now())
		p.clock.Advance(time.Hour)

		b.mustMirror().assertUnwatched(t, 2, 0, 0)

		assertUnmarks(t, plex, plexItem(0), plexItem(1))
	})
}

func TestAPlayOfAFileDuringTheRunOnAServerThatIsOnlyCopiedToIsOnlyClearedWithABackupOfIt(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := doubleFileMirrored(t, jellyfinListings["1x5"])
	b.setDirectionOf(plex.URL, copyTo)
	jellyfin.Unwatch(jellyfinItem(0), "alice")
	var once sync.Once
	plex.OnMark(func(string) { once.Do(func() { plex.PlayAt(plexItem(1), p.clock.Now()) }) })

	b.mustMirror().assertUnwatched(t, 1, 0, 1)

	assertUnmarks(t, plex, plexItem(0))
	p.clock.Advance(time.Hour)
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, plex, plexItem(0), plexItem(1))
	if got := len(b.madeBeforeAMirror()); got != 2 {
		t.Errorf("%d backups before a mirror, want one for each run", got)
	}
}
