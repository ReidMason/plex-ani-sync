package server_test

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

// removalsOf approves every removal of a plan, or only the given items, and no addition.
func removalsOf(plan restorePlan, itemIDs ...string) map[string]any {
	if itemIDs == nil {
		for _, show := range plan.MediaSource.Removals {
			for _, e := range show.Episodes {
				itemIDs = append(itemIDs, e.ItemID)
			}
		}
	}
	return map[string]any{"planMadeAt": plan.MadeAt, "removals": itemIDs}
}

func (b *browser) mustApplyRestorePlan(body map[string]any) restoreApplied {
	b.t.Helper()
	status, applied := b.applyRestorePlan(body)
	if status != http.StatusOK {
		b.t.Fatalf("restoring: status %d %+v", status, applied)
	}
	return applied
}

func TestOnlyApprovedRemovalsAreMarkedAsUnwatched(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, played(5))
	addEpisodes(srv, "Frieren", 1, 2, 4, nil)
	b.mustAdd(srv.URL)
	made := b.mustBackUpAll().Backups[0]
	srv.Unwatch(plexItem(0))
	srv.PlayAt(plexItem(1), playedDaysAgo(2))
	srv.PlayAt(plexItem(2), playedDaysAgo(1))
	plan := b.mustMakeRestorePlan(made.ID)

	b.mustRestore(plan).assertCounts(t, 1, 0, 0)
	if sent := srv.Unmarks(); len(sent) != 0 {
		t.Errorf("unmarked %v without approval", sent)
	}
	applied := b.mustApplyRestorePlan(removalsOf(plan, plexItem(1)))

	applied.assertCounts(t, 1, 0, 0)
	applied.Plan.assert(t, nil, []string{"Frieren 1x3"}, nil)
	assertPlays(t, srv, map[string]plexservertest.Plays{plexItem(1): {}, plexItem(2): {Count: 1, Last: playedDaysAgo(1)}})
	if sent := srv.Unmarks(); !slices.Equal(sent, []string{plexItem(1)}) {
		t.Errorf("unmarked %v, want only the approved one", sent)
	}
	if newest := b.backups()[0]; newest != applied.Backup || newest.Trigger != "before_restore" {
		t.Errorf("newest backup %+v, want the one made before the restore %+v", newest, applied.Backup)
	}
}

// everythingIn approves every change of a plan.
func everythingIn(plan restorePlan) map[string]any {
	body := additionsOf(plan)
	body["removals"] = removalsOf(plan)["removals"]
	return body
}

func TestRestoringEverythingLeavesPlexAsItWas(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	srv.SetClock(p.clock.Now)
	addEpisodes(srv, "Frieren", 1, 1, 12, playedWithGUIDs())
	addEpisodes(srv, "Frieren", 1, 13, 24, nil)
	addEpisodes(srv, "Bleach", 1, 1, 1, func(e *plexservertest.Episode) { e.LastViewedAt, e.ViewOffset = playedDaysAgo(4).Unix(), 300000 })
	b.mustAdd(srv.URL)
	before := b.mustBackUpAll().Backups[0]
	for n := range 6 {
		srv.Unwatch(plexItem(n))
		srv.PlayAt(plexItem(12+n), testStart)
	}

	b.mustApplyRestorePlan(everythingIn(b.mustMakeRestorePlan(before.ID))).assertCounts(t, 12, 0, 0)

	b.mustMakeRestorePlan(before.ID).assert(t, nil, nil, nil)
	p.clock.Advance(time.Hour)
	b.assertSameHistory(before, b.mustBackUpAll().Backups[0])
}

