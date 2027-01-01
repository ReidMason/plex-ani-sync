package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type restoreApplied struct {
	Plan        restorePlan    `json:"plan"`
	Backup      backup         `json:"backup"`
	Written     int            `json:"written"`
	NotNeeded   int            `json:"notNeeded"`
	Failed      int            `json:"failed"`
	Error       string         `json:"error"`
	Unavailable []failedBackup `json:"unavailableMediaSources"`
}

func (b *browser) applyRestorePlan(body map[string]any) (int, restoreApplied) {
	b.t.Helper()
	status, raw := b.postJSON("/api/restore/plan/apply", body)
	var out restoreApplied
	_ = json.Unmarshal(raw, &out)
	return status, out
}

// additionsOf approves every addition of a plan, or only the given items.
func additionsOf(plan restorePlan, itemIDs ...string) map[string]any {
	if itemIDs == nil {
		for _, show := range plan.MediaSource.Additions {
			for _, e := range show.Episodes {
				itemIDs = append(itemIDs, e.ItemID)
			}
		}
	}
	return map[string]any{"planMadeAt": plan.MadeAt, "additions": itemIDs}
}

func (b *browser) mustRestore(plan restorePlan, itemIDs ...string) restoreApplied {
	b.t.Helper()
	status, applied := b.applyRestorePlan(additionsOf(plan, itemIDs...))
	if status != http.StatusOK {
		b.t.Fatalf("restoring: status %d %+v", status, applied)
	}
	return applied
}

func (a restoreApplied) assertCounts(t *testing.T, written, notNeeded, failed int) {
	t.Helper()
	if a.Written != written || a.NotNeeded != notNeeded || a.Failed != failed {
		t.Errorf("written %d, not needed %d, failed %d; want %d, %d, %d", a.Written, a.NotNeeded, a.Failed, written, notNeeded, failed)
	}
}

func assertPlays(t *testing.T, srv *plexservertest.Server, want map[string]plexservertest.Plays) {
	t.Helper()
	for item, plays := range want {
		if got := srv.PlaysOf(item); got != plays {
			t.Errorf("%s has %+v, want %+v", item, got, plays)
		}
	}
}

func TestApprovedEpisodesAreMarkedAsWatchedAgainAfterTheServerIsBackedUp(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	srv.SetClock(p.clock.Now)
	srv.Unwatch(plexItem(0))
	srv.Unwatch(plexItem(1))
	srv.PlayAt(plexItem(2), testStart)
	plan := b.mustMakeRestorePlan(made.ID)
	p.clock.Advance(time.Hour)

	applied := b.mustRestore(plan)

	applied.assertCounts(t, 2, 0, 0)
	applied.Plan.assert(t, nil, []string{"Frieren 1x3"}, nil)
	restored := plexservertest.Plays{Count: 1, Last: p.clock.Now()}
	assertPlays(t, srv, map[string]plexservertest.Plays{plexItem(0): restored, plexItem(1): restored, plexItem(2): {Count: 1, Last: testStart}})
	newest := b.backups()[0]
	if newest != applied.Backup || newest.Trigger != "before_restore" || !newest.MadeAt.Equal(p.clock.Now()) || newest.Items != 3 {
		t.Errorf("newest backup %+v, want the one made before the restore %+v", newest, applied.Backup)
	}
	if _, kept := b.storedRestorePlan(); len(kept.MediaSource.Additions) != 0 {
		t.Errorf("kept %+v, want what was restored gone from the plan", kept.MediaSource)
	}
	undo := b.mustMakeRestorePlan(newest.ID)
	undo.assert(t, nil, []string{"Frieren 1x1", "Frieren 1x2"}, nil)
}

