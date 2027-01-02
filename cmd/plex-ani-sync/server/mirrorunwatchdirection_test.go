package server_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

// addMirrored adds a Jellyfin server with Episodes 1 to 3, all played 70 days ago or none.
func (b *browser) addMirrored(t *testing.T, direction string, playedBy map[string]time.Time) *jellyfinservertest.Server {
	t.Helper()
	srv := newJellyfinWithAnime(t)
	addJellyfinEpisodes(srv, "Frieren", "77", 1, 3, playedBy)
	b.includeInMirror(b.addJellyfinAnimeAs(srv.URL, "alice", jellyfinPassword), jellyfinAnime)
	b.setDirectionOf(srv.URL, direction)
	return srv
}

// withLeader adds a server that is only copied from to those of mirroredToJellyfin, with every Episode Watched on all three.
func withLeader(t *testing.T) (p *app, b *browser, plex *plexservertest.Server, jellyfin, leader *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin = mirroredToJellyfin(t)
	leader = b.addMirrored(t, copyFrom, playedByAlice(70))
	b.mustMirror().assertCounts(t, 0, 0, 0)
	p.clock.Advance(time.Hour)
	return p, b, plex, jellyfin, leader
}

// withUnwatchDone has Episode 2 unwatched on Plex and then by Mirror on Jellyfin, so that only the leader still shows it as Watched.
func withUnwatchDone(t *testing.T) (p *app, b *browser, plex *plexservertest.Server, jellyfin, leader *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin, leader = withLeader(t)
	plex.Unwatch(plexItem(1))
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	p.clock.Advance(time.Hour)
	return p, b, plex, jellyfin, leader
}

func assertNeverTouched(t *testing.T, srv *jellyfinservertest.Server) {
	t.Helper()
	if marks, unmarks := srv.Marks(), srv.Unmarks(); len(marks) > 0 || len(unmarks) > 0 {
		t.Errorf("marked %v and unwatched %q on a server Mirror must not change", marks, unmarks)
	}
}

func (p mirrorPlan) assertNoChanges(t *testing.T) {
	t.Helper()
	if len(p.Shows) > 0 {
		t.Errorf("plan %+v, want no changes", p.Shows)
	}
	p.assertSkipped(t)
}

func TestUnwatchingOnAServerThatIsOnlyCopiedToIsUndoneAndNeverPassedOn(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	b.setDirectionOf(jellyfin.URL, copyTo)
	b.mustMirror()
	jellyfin.Unwatch(jellyfinItem(0), "alice")

	plan := b.mustMakeMirrorPlan()
	run := b.mustMirror()

	plan.assertToUnwatch(t, plex.URL)
	plan.assertProposed(t, jellyfin.URL, "Frieren 1x1")
	run.assertCounts(t, 1, 0, 0)
	run.assertUnwatched(t, 0, 0, 0)
	assertUnmarks(t, plex)
	if got := jellyfin.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 {
		t.Errorf("plays %+v, want it played again", got)
	}
}

func TestUnwatchingOnAServerThatIsOnlyCopiedFromReachesEveryOtherThatCanBeCopiedTo(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin, leader := withLeader(t)
	follower := b.addMirrored(t, copyTo, playedByAlice(70))
	other := b.addMirrored(t, copyFrom, playedByAlice(70))
	b.mustMirror()
	p.clock.Advance(time.Hour)
	leader.Unwatch(jellyfinItem(1), "alice")

	plan := b.mustMakeMirrorPlan()
	b.mustMirror().assertUnwatched(t, 3, 0, 0)

	for _, url := range []string{plex.URL, jellyfin.URL, follower.URL} {
		plan.assertToUnwatch(t, url, "Frieren 1x2")
	}
	plan.assertToUnwatch(t, other.URL)
	assertUnmarks(t, plex, plexItem(1))
	assertUnmarks(t, jellyfin, jellyfinItem(1))
	assertUnmarks(t, follower, jellyfinItem(1))
	assertNeverTouched(t, leader)
	assertNeverTouched(t, other)
	p.clock.Advance(time.Hour)
	b.mustMakeMirrorPlan().assertNoChanges(t)
}

