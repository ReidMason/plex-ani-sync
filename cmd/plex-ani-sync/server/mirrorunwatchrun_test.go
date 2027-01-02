package server_test

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const (
	accountUnsure = "Not tried, because it could not be confirmed that the server is still signed in to as the same person"
	notBackedUp   = "Not tried, because the server could not be backed up first"
)

// madeBeforeAMirror has the address of each, oldest first.
func (b *browser) madeBeforeAMirror() []string {
	b.t.Helper()
	var out []string
	for _, made := range slices.Backward(b.backups()) {
		if made.Trigger == "before_mirror" {
			out = append(out, made.Origin.Address)
		}
	}
	return out
}

func (b *browser) newestBeforeAMirror() backup {
	b.t.Helper()
	for _, made := range b.backups() {
		if made.Trigger == "before_mirror" {
			return made
		}
	}
	b.t.Fatal("no backup was made before a mirror")
	return backup{}
}

func assertUnmarks(t *testing.T, srv interface{ Unmarks() []string }, want ...string) {
	t.Helper()
	got := slices.Sorted(slices.Values(srv.Unmarks()))
	if !slices.Equal(got, want) {
		t.Errorf("unwatched %q, want %q", got, want)
	}
}

// withPlayAndUnwatch has Episode 2 to unwatch on Jellyfin and Episode 4 to play there, so that during does its work once everything has been read and before the
// Backup is made.
func withPlayAndUnwatch(t *testing.T, during func(p *app, b *browser, plex *plexservertest.Server, jellyfin *jellyfinservertest.Server), opts ...appOption) (*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin := mirroredToJellyfin(t, opts...)
	addEpisodes(plex, "Frieren", 1, 4, 4, played(1))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)
	plex.Unwatch(plexItem(1))
	var once sync.Once
	jellyfin.OnMark(func() { once.Do(func() { during(p, b, plex, jellyfin) }) })
	return p, b, plex, jellyfin
}

func TestAnUnwatchIsCarriedOutOnEveryOtherServerAfterABackupOfEach(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 2, 2, nil)
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 3, nil)
	b.includeInMirror(b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
	b.mustMirror()
	p.clock.Advance(24 * time.Hour)
	plex.Unwatch(plexItem(1))
	plex.Unwatch(plexItem(2))

	run := b.mustMirror()

	run.assertCounts(t, 0, 0, 0)
	run.assertUnwatched(t, 4, 0, 0)
	assertUnmarks(t, jellyfin, jellyfinItem(1), jellyfinItem(2), jellyfinItem(3))
	assertUnmarks(t, third, jellyfinItem(1), jellyfinItem(2))
	assertUnmarks(t, plex)
	for _, n := range []int{1, 2, 3} {
		if got := jellyfin.PlaysOf(jellyfinItem(n), "alice"); got.Count != 0 {
			t.Errorf("item %d has %+v, want no plays", n, got)
		}
	}
	got, want := b.madeBeforeAMirror(), []string{jellyfin.URL, third.URL}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("backed up %q, want only the servers changed, once each %q", got, want)
	}
	if last := b.lastMirrorRun(); last == nil || last.Unwatched != 4 {
		t.Errorf("last run %+v, want 4 unwatched", last)
	}
}

func TestAServerWithNothingToUnwatchIsNotBackedUp(t *testing.T) {
	t.Parallel()
	_, b, _, _ := mirroredToJellyfin(t)
	b.mustMirror()
	if got := b.madeBeforeAMirror(); len(got) > 0 {
		t.Errorf("backed up %q", got)
	}
}

func TestPlexPlaysAMirrorMadeAreUnwatchedWhateverDateTheyShow(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	plex.SetClock(p.clock.Now)
	plex.Unwatch(plexItem(0))
	jellyfin.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(60))
	b.mustMirror().assertCounts(t, 3, 0, 0)
	p.clock.Advance(24 * time.Hour)
	jellyfin.Unwatch(jellyfinItem(0), "alice")

	b.mustMirror().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, plex, plexItem(0))
}

