package server_test

import (
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

// addThird adds another Jellyfin server with both Shows, played by alice as on the others at first if asked to.
func (w *webhookMirror) addThird(isPlayed bool) *jellyfinservertest.Server {
	w.t.Helper()
	srv := newJellyfinWithAnime(w.t)
	for _, n := range []int{21, 22, 23, 24, 25, 26, 31, 32, 33} {
		e := jellyfinservertest.Episode{ID: jellyfinID(n), ShowID: jellyfinID(showOf(n)), Show: "Frieren", Season: 1, Number: n - 20, Title: "x"}
		if showOf(n) == mushishiShow {
			e.Show, e.Number = "Mushishi", n-30
		}
		if isPlayed && w.watchedAtFirst(n) {
			e.PlayedBy = playedByAlice(10)
		}
		srv.AddEpisode(jellyfinAnime, e)
	}
	srv.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	srv.SetProviderIDs(jellyfinAnime, "Mushishi", map[string]string{"Tvdb": "78"})
	w.b.includeInMirror(w.b.addJellyfinAnimeAs(srv.URL, "alice", jellyfinPassword), jellyfinAnime)
	return srv
}

func TestReadingOneShowForgetsNothingAboutTheOthers(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.plex.Unwatch(plexID(31))
	w.jellyfin.Unwatch(jellyfinID(32), "alice")

	w.playOnPlex(21)
	w.quiet()
	w.assertChanged(nil, nil, []int{21}, nil)

	w.b.mustMirror().assertUnwatched(t, 2, 0, 0)
	w.assertChanged(nil, []int{32}, []int{21}, []int{31})
}

func TestAnUnwatchOfAnotherShowKeepsWaiting(t *testing.T) {
	t.Parallel()
	for name, whileRead := range map[string]func(w *webhookMirror, third *jellyfinservertest.Server, down bool){
		"with every server read":                         func(*webhookMirror, *jellyfinservertest.Server, bool) {},
		"while a server with it is unavailable":          func(_ *webhookMirror, third *jellyfinservertest.Server, down bool) { third.SetDown(down) },
		"while the server it was made on is unavailable": func(w *webhookMirror, _ *jellyfinservertest.Server, down bool) { w.plex.SetDown(down) },
		"while the item is missing": func(w *webhookMirror, _ *jellyfinservertest.Server, missing bool) {
			w.plex.SetMissing(plexID(31), missing)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := startWebhookMirror(t)
			third := w.addThird(true)
			w.b.mustMirror()
			w.plex.Unwatch(plexID(31))
			for _, srv := range []*jellyfinservertest.Server{w.jellyfin, third} {
				srv.FailMarks(jellyfinID(31))
			}
			if run := w.b.mustMirror(); len(run.Failed.lines()) != 2 {
				t.Fatalf("run %+v, want the unwatch waiting for both", run)
			}
			for _, srv := range []*jellyfinservertest.Server{w.jellyfin, third} {
				srv.FailMarks()
			}
			before, beforeOnThird := len(w.jellyfin.Unmarks()), len(third.Unmarks())
			whileRead(w, third, true)

			w.playOnJellyfin(21)
			w.quiet()

			if len(w.jellyfin.Unmarks()) != before || len(third.Unmarks()) != beforeOnThird {
				t.Errorf("unwatched %q and %q of a show that wasn't read", w.jellyfin.Unmarks()[before:], third.Unmarks()[beforeOnThird:])
			}
			whileRead(w, third, false)
			w.b.mustMirror().assertUnwatched(t, 2, 0, 0)
		})
	}
}

func TestAnOutstandingUnwatchOfAnotherShowIsKept(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	leader := w.addThird(true)
	w.b.setDirectionOf(leader.URL, copyFrom)
	w.b.mustMirror()
	w.clock.Advance(time.Hour)
	w.plex.Unwatch(plexID(31))
	w.b.mustMirror().assertUnwatched(t, 1, 0, 0)
	w.clock.Advance(time.Hour)
	marked := w.jellyfin.Marks()

	w.playOnPlex(21)
	w.quiet()
	run := w.b.mustMirror()

	run.assertCounts(t, 0, 0, 0)
	if got := w.jellyfin.Marks(); len(got) != len(marked)+1 || len(w.plex.Marks()) != 0 {
		t.Errorf("marked %v on jellyfin and %q on plex, want what was unwatched to stay so", got, w.plex.Marks())
	}
	assertNeverTouched(t, leader)
}

