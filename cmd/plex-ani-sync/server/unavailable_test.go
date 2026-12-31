package server_test

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/postgres"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func addPlayedShow(srv *plexservertest.Server, title, guid string, daysAgo int) {
	addEpisodes(srv, title, 1, 1, 2, played(daysAgo))
	srv.SetShowGUIDs("2", title, guid)
}

// readableAndFailing has one current, one stalled and one abandoned Show on the first Media Source, and one current Show on the second.
func readableAndFailing(t *testing.T, opts ...appOption) (p *app, b *browser, readable, failing *plexservertest.Server) {
	t.Helper()
	p, b, readable, failing = twoMediaSources(t, append(opts, withFourEntries)...)
	addPlayedShow(readable, "Current", "tvdb://1", 1)
	addPlayedShow(readable, "Stalled", "tvdb://2", 20)
	addPlayedShow(readable, "Abandoned", "tvdb://3", 60)
	addPlayedShow(failing, "Elsewhere", "tvdb://4", 1)
	selectAnime(b, readable)
	selectAnime(b, failing)
	return p, b, readable, failing
}

func assertUnavailable(t *testing.T, got []unavailableMediaSource, urls ...string) {
	t.Helper()
	if len(got) != len(urls) {
		t.Fatalf("unavailable %+v, want %v", got, urls)
	}
	for i, u := range got {
		if u.URL != urls[i] || u.ID == 0 || u.Kind != "plex" {
			t.Errorf("unavailable %+v, want %s", u, urls[i])
		}
	}
}

func TestProgressStillSyncsFromReadableMediaSourcesWhileAnotherIsUnavailable(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail        func(*app, *plexservertest.Server)
		needsSignIn bool
	}{
		"down":                      {fail: func(_ *app, s *plexservertest.Server) { s.SetDown(true) }},
		"failing to load a Library": {fail: func(_ *app, s *plexservertest.Server) { s.FailLibrary("2") }},
		"rejecting a revoked Plex Account": {fail: func(p *app, s *plexservertest.Server) {
			p.tv.RevokeToken("tok-a")
			s.Reject("tok-a")
		}, needsSignIn: true},
		"forbidding a revoked Plex Account": {fail: func(p *app, s *plexservertest.Server) {
			p.tv.RevokeToken("tok-a")
			s.Forbid("tok-a")
		}, needsSignIn: true},
		"rejecting a working Plex Account":  {fail: func(_ *app, s *plexservertest.Server) { s.Reject("tok-a") }},
		"forbidding a working Plex Account": {fail: func(_ *app, s *plexservertest.Server) { s.Forbid("tok-a") }},
		"rejecting during a plex.tv outage": {fail: func(p *app, s *plexservertest.Server) {
			p.tv.SetDown(true)
			s.Reject("tok-a")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, _, failing := readableAndFailing(t)
			linkedToList(p, b)
			b.plexUsername()
			c.fail(p, failing)

			status, plan := b.syncNow()

			if got := plan.change(10); status != http.StatusOK || got == nil || got.Proposed != (planState{"CURRENT", 2}) {
				t.Fatalf("status %d plan %+v", status, plan)
			}
			if plan.change(40) != nil {
				t.Errorf("plan %+v, want nothing from the Unavailable source", plan)
			}
			assertUnavailable(t, plan.Unavailable, failing.URL)
			if plan.Unavailable[0].NeedsSignIn != c.needsSignIn {
				t.Errorf("unavailable %+v", plan.Unavailable)
			}
		})
	}
}

func (p syncPlan) skipped(title string) *planSkip {
	for i := range p.Skipped {
		if p.Skipped[i].Title == title {
			return &p.Skipped[i]
		}
	}
	return nil
}

func TestPausedAndDroppedChangesAreHeldBackUntilEveryMediaSourceIsReadable(t *testing.T) {
	t.Parallel()
	p, b, _, failing := readableAndFailing(t)
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 30, Status: "CURRENT", Progress: 1})
	failing.SetDown(true)

	_, partial := b.syncNow()
	failing.SetDown(false)
	_, complete := b.syncNow()

	if len(partial.Changes) != 1 || partial.change(10) == nil {
		t.Errorf("partial changes %+v, want only the current Show", partial.Changes)
	}
	for title, reason := range map[string]string{
		"Stalled":   "Would be marked paused, held back until every media source can be read",
		"Abandoned": "Would be marked dropped, held back until every media source can be read",
	} {
		if got := partial.skipped(title); got == nil || got.Reason != reason || got.Status != "mapped" {
			t.Errorf("%s skipped as %+v, want %q", title, got, reason)
		}
	}
	for id, want := range map[int]planState{10: {"CURRENT", 2}, 20: {"PAUSED", 2}, 30: {"DROPPED", 2}, 40: {"CURRENT", 2}} {
		if got := complete.change(id); got == nil || got.Proposed != want {
			t.Errorf("entry %d: %+v, want %+v", id, got, want)
		}
	}
	if len(complete.Skipped) != 0 || len(complete.Unavailable) != 0 {
		t.Errorf("complete plan %+v", complete)
	}
}