func TestTheBackupMadeBeforeAMirrorRestoresWhatWasUnwatched(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	before := jellyfin.PlaysOf(jellyfinItem(1), "alice")
	plex.Unwatch(plexItem(1))
	b.mustMirror().assertUnwatched(t, 1, 0, 0)

	plan := b.mustMakeRestorePlan(b.newestBeforeAMirror().ID)
	plan.assert(t, []string{"Frieren 1x2"}, nil, nil)
	b.mustRestore(plan).assertCounts(t, 1, 0, 0)

	if got := jellyfin.PlaysOf(jellyfinItem(1), "alice"); got.Count != 1 || !got.Last.Equal(before.Last) {
		t.Errorf("plays %+v, want them as before the mirror %+v", got, before)
	}
}

func TestNothingIsUnwatchedOnAServerThatCannotBeBackedUp(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := withPlayAndUnwatch(t, func(_ *app, _ *browser, _ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
		jellyfin.FailLibrary(jellyfinAnime)
	})
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 4, playedByAlice(70))
	b.includeInMirror(b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
	p.clock.Advance(time.Hour)

	run := b.mustMirror()

	run.assertUnwatched(t, 1, 0, 0)
	if run.Marked != 1 || len(run.Failed) != 1 || run.Failed[0].MarkAs != "unwatched" || !strings.HasPrefix(run.Failed[0].Reason, notBackedUp+". ") {
		t.Errorf("run %+v, want the play made and the unwatch failed for lack of a backup", run)
	}
	assertUnmarks(t, jellyfin)
	assertUnmarks(t, third, jellyfinItem(1))
	assertUnmarks(t, plex)
	if got := b.madeBeforeAMirror(); !slices.Equal(got, []string{third.URL}) {
		t.Errorf("backed up %q, want only the other server", got)
	}
}

func TestNothingIsUnwatchedUnlessItIsCertainWhoIsSignedIn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		during func(p *app, b *browser, plex *plexservertest.Server)
		want   string
	}{
		"another plex account": {func(p *app, b *browser, plex *plexservertest.Server) {
			b.linkBea(p, plex)
		}, accountUnsure},
		"plex can't say": {func(p *app, _ *browser, _ *plexservertest.Server) { p.tv.SetDown(true) }, accountUnsure},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, jellyfin := mirroredToJellyfin(t)
			addEpisodes(plex, "Frieren", 1, 4, 4, nil)
			addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, playedByAlice(1))
			jellyfin.Unwatch(jellyfinItem(1), "alice")
			var once sync.Once
			plex.OnMark(func(string) { once.Do(func() { c.during(p, b, plex) }) })

			run := b.mustMirror()

			run.assertUnwatched(t, 0, 0, 0)
			run.assertFailed(t, "Frieren 1x2 on "+plex.URL+": "+c.want)
			assertUnmarks(t, plex)
			if got := b.madeBeforeAMirror(); len(got) > 0 {
				t.Errorf("backed up %q", got)
			}
		})
	}
}

func TestAnItemIsCheckedAgainBeforeItIsUnwatched(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		during                        func(jellyfin *jellyfinservertest.Server)
		alreadyUnwatched, playedSince int
	}{
		"already unwatched": {func(jellyfin *jellyfinservertest.Server) { jellyfin.Unwatch(jellyfinItem(1), "alice") }, 1, 0},
		"played again":      {func(jellyfin *jellyfinservertest.Server) { jellyfin.PlayAt(jellyfinItem(1), "alice", testStart) }, 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, _, jellyfin := withPlayAndUnwatch(t, func(_ *app, _ *browser, _ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
				c.during(jellyfin)
			})

			run := b.mustMirror()

			run.assertCounts(t, 1, 0, 0)
			run.assertUnwatched(t, 0, c.alreadyUnwatched, c.playedSince)
			assertUnmarks(t, jellyfin)
		})
	}
}