func TestAnUnwatchStaysWaitingWhileAnUnavailableServerMayHaveItWatched(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	third := w.addThird(true)
	w.b.mustMirror()
	third.SetDown(true)

	w.unwatchOnJellyfin(23)
	w.quiet()
	w.assertChanged(nil, []int{23}, nil, nil)
	third.SetDown(false)

	w.b.mustMirror().assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, third, jellyfinID(23))
}

func TestAnItemMissingFromTheShowThatWasReadIsANewStartWhenItComesBack(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.SetMissing(jellyfinID(22), true)
	w.playOnPlex(21)
	w.quiet()
	w.jellyfin.SetMissing(jellyfinID(22), false)
	w.jellyfin.Unwatch(jellyfinID(22), "alice")

	w.b.mustMirror().assertUnwatched(t, 0, 0, 0)

	w.assertChanged(nil, nil, []int{21, 22}, nil)
}

func TestAShowThatMayNotHaveBeenReadWholeIsLeftAlone(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.MoveToShow(jellyfinID(22), "Elsewhere", jellyfinID(80))
	w.jellyfin.SetProviderIDs(jellyfinAnime, "Elsewhere", map[string]string{"Tvdb": "500"})

	w.playOnPlex(21)
	done := w.quiet()

	w.assertNothingChanged()
	if got := w.linesWith("show left alone, as it may not have been read whole"); len(got) != 1 || done["outcome"] != "nothing_read" {
		t.Errorf("logged %v, finished with %v", got, done)
	}
	w.b.mustMirror().assertCounts(t, 1, 0, 0)
}

func TestMessagesWaitForTheRunThatIsActive(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.plex.PlayAt(plexID(33), w.clock.Now())
	marking, release := w.jellyfin.HoldResponses(jellyfinID(33))
	defer release()
	done := w.b.mirrorInBackground()
	<-marking

	w.playOnPlex(21)
	w.pass(time.Hour)
	settle()
	if got := w.jellyfin.Marks()[jellyfinID(21)]; got != nil {
		t.Errorf("mirrored during another run: %q", got)
	}
	before := len(w.groups())
	release()
	w.jellyfin.StopHolding()
	<-done
	w.poll("the message to be handled", func() bool { return len(w.groups()) == before+2 })

	w.assertChanged(nil, nil, []int{21, 33}, nil)
}

func TestTheNightlyBackupMirrorAndSyncAreOneRunThatMessagesWaitFor(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t, withDailyBackups)
	w.b.awaitBackups(2)
	w.b.setScheduledMirror(true)
	w.awaitStartingPoints(2)
	backingUp, release := w.jellyfin.HoldResponses("/Items")
	defer release()
	w.clock.Advance(day)
	<-backingUp

	w.playOnPlex(21)
	w.pass(time.Minute)
	settle()
	if got := w.groups(); len(got) != 0 {
		t.Errorf("handled during the nightly backup: %v", got)
	}
	release()
	w.jellyfin.StopHolding()
	w.poll("both runs", func() bool { return len(w.groups()) == 2 })

	w.assertChanged(nil, nil, []int{21}, nil)
	if last := w.b.lastMirrorRun(); last == nil || last.Trigger != "scheduled" || last.Marked != 1 {
		t.Errorf("last run %+v, want the scheduled one to have come first", last)
	}
}

func TestMessagesWaitForTheNightlySyncAfterTheBackupWithoutAScheduledMirror(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t, withDailyBackups, withAniListCredentials(), withFribb(frierenSeasonOne))
	w.b.awaitBackups(2)
	authorisedOnList(w.app, w.b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	w.b.setSchedule(true, "apply")
	backingUp, release := w.jellyfin.HoldResponses("/Items")
	defer release()
	w.clock.Advance(day)
	<-backingUp

	w.playOnPlex(21)
	stop := make(chan struct{})
	defer close(stop)
	go w.clock.RunUntil(stop)
	settle()
	release()
	w.jellyfin.StopHolding()
	w.poll("the message to be handled", func() bool { return len(w.groups()) == 1 })

	if got := w.progress(); got == 1 {
		t.Error("the sync had to wait for the next check")
	}
	w.assertChanged(nil, nil, []int{21}, nil)
}

func TestMessagesThatWaitAreDroppedWhenItIsTurnedOffOrTheAppStops(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.playOnPlex(21)
	w.b.setWebhookMirror(false)

	done := w.quiet()

	w.assertNothingChanged()
	if done["reason"] != "webhook mirror is off" {
		t.Errorf("finished with %v", done)
	}
	w.b.setWebhookMirror(true)
	w.awaitStartingPoints(2)
	w.playOnPlex(21)
	w.stop()
	if got := w.linesWith("webhook messages not mirrored"); len(got) != 1 || got[0]["reason"] != "the app is stopping" {
		t.Errorf("logged %v", got)
	}
	restarted := *w
	restarted.webhookApp = startWebhookApp(t, restartOf(w.app))
	restarted.b = restarted.signedIn("sub-alice", "Alice")
	w.clock.Advance(10 * time.Minute)
	settle()
	w.assertNothingChanged()

	restarted.b.mustMirror().assertCounts(t, 1, 0, 0)
}