func TestAShowIsNotDroppedWhenTheMediaSourceItWasWatchedOnAnswersWithSomethingUnreadable(t *testing.T) {
	t.Parallel()
	p, b, readable, garbled := twoMediaSources(t, withFourEntries)
	addPlayedShow(readable, "Moved", "tvdb://1", 60)
	addPlayedShow(garbled, "Moved", "tvdb://1", 1)
	selectAnime(b, readable)
	selectAnime(b, garbled)
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	garbled.Garble()

	status, plan := b.syncNow()

	if status != http.StatusOK || len(plan.Changes) != 0 || plan.skipped("Moved") == nil {
		t.Errorf("status %d plan %+v, want the change held back", status, plan)
	}
	assertUnavailable(t, plan.Unavailable, garbled.URL)
}

func TestASyncFailsAndKeepsTheLastGoodPlanWhenTheSignInEveryMediaSourceUsesCannotBeRead(t *testing.T) {
	t.Parallel()
	p, b, _, _ := readableAndFailing(t)
	linkedToList(p, b)
	b.syncNow()
	_, good := b.storedPlan()
	p.stop()

	restarted := startApp(t, restartOf(p), withEncryptionKey(bytes.Repeat([]byte{3}, 32)))
	alice := restarted.signedIn("sub-alice", "Alice")
	stream := alice.activityStream()
	status, plan := alice.syncNow()
	_, stored := alice.storedPlan()

	if status != http.StatusInternalServerError || plan.Error != "internal_error" {
		t.Errorf("status %d plan %+v", status, plan)
	}
	if e := lastEventOfRun(stream); e.Type != "failed" || e.Reason != "media_source_unavailable" {
		t.Errorf("event %+v", e)
	}
	if !stored.ComputedAt.Equal(good.ComputedAt) || len(stored.Changes) != len(good.Changes) {
		t.Errorf("stored %+v, want %+v", stored, good)
	}
}

func TestASyncFailsAndKeepsTheLastGoodPlanWhenEveryMediaSourceIsUnavailable(t *testing.T) {
	t.Parallel()
	p, b, first, second := readableAndFailing(t)
	linkedToList(p, b)
	b.syncNow()
	_, good := b.storedPlan()
	first.SetDown(true)
	second.SetDown(true)
	stream := b.activityStream()

	status, plan := b.syncNow()
	_, stored := b.storedPlan()

	if status != http.StatusBadGateway || plan.Error != "unreachable" {
		t.Errorf("status %d plan %+v", status, plan)
	}
	if e := lastEventOfRun(stream); e.Type != "failed" || e.Reason != "media_source_unavailable" {
		t.Errorf("event %+v", e)
	}
	if !stored.ComputedAt.Equal(good.ComputedAt) || len(stored.Changes) != 4 || len(stored.Unavailable) != 0 {
		t.Errorf("stored %+v, want %+v", stored, good)
	}
}

func TestNoHistoryIsUsedFromAMediaSourceWithOneUnloadableAnimeLibrary(t *testing.T) {
	t.Parallel()
	p, b, readable, failing := twoMediaSources(t, withFourEntries)
	addPlayedShow(readable, "Current", "tvdb://1", 1)
	selectAnime(b, readable)
	addPlayedShow(failing, "Elsewhere", "tvdb://4", 1)
	failing.AddLibrary("3", "show", "More Anime")
	b.selectAnimeLibraries(b.mustAdd(failing.URL).ID, []string{"2", "3"})
	linkedToList(p, b)
	failing.FailLibrary("3")

	_, plan := b.syncNow()

	if len(plan.Changes) != 1 || plan.change(10) == nil {
		t.Errorf("changes %+v, want none from the source with a failing Library", plan.Changes)
	}
	assertUnavailable(t, plan.Unavailable, failing.URL)
}