// The writes run a few at a time, so the last of many is checked after the first is sent.
func TestAnItemIsCheckedAgainAfterTheBackupToo(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := manyToUnwatch(t, 12)
	var once sync.Once
	jellyfin.OnMark(func() {
		once.Do(func() {
			jellyfin.PlayAt(jellyfinItem(10), "alice", p.clock.Now())
			jellyfin.Unwatch(jellyfinItem(11), "alice")
		})
	})

	run := b.mustMirror()

	run.assertUnwatched(t, 10, 1, 1)
	if got := jellyfin.Unmarks(); len(got) != 10 || slices.Contains(got, jellyfinItem(10)) || slices.Contains(got, jellyfinItem(11)) {
		t.Errorf("unwatched %q", got)
	}
	if got := jellyfin.PlaysOf(jellyfinItem(10), "alice"); got.Count == 0 {
		t.Error("the later play is gone")
	}
	p.clock.Advance(time.Hour)
	b.mustMirror().assertCounts(t, 1, 0, 0)
	if got := plex.PlaysOf(plexItem(10)); got.Count != 1 {
		t.Errorf("plays on plex %+v, want the later one copied", got)
	}
}

func manyToUnwatch(t *testing.T, n int) (*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {
	t.Helper()
	p := startApp(t)
	b, plex := animeSetup(t, p)
	addEpisodes(plex, "Frieren", 1, 1, n, played(30))
	selectFrierenOn(b, plex)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, n, nil)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()
	b.mustMirror().assertCounts(t, n, 0, 0)
	p.clock.Advance(24 * time.Hour)
	for i := range n {
		plex.Unwatch(plexItem(i))
	}
	return p, b, plex, jellyfin
}

func TestAServerProtectedWhileItIsBeingUnwatchedIsLeftAloneFromThenOn(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := manyToUnwatch(t, 40)
	id := b.sourceAt(jellyfin.URL).ID
	var once sync.Once
	jellyfin.OnMark(func() { once.Do(func() { b.setMirrorDirection(id, copyFrom) }) })

	run := b.mustMirror()

	sent := len(jellyfin.Unmarks())
	if sent == 0 || sent >= 10 || run.Unwatched != sent || len(run.Failed.lines()) != 40-sent {
		t.Errorf("sent %d, unwatched %d and failed %d", sent, run.Unwatched, len(run.Failed.lines()))
	}
	if got := run.Failed.lines()[0]; !strings.HasSuffix(got, noLongerCopiedTo) {
		t.Errorf("failure %q", got)
	}
}

func TestAServerProtectedBeforeItsUnwatchesIsNotBackedUp(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := withPlayAndUnwatch(t, func(_ *app, b *browser, _ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
		b.setMirrorDirection(b.sourceAt(jellyfin.URL).ID, copyFrom)
	})
	run := b.mustMirror()
	run.assertUnwatched(t, 0, 0, 0)
	assertUnmarks(t, jellyfin)
	if got := b.madeBeforeAMirror(); len(got) > 0 {
		t.Errorf("backed up %q", got)
	}
}

func TestEachUnwatchFailsOnItsOwnAndIsOnlyFinishedOnceDoneEverywhere(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	third := withThirdServer(t, b)
	b.mustMirror().assertCounts(t, 1, 0, 0)
	p.clock.Advance(time.Hour)
	plex.Unwatch(plexItem(0))
	plex.Unwatch(plexItem(1))
	third.FailMarks(jellyfinItem(0))

	first := b.mustMirror()

	first.assertUnwatched(t, 2, 0, 0)
	first.assertFailed(t, "Frieren 1x1 on "+third.URL+": The server gave no clear answer, so it may or may not have been marked")
	p.clock.Advance(time.Hour)
	third.FailMarks()
	plan := b.mustMakeMirrorPlan()
	plan.assertToUnwatch(t, third.URL, "Frieren 1x1")
	plan.assertToUnwatch(t, jellyfin.URL)
	second := b.mustMirror()
	second.assertCounts(t, 0, 0, 0)
	second.assertUnwatched(t, 1, 0, 0)
	p.clock.Advance(time.Hour)
	third.PlayAt(jellyfinItem(0), "alice", p.clock.Now())
	b.mustMirror().assertCounts(t, 2, 0, 0)
	if got := plex.PlaysOf(plexItem(0)); got.Count != 1 {
		t.Errorf("plays on plex %+v, want the later play to count as real", got)
	}
}

