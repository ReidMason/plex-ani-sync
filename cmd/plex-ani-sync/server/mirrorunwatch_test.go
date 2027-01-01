package server_test

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const reasonUnwatchUnread = "It was marked unwatched on a server that can't be compared now"

func (p mirrorPlan) assertToUnwatch(t *testing.T, sourceURL string, want ...string) {
	t.Helper()
	if got := p.markedAs(sourceURL, "unwatched"); !slices.Equal(got, want) {
		t.Errorf("to unwatch on %s: %q, want %q", sourceURL, got, want)
	}
}

type failingMarks interface{ FailMarks(itemIDs ...string) }

// mirrorLeavingWaiting runs Mirror while the server fails to unwatch the item, and so leaves that waiting.
func (b *browser) mirrorLeavingWaiting(target failingMarks, itemID string) {
	b.t.Helper()
	target.FailMarks(itemID)
	run := b.mustMirror()
	target.FailMarks()
	if len(run.Failed) != 1 || run.Failed[0].MarkAs != "unwatched" || len(run.Failed.lines()) != 1 {
		b.t.Fatalf("run %+v, want one failed unwatch", run)
	}
}

// startAgainInMirror leaves a Media Source out and includes it again.
func (b *browser) startAgainInMirror(url string) {
	b.t.Helper()
	id := b.sourceAt(url).ID
	b.setMirrorDirection(id, mirrorOff)
	b.setMirrorDirection(id, bothWays)
}

// mirroredToJellyfin has Episodes 1 to 3 played on Plex and mirrored to Jellyfin a day ago.
func mirroredToJellyfin(t *testing.T, opts ...appOption) (*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin := plexToJellyfin(t, opts...)
	b.mustMirror().assertCounts(t, 3, 0, 0)
	p.clock.Advance(24 * time.Hour)
	return p, b, plex, jellyfin
}

// assertUnwatched counts only what was to be unwatched.
func (r mirrorRun) assertUnwatched(t *testing.T, unwatched, alreadyUnwatched, playedSince int) {
	t.Helper()
	if r.Unwatched != unwatched || r.AlreadyUnwatched != alreadyUnwatched || r.PlayedSince != playedSince {
		t.Errorf("unwatched %d, already unwatched %d, played since %d; want %d, %d, %d", r.Unwatched, r.AlreadyUnwatched, r.PlayedSince, unwatched, alreadyUnwatched, playedSince)
	}
}

func assertNothingUnwatched(t *testing.T, plex *plexservertest.Server, jellyfins ...*jellyfinservertest.Server) {
	t.Helper()
	sent := plex.Unmarks()
	for _, jellyfin := range jellyfins {
		sent = append(sent, jellyfin.Unmarks()...)
	}
	if len(sent) > 0 {
		t.Errorf("unwatched %q on a server", sent)
	}
}