// assertSameHistory compares what two Backups hold, apart from when they were made.
func (b *browser) assertSameHistory(before, after backup) {
	b.t.Helper()
	linesOf := func(made backup) []string {
		var document map[string]any
		if err := json.Unmarshal([]byte(unpacked(b.t, b.mustDownloadBackup(made.ID))), &document); err != nil {
			b.t.Fatal(err)
		}
		delete(document, "madeAt")
		indented, _ := json.MarshalIndent(document, "", " ")
		return strings.Split(string(indented), "\n")
	}
	want, got := linesOf(before), linesOf(after)
	if len(got) != len(want) {
		b.t.Errorf("the server holds\n%s\nwant as it was\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		return
	}
	for i := range want {
		if got[i] != want[i] {
			b.t.Errorf("line %d: %s, want as it was: %s", i, got[i], want[i])
		}
	}
}

func TestAnEpisodeWithoutANumberOrIDsKeepsItsRealDateInBackupsAfterARestore(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	srv.SetClock(p.clock.Now)
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, WithoutNumber: true, Title: "Recap", ViewCount: 1, LastViewedAt: playedDaysAgo(40).Unix()})
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, WithoutNumber: true, Title: "Preview", ViewCount: 1, LastViewedAt: playedDaysAgo(9).Unix()})
	b.mustAdd(srv.URL)
	before := b.mustBackUpAll().Backups[0]
	srv.Unwatch(plexItem(0))
	srv.Unwatch(plexItem(1))

	b.mustRestore(b.mustMakeRestorePlan(before.ID)).assertCounts(t, 2, 0, 0)

	b.assertSameHistory(before, b.mustBackUpAll().Backups[0])
}

func TestRestoringAllThatWasUnwatchedLeavesPlexAsItWas(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	srv.SetClock(p.clock.Now)
	srv.AddLibrary("9", "show", "Drama")
	srv.SetShowGUIDs("2", "Frieren", "tmdb://5")
	addEpisodes(srv, "Frieren", 1, 1, 12, playedWithGUIDs())
	addEpisodes(srv, "Frieren", 1, 13, 14, nil)
	addEpisodes(srv, "Without IDs", 1, 1, 1, played(40))
	addEpisodes(srv, "Also Without IDs", 1, 1, 1, played(70))
	srv.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "Mini Anime", ViewCount: 1, LastViewedAt: playedDaysAgo(3).Unix()})
	srv.AddEpisode("9", plexservertest.Episode{Show: "Lost", Season: 1, Number: 1, Title: "Pilot", ViewCount: 1, LastViewedAt: playedDaysAgo(90).Unix()})
	b.mustAdd(srv.URL)
	before := b.mustBackUpAll().Backups[0]
	for n := range 12 {
		srv.Unwatch(plexItem(n))
	}
	for _, n := range []int{14, 15, 16} {
		srv.Unwatch(plexItem(n))
	}
	srv.Unwatch("9-episode-0")

	b.mustRestore(b.mustMakeRestorePlan(before.ID)).assertCounts(t, 16, 0, 0)

	b.mustMakeRestorePlan(before.ID).assert(t, nil, nil, nil)
	p.clock.Advance(time.Hour)
	b.assertSameHistory(before, b.mustBackUpAll().Backups[0])
}

func TestRestoringAllThatWasUnwatchedLeavesJellyfinAsItWasWithItsDates(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddUser("bea", jellyfinPassword)
	addJellyfinEpisodes(srv, "Frieren", "77", 1, 1, playedByAlice(60))
	srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 2, NumberEnd: 3, Title: "x", PlayedBy: map[string]time.Time{"alice": playedDaysAgo(30).Add(1234500 * time.Nanosecond)}})
	addJellyfinEpisodes(srv, "Frieren", "77", 4, 4, nil)
	b.mustAddJellyfin(srv)
	before := b.mustBackUpAll().Backups[0]
	srv.Unwatch(jellyfinItem(0), "alice")
	srv.Unwatch(jellyfinItem(1), "alice")

	b.mustRestore(b.mustMakeRestorePlan(before.ID)).assertCounts(t, 3, 0, 0)

	if got := srv.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 || !got.Last.Equal(playedDaysAgo(60)) {
		t.Errorf("plays %+v, want one on the original date", got)
	}
	if got := srv.PlaysOf(jellyfinItem(0), "bea"); got.Count != 0 {
		t.Errorf("another user has %+v", got)
	}
	b.assertSameHistory(before, b.mustBackUpAll().Backups[0])
}