func TestRestoringEverythingLeavesJellyfinAsItWas(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddUser("bea", jellyfinPassword)
	addJellyfinEpisodes(srv, "Frieren", "77", 1, 2, playedByAlice(60))
	addJellyfinEpisodes(srv, "Frieren", "77", 3, 3, map[string]time.Time{"bea": playedDaysAgo(9)})
	srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 4, NumberEnd: 5, Title: "x"})
	srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{
		Show: "Frieren", Season: 1, Number: 6, Title: "x", StartedBy: playedByAlice(3), ResumePositions: map[string]time.Duration{"alice": time.Minute},
	})
	b.mustAddJellyfin(srv)
	before := b.mustBackUpAll().Backups[0]
	srv.Unwatch(jellyfinItem(0), "alice")
	srv.PlayAt(jellyfinItem(2), "alice", testStart)
	srv.PlayAt(jellyfinItem(3), "alice", testStart)
	plan := b.mustMakeRestorePlan(before.ID)
	plan.assert(t, []string{"Frieren 1x1"}, []string{"Frieren 1x3", "Frieren 1x4-5"}, nil)

	b.mustApplyRestorePlan(everythingIn(plan)).assertCounts(t, 4, 0, 0)

	if got := srv.PlaysOf(jellyfinItem(2), "bea"); got.Count != 1 {
		t.Errorf("another user has %+v, want their play kept", got)
	}
	if sent := srv.Unmarks(); len(sent) != 2 {
		t.Errorf("unmarked %v, want the file holding two Episodes unmarked once", sent)
	}
	b.assertSameHistory(before, b.mustBackUpAll().Backups[0])
}

func TestWhatWasUnwatchedCanBeRestoredFromTheBackupMadeJustBefore(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	addJellyfinEpisodes(srv, "Frieren", "77", 1, 2, nil)
	b.mustAddJellyfin(srv)
	empty := b.mustBackUpAll().Backups[0]
	srv.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(20))
	srv.PlayAt(jellyfinItem(1), "alice", playedDaysAgo(10))
	watched := b.mustBackUpAll().Backups[0]

	removed := b.mustApplyRestorePlan(removalsOf(b.mustMakeRestorePlan(empty.ID)))
	removed.assertCounts(t, 2, 0, 0)
	b.assertSameHistory(empty, b.mustBackUpAll().Backups[0])
	b.mustRestore(b.mustMakeRestorePlan(removed.Backup.ID)).assertCounts(t, 2, 0, 0)

	b.assertSameHistory(watched, b.mustBackUpAll().Backups[0])
}

// watchedSinceBackup has all seven Episodes played since the Backup the plan was made from, where item 0 is Episode 1.
func watchedSinceBackup(t *testing.T) (*app, *browser, *plexservertest.Server, restorePlan) {
	t.Helper()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	srv.SetClock(p.clock.Now)
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	for n := 1; n <= 7; n++ {
		addEpisodes(srv, "Frieren", 1, n, n, withGUIDs("tvdb://"+plexItem(n)))
	}
	b.mustAdd(srv.URL)
	made := b.mustBackUpAll().Backups[0]
	for n := range 7 {
		srv.PlayAt(plexItem(n), playedDaysAgo(1))
	}
	return p, b, srv, b.mustMakeRestorePlan(made.ID)
}

// Few enough are marked at once for the last to be checked after the first mark.
func beforeTheLastIsChecked(srv *plexservertest.Server, change func()) {
	var once sync.Once
	srv.OnMark(func(string) { once.Do(change) })
}

func TestAnEpisodeAlreadyUnplayedKeepsItsResumePosition(t *testing.T) {
	t.Parallel()
	_, b, srv, plan := watchedSinceBackup(t)
	restart := func(item string) {
		srv.Unwatch(item)
		srv.StartAt(item, testStart, 300000)
	}
	restart(plexItem(0))
	beforeTheLastIsChecked(srv, func() { restart(plexItem(6)) })

	applied := b.mustApplyRestorePlan(removalsOf(plan))

	applied.assertCounts(t, 5, 2, 0)
	applied.Plan.assert(t, nil, nil, nil)
	for _, item := range []string{plexItem(0), plexItem(6)} {
		if got := srv.DetailsOf(item); got != (plexservertest.Details{LastViewedAt: testStart.Unix(), ViewOffset: 300000}) {
			t.Errorf("%s has %+v, want its resume position kept", item, got)
		}
		if slices.Contains(srv.Unmarks(), item) {
			t.Errorf("unmarked %s", item)
		}
	}
}