func TestAnUnwatchStaysDoneWhileAServerThatIsOnlyCopiedFromStillShowsThePlay(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, p *app, b *browser, plex *plexservertest.Server, leader *jellyfinservertest.Server){
		"as nothing else happens": func(*testing.T, *app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {},
		"once the server it was unwatched on can't be copied from": func(_ *testing.T, _ *app, b *browser, plex *plexservertest.Server, _ *jellyfinservertest.Server) {
			b.setDirectionOf(plex.URL, copyTo)
		},
		"once the item it was unwatched on was added again": func(_ *testing.T, _ *app, _ *browser, plex *plexservertest.Server, _ *jellyfinservertest.Server) {
			plex.SetAddedAt(plexItem(1), testStart)
		},
		"after its own item was missing for a run": func(t *testing.T, p *app, b *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			leader.SetMissing(jellyfinItem(1), true)
			b.mustMirror().assertCounts(t, 0, 0, 0)
			p.clock.Advance(time.Hour)
			leader.SetMissing(jellyfinItem(1), false)
		},
		"after it was unavailable for a run": func(t *testing.T, p *app, b *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			leader.SetDown(true)
			b.mustMirror().assertCounts(t, 0, 0, 0)
			p.clock.Advance(time.Hour)
			leader.SetDown(false)
		},
		"after a restart": func(t *testing.T, p *app, b *browser, _ *plexservertest.Server, _ *jellyfinservertest.Server) {
			p.stop()
			b.app = startApp(t, restartOf(p))
			*b = *b.app.signedIn("sub-alice", "Alice")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, jellyfin, leader := withUnwatchDone(t)
			plexMarks, jellyfinMarks, backups := len(plex.Marks()), len(jellyfin.Marks()), len(b.madeBeforeAMirror())

			change(t, p, b, plex, leader)

			for range 3 {
				b.mustMakeMirrorPlan().assertNoChanges(t)
				run := b.mustMirror()
				run.assertCounts(t, 0, 0, 0)
				run.assertUnwatched(t, 0, 0, 0)
			}
			if len(plex.Marks()) != plexMarks || len(jellyfin.Marks()) != jellyfinMarks || len(b.madeBeforeAMirror()) != backups {
				t.Errorf("marked %q on plex and %v on jellyfin, and backed up %q", plex.Marks(), jellyfin.Marks(), b.madeBeforeAMirror())
			}
			assertNeverTouched(t, leader)
		})
	}
}

func TestAnUnwatchOnlyWaitsForServersItCouldBeCarriedOutOn(t *testing.T) {
	t.Parallel()
	p, b, _, _, _ := withUnwatchDone(t)
	// Were the unwatch still waiting, an old play on a server that joins later would be cleared.
	late := b.addMirrored(t, bothWays, playedByAlice(200))

	b.mustMakeMirrorPlan().assertToUnwatch(t, late.URL)
	run := b.mustMirror()

	run.assertUnwatched(t, 0, 0, 0)
	run.assertCounts(t, 2, 0, 0)
	assertUnmarks(t, late)
	p.clock.Advance(time.Hour)
	b.mustMakeMirrorPlan().assertNoChanges(t)
}

func TestALaterPlayOnAServerThatIsOnlyCopiedFromIsMirroredAfterAnUnwatch(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin, leader := withUnwatchDone(t)
	later := p.clock.Now()
	leader.PlayAt(jellyfinItem(1), "alice", later)
	p.clock.Advance(time.Hour)

	b.mustMirror().assertCounts(t, 2, 0, 0)

	if got := jellyfin.PlaysOf(jellyfinItem(1), "alice"); got.Count != 1 || !got.Last.Equal(later.Truncate(100*time.Nanosecond)) {
		t.Errorf("plays on jellyfin %+v, want the later one", got)
	}
	if got := plex.PlaysOf(plexItem(1)); got.Count != 1 {
		t.Errorf("plays on plex %+v, want the later one", got)
	}
	p.clock.Advance(time.Hour)
	plex.Unwatch(plexItem(1))
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	p.clock.Advance(time.Hour)
	b.mustMakeMirrorPlan().assertNoChanges(t)
}