func TestAnUnwatchReachesAnUnavailableServerOnceItIsBack(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	third := withThirdServer(t, b)
	b.mustMirror().assertCounts(t, 1, 0, 0)
	p.clock.Advance(time.Hour)
	plex.Unwatch(plexItem(0))
	third.SetDown(true)

	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, jellyfin, jellyfinItem(0))
	p.clock.Advance(time.Hour)
	again := b.mustMirror()
	again.assertCounts(t, 0, 0, 0)
	again.assertUnwatched(t, 0, 0, 0)
	third.SetDown(false)
	p.clock.Advance(time.Hour)

	back := b.mustMirror()

	back.assertCounts(t, 0, 0, 0)
	back.assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, third, jellyfinItem(0))
	assertUnmarks(t, plex)
}

func TestAnUnwatchStopsWaitingForAServerThatLeftMirror(t *testing.T) {
	t.Parallel()
	p, b, plex, _ := mirroredToJellyfin(t)
	third := withThirdServer(t, b)
	b.mustMirror().assertCounts(t, 1, 0, 0)
	p.clock.Advance(time.Hour)
	plex.Unwatch(plexItem(0))
	third.SetDown(true)
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	id := b.sourceAt(third.URL).ID
	b.setMirrorDirection(id, mirrorOff)
	p.clock.Advance(time.Hour)
	b.mustMirror()
	third.SetDown(false)
	b.setMirrorDirection(id, bothWays)
	p.clock.Advance(time.Hour)

	b.mustMirror().assertUnwatched(t, 0, 0, 0)

	assertUnmarks(t, third)
	if got := plex.PlaysOf(plexItem(0)); got.Count != 1 {
		t.Errorf("plays on plex %+v, want those of the server that was included again", got)
	}
}

func TestRestoringAPlayCancelsAWaitingUnwatch(t *testing.T) {
	t.Parallel()
	t.Run("where it was unwatched", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin := mirroredToJellyfin(t)
		made := b.mustBackUp(b.sourceAt(plex.URL))
		plex.Unwatch(plexItem(1))
		b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
		sent := len(jellyfin.Unmarks())
		p.clock.Advance(time.Hour)

		b.mustRestore(b.mustMakeRestorePlan(made.ID)).assertCounts(t, 1, 0, 0)

		p.clock.Advance(time.Hour)
		b.mustMirror().assertUnwatched(t, 0, 0, 0)
		if got := jellyfin.Unmarks()[sent:]; len(got) > 0 {
			t.Errorf("unwatched %q after the restore", got)
		}
	})
	t.Run("on a server outside mirror", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin := mirroredToJellyfin(t)
		other := newJellyfinWithAnime(t)
		addJellyfinEpisodes(other, "Frieren", "77", 1, 3, playedByAlice(90))
		source := b.addJellyfinAnimeAs(other.URL, "alice", jellyfinPassword)
		made := b.mustBackUp(source)
		other.Unwatch(jellyfinItem(1), "alice")
		plex.Unwatch(plexItem(1))
		b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
		sent := len(jellyfin.Unmarks())
		p.clock.Advance(time.Hour)

		b.mustRestore(b.mustMakeRestorePlan(made.ID)).assertCounts(t, 1, 0, 0)

		p.clock.Advance(time.Hour)
		run := b.mustMirror()
		run.assertUnwatched(t, 0, 0, 0)
		run.assertCounts(t, 1, 0, 0)
		if got := jellyfin.Unmarks()[sent:]; len(got) > 0 {
			t.Errorf("unwatched %q after the restore", got)
		}
	})
}

func TestWhatARestoreUnwatchesIsMirrored(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	plex.Unwatch(plexItem(0))
	made := b.mustBackUp(b.sourceAt(plex.URL))
	plex.PlayAt(plexItem(0), playedDaysAgo(1))
	b.mustMirror().assertCounts(t, 3, 0, 0)
	p.clock.Advance(time.Hour)
	b.mustApplyRestorePlan(removalsOf(b.mustMakeRestorePlan(made.ID))).assertCounts(t, 1, 0, 0)
	p.clock.Advance(time.Hour)

	b.mustMirror().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, jellyfin, jellyfinItem(0))
}