func (p restorePlan) assertRemovalFailures(t *testing.T, want ...string) {
	t.Helper()
	p.MediaSource.Additions = p.MediaSource.Removals
	p.assertFailures(t, want...)
}

func TestAnEpisodePlayedAgainSinceThePlanIsNotUnwatched(t *testing.T) {
	t.Parallel()
	_, b, srv, plan := watchedSinceBackup(t)
	srv.PlayAt(plexItem(0), testStart)
	beforeTheLastIsChecked(srv, func() { srv.PlayAt(plexItem(6), testStart) })

	applied := b.mustApplyRestorePlan(removalsOf(plan))

	applied.assertCounts(t, 5, 0, 2)
	applied.Plan.assertRemovalFailures(t,
		"Frieren 1x1: It has been played again since this plan was made. Make a new plan to see it",
		"Frieren 1x7: It was played again during the restore")
	playedAgain := plexservertest.Plays{Count: 2, Last: testStart}
	assertPlays(t, srv, map[string]plexservertest.Plays{plexItem(0): playedAgain, plexItem(6): playedAgain})
}

func TestAnItemThatIsAnotherEpisodeByTheTimeItIsRestoredIsNotUnwatched(t *testing.T) {
	t.Parallel()
	_, b, srv, plan := watchedSinceBackup(t)
	srv.Reidentify(plexItem(0), "tvdb://another")

	applied := b.mustApplyRestorePlan(removalsOf(plan, plexItem(0), plexItem(1)))

	applied.assertCounts(t, 1, 0, 1)
	if failure := applied.Plan.MediaSource.Removals[0].Episodes[0].Failure; failure != "Its ID on the server now belongs to a different episode" {
		t.Errorf("failure %q", failure)
	}
	if sent := srv.Unmarks(); !slices.Equal(sent, []string{plexItem(1)}) {
		t.Errorf("unmarked %v, want only the Episode that is still the same", sent)
	}
}

func TestUnwatchingOneEpisodeOfASharedPlexFileLeavesTheOthersWatched(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 3, func(e *plexservertest.Episode) { e.File = "/media/shared.mkv" })
	b.mustAdd(srv.URL)
	made := b.mustBackUpAll().Backups[0]
	srv.PlayAt(plexItem(0), testStart)
	srv.PlayAt(plexItem(1), testStart)

	applied := b.mustApplyRestorePlan(removalsOf(b.mustMakeRestorePlan(made.ID), plexItem(0)))

	applied.assertCounts(t, 1, 0, 0)
	applied.Plan.assert(t, nil, []string{"Frieren 1x2"}, nil)
	assertPlays(t, srv, map[string]plexservertest.Plays{plexItem(0): {}, plexItem(1): {Count: 1, Last: testStart}})
}

func TestAFailedUnwatchStaysInThePlanWithItsReasonAndCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	p, b, srv, plan := watchedSinceBackup(t)
	srv.FailMarks(plexItem(0))

	applied := b.mustApplyRestorePlan(removalsOf(plan, plexItem(0), plexItem(1)))

	applied.assertCounts(t, 1, 0, 1)
	const failure = "The server gave no clear answer, so it may or may not have been marked"
	if got := applied.Plan.MediaSource.Removals[0].Episodes[0].Failure; got != failure {
		t.Errorf("failure %q", got)
	}
	srv.FailMarks()
	p.clock.Advance(time.Hour)
	_, kept := b.storedRestorePlan()
	b.mustApplyRestorePlan(removalsOf(kept, plexItem(0))).assertCounts(t, 1, 0, 0)
	b.removeServer(srv.URL)

	records := b.mirrorRecords()
	got := summaries(records)
	slices.Sort(got[1:])
	if want := []string{"Frieren 1x1 succeeded", "Frieren 1x1 unconfirmed: " + failure, "Frieren 1x2 succeeded"}; !slices.Equal(got, want) {
		t.Errorf("records %q, want %q", got, want)
	}
	for _, r := range records {
		if r.WrittenBy != "restore" || r.MarkedAs != "unwatched" || r.MediaSource.URL != srv.URL {
			t.Errorf("record %+v, want an unwatch by a restore", r)
		}
	}
}