func TestAnUnwatchIsCarriedOutOnceTheLastServerShowingThePlayCanBeCopiedTo(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(b *browser, plex *plexservertest.Server, leader *jellyfinservertest.Server){
		"only copied to": func(b *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			b.setDirectionOf(leader.URL, copyTo)
		},
		"copied both ways": func(b *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			b.setDirectionOf(leader.URL, bothWays)
		},
		"one after the other": func(b *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			b.setDirectionOf(leader.URL, copyTo)
			b.setDirectionOf(leader.URL, bothWays)
		},
		"without the server it was unwatched on": func(b *browser, plex *plexservertest.Server, leader *jellyfinservertest.Server) {
			b.setDirectionOf(leader.URL, bothWays)
			b.setDirectionOf(plex.URL, mirrorOff)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, _, leader := withUnwatchDone(t)
			change(b, plex, leader)

			plan := b.mustMakeMirrorPlan()
			b.mirrorLeavingWaiting(leader, jellyfinItem(1))
			p.clock.Advance(time.Hour)
			sent := len(leader.Unmarks())
			b.mustMirror().assertUnwatched(t, 1, 0, 0)

			plan.assertToUnwatch(t, leader.URL, "Frieren 1x2")
			plan.assertProposed(t, leader.URL)
			if got := leader.Unmarks()[sent:]; !slices.Equal(got, []string{jellyfinItem(1)}) {
				t.Errorf("unwatched %q on the leader", got)
			}
			if got := b.newestBeforeAMirror().Origin.Address; got != leader.URL {
				t.Errorf("last backed up %q, want the server unwatched on", got)
			}
			p.clock.Advance(time.Hour)
			b.mustMakeMirrorPlan().assertNoChanges(t)
		})
	}
}

func TestAnUnwatchDoneElsewhereIsNotCarriedOutLaterWhenThePlayMayBeWanted(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(t *testing.T, p *app, b *browser, plex *plexservertest.Server, leader *jellyfinservertest.Server)
		marked int
	}{
		"played there since": {func(_ *testing.T, p *app, _ *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			leader.PlayAt(jellyfinItem(1), "alice", p.clock.Now())
		}, 2},
		"played on another server since": {func(_ *testing.T, p *app, _ *browser, plex *plexservertest.Server, _ *jellyfinservertest.Server) {
			plex.PlayAt(plexItem(1), p.clock.Now())
		}, 1},
		"played on another server and mirrored since": {func(t *testing.T, p *app, b *browser, plex *plexservertest.Server, _ *jellyfinservertest.Server) {
			plex.PlayAt(plexItem(1), p.clock.Now())
			b.mustMirror().assertCounts(t, 1, 0, 0)
		}, 0},
		"restored on a server outside mirror": {func(t *testing.T, _ *app, b *browser, _ *plexservertest.Server, _ *jellyfinservertest.Server) {
			outside := newJellyfinWithAnime(t)
			addJellyfinEpisodes(outside, "Frieren", "77", 1, 3, playedByAlice(90))
			made := b.mustBackUp(b.addJellyfinAnimeAs(outside.URL, "alice", jellyfinPassword))
			outside.Unwatch(jellyfinItem(1), "alice")
			b.mustRestore(b.mustMakeRestorePlan(made.ID)).assertCounts(t, 1, 0, 0)
		}, 2},
		"its item was added again": {func(_ *testing.T, _ *app, _ *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			leader.SetAddedAt(jellyfinItem(1), testStart)
		}, 2},
		"the server left mirror and came back": {func(_ *testing.T, _ *app, b *browser, _ *plexservertest.Server, leader *jellyfinservertest.Server) {
			b.setDirectionOf(leader.URL, mirrorOff)
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, _, leader := withUnwatchDone(t)
			c.change(t, p, b, plex, leader)
			p.clock.Advance(time.Hour)
			b.setDirectionOf(leader.URL, bothWays)

			b.mustMakeMirrorPlan().assertToUnwatch(t, leader.URL)
			run := b.mustMirror()

			run.assertUnwatched(t, 0, 0, 0)
			run.assertCounts(t, c.marked, 0, 0)
			assertUnmarks(t, leader)
		})
	}
}