func TestAnUnknownPlayDateIsNotReplacedByTheDateOfTheRestore(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, plex := animeSetup(t, p)
	plex.SetClock(p.clock.Now)
	addEpisodes(plex, "Frieren", 1, 1, 1, func(e *plexservertest.Episode) { e.ViewCount = 1 })
	b.mustAdd(plex.URL)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, map[string]time.Time{"alice": {}})
	b.mustAddJellyfin(jellyfin)
	before := b.mustBackUpAll().Backups
	plex.Unwatch(plexItem(0))
	jellyfin.Unwatch(jellyfinItem(0), "alice")

	for _, made := range before {
		b.mustRestore(b.mustMakeRestorePlan(made.ID)).assertCounts(t, 1, 0, 0)
	}

	if plex.PlaysOf(plexItem(0)).Last.IsZero() || jellyfin.PlaysOf(jellyfinItem(0), "alice").Last.IsZero() {
		t.Fatal("want both servers to show a date")
	}
	for i, made := range b.mustBackUpAll().Backups {
		b.assertSameHistory(before[i], made)
	}
}

func TestNothingIsRestoredUnlessTheServerCanBeBackedUpFirst(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		breakServer func(*plexservertest.Server)
		reason      string
	}{
		"down":                        {func(srv *plexservertest.Server) { srv.SetDown(true) }, "It could not be reached"},
		"one library failing":         {func(srv *plexservertest.Server) { srv.AddLibrary("9", "show", "Drama"); srv.FailLibrary("9") }, "Its answer could not be read"},
		"no episodes":                 {func(srv *plexservertest.Server) { srv.RemoveLibrary("2") }, "It has no episodes, so its libraries may be missing"},
		"no access":                   {func(srv *plexservertest.Server) { srv.Forbid("tok-a") }, "It refused access to its libraries"},
		"a title that can't be saved": {func(srv *plexservertest.Server) { addEpisodes(srv, "Frieren", 1, 4, 4, titled("Magic\x00")) }, "Its answer could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			captured, logs := withCapturedLogs()
			_, b, srv, made := watchedThenBackedUp(t, captured)
			srv.Unwatch(plexItem(0))
			plan := b.mustMakeRestorePlan(made.ID)
			c.breakServer(srv)

			status, applied := b.applyRestorePlan(additionsOf(plan))

			if status != http.StatusBadGateway || applied.Error != "restore_target_unavailable" || len(applied.Unavailable) != 1 || applied.Unavailable[0].Reason != c.reason {
				t.Errorf("status %d %+v, want %q", status, applied, c.reason)
			}
			b.assertNothingRestored(srv, plan)
			if failed := b.backupStatus().Unavailable; len(failed) != 1 || failed[0].Reason != c.reason {
				t.Errorf("backups page shows %+v", failed)
			}
			logs.assertOneFailedBackup(t)
		})
	}
}

func (b *browser) assertNothingRestored(srv *plexservertest.Server, plan restorePlan) {
	b.t.Helper()
	if marks := slices.Concat(srv.Marks(), srv.Unmarks()); len(marks) != 0 {
		b.t.Errorf("marked %v, want nothing written", marks)
	}
	if backups := b.backups(); len(backups) != 1 {
		b.t.Errorf("backups %+v, want only the first", backups)
	}
	if _, kept := b.storedRestorePlan(); !reflect.DeepEqual(kept, plan) {
		b.t.Errorf("kept\n%+v, want\n%+v", kept, plan)
	}
}

func TestNothingIsRestoredToAnotherPlexAccountThanThePlanWasMadeFor(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*app, *browser){
		"another one linked":        func(p *app, b *browser) { b.link(p, "tok-b", "bea_plex") },
		"it can't be confirmed now": func(p *app, _ *browser) { p.tv.SetDown(true) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, srv, made := watchedThenBackedUp(t)
			srv.Allow("tok-b")
			srv.Unwatch(plexItem(0))
			plan := b.mustMakeRestorePlan(made.ID)
			change(p, b)

			if status, applied := b.applyRestorePlan(additionsOf(plan)); status != http.StatusConflict || applied.Error != "restore_account_changed" {
				t.Errorf("status %d %+v", status, applied)
			}
			b.assertNothingRestored(srv, plan)
		})
	}
}