func TestWhatMirrorUnwatchedIsNotTakenForTheUsersOwnUnwatch(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(1))
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	backups := len(b.madeBeforeAMirror())

	plan := b.mustMakeMirrorPlan()
	plan.assertToUnwatch(t, plex.URL)
	plan.assertToUnwatch(t, jellyfin.URL)
	plan.assertProposed(t, plex.URL)
	plan.assertProposed(t, jellyfin.URL)
	p.clock.Advance(time.Hour)
	// Were either still remembered as unwatched, a server with an old play of it would have that cleared.
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 2, 2, playedByAlice(200))
	b.includeInMirror(b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
	run := b.mustMirror()

	run.assertUnwatched(t, 0, 0, 0)
	run.assertCounts(t, 2, 0, 0)
	assertUnmarks(t, third)
	if got := len(b.madeBeforeAMirror()); got != backups {
		t.Errorf("%d backups before a mirror, want still %d", got, backups)
	}
}

func TestUnwatchesAreKeptAsMirrorRecords(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(1))
	b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
	p.clock.Advance(time.Hour)
	b.mustMirror()

	records := b.mirrorRecords()

	if len(records) != 5 {
		t.Fatalf("records %q, want 5", summaries(records))
	}
	assertRecords(t, records[:2], "Frieren 1x2 succeeded", "Frieren 1x2 unconfirmed: The server gave no clear answer, so it may or may not have been marked")
	for i, r := range records {
		want := "watched"
		if i < 2 {
			want = "unwatched"
		}
		if r.MarkedAs != want || r.WrittenBy != "mirror" {
			t.Errorf("record %d is marked as %s by %s, want %s by mirror", i, r.MarkedAs, r.WrittenBy, want)
		}
	}
}

func TestALaterPlayOfWhatMirrorUnwatchedCountsAsReal(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	plex.SetClock(p.clock.Now)
	plex.Unwatch(plexItem(0))
	jellyfin.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(60))
	b.mustMirror()
	p.clock.Advance(24 * time.Hour)
	jellyfin.Unwatch(jellyfinItem(0), "alice")
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	p.clock.Advance(24 * time.Hour)
	later := p.clock.Now()
	plex.PlayAt(plexItem(0), later)
	p.clock.Advance(time.Hour)

	b.mustMirror().assertCounts(t, 1, 0, 0)

	if got := jellyfin.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 || !got.Last.Equal(later.Truncate(time.Second)) {
		t.Errorf("plays %+v, want one at %s", got, later)
	}
}

func TestUnwatchesLeaveTrackersAlone(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t, withFribb(frierenSeasonOne))
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 3})
	b.mustMirror()
	p.clock.Advance(24 * time.Hour)
	plex.Unwatch(plexItem(2))

	b.mustMirror().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, jellyfin, jellyfinItem(2))
	if got := p.anilist.Writes(); got != 0 {
		t.Errorf("%d writes to AniList, want none", got)
	}
}

func TestNothingElseOfTheUserRunsWhileMirrorUnwatches(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(1))
	made := b.mustBackUp(b.sourceAt(plex.URL))
	var sync1, backup1, restore1 int
	jellyfin.OnMark(func() {
		sync1, _ = b.syncNow()
		backup1, _ = b.backUp(map[string]any{"mediaSourceId": b.sourceAt(plex.URL).ID})
		restore1, _ = b.makeRestorePlan(made.ID)
	})

	b.mustMirror().assertUnwatched(t, 1, 0, 0)

	if want := http.StatusConflict; sync1 != want || backup1 != want || restore1 != want {
		t.Errorf("sync %d, backup %d, restore %d while unwatching, want %d", sync1, backup1, restore1, want)
	}
}