func TestAnUnwatchThatFailsIsTriedAgainByEveryRunUntilItWorks(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		unwatch func(*plexservertest.Server, *jellyfinservertest.Server)
		target  func(*plexservertest.Server, *jellyfinservertest.Server) (url, itemID string)
	}{
		"from plex to jellyfin": {
			unwatch: func(plex *plexservertest.Server, _ *jellyfinservertest.Server) { plex.Unwatch(plexItem(1)) },
			target: func(_ *plexservertest.Server, jellyfin *jellyfinservertest.Server) (string, string) {
				return jellyfin.URL, jellyfinItem(1)
			},
		},
		"from jellyfin, where mirror made the play, to plex": {
			unwatch: func(_ *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
				jellyfin.Unwatch(jellyfinItem(1), "alice")
			},
			target: func(plex *plexservertest.Server, _ *jellyfinservertest.Server) (string, string) {
				return plex.URL, plexItem(1)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, jellyfin := mirroredToJellyfin(t)
			c.unwatch(plex, jellyfin)
			url, itemID := c.target(plex, jellyfin)
			plex.FailMarks(itemID)
			jellyfin.FailMarks(itemID)
			plexMarks, jellyfinMarks := len(plex.Marks()), len(jellyfin.Marks())
			assertWaiting := func() {
				t.Helper()
				plan := b.mustMakeMirrorPlan()
				plan.assertToUnwatch(t, url, "Frieren 1x2")
				plan.assertProposed(t, plex.URL)
				plan.assertProposed(t, jellyfin.URL)
				plan.assertSkipped(t)
			}

			assertWaiting()
			assertWaiting()
			for range 3 {
				run := b.mustMirror()
				run.assertCounts(t, 0, 0, 1)
				run.assertFailed(t, "Frieren 1x2 on "+url+": The server gave no clear answer, so it may or may not have been marked")
				if run.Failed[0].MarkAs != "unwatched" || run.Unwatched != 0 {
					t.Errorf("run %+v, want a failed unwatch", run)
				}
				p.clock.Advance(time.Hour)
				assertWaiting()
			}
			p.stop()
			b = startApp(t, restartOf(p)).signedIn("sub-alice", "Alice")
			assertWaiting()

			plex.FailMarks()
			jellyfin.FailMarks()
			b.mustMirror().assertUnwatched(t, 1, 0, 0)
			plan := b.mustMakeMirrorPlan()
			plan.assertToUnwatch(t, url)
			plan.assertProposed(t, plex.URL)
			plan.assertProposed(t, jellyfin.URL)
			if len(plex.Marks()) != plexMarks || len(jellyfin.Marks()) != jellyfinMarks {
				t.Errorf("marked %q on plex and %q on jellyfin while waiting", plex.Marks(), jellyfin.Marks())
			}
		})
	}
}

func TestPlayingAnEpisodeAgainCancelsItsUnwatch(t *testing.T) {
	t.Parallel()
	t.Run("on another server", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin := mirroredToJellyfin(t)
		plex.Unwatch(plexItem(1))
		b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
		unmarks := len(jellyfin.Unmarks())
		p.clock.Advance(time.Hour)

		jellyfin.PlayAt(jellyfinItem(1), "alice", p.clock.Now())

		b.mustMirror().assertCounts(t, 1, 0, 0)
		plan := b.mustMakeMirrorPlan()
		plan.assertToUnwatch(t, plex.URL)
		plan.assertToUnwatch(t, jellyfin.URL)
		assertNothingUnwatched(t, plex)
		if got := jellyfin.Unmarks(); len(got) != unmarks {
			t.Errorf("unwatched %q after it was played again", got[unmarks:])
		}
	})
	t.Run("where it was unwatched", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin := mirroredToJellyfin(t)
		plex.Unwatch(plexItem(1))
		b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
		p.clock.Advance(time.Hour)

		plex.PlayAt(plexItem(1), p.clock.Now())

		run := b.mustMirror()
		run.assertCounts(t, 0, 0, 0)
		run.assertUnwatched(t, 0, 0, 0)
		b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
	})
}

func TestOnlyARunThatHappenedIsRemembered(t *testing.T) {
	t.Parallel()
	for name, compare := range map[string]func(*browser, *jellyfinservertest.Server){
		"a dry run": func(b *browser, _ *jellyfinservertest.Server) { b.mustMakeMirrorPlan() },
		"a run that could not happen": func(b *browser, jellyfin *jellyfinservertest.Server) {
			jellyfin.SetDown(true)
			if status, run := b.mirrorNow(); status != http.StatusBadGateway {
				b.t.Errorf("mirroring: status %d %+v", status, run)
			}
			jellyfin.SetDown(false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, plex, jellyfin := plexToJellyfin(t)
			jellyfin.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(1))
			compare(b, jellyfin)
			plex.Unwatch(plexItem(0))

			plan := b.mustMakeMirrorPlan()

			plan.assertToUnwatch(t, jellyfin.URL)
			plan.assertProposed(t, plex.URL, "Frieren 1x1")
		})
	}
}

func TestAnUnwatchOnlyADryRunSawIsStillFoundByTheNextRun(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(0))
	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
	plex.PlayAt(plexItem(0), playedDaysAgo(1))

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
	plex.Unwatch(plexItem(0))

	b.mustMirror().assertUnwatched(t, 1, 0, 0)
}