func TestABackupOfAnotherPlexAccountCanBeRestoredAndStaysMarkedAsSuch(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	srv.Allow("tok-b")
	b.link(p, "tok-b", "bea_plex")
	srv.Unwatch(plexItem(0))
	srv.Unwatch(plexItem(1))

	applied := b.mustRestore(b.mustMakeRestorePlan(made.ID), plexItem(0))

	applied.assertCounts(t, 1, 0, 0)
	if applied.Plan.MediaSource.Account != "different" {
		t.Errorf("account %q, want what is left still marked as another's", applied.Plan.MediaSource.Account)
	}
}

func TestOnlyChangesInTheStoredPlanCanBeApproved(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	srv.Unwatch(plexItem(0))
	srv.PlayAt(plexItem(2), testStart)
	older := b.mustMakeRestorePlan(made.ID)
	p.clock.Advance(time.Minute)
	plan := b.mustMakeRestorePlan(made.ID)
	withAnotherRemoval := additionsOf(plan)
	withAnotherRemoval["removals"] = []string{plexItem(2), plexItem(1)}

	for name, c := range map[string]struct {
		body   map[string]any
		status int
		code   string
	}{
		"an item that doesn't differ": {additionsOf(plan, plexItem(0), plexItem(1)), http.StatusConflict, "changes_not_in_plan"},
		"a removal as an addition":    {additionsOf(plan, plexItem(2)), http.StatusConflict, "changes_not_in_plan"},
		"a plan that was replaced":    {additionsOf(older), http.StatusConflict, "changes_not_in_plan"},
		"no plan named":               {map[string]any{"additions": []string{plexItem(0)}}, http.StatusConflict, "changes_not_in_plan"},
		"nothing":                     {map[string]any{"planMadeAt": plan.MadeAt}, http.StatusBadRequest, "invalid_items"},
		"an addition as a removal":    {removalsOf(plan, plexItem(0)), http.StatusConflict, "changes_not_in_plan"},
		"a removal not in the plan":   {withAnotherRemoval, http.StatusConflict, "changes_not_in_plan"},
		"a removal in an older plan":  {removalsOf(older), http.StatusConflict, "changes_not_in_plan"},
	} {
		if status, applied := b.applyRestorePlan(c.body); status != c.status || applied.Error != c.code {
			t.Errorf("%s: status %d %+v, want %d %s", name, status, applied, c.status, c.code)
		}
	}
	b.assertNothingRestored(srv, plan)
}

func TestARestorePlanIsOnlyAppliedByItsUser(t *testing.T) {
	t.Parallel()
	p, alice, srv, made := watchedThenBackedUp(t)
	srv.Unwatch(plexItem(0))
	plan := alice.mustMakeRestorePlan(made.ID)

	if status, applied := p.signedIn("sub-bob", "Bob").applyRestorePlan(additionsOf(plan)); status != http.StatusNotFound || applied.Error != "no_plan" {
		t.Errorf("bob: status %d %+v", status, applied)
	}
	if status, _ := p.browser().applyRestorePlan(additionsOf(plan)); status != http.StatusUnauthorized {
		t.Errorf("signed out: status %d", status)
	}
	alice.assertNothingRestored(srv, plan)
}

func TestAnEpisodePlayedSinceThePlanIsLeftAlone(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 7, played(5))
	b.mustAdd(srv.URL)
	made := b.mustBackUpAll().Backups[0]
	for n := range 7 {
		srv.Unwatch(plexItem(n))
	}
	plan := b.mustMakeRestorePlan(made.ID)
	srv.PlayAt(plexItem(0), testStart)
	// Few enough are marked at once for the last to be checked after the first mark.
	srv.OnMark(func(string) {
		if srv.PlaysOf(plexItem(6)).Count == 0 {
			srv.PlayAt(plexItem(6), testStart)
		}
	})

	applied := b.mustRestore(plan)

	applied.assertCounts(t, 5, 2, 0)
	applied.Plan.assert(t, nil, nil, nil)
	byUser := plexservertest.Plays{Count: 1, Last: testStart}
	assertPlays(t, srv, map[string]plexservertest.Plays{plexItem(0): byUser, plexItem(6): byUser})
}

