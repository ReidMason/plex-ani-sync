package server_test

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const (
	notAllUnwatched = "Its file holds several episodes, and not all of them were marked unwatched"
	noClearAnswer   = "The server gave no clear answer, so it may or may not have been marked"
)

func forEachListing(t *testing.T, test func(t *testing.T, listed jellyfinservertest.Episode)) {
	t.Helper()
	t.Parallel()
	for name, listed := range jellyfinListings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, listed)
		})
	}
}

// doubleFileMirrored has Episodes 5 and 6 in one file, played on Plex as two items and on Jellyfin as one, and remembered as such a day ago.
func doubleFileMirrored(t *testing.T, listed jellyfinservertest.Episode) (*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {
	t.Helper()
	listed.Path, listed.PlayedBy = doubleOnJellyfin, playedByAlice(4)
	p, b, plex, jellyfin := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{listed}, func(plex *plexservertest.Server) {
		addEpisodes(plex, "Frieren", 1, 5, 5, inDoubleFile("tvdb://5", nil))
		addEpisodes(plex, "Frieren", 1, 6, 6, inDoubleFile("tvdb://6", nil))
	})
	b.mustMirror().assertCounts(t, 2, 0, 0)
	p.clock.Advance(24 * time.Hour)
	return p, b, plex, jellyfin
}

func assertNothingLeft(t *testing.T, plan mirrorPlan) {
	t.Helper()
	if len(plan.Shows) != 0 || len(plan.Skipped) != 0 {
		t.Errorf("afterwards %+v, want nothing left", plan)
	}
}

func nameOf(listed jellyfinservertest.Episode) string {
	if listed.NumberEnd > 0 {
		return fmt.Sprintf("Frieren %dx%d-%d", listed.Season, listed.Number, listed.NumberEnd)
	}
	return fmt.Sprintf("Frieren %dx%d", listed.Season, listed.Number)
}

func TestUnwatchingAFileOnJellyfinUnwatchesEveryEpisodeInItOnPlex(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		p, b, plex, jellyfin := doubleFileMirrored(t, listed)
		jellyfin.Unwatch(jellyfinItem(0), "alice")

		var recordedFirst []string
		plex.OnMark(func(string) {
			if recordedFirst == nil {
				recordedFirst = summaries(b.mirrorRecords()[:2])
			}
		})

		plan := b.mustMakeMirrorPlan()
		run := b.mustMirror()

		plan.assertToUnwatch(t, plex.URL, "Frieren 1x5", "Frieren 1x6")
		plan.assertSkipped(t)
		run.assertCounts(t, 0, 0, 0)
		run.assertUnwatched(t, 2, 0, 0)
		assertUnmarks(t, plex, plexItem(0), plexItem(1))
		if want := []string{"Frieren 1x6 unconfirmed: " + noClearAnswer, "Frieren 1x5 unconfirmed: " + noClearAnswer}; !slices.Equal(recordedFirst, want) {
			t.Errorf("recorded %q before the first is marked, want both", recordedFirst)
		}
		assertRecords(t, b.mirrorRecords()[:2], "Frieren 1x6 succeeded", "Frieren 1x5 succeeded")
		p.clock.Advance(time.Hour)
		assertNothingLeft(t, b.mustMakeMirrorPlan())
		b.mustMirror().assertUnwatched(t, 0, 0, 0)
	})
}

func TestAFileOnJellyfinIsUnwatchedOnceEveryEpisodeInItIsOnPlex(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		p, b, plex, jellyfin := doubleFileMirrored(t, listed)
		plex.Unwatch(plexItem(0))

		for range 2 {
			half := b.mustMakeMirrorPlan()
			half.assertToUnwatch(t, jellyfin.URL)
			half.assertProposed(t, plex.URL)
			half.assertSkipped(t, nameOf(listed)+" on "+jellyfin.URL+": "+notAllUnwatched)
			run := b.mustMirror()
			run.assertCounts(t, 0, 0, 0)
			run.assertUnwatched(t, 0, 0, 0)
			p.clock.Advance(time.Hour)
		}
		assertNothingUnwatched(t, plex, jellyfin)
		if got := b.madeBeforeAMirror(); len(got) > 0 {
			t.Errorf("backed up %q with nothing to unwatch", got)
		}
		plex.Unwatch(plexItem(1))

		b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, nameOf(listed))
		b.mustMirror().assertUnwatched(t, listedEpisodes(listed), 0, 0)

		assertUnmarks(t, jellyfin, jellyfinItem(0))
		assertUnmarks(t, plex)
		p.clock.Advance(time.Hour)
		assertNothingLeft(t, b.mustMakeMirrorPlan())
	})
}