func TestAnUnplayedEpisodeWithANewStartingPointIsPlayedAgainRatherThanUnwatched(t *testing.T) {
	t.Parallel()
	const everyEpisode = "Frieren 1x1"
	for name, change := range map[string]func(*browser, *plexservertest.Server){
		"another added date": func(_ *browser, plex *plexservertest.Server) { plex.SetAddedAt(plexItem(0), testStart) },
		"no added date":      func(_ *browser, plex *plexservertest.Server) { plex.SetAddedAt(plexItem(0), time.Time{}) },
		"a server left out of mirror and included again": func(b *browser, plex *plexservertest.Server) {
			b.startAgainInMirror(plex.URL)
		},
		"a server removed and added again": func(b *browser, plex *plexservertest.Server) {
			b.removeServer(plex.URL)
			b.includeInMirror(b.mustAdd(plex.URL), "2")
		},
		"a library deselected and selected again": func(b *browser, plex *plexservertest.Server) {
			b.selectMirrorLibraries(b.sourceAt(plex.URL).ID, nil)
			b.selectMirrorLibraries(b.sourceAt(plex.URL).ID, []string{"2"})
		},
		"a server rebuilt at the same address": func(_ *browser, plex *plexservertest.Server) {
			plex.SetMachineIdentifier(func(string) string { return "rebuilt" })
		},
		"an item that was missing for a run": func(b *browser, plex *plexservertest.Server) {
			plex.SetMissing(plexItem(0), true)
			b.mustMakeMirrorPlan().assertToUnwatch(b.t, b.mediaSources()[1].URL)
			b.mustMirror().assertCounts(b.t, 0, 0, 0)
			plex.SetMissing(plexItem(0), false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, plex, jellyfin := mirroredToJellyfin(t)
			plex.Unwatch(plexItem(0))

			change(b, plex)

			plan := b.mustMakeMirrorPlan()
			plan.assertToUnwatch(t, plex.URL)
			plan.assertToUnwatch(t, jellyfin.URL)
			plan.assertProposed(t, plex.URL, everyEpisode)
			b.mustMirror().assertCounts(t, 1, 0, 0)
			assertNothingUnwatched(t, plex, jellyfin)
		})
	}
}

func TestAJellyfinItemWithAnotherAddedDateIsNotUnwatched(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	jellyfin.Unwatch(jellyfinItem(0), "alice")
	jellyfin.Unwatch(jellyfinItem(1), "alice")
	jellyfin.SetAddedAt(jellyfinItem(0), testStart)

	plan := b.mustMakeMirrorPlan()

	plan.assertToUnwatch(t, plex.URL, "Frieren 1x2")
	plan.assertProposed(t, jellyfin.URL, "Frieren 1x1")
}

func TestAnUnwatchIsStillFoundAfterAnotherLibraryIsChosen(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.AddLibrary("9", "show", "More")
	plex.Unwatch(plexItem(0))

	b.selectMirrorLibraries(b.sourceAt(plex.URL).ID, []string{"2", "9"})

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
}

// withThirdServer adds a Jellyfin server with Episode 1 unplayed to those of mirroredToJellyfin.
func withThirdServer(t *testing.T, b *browser) *jellyfinservertest.Server {
	t.Helper()
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 1, nil)
	b.includeInMirror(b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
	return third
}

func TestAnUnavailableServerProposesNothingAndKeepsWhatWasRemembered(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	third := withThirdServer(t, b)
	b.mustMirror().assertCounts(t, 1, 0, 0)
	plex.Unwatch(plexItem(0))
	plex.SetDown(true)

	while := b.mustMakeMirrorPlan()
	b.mustMirror().assertCounts(t, 0, 0, 0)
	plex.SetDown(false)
	after := b.mustMakeMirrorPlan()

	while.assertToUnwatch(t, jellyfin.URL)
	while.assertToUnwatch(t, third.URL)
	after.assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
	after.assertToUnwatch(t, third.URL, "Frieren 1x1")
	after.assertProposed(t, plex.URL)
}