func TestFailedChangesAndUnavailableServersAreLeftToTheNextMirror(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.FailMarks(jellyfinID(21))
	w.playOnPlex(21)
	w.quiet()
	w.jellyfin.FailMarks()
	w.jellyfin.SetDown(true)
	w.playOnPlex(24)
	if done := w.quiet(); done["reason"] != "too_few_reachable" {
		t.Errorf("finished with %v", done)
	}
	w.jellyfin.SetDown(false)
	tried := len(w.jellyfin.Marks()[jellyfinID(21)])
	w.clock.Advance(20 * time.Hour)
	settle()

	if got := w.jellyfin.Marks(); len(got[jellyfinID(21)]) != tried || got[jellyfinID(24)] != nil {
		t.Errorf("tried again: %v", got)
	}
	w.b.mustMirror().assertCounts(t, 2, 0, 0)
}

func TestAShowKnownByItsTMDBIDOnOneServerIsFound(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t, withFribb(datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, TMDBID: 5, Season: tvdb(1), Type: "TV"}))
	w.jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tmdb": "5"})

	w.playOnPlex(21)
	w.quiet()

	w.assertChanged(nil, nil, []int{21}, nil)
}

func TestAShowWithoutAnIDIsLeftAlone(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.plex.SetShowGUIDs("2", "Frieren")

	w.playOnPlex(21)
	w.quiet()

	w.assertNothingChanged()
	if got := w.linesWith("webhook show not mirrored"); len(got) != 1 || got[0]["reason"] != "No TVDB ID found for this show" {
		t.Errorf("logged %v", got)
	}
}

func TestOneShowIsMirroredAsAMirrorOfEverythingWould(t *testing.T) {
	t.Parallel()
	for name, arrange := range map[string]func(w *webhookMirror){
		"a file with several episodes": func(w *webhookMirror) {
			w.jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{ID: jellyfinID(41), ShowID: jellyfinID(frierenShow), Show: "Frieren", Season: 2, Number: 1, NumberEnd: 2, Title: "x", Path: "/media/both.mkv"})
			for n := 1; n <= 2; n++ {
				e := plexservertest.Episode{ID: plexID(40 + n), ShowID: plexID(frierenShow), Show: "Frieren", Season: 2, Number: n, Title: "x", File: "/media/both.mkv"}
				played(n)(&e)
				w.plex.AddEpisode("2", e)
			}
		},
		"only part of such a file played": func(w *webhookMirror) {
			w.jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{ID: jellyfinID(41), ShowID: jellyfinID(frierenShow), Show: "Frieren", Season: 2, Number: 1, NumberEnd: 2, Title: "x", Path: "/media/both.mkv"})
			first := plexservertest.Episode{ID: plexID(41), ShowID: plexID(frierenShow), Show: "Frieren", Season: 2, Number: 1, Title: "x", File: "/media/both.mkv"}
			played(1)(&first)
			w.plex.AddEpisode("2", first)
			w.plex.AddEpisode("2", plexservertest.Episode{ID: plexID(42), ShowID: plexID(frierenShow), Show: "Frieren", Season: 2, Number: 2, Title: "x", File: "/media/both.mkv"})
		},
		"another numbering": func(w *webhookMirror) {
			for n := 1; n <= 3; n++ {
				ids := map[string]string{"Tvdb": string(rune('0' + n))}
				w.jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{ID: jellyfinID(40 + n), ShowID: jellyfinID(frierenShow), Show: "Frieren", Season: 2, Number: n + 6, Title: "x", ProviderIDs: ids})
				e := plexservertest.Episode{ID: plexID(40 + n), ShowID: plexID(frierenShow), Show: "Frieren", Season: 2, Number: n, Title: "x", GUIDs: []string{"tvdb://" + ids["Tvdb"]}}
				played(n)(&e)
				w.plex.AddEpisode("2", e)
			}
		},
		"a special without an id": func(w *webhookMirror) {
			e := plexservertest.Episode{ID: plexID(41), ShowID: plexID(frierenShow), Show: "Frieren", Season: 0, Number: 1, Title: "x"}
			played(1)(&e)
			w.plex.AddEpisode("2", e)
			w.jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{ID: jellyfinID(41), ShowID: jellyfinID(frierenShow), Show: "Frieren", Season: 0, Number: 1, Title: "x"})
		},
		"several unwatches and plays": func(w *webhookMirror) {
			w.plex.Unwatch(plexID(22))
			w.jellyfin.Unwatch(jellyfinID(23), "alice")
			w.jellyfin.PlayAt(jellyfinID(25), "alice", w.clock.Now())
		},
		"two copies on one server": func(w *webhookMirror) {
			w.jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{ID: jellyfinID(41), ShowID: jellyfinID(80), Show: "Frieren", Season: 1, Number: 1, Title: "x"})
			w.plex.AddEpisode("2", plexservertest.Episode{ID: plexID(42), ShowID: plexID(80), Show: "Frieren again", Season: 1, Number: 2, Title: "x"})
			w.plex.SetShowGUIDs("2", "Frieren again", "tvdb://77")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			changed := func(mirror func(w *webhookMirror)) [][]string {
				w := startWebhookMirror(t)
				arrange(w)
				w.plex.PlayAt(plexID(21), w.clock.Now())
				mirror(w)
				var marked []string
				for id, dates := range w.jellyfin.Marks() {
					marked = append(append(marked, id), dates...)
				}
				slices.Sort(marked)
				return [][]string{slices.Sorted(slices.Values(w.plex.Marks())), w.plex.Unmarks(), marked, w.jellyfin.Unmarks()}
			}

			all := changed(func(w *webhookMirror) { w.b.mustMirror() })
			one := changed(func(w *webhookMirror) { w.send(finishedOnPlex, 21); w.quiet() })

			if !slices.EqualFunc(one, all, slices.Equal) {
				t.Errorf("one show: %q\nwant as everything: %q", one, all)
			}
		})
	}
}