func TestAnItemIdentifiedAsAnotherEpisodeSinceIsNotUnwatchedLater(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Reidentify(plexItem(1), "tvdb://102")
	b.setDirectionOf(plex.URL, copyFrom)
	b.mustMirror()
	p.clock.Advance(time.Hour)
	jellyfin.Unwatch(jellyfinItem(1), "alice")
	b.mustMirror().assertUnwatched(t, 0, 0, 0)
	p.clock.Advance(time.Hour)
	plex.Reidentify(plexItem(1), "tvdb://999")
	b.setDirectionOf(plex.URL, bothWays)

	b.mustMakeMirrorPlan().assertToUnwatch(t, plex.URL)
	b.mustMirror().assertUnwatched(t, 0, 0, 0)

	assertUnmarks(t, plex)
}

func TestAnUnwatchWaitsWhileItIsUnsureWhoseTheLastPlayIs(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	b.setDirectionOf(plex.URL, copyFrom)
	b.mustMirror()
	p.clock.Advance(time.Hour)
	jellyfin.Unwatch(jellyfinItem(1), "alice")
	marks := len(jellyfin.Marks())
	p.tv.SetDown(true)
	b.mustMirror().assertCounts(t, 0, 0, 0)
	p.tv.SetDown(false)
	p.clock.Advance(time.Hour)

	for range 2 {
		b.mustMirror().assertCounts(t, 0, 0, 0)
		p.clock.Advance(time.Hour)
	}

	if got := len(jellyfin.Marks()); got != marks {
		t.Errorf("jellyfin was sent %d marks, want still %d", got, marks)
	}
	assertNeverMarked(t, plex)
}

func TestAnUnwatchOnAServerProtectedDuringTheRunIsSkippedWithAReasonAndStaysDoneElsewhere(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := withPlayAndUnwatch(t, func(_ *app, b *browser, _ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
		b.setDirectionOf(jellyfin.URL, copyFrom)
	})

	run := b.mustMirror()

	if got := run.Failed.lines(); len(got) != 1 || run.Failed[0].MarkAs != "unwatched" || !strings.HasSuffix(got[0], noLongerCopiedTo) {
		t.Errorf("failed %q, want the unwatch skipped as the server can't be copied to", got)
	}
	if got := b.madeBeforeAMirror(); len(got) > 0 {
		t.Errorf("backed up %q", got)
	}
	marks := len(plex.Marks())
	p.clock.Advance(time.Hour)
	for range 2 {
		b.mustMirror().assertUnwatched(t, 0, 0, 0)
		p.clock.Advance(time.Hour)
	}
	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
	if got := len(plex.Marks()); got != marks {
		t.Errorf("plex was sent %d marks, want still %d", got, marks)
	}
	assertUnmarks(t, jellyfin)
	b.setDirectionOf(jellyfin.URL, copyTo)
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, jellyfin, jellyfinItem(1))
}

func TestAFileOnAServerThatIsOnlyCopiedFromIsUnwatchedOnceThatIsPossible(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		p, b, plex, jellyfin := doubleFileMirrored(t, listed)
		b.setDirectionOf(jellyfin.URL, copyFrom)
		marks := len(plex.Marks())
		for n := range 2 {
			plex.Unwatch(plexItem(n))
			b.mustMirror().assertUnwatched(t, 0, 0, 0)
			p.clock.Advance(time.Hour)
			b.mustMakeMirrorPlan().assertProposed(t, plex.URL)
		}
		b.setDirectionOf(plex.URL, copyTo)
		b.mustMirror().assertCounts(t, 0, 0, 0)
		assertNeverTouched(t, jellyfin)
		b.setDirectionOf(plex.URL, bothWays)
		b.setDirectionOf(jellyfin.URL, copyTo)
		p.clock.Advance(time.Hour)

		b.mustMirror().assertUnwatched(t, listedEpisodes(listed), 0, 0)

		assertUnmarks(t, jellyfin, jellyfinItem(0))
		if got := b.madeBeforeAMirror(); !slices.Equal(got, []string{jellyfin.URL}) {
			t.Errorf("backed up %q, want only the server unwatched on", got)
		}
		if got := len(plex.Marks()); got != marks {
			t.Errorf("plex was sent %d marks, want still %d", got, marks)
		}
		p.clock.Advance(time.Hour)
		assertNothingLeft(t, b.mustMakeMirrorPlan())
	})
}