func TestAnEpisodeIsNotPlayedWhileItsUnwatchWaitsOnAnUnavailableServer(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(0))
	b.mirrorLeavingWaiting(jellyfin, jellyfinItem(0))
	third := withThirdServer(t, b)
	plex.SetDown(true)

	plan := b.mustMakeMirrorPlan()
	b.mustMirror().assertCounts(t, 0, 0, 0)

	plan.assertSkipped(t, "Frieren 1x1 on "+third.URL+": "+reasonUnwatchUnread)
	plan.assertToUnwatch(t, jellyfin.URL)
	assertMarks(t, third, map[string][]string{})

	p.clock.Advance(time.Hour)
	jellyfin.PlayAt(jellyfinItem(0), "alice", p.clock.Now())
	b.mustMirror().assertCounts(t, 1, 0, 0)
	plex.SetDown(false)
	back := b.mustMakeMirrorPlan()
	back.assertToUnwatch(t, jellyfin.URL)
	back.assertProposed(t, plex.URL, "Frieren 1x1")
}

func TestAnUnwatchOutlivesItsItemGoingMissing(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(0))
	b.mirrorLeavingWaiting(jellyfin, jellyfinItem(0))
	plex.SetMissing(plexItem(0), true)

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
	b.mustMirror().assertCounts(t, 0, 0, 0)
	plex.SetMissing(plexItem(0), false)

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
}

func TestAnItemHoldingSeveralEpisodesIsSkippedWhenOneWasUnwatched(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexAndJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 1, 2, played(1))
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 1, NumberEnd: 2, Title: "x"})
	jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	selectFrierenOn(b, plex)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()
	b.mustMirror().assertCounts(t, 2, 0, 0)
	plex.Unwatch(plexItem(0))

	plan := b.mustMakeMirrorPlan()

	plan.assertToUnwatch(t, jellyfin.URL)
	plan.assertProposed(t, plex.URL)
	plan.assertSkipped(t, "Frieren 1x1-2 on "+jellyfin.URL+": Its file holds several episodes, and Mirror can't mark those unwatched yet")
}

func TestUnwatchesAreCountedInTheLogAndListedAtDebugLevel(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	p, b, plex, jellyfin := mirroredToJellyfin(t, withConfigEdit(func(c *server.Config) {
		c.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}))
	plexID, jellyfinID := float64(b.sourceAt(plex.URL).ID), float64(b.sourceAt(jellyfin.URL).ID)
	plex.Unwatch(plexItem(0))
	plex.Unwatch(plexItem(1))
	plex.SetAddedAt(plexItem(1), testStart)
	episode := func(msg, number string) logLine {
		return logLine{"level": "DEBUG", "msg": msg, "show": "Frieren", "season": 1.0, "number": number, "media_source_id": plexID}
	}
	with := func(line logLine, key string, value any) logLine {
		line[key] = value
		return line
	}

	first := linesOf(t, logs, func() { b.mirrorLeavingWaiting(jellyfin, jellyfinItem(0)) })
	p.clock.Advance(time.Hour)
	second := linesOf(t, logs, func() { b.mirrorLeavingWaiting(jellyfin, jellyfinItem(0)) })
	jellyfin.PlayAt(jellyfinItem(0), "alice", p.clock.Now())
	third := linesOf(t, logs, func() { b.mustMirror() })

	assertOneRunID(t, first)
	assertLogged(t, first,
		logLine{"level": "INFO", "msg": "unwatches compared", "found": 1.0, "waiting": 1.0, "cancelled": 0.0},
		with(episode("episode unwatched", "1"), "reason", "It was watched when last read, and isn't now"),
		with(episode("episode has a new starting point", "2"), "reason", "Its added date changed"),
		logLine{"level": "INFO", "msg": "mirror finished", "unwatched": 0.0, "failed": 1.0},
		logLine{"level": "DEBUG", "msg": "mirror change", "episode": "1x1", "media_source_id": jellyfinID, "marked_as": "unwatched", "outcome": "failed"},
	)
	assertLogged(t, second, logLine{"msg": "unwatches compared", "found": 0.0, "waiting": 1.0, "cancelled": 0.0})
	assertLogged(t, third, logLine{"msg": "unwatches compared", "found": 0.0, "waiting": 0.0, "cancelled": 1.0},
		with(episode("episode unwatched", "1"), "reason", "It was played since it was last seen watched"))
	assertPrivate(t, logs, []string{"tok-a", "/media/", ".mkv", plex.URL, jellyfin.URL})
}