func TestALibraryRemovedFromAHealthyMediaSourceDoesNotMakeItUnavailable(t *testing.T) {
	t.Parallel()
	p, b, _, healthy := readableAndFailing(t)
	linkedToList(p, b)
	healthy.RemoveLibrary("2")

	status, plan := b.syncNow()

	if status != http.StatusOK || len(plan.Unavailable) != 0 || len(plan.Changes) != 3 {
		t.Errorf("status %d plan %+v", status, plan)
	}
}

func TestOnlyTheUnavailableMediaSourceIsNamedWhenAnotherHadItsLibraryRemoved(t *testing.T) {
	t.Parallel()
	p, b, trimmed, failing := readableAndFailing(t)
	trimmed.AddLibrary("3", "show", "More Anime")
	b.selectAnimeLibraries(b.mediaSources()[0].ID, []string{"2", "3"})
	linkedToList(p, b)
	trimmed.RemoveLibrary("3")
	failing.SetDown(true)

	status, plan := b.syncNow()

	if status != http.StatusOK || len(plan.Changes) != 1 || plan.change(10) == nil {
		t.Errorf("status %d changes %+v, want only the current Show", status, plan.Changes)
	}
	if plan.skipped("Stalled") == nil || plan.skipped("Abandoned") == nil {
		t.Errorf("skipped %+v, want paused and dropped held back", plan.Skipped)
	}
	assertUnavailable(t, plan.Unavailable, failing.URL)
}

func TestHoldingBackUsesAnEpisodeCountFirstFetchedDuringTheSync(t *testing.T) {
	t.Parallel()
	p, b, readable, failing := readableAndFailing(t)
	addEpisodes(readable, "Stalled", 1, 3, 3, nil)
	p.anilist.Set(anilisttest.Media{ID: 20, Episodes: ptr(3), Title: anilisttest.Title{Romaji: "Stalled"}})
	p.anilist.Set(anilisttest.Media{ID: 30, Episodes: ptr(2), Title: anilisttest.Title{Romaji: "Abandoned"}})
	linkedToList(p, b)
	failing.SetDown(true)

	_, plan := b.syncNow()

	if got := plan.change(30); got == nil || got.Proposed != (planState{"COMPLETED", 2}) {
		t.Errorf("a finished Show: %+v, want it completed rather than held back", got)
	}
	if got := plan.skipped("Stalled"); plan.change(20) != nil || got == nil || got.Reason != "Would be marked paused, held back until every media source can be read" {
		t.Errorf("an unfinished Show: change %+v skipped %+v, want it held back", plan.change(20), got)
	}
}

func TestASyncCancelledWhileReadingAMediaSourceKeepsTheLastGoodPlan(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	p, b, first, second := readableAndFailing(t, captured)
	linkedToList(p, b)
	b.syncNow()
	_, good := b.storedPlan()
	stream := b.activityStream()
	firstArrived, releaseFirst := first.HoldRequests()
	defer releaseFirst()
	secondArrived, releaseSecond := second.HoldRequests()
	defer releaseSecond()

	cancelled := b.syncNowInBackground(context.Background())
	<-firstArrived
	<-secondArrived
	p.stop()
	status := <-cancelled

	restarted := startApp(t, restartOf(p))
	_, stored := restarted.signedIn("sub-alice", "Alice").storedPlan()
	if e := lastEventOfRun(stream); status == http.StatusOK || e.Type != "failed" {
		t.Errorf("status %d event %+v, want the run to fail", status, e)
	}
	if strings.Contains(logs.String(), "media source unavailable") {
		t.Error("a cancelled read was reported as an Unavailable Media Source")
	}
	if !stored.ComputedAt.Equal(good.ComputedAt) || stored.Outcome != "succeeded" || len(stored.Changes) != 4 || len(stored.Unavailable) != 0 {
		t.Errorf("stored %+v, want %+v", stored, good)
	}
}

func TestUnavailableMediaSourcesAreKeptWithTheStoredPlanAndReportedWhenTheRunFinishes(t *testing.T) {
	t.Parallel()
	p, b, _, failing := readableAndFailing(t)
	linkedToList(p, b)
	failing.SetDown(true)
	stream := b.activityStream()

	b.syncNow()

	_, stored := b.storedPlan()
	assertUnavailable(t, stored.Unavailable, failing.URL)
	if stored.skipped("Abandoned") == nil {
		t.Errorf("stored %+v", stored)
	}
	finished := lastEventOfRun(stream)
	if finished.Type != "finished" {
		t.Errorf("event %+v", finished)
	}
	assertUnavailable(t, finished.Unavailable, failing.URL)
}