func TestALaterPlayOfAnyEpisodeInAFileCancelsTheUnwatchOfAllOfIt(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		p, b, plex, jellyfin := doubleFileMirrored(t, listed)
		jellyfin.Unwatch(jellyfinItem(0), "alice")
		plex.PlayAt(plexItem(1), p.clock.Now())
		p.clock.Advance(time.Hour)

		run := b.mustMirror()

		run.assertUnwatched(t, 0, 0, 0)
		run.assertCounts(t, listedEpisodes(listed), 0, 0)
		assertNothingUnwatched(t, plex, jellyfin)
	})
}

func TestRestoringOneEpisodeOfAFileCancelsTheUnwatchOfAllOfIt(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		p, b, plex, jellyfin := doubleFileMirrored(t, listed)
		made := b.mustBackUp(b.sourceAt(plex.URL))
		jellyfin.Unwatch(jellyfinItem(0), "alice")
		b.mirrorLeavingWaiting(plex, plexItem(1))
		assertUnmarks(t, plex, plexItem(0), plexItem(1))
		p.clock.Advance(time.Hour)
		b.mustRestore(b.mustMakeRestorePlan(made.ID)).assertCounts(t, 1, 0, 0)
		p.clock.Advance(time.Hour)

		run := b.mustMirror()

		run.assertUnwatched(t, 0, 0, 0)
		run.assertCounts(t, listedEpisodes(listed), 0, 0)
		if got := len(plex.Unmarks()); got != 2 {
			t.Errorf("%d unwatches sent, want none after the restore", got)
		}
	})
}

func TestAFileUnwatchedHalfwayIsFinishedByTheNextRun(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		p, b, plex, jellyfin := doubleFileMirrored(t, listed)
		jellyfin.Unwatch(jellyfinItem(0), "alice")
		plex.FailMarks(plexItem(0))

		first := b.mustMirror()

		first.assertUnwatched(t, 1, 0, 0)
		first.assertFailed(t, "Frieren 1x5 on "+plex.URL+": "+noClearAnswer)
		plex.FailMarks()
		p.clock.Advance(time.Hour)
		plan := b.mustMakeMirrorPlan()
		plan.assertToUnwatch(t, plex.URL, "Frieren 1x5")
		plan.assertProposed(t, plex.URL)
		plan.assertProposed(t, jellyfin.URL)
		second := b.mustMirror()
		second.assertCounts(t, 0, 0, 0)
		second.assertUnwatched(t, 1, 0, 0)
		p.clock.Advance(time.Hour)
		assertNothingLeft(t, b.mustMakeMirrorPlan())
	})
}

func TestPlayingTheRestOfAFileUnwatchedHalfwayKeepsThatPlayAndTheUnwatch(t *testing.T) {
	forEachListing(t, func(t *testing.T, listed jellyfinservertest.Episode) {
		for name, unwatched := range map[string]int{"first episode": 0, "second episode": 1} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				p, b, plex, jellyfin := doubleFileMirrored(t, listed)
				left := 1 - unwatched
				jellyfin.Unwatch(jellyfinItem(0), "alice")
				b.mirrorLeavingWaiting(plex, plexItem(left))
				sent := len(plex.Unmarks())
				p.clock.Advance(time.Hour)
				playedAt := p.clock.Now()
				plex.PlayAt(plexItem(left), playedAt)

				for range 2 {
					p.clock.Advance(time.Hour)
					assertNothingLeft(t, b.mustMakeMirrorPlan())
					run := b.mustMirror()
					run.assertCounts(t, 0, 0, 0)
					run.assertUnwatched(t, 0, 0, 0)
				}

				if got := len(plex.Unmarks()); got != sent {
					t.Errorf("%d unwatches sent after the play, want none", got-sent)
				}
				if got := plex.PlaysOf(plexItem(left)); got.Count == 0 || !got.Last.Equal(playedAt) {
					t.Errorf("the episode played since has %+v, want its play at %s", got, playedAt)
				}
				if got := plex.PlaysOf(plexItem(unwatched)); got.Count != 0 {
					t.Errorf("the unwatched episode has %+v, want no plays", got)
				}
				if got := jellyfin.PlaysOf(jellyfinItem(0), "alice"); got.Count != 0 {
					t.Errorf("the file on Jellyfin has %+v, want no plays as half of it is unwatched", got)
				}
			})
		}
	})
}