func TestTheLogFollowsAMessageFromArrivingToItsResult(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.FailMarks(jellyfinID(24))
	w.plex.PlayAt(plexID(24), w.clock.Now())
	w.playOnPlex(21)
	w.pass(10 * time.Second)
	w.send(markedOnJellyfin, 31)
	w.quiet()

	arrived := w.linesWith("webhook message waits to be mirrored")
	if len(arrived) != 2 || arrived[0]["message_id"] == nil || arrived[0]["item_id"] != plexID(21) || arrived[0]["show_id"] != plexID(frierenShow) {
		t.Fatalf("arrived: %v", arrived)
	}
	runID := arrived[0]["run_id"]
	id := func(src string) float64 { return float64(w.b.sourceAt(src).ID) }
	for msg, want := range map[string]logLine{
		"webhook message waits to be mirrored": {"run_id": runID, "message_id": arrived[1]["message_id"], "waiting_shows": 2.0},
		"webhook show not mirrored":            {"run_id": runID, "reason": "mirror already knows this", "media_source_id": id(w.jellyfin.URL), "show_id": jellyfinID(mushishiShow)},
		"mirror started":                       {"run_id": runID, "trigger": "webhook", "messages": 2.0, "shows": 2.0, "waited": float64(40 * time.Second)},
		"media source read":                    {"run_id": runID, "media_source_id": id(w.jellyfin.URL), "shows": 1.0, "episodes": 6.0},
		"mirror finished":                      {"run_id": runID, "outcome": "succeeded", "marked": 1.0, "failed": 1.0, "not_needed": 0.0},
	} {
		assertLogged(t, w.linesWith(msg), want)
	}
	assertLogged(t, w.linesWith("mirror change"), logLine{"run_id": runID, "level": "INFO", "episode": "1x1", "outcome": "marked"}, logLine{"run_id": runID, "level": "INFO", "episode": "1x4", "outcome": "failed"})
	for _, line := range w.linesWith("media source read") {
		if line["run_id"] == runID && line["duration"] == nil {
			t.Errorf("no duration on %v", line)
		}
	}
	private := append([]string{"tok-a", "/media/", secretOf(w.plexAddress), secretOf(w.jellyfinAddress)}, w.jellyfin.IssuedTokens()...)
	for _, address := range []string{w.plex.URL, w.jellyfin.URL} {
		parsed, _ := url.Parse(address)
		private = append(private, parsed.Host)
	}
	assertPrivate(t, w.logs, private)
}

func TestAnIDMadeOfTheAddressIsNeverLogged(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	secret := secretOf(w.plexAddress)
	message := examplePlexWebhook(t, "finish_by_owner", 0)

	w.deliver(w.plexAddress, message.ContentType, aboutEpisode(message.Body, plexID(21), secret, plexID(frierenShow), secret))
	w.quiet()

	w.assertNothingChanged()
	assertPrivate(t, w.logs, []string{secret})
}