func TestAPlanStoredBeforeUnavailableMediaSourcesWereRecordedStillLoads(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	p.storePlan(t, "sub-alice", `{"changes":[{"anilistId":10,"title":"Current","seasons":[1],"runs":[{"season":1,"first":1,"last":2,"partial":false}],"current":null,"proposed":{"status":"CURRENT","progress":2},"reason":"Not on your AniList list; 2 episodes watched"}],"skipped":[]}`)

	status, stored := b.storedPlan()

	if got := stored.change(10); status != http.StatusOK || got == nil || got.Proposed != (planState{"CURRENT", 2}) {
		t.Errorf("status %d stored %+v", status, stored)
	}
	if stored.Unavailable == nil || len(stored.Unavailable) != 0 {
		t.Errorf("unavailable %+v, want an empty list", stored.Unavailable)
	}
}

func (p *app) storePlan(t *testing.T, subject, plan string) {
	t.Helper()
	ctx := context.Background()
	db, err := postgres.Open(ctx, p.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	userID, err := db.UpsertUser(ctx, p.provider.URL, subject)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertSyncPlan(ctx, store.NewSyncPlan{UserID: userID, Plan: []byte(plan), ComputedAt: p.clock.Now(), Trigger: "manual", Outcome: "succeeded", Mode: "dry_run"}); err != nil {
		t.Fatal(err)
	}
}

func TestApplyRefusesPausedAndDroppedFromAnOlderPlanWhileTheStoredPlanHasUnavailableMediaSources(t *testing.T) {
	t.Parallel()
	p, b, _, failing := readableAndFailing(t, withAniListCredentials())
	authorisedOnList(p, b)
	_, older := b.syncNow()
	failing.SetDown(true)
	b.syncNow()
	current := applyItem{AniListID: 10, Status: "CURRENT", Progress: 2}

	for _, id := range []int{20, 30} {
		proposed := older.change(id).Proposed
		status, out := b.applySync(current, applyItem{AniListID: int64(id), Status: proposed.Status, Progress: proposed.Progress})
		if status != http.StatusConflict || out.Error != "changes_held_back" {
			t.Errorf("%s: status %d %+v", proposed.Status, status, out)
		}
	}
	if p.anilist.Writes() != 0 {
		t.Errorf("%d writes, want none", p.anilist.Writes())
	}
	if status, out := b.applySyncSteppingClock(current); status != http.StatusOK || out.result(10).Result != "synced" {
		t.Errorf("a change that isn't held back: status %d %+v", status, out)
	}
}

func TestApplyWritesPausedAndDroppedAgainOnceEveryMediaSourceIsReadable(t *testing.T) {
	t.Parallel()
	p, b, _, failing := readableAndFailing(t, withAniListCredentials())
	authorisedOnList(p, b)
	failing.SetDown(true)
	b.syncNow()
	failing.SetDown(false)
	b.syncNow()

	status, out := b.applySyncSteppingClock(applyItem{AniListID: 20, Status: "PAUSED", Progress: 2}, applyItem{AniListID: 30, Status: "DROPPED", Progress: 2})

	if status != http.StatusOK || out.result(20).Result != "synced" || out.result(30).Result != "synced" {
		t.Errorf("status %d %+v", status, out)
	}
}

func TestAnApplyRunMissingAMediaSourceWritesOnlyWhatWasNotHeldBackAndIsNotRetried(t *testing.T) {
	t.Parallel()
	p, b, _, failing := readableAndFailing(t, withAniListCredentials())
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 30, Status: "CURRENT", Progress: 1})
	failing.SetDown(true)
	b.setSchedule(true, "apply")
	stream := b.activityStream()

	p.advance(24 * time.Hour)
	stored := b.awaitApplied()
	finished := lastEventOfRun(stream)
	failing.SetDown(false)
	p.advance(3 * time.Hour)
	_, later := b.storedPlan()

	if stored.Outcome != "succeeded" || stored.Written != 1 || stored.skipped("Abandoned") == nil {
		t.Errorf("stored %+v", stored)
	}
	assertUnavailable(t, stored.Unavailable, failing.URL)
	assertUnavailable(t, finished.Unavailable, failing.URL)
	for _, e := range p.anilist.List("alice_anime") {
		if want := map[int]planState{10: {"CURRENT", 2}, 30: {"CURRENT", 1}}[e.MediaID]; (planState{e.Status, e.Progress}) != want {
			t.Errorf("list entry %+v, want %+v", e, want)
		}
	}
	if p.anilist.Writes() != 1 || !later.ComputedAt.Equal(stored.ComputedAt) {
		t.Errorf("writes %d, recomputed at %v after %v", p.anilist.Writes(), later.ComputedAt, stored.ComputedAt)
	}
}