func TestUnwatchingStopsOnceTheServerStopsAnswering(t *testing.T) {
	t.Parallel()
	_, b, srv, plan := watchedSinceBackup(t)
	srv.GoDownOnMark(false)

	applied := b.mustApplyRestorePlan(removalsOf(plan))
	srv.SetDown(false)

	applied.assertCounts(t, 0, 0, 7)
	for _, e := range applied.Plan.MediaSource.Removals[0].Episodes {
		if e.Failure == "" {
			t.Errorf("%s was left without a reason", e)
		}
		if srv.PlaysOf(e.ItemID).Count != 1 {
			t.Errorf("%s was unwatched", e)
		}
	}
}

// mirroredThenUnwatched has Episode 1 mirrored to Plex from a play 60 days ago, and then unwatched there by a Restore a minute later. The Show is dropped on AniList.
func mirroredThenUnwatched(t *testing.T, prepare func(*plexservertest.Server)) (*app, *browser, *plexservertest.Server) {
	t.Helper()
	p, b, _, plex := droppedToPlex(t, playedByAlice(60))
	var made backup
	for _, each := range b.mustBackUpAll().Backups {
		if each.Origin.Kind == "plex" {
			made = each
		}
	}
	prepare(plex)
	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(plex.URL)[0])
	plex.SetDown(false)
	if plex.PlaysOf(plexItem(0)).Count != 1 {
		t.Fatal("want the Episode mirrored")
	}
	p.clock.Advance(time.Minute)
	b.mustApplyRestorePlan(removalsOf(b.mustMakeRestorePlan(made.ID))).assertCounts(t, 1, 0, 0)
	p.clock.Advance(time.Minute)
	return p, b, plex
}

func TestUnwatchingAMirroredEpisodeEndsItsFalsePlay(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*plexservertest.Server){
		"with a known false date":    func(*plexservertest.Server) {},
		"with an unknown false date": func(plex *plexservertest.Server) { plex.GoDownOnMark(true) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			t.Run("so a real play counts", func(t *testing.T) {
				t.Parallel()
				p, b, plex := mirroredThenUnwatched(t, prepare)

				plex.PlayAt(plexItem(0), p.clock.Now())

				b.assertBackToWatching()
			})
			t.Run("until it is mirrored again", func(t *testing.T) {
				t.Parallel()
				_, b, plex := mirroredThenUnwatched(t, prepare)

				b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(plex.URL)[0]).assertCounts(t, 1, 0, 0)

				assertPlayedOnce(t, plex, 0)
				b.assertLastWatched(map[string]int{"Frieren": 60})
				b.assertStaysDropped()
			})
			t.Run("until it is restored again", func(t *testing.T) {
				t.Parallel()
				_, b, plex := mirroredThenUnwatched(t, prepare)
				undo := b.backups()[0]

				b.mustRestore(b.mustMakeRestorePlan(undo.ID)).assertCounts(t, 1, 0, 0)

				assertPlayedOnce(t, plex, 0)
				b.assertLastWatched(map[string]int{"Frieren": 60})
				b.assertStaysDropped()
			})
		})
	}
}

func TestAFalseDateFromBeforeAnUnwatchIsStillFalse(t *testing.T) {
	t.Parallel()
	p, b, plex := mirroredThenUnwatched(t, func(*plexservertest.Server) {})

	// Another Plex Account on the server can still have the mirrored play.
	plex.PlayAt(plexItem(0), p.clock.Now().Add(-2*time.Minute))

	b.assertLastWatched(map[string]int{"Frieren": 60})
}

func TestAMirrorNeverUnwatchesWhatARestoreDid(t *testing.T) {
	t.Parallel()
	_, b, plex := mirroredThenUnwatched(t, func(*plexservertest.Server) {})
	before := plex.Unmarks()

	plan := b.mustMakeMirrorPlan()
	plan.assertProposed(t, plex.URL, "Frieren 1x1", "Frieren 1x2")
	b.mustApplyMirrorPlan(plan.changesOn(plex.URL)...).assertCounts(t, 2, 0, 0)

	if after := plex.Unmarks(); !slices.Equal(after, before) {
		t.Errorf("unmarked %v, want only what the Restore did %v", after, before)
	}
}