func TestNoEpisodeOfAFileIsUnwatchedWhenOneWasPlayedSinceItWasRead(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := doubleFileMirrored(t, jellyfinListings["1x5"])
	addEpisodes(plex, "Frieren", 1, 7, 7, nil)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 7, 7, playedByAlice(1))
	jellyfin.Unwatch(jellyfinItem(0), "alice")
	plex.OnMark(func(key string) {
		if key == plexItem(2) {
			plex.PlayAt(plexItem(1), p.clock.Now())
		}
	})

	run := b.mustMirror()

	run.assertCounts(t, 1, 0, 0)
	run.assertUnwatched(t, 0, 0, 2)
	assertUnmarks(t, plex)
}

func TestTheRestOfAFileIsLeftAloneOnceItCannotBeUnwatchedAnyMore(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		during         func(p *app, b *browser, plex *plexservertest.Server)
		already, since int
		failed         string
		secondRecord   string
	}{
		"as it was played": {
			during: func(p *app, _ *browser, plex *plexservertest.Server) { plex.PlayAt(plexItem(1), p.clock.Now()) },
			since:  1, secondRecord: "Frieren 1x6 failed: Not tried, because it was played again",
		},
		"as it is already unwatched": {
			during:  func(_ *app, _ *browser, plex *plexservertest.Server) { plex.Unwatch(plexItem(1)) },
			already: 1, secondRecord: "Frieren 1x6 succeeded",
		},
		"as mirror may no longer copy to the server": {
			during: func(_ *app, b *browser, plex *plexservertest.Server) {
				b.setMirrorDirection(b.sourceAt(plex.URL).ID, copyFrom)
			},
			failed: noLongerCopiedTo, secondRecord: "Frieren 1x6 failed" + noLongerCopiedTo,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, jellyfin := doubleFileMirrored(t, jellyfinListings["1x5"])
			jellyfin.Unwatch(jellyfinItem(0), "alice")
			var once sync.Once
			plex.OnMark(func(string) { once.Do(func() { c.during(p, b, plex) }) })

			run := b.mustMirror()

			run.assertUnwatched(t, 1, c.already, c.since)
			if c.failed != "" {
				run.assertFailed(t, "Frieren 1x6 on "+plex.URL+c.failed)
			}
			assertUnmarks(t, plex, plexItem(0))
			if got := summaries(b.mirrorRecords()[:2]); !slices.Contains(got, c.secondRecord) || !slices.Contains(got, "Frieren 1x5 succeeded") {
				t.Errorf("records %q, want %q too", got, c.secondRecord)
			}
		})
	}
}

func TestAFileOnJellyfinIsNotUnwatchedWhileThePlexThatListsItsEpisodesIsDown(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := doubleFileMirrored(t, jellyfinListings["1x5"])
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 5, 5, playedByAlice(4))
	b.includeInMirror(b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
	b.mustMirror().assertCounts(t, 0, 0, 0)
	p.clock.Advance(time.Hour)
	third.Unwatch(jellyfinItem(0), "alice")
	plex.SetDown(true)

	plan := b.mustMakeMirrorPlan()
	b.mustMirror().assertUnwatched(t, 0, 0, 0)

	plan.assertSkipped(t, "Frieren 1x5 on "+jellyfin.URL+": Its file may hold other episodes, and a server that could tell can't be read now")
	plex.SetDown(false)
	p.clock.Advance(time.Hour)
	b.mustMirror().assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, jellyfin)
	assertUnmarks(t, plex, plexItem(0))
	b.mustMakeMirrorPlan().assertSkipped(t, "Frieren 1x5 on "+jellyfin.URL+": "+notAllUnwatched)
}