func TestUnwatchesAreLoggedPerServer(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	_, b, _, jellyfin := withPlayAndUnwatch(t, func(*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {}, withConfigEdit(func(c *server.Config) {
		c.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}))
	id := float64(b.sourceAt(jellyfin.URL).ID)

	lines := linesOf(t, logs, func() { b.mustMirror() })

	assertLogged(t, lines,
		logLine{"level": "INFO", "msg": "backup made", "media_source_id": id, "trigger": "before_mirror"},
		logLine{"level": "INFO", "msg": "episodes unwatched on media source", "media_source_id": id, "unwatched": 1.0, "not_needed": 0.0, "played_since": 0.0, "failed": 0.0},
		logLine{"level": "DEBUG", "msg": "mirror change", "episode": "1x2", "media_source_id": id, "marked_as": "unwatched", "outcome": "marked"},
	)
	assertOneRunID(t, lines)
	assertPrivate(t, logs, []string{jellyfin.URL})
}

func TestNothingIsUnwatchedOnPlexWhileItsAccountCannotBeConfirmed(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	jellyfin.Unwatch(jellyfinItem(1), "alice")
	p.tv.SetDown(true)

	run := b.mustMirror()

	run.assertFailed(t, "Frieren 1x2 on "+plex.URL+": "+accountUnsure)
	assertUnmarks(t, plex)
	p.tv.SetDown(false)
	p.clock.Advance(time.Hour)
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, plex, plexItem(1))
}

func TestAnItemIdentifiedDifferentlySinceItWasReadIsNotUnwatched(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		guids []string
		want  string
	}{
		"as another episode": {[]string{"tvdb://999"}, "episode"},
		"with another ID":    {[]string{"tvdb://102", "imdb://tt9"}, "Not tried, because it has been identified differently since it was read"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, plex, jellyfin := mirroredToJellyfin(t)
			plex.Reidentify(plexItem(1), "tvdb://102")
			addEpisodes(plex, "Frieren", 1, 4, 4, nil)
			addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, playedByAlice(1))
			jellyfin.Unwatch(jellyfinItem(1), "alice")
			var once sync.Once
			plex.OnMark(func(string) { once.Do(func() { plex.Reidentify(plexItem(1), c.guids...) }) })

			run := b.mustMirror()

			run.assertUnwatched(t, 0, 0, 0)
			if len(run.Failed) != 1 || !strings.Contains(run.Failed[0].Reason, c.want) {
				t.Errorf("failed %+v, want %q", run.Failed, c.want)
			}
			assertUnmarks(t, plex)
		})
	}
}

func TestNoCopyIsUnwatchedWhenAnotherCannotBe(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		during                         func(jellyfin *jellyfinservertest.Server, second string)
		unwatched, playedSince, failed int
	}{
		"as it was played again": {func(jellyfin *jellyfinservertest.Server, second string) { jellyfin.PlayAt(second, "alice", testStart) }, 11, 1, 0},
		"as it can't be read":    {func(jellyfin *jellyfinservertest.Server, second string) { jellyfin.SetMissing(second, true) }, 11, 0, 1},
	} {
		for when, isBackedUp := range map[string]bool{"before the backup": false, "after the backup": true} {
			t.Run(name+" "+when, func(t *testing.T) {
				t.Parallel()
				p := startApp(t)
				b, plex := animeSetup(t, p)
				addEpisodes(plex, "Frieren", 1, 1, 12, played(30))
				selectFrierenOn(b, plex)
				jellyfin := newJellyfinWithAnime(t)
				addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 12, nil)
				addJellyfinEpisodes(jellyfin, "Frieren", "77", 12, 13, nil)
				b.addJellyfinAnime(jellyfin)
				b.includeAllInMirror()
				b.mustMirror().assertCounts(t, 12, 0, 0)
				p.clock.Advance(24 * time.Hour)
				for n := range 12 {
					plex.Unwatch(plexItem(n))
				}
				if !isBackedUp {
					addEpisodes(plex, "Frieren", 1, 13, 13, played(1))
				}
				var once sync.Once
				jellyfin.OnMark(func() { once.Do(func() { c.during(jellyfin, jellyfinItem(12)) }) })

				run := b.mustMirror()

				run.assertUnwatched(t, c.unwatched, 0, c.playedSince)
				if got := len(run.Failed.lines()); got != c.failed {
					t.Errorf("failed %q, want %d", run.Failed.lines(), c.failed)
				}
				if got := jellyfin.Unmarks(); slices.Contains(got, jellyfinItem(11)) || slices.Contains(got, jellyfinItem(12)) {
					t.Errorf("unwatched %q, want neither copy of Episode 12", got)
				}
			})
		}
	}
}