func TestALibraryOnlyReachedThroughAnUnreadableAddressKeepsWhatWasRemembered(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	plex.AddLibrary("3", "show", "More")
	plex.AddEpisode("3", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 4, Title: "x", ViewCount: 1, LastViewedAt: playedDaysAgo(1).Unix()})
	plex.SetShowGUIDs("3", "Frieren", "tvdb://77")
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)
	b.includeInMirror(b.mustAdd(otherAddress(plex.URL)), "3")
	setIdentities := func(other string) {
		plex.SetMachineIdentifier(func(host string) string {
			if strings.HasPrefix(host, "localhost") {
				return other
			}
			return "machine-1"
		})
	}
	setIdentities("machine-1")
	b.mustMirror().assertCounts(t, 4, 0, 0)
	plex.Unwatch("3-episode-0")
	plex.Unwatch(plexItem(0))

	setIdentities("")
	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
	b.mirrorLeavingWaiting(jellyfin, jellyfinItem(0))
	setIdentities("machine-1")

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1", "Frieren 1x4")
}

func TestWhatARunMarkedBeforeTheAppStoppedIsRemembered(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	held, release := jellyfin.HoldResponses(jellyfinItem(0))
	defer release()
	done := b.mirrorInBackground()
	<-held
	p.await("the other marks", func() bool {
		return len(slices.DeleteFunc(b.mirrorRecords(), func(r mirrorRecord) bool { return r.Outcome != "succeeded" })) == 2
	})
	p.stop()
	<-done
	release()
	jellyfin.Unwatch(jellyfinItem(1), "alice")

	b = startApp(t, restartOf(p)).signedIn("sub-alice", "Alice")

	b.mustMakeMirrorPlan().assertToUnwatch(t, plex.URL, "Frieren 1x2")
}

func TestADirectionChangedWhileAServerIsReadStillGivesItANewStartingPoint(t *testing.T) {
	t.Parallel()
	for _, direction := range []string{mirrorOff, copyTo} {
		t.Run(direction, func(t *testing.T) {
			t.Parallel()
			_, b, plex, jellyfin := mirroredToJellyfin(t)
			arrived, release := jellyfin.HoldResponses("/Items")
			defer release()
			done := b.mirrorInBackground()
			<-arrived
			b.setMirrorDirection(b.sourceAt(plex.URL).ID, direction)
			release()
			<-done
			plex.Unwatch(plexItem(0))
			b.setMirrorDirection(b.sourceAt(plex.URL).ID, bothWays)

			plan := b.mustMakeMirrorPlan()

			plan.assertToUnwatch(t, jellyfin.URL)
			plan.assertProposed(t, plex.URL, "Frieren 1x1")
		})
	}
}

func TestAnUnwatchFromWhileAServerCouldNotBeCopiedFromIsNeverProposed(t *testing.T) {
	t.Parallel()
	for name, mirrorMeanwhile := range map[string]func(*browser){
		"without a run meanwhile": func(*browser) {},
		"with a run meanwhile":    func(b *browser) { b.mustMirror() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, plex, jellyfin := mirroredToJellyfin(t)
			b.setMirrorDirection(b.sourceAt(jellyfin.URL).ID, copyTo)
			mirrorMeanwhile(b)
			jellyfin.Unwatch(jellyfinItem(0), "alice")

			whileCopiedTo := b.mustMakeMirrorPlan()
			b.setMirrorDirection(b.sourceAt(jellyfin.URL).ID, bothWays)
			after := b.mustMakeMirrorPlan()

			for _, plan := range []mirrorPlan{whileCopiedTo, after} {
				plan.assertToUnwatch(t, plex.URL)
				plan.assertProposed(t, jellyfin.URL, "Frieren 1x1")
			}
		})
	}
}

func TestAnUnwatchIsFoundWhenAnyAddressOfTheServerCanBeCopiedFrom(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	b.includeInMirror(b.mustAdd(otherAddress(plex.URL)), "2")
	b.setMirrorDirection(b.sourceAt(plex.URL).ID, copyTo)
	b.mustMirror().assertCounts(t, 3, 0, 0)
	plex.Unwatch(plexItem(0))

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
	b.mirrorLeavingWaiting(jellyfin, jellyfinItem(0))
	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
}