func TestAnItemThatIsAnotherEpisodeByTheTimeItIsRestoredIsNotMarked(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	srv.AddLibrary("9", "show", "Drama")
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	addEpisodes(srv, "Frieren", 1, 1, 2, playedWithGUIDs("tvdb://1"))
	srv.AddEpisode("9", plexservertest.Episode{Show: "Lost", Season: 1, Number: 1, Title: "Pilot", ViewCount: 1})
	b.mustAdd(srv.URL)
	made := b.mustBackUpAll().Backups[0]
	srv.Unwatch(plexItem(0))
	srv.Unwatch(plexItem(1))
	srv.Unwatch("9-episode-0")
	plan := b.mustMakeRestorePlan(made.ID)
	srv.Reidentify(plexItem(0), "tvdb://2")
	srv.RemoveLibrary("9")

	applied := b.mustRestore(plan)

	applied.assertCounts(t, 1, 0, 2)
	applied.Plan.assertFailures(t, "Frieren 1x1: Its ID on the server now belongs to a different episode", "Lost 1x1: The server no longer has it")
	if marks := srv.Marks(); !slices.Equal(marks, []string{plexItem(1)}) {
		t.Errorf("marked %v, want only the Episode that is still the same", marks)
	}
}

func (p restorePlan) assertFailures(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for _, show := range p.MediaSource.Additions {
		for _, e := range show.Episodes {
			got = append(got, show.Title+" "+e.String()+": "+e.Failure)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("left in the plan %q, want %q", got, want)
	}
}

func TestEachEpisodeIsRestoredOnItsOwnAndAFailedOneCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	srv.Unwatch(plexItem(0))
	srv.Unwatch(plexItem(1))
	plan := b.mustMakeRestorePlan(made.ID)
	srv.FailMarks(plexItem(0))

	applied := b.mustRestore(plan)

	applied.assertCounts(t, 1, 0, 1)
	const failure = "The server gave no clear answer, so it may or may not have been marked"
	applied.Plan.assertFailures(t, "Frieren 1x1: "+failure)
	_, kept := b.storedRestorePlan()
	kept.assertFailures(t, "Frieren 1x1: "+failure)
	srv.FailMarks()
	p.clock.Advance(time.Hour)
	again := b.mustRestore(kept)
	again.assertCounts(t, 1, 0, 0)
	again.Plan.assert(t, nil, nil, nil)

	for _, src := range b.mediaSources() {
		b.removeMediaSource(src.ID)
	}
	records := b.mirrorRecords()
	got := summaries(records)
	slices.Sort(got[1:])
	if want := []string{"Frieren 1x1 succeeded", "Frieren 1x1 unconfirmed: " + failure, "Frieren 1x2 succeeded"}; !slices.Equal(got, want) {
		t.Errorf("records %q, want %q", got, want)
	}
	for _, r := range records {
		if r.WrittenBy != "restore" || r.MediaSource.URL != srv.URL {
			t.Errorf("record %+v, want one of a restore to the server", r)
		}
	}
}

func TestRestoringAnOldPlayToPlexLeavesADroppedShowDropped(t *testing.T) {
	t.Parallel()
	for name, after := range map[string]func(*browser, *plexservertest.Server){
		"at once": func(*browser, *plexservertest.Server) {},
		"with Plex removed and added again": func(b *browser, srv *plexservertest.Server) {
			b.removeServer(srv.URL)
			selectAnime(b, srv)
		},
		"with Plex added again under another address": func(b *browser, srv *plexservertest.Server) {
			b.removeServer(srv.URL)
			b.addPlexAnimeAt(otherAddress(srv.URL))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, srv, made := droppedThenUnwatched(t)
			b.syncNow()

			b.mustRestore(b.mustMakeRestorePlan(made.ID)).assertCounts(t, 2, 0, 0)
			after(b, srv)

			assertPlays(t, srv, map[string]plexservertest.Plays{plexItem(0): {Count: 1, Last: p.clock.Now()}})
			b.assertLastWatched(map[string]int{"Frieren": 60})
			b.assertStaysDropped()
		})
	}
}