func TestRemovalsOnAnotherServerOnlyUnwatchItemsWhoseEpisodesWereAllUnwatched(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexAndJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 1, 3, nil)
	addEpisodes(plex, "Frieren", 1, 4, 4, played(5))
	for _, first := range []int{1, 3, 5} {
		jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: first, NumberEnd: first + 1, Title: "x", PlayedBy: playedByAlice(2)})
	}
	jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	made := b.mustBackUp(b.mustAdd(plex.URL))

	plan := b.mustMakeRestorePlanTo(made, b.mustAddJellyfin(jellyfin))

	plan.assert(t, nil, []string{"Frieren 1x1-2"},
		[]string{"Frieren 1x3: The server holds it together with other episodes, which the backup doesn't have or has with another watched state"})
	if status, applied := b.applyRestorePlan(removalsOf(plan, jellyfinItem(1))); status != http.StatusConflict || applied.Error != "changes_not_in_plan" {
		t.Errorf("approving a skipped item: status %d %+v", status, applied)
	}
	applied := b.mustApplyRestorePlan(removalsOf(plan))
	applied.assertCounts(t, 2, 0, 0)
	if sent := jellyfin.Unmarks(); !slices.Equal(sent, []string{jellyfinItem(0)}) {
		t.Errorf("unmarked %v, want only the item whose Episodes were all unwatched", sent)
	}
	if sent := plex.Unmarks(); len(sent) != 0 {
		t.Errorf("unmarked %v on the server the backup is of", sent)
	}
	b.mustRestore(b.mustMakeRestorePlan(applied.Backup.ID)).assertCounts(t, 2, 0, 0)
	if got := jellyfin.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 || !got.Last.Equal(playedDaysAgo(2)) {
		t.Errorf("after undoing it has %+v, want its play back", got)
	}
}

func TestARemovalOnAnotherServerThatNoLongerCertainlyMatchesTheBackupIsLeftAlone(t *testing.T) {
	t.Parallel()
	_, b, old, other := twoMediaSources(t)
	for _, srv := range []*plexservertest.Server{old, other} {
		srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
		srv.SetShowGUIDs("2", "Bleach", "tvdb://78")
	}
	for n, id := range []string{"tvdb://1", "tvdb://2", "tvdb://3"} {
		addEpisodes(old, "Frieren", 1, n+1, n+1, withGUIDs(id))
	}
	addEpisodes(old, "Bleach", 1, 1, 1, nil)
	addEpisodes(other, "Frieren", 1, 1, 3, played(1))
	addEpisodes(other, "Bleach", 1, 1, 1, played(1))
	made := b.mustBackUp(b.mustAdd(old.URL))
	plan := b.mustMakeRestorePlanTo(made, b.mustAdd(other.URL))
	plan.assert(t, nil, []string{"Bleach 1x1", "Frieren 1x1", "Frieren 1x2", "Frieren 1x3"}, nil)
	if status := b.deleteBackup(made.ID); status != http.StatusNoContent {
		t.Fatalf("deleting the backup: status %d", status)
	}
	// Item 0 is now an Episode the Backup doesn't have, and items 1 and 2 could both be Episode 2.
	other.Reidentify(plexItem(0), "tvdb://9")
	other.Reidentify(plexItem(2), "tvdb://2")

	applied := b.mustApplyRestorePlan(removalsOf(plan))

	applied.assertCounts(t, 1, 0, 3)
	applied.Plan.assertRemovalFailures(t,
		"Frieren 1x1: It no longer matches an episode in the backup",
		"Frieren 1x2: It no longer matches an episode in the backup",
		"Frieren 1x3: It has been identified differently since this plan was made. Make a new plan to see it")
	if sent := other.Unmarks(); !slices.Equal(sent, []string{plexItem(3)}) {
		t.Errorf("unmarked %v, want only the one that still matches", sent)
	}
}