func TestAScheduledSyncWithEveryMediaSourceUnavailableKeepsThePlanAndRetriesHourly(t *testing.T) {
	t.Parallel()
	p, b, first, second := readableAndFailing(t)
	linkedToList(p, b)
	b.syncNow()
	_, good := b.storedPlan()
	first.SetDown(true)
	second.SetDown(true)
	b.setSchedule(true, "dry_run")

	p.advance(24 * time.Hour)
	failed := b.awaitPlan(func(s storedSyncPlan) bool { return s.Outcome == "failed" })
	first.SetDown(false)
	second.SetDown(false)
	p.advance(time.Hour)
	recovered := b.awaitPlan(func(s storedSyncPlan) bool { return s.Outcome == "succeeded" })

	if !failed.ComputedAt.Equal(good.ComputedAt) || len(failed.Changes) != 4 || len(failed.Unavailable) != 0 {
		t.Errorf("failed %+v, want the plan from %v kept", failed, good.ComputedAt)
	}
	if recovered.Trigger != "scheduled" || !recovered.ComputedAt.After(good.ComputedAt) || len(recovered.Unavailable) != 0 {
		t.Errorf("recovered %+v", recovered)
	}
}

func TestTheNextMidnightPicksUpWhatAPartialScheduledSyncMissed(t *testing.T) {
	t.Parallel()
	p, b, _, failing := readableAndFailing(t)
	linkedToList(p, b)
	failing.SetDown(true)
	b.setSchedule(true, "dry_run")
	p.advance(24 * time.Hour)
	partial := b.awaitStoredPlan()
	failing.SetDown(false)
	p.advance(3 * time.Hour)
	_, unretried := b.storedPlan()

	p.advance(21 * time.Hour)
	complete := b.awaitPlan(func(s storedSyncPlan) bool { return !s.ComputedAt.Equal(partial.ComputedAt) })

	assertUnavailable(t, partial.Unavailable, failing.URL)
	if partial.Outcome != "succeeded" || !unretried.ComputedAt.Equal(partial.ComputedAt) {
		t.Errorf("partial %+v then %+v", partial, unretried)
	}
	if len(complete.Unavailable) != 0 || complete.change(30) == nil || complete.change(40) == nil {
		t.Errorf("complete %+v", complete)
	}
}

func TestTheMappingsListShowsReadableMediaSourcesAndNamesTheUnavailableOnesUntilTheyReturn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail, restore func(*app, *plexservertest.Server)
		needsSignIn   bool
	}{
		"down": {
			fail:    func(_ *app, s *plexservertest.Server) { s.SetDown(true) },
			restore: func(_ *app, s *plexservertest.Server) { s.SetDown(false) },
		},
		"rejecting a revoked Plex Account": {
			fail: func(p *app, s *plexservertest.Server) {
				p.tv.RevokeToken("tok-a")
				s.Reject("tok-a")
			},
			restore:     func(_ *app, s *plexservertest.Server) { s.Allow("tok-a") },
			needsSignIn: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, _, failing := readableAndFailing(t)
			c.fail(p, failing)

			status, partial := b.animeList()
			c.restore(p, failing)
			_, complete := b.animeList()

			if got := titles(partial.Shows); status != http.StatusOK || !slices.Equal(got, []string{"Abandoned", "Current", "Stalled"}) {
				t.Errorf("status %d shows %v, want only those that could be read", status, got)
			}
			assertUnavailable(t, partial.Unavailable, failing.URL)
			if partial.Unavailable[0].NeedsSignIn != c.needsSignIn {
				t.Errorf("unavailable %+v", partial.Unavailable)
			}
			if got := titles(complete.Shows); !slices.Equal(got, []string{"Abandoned", "Current", "Elsewhere", "Stalled"}) {
				t.Errorf("shows %v once every source is readable", got)
			}
			if complete.Unavailable == nil || len(complete.Unavailable) != 0 {
				t.Errorf("unavailable %+v, want an empty list", complete.Unavailable)
			}
		})
	}
}

func titles(shows []animeShow) []string {
	out := make([]string, len(shows))
	for i, s := range shows {
		out[i] = s.Title
	}
	return out
}

func TestTheMappingsListFailsWhenEveryMediaSourceIsUnavailable(t *testing.T) {
	t.Parallel()
	_, b, first, second := readableAndFailing(t)
	first.SetDown(true)
	second.SetDown(true)

	status, list := b.animeList()

	if status != http.StatusBadGateway || list.Error != "unreachable" {
		t.Errorf("status %d list %+v", status, list)
	}
}