func droppedThenUnwatched(t *testing.T) (*app, *browser, *plexservertest.Server, backup) {
	t.Helper()
	p := startApp(t, withFribb(frierenSeasonOne))
	b, srv := animeSetup(t, p)
	srv.SetClock(p.clock.Now)
	addEpisodes(srv, "Frieren", 1, 1, 2, played(60))
	addEpisodes(srv, "Frieren", 1, 3, 3, nil)
	selectFrierenOn(b, srv)
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "DROPPED", Progress: 2})
	made := b.mustBackUpAll().Backups[0]
	srv.Unwatch(plexItem(0))
	srv.Unwatch(plexItem(1))
	return p, b, srv, made
}

func TestARealPlayAfterARestoreCounts(t *testing.T) {
	t.Parallel()
	p, b, srv, made := droppedThenUnwatched(t)
	b.mustRestore(b.mustMakeRestorePlan(made.ID))
	p.clock.Advance(24 * time.Hour)

	srv.PlayAt(plexItem(0), p.clock.Now())

	b.assertBackToWatching()
}

func TestARestoreWorksOnceTheServerWasRemovedAndAddedAgainSinceThePlan(t *testing.T) {
	t.Parallel()
	_, b, srv, made := watchedThenBackedUp(t)
	srv.Unwatch(plexItem(0))
	plan := b.mustMakeRestorePlan(made.ID)
	b.removeServer(srv.URL)

	if status, applied := b.applyRestorePlan(additionsOf(plan)); status != http.StatusConflict || applied.Error != "restore_target_missing" {
		t.Errorf("without the server: status %d %+v", status, applied)
	}
	b.mustAdd(otherAddress(srv.URL))
	b.mustRestore(plan).assertCounts(t, 1, 0, 0)
}

func TestARestoreCannotOverlapAnotherRunAndIsReportedToItsUserUntilItEnds(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	srv.Unwatch(plexItem(0))
	plan := b.mustMakeRestorePlan(made.ID)
	arrived, release := srv.HoldRequests()
	backedUp := make(chan int, 1)
	go func() { status, _ := b.backUp(map[string]any{}); backedUp <- status }()
	<-arrived
	if status, refused := b.applyRestorePlan(additionsOf(plan)); status != http.StatusConflict || refused.Error != "sync_in_progress" {
		t.Errorf("during a backup: status %d %+v", status, refused)
	}
	release()
	<-backedUp

	arrived, release = srv.HoldRequests()
	ctx, leave := context.WithCancel(context.Background())
	left := make(chan struct{})
	body, _ := json.Marshal(additionsOf(plan))
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/restore/plan/apply", body).WithContext(ctx)); err == nil {
			resp.Body.Close()
		}
	}()
	<-arrived
	leave()
	<-left
	backingUp, _ := b.backUp(map[string]any{})
	syncing, _ := b.syncNow()
	planning, _ := b.makeMirrorPlan()
	mirroring, _ := b.mirrorNow()
	if kind := b.restoreRunKind(); kind != "apply" || backingUp != http.StatusConflict || syncing != http.StatusConflict || planning != http.StatusConflict || mirroring != http.StatusConflict {
		t.Errorf("reported %q, backing up: status %d, syncing: %d, planning a mirror: %d, mirroring: %d", kind, backingUp, syncing, planning, mirroring)
	}
	if kind := p.signedIn("sub-bob", "Bob").restoreRunKind(); kind != "" {
		t.Errorf("reported %q to another user", kind)
	}
	release()

	deadline := time.Now().Add(5 * time.Second)
	for b.restoreRunKind() != "" {
		if time.Now().After(deadline) {
			t.Fatal("still running")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if srv.PlaysOf(plexItem(0)).Count != 1 {
		t.Error("want the restore carried out after leaving the page")
	}
}
