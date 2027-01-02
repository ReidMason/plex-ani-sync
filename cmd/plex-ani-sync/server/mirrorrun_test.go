package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

// mirrorRun is the last one kept, or what the server answered to Mirror now.
type mirrorRun struct {
	RanAt            time.Time                `json:"ranAt"`
	Trigger          string                   `json:"trigger"`
	Failure          string                   `json:"failure"`
	Marked           int                      `json:"marked"`
	NotNeeded        int                      `json:"notNeeded"`
	Unwatched        int                      `json:"unwatched"`
	AlreadyUnwatched int                      `json:"alreadyUnwatched"`
	PlayedSince      int                      `json:"playedSince"`
	Failed           mirrorLeft               `json:"failed"`
	Skipped          mirrorLeft               `json:"skipped"`
	Unavailable      []unavailableMediaSource `json:"unavailableMediaSources"`
	Error            string                   `json:"error"`
}

func (b *browser) mirrorNow() (int, mirrorRun) {
	b.t.Helper()
	resp := b.do(http.MethodPost, b.app.URL+"/api/mirror/run")
	defer resp.Body.Close()
	var out mirrorRun
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (b *browser) mustMirror() mirrorRun {
	b.t.Helper()
	status, run := b.mirrorNow()
	if status != http.StatusOK {
		b.t.Fatalf("mirroring: status %d %+v", status, run)
	}
	return run
}

// lastMirrorRun is nil when there has been none.
func (b *browser) lastMirrorRun() *mirrorRun {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/mirror/last-run")
	defer resp.Body.Close()
	var out *mirrorRun
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
		b.t.Fatalf("last mirror run: status %d, error %v", resp.StatusCode, err)
	}
	return out
}

func (r mirrorRun) assertCounts(t *testing.T, marked, notNeeded, failed int) {
	t.Helper()
	if got := len(r.Failed.lines()); r.Marked != marked || r.NotNeeded != notNeeded || got != failed {
		t.Errorf("marked %d, not needed %d, failed %d; want %d, %d, %d", r.Marked, r.NotNeeded, got, marked, notNeeded, failed)
	}
}

func (r mirrorRun) assertFailed(t *testing.T, want ...string) {
	t.Helper()
	if got := r.Failed.lines(); !slices.Equal(got, want) {
		t.Errorf("failed %q, want %q", got, want)
	}
}

func assertMarks(t *testing.T, srv *jellyfinservertest.Server, want map[string][]string) {
	t.Helper()
	if got := srv.Marks(); !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("marks sent %q, want %q", got, want)
	}
}

func jellyfinItem(n int) string { return fmt.Sprintf("%s-episode-%d", jellyfinAnime, n) }

func playedDaysAgo(n int) time.Time { return testStart.AddDate(0, 0, -n) }

func dateSent(daysAgo int) string {
	return playedDaysAgo(daysAgo).UTC().Format("2006-01-02T15:04:05.0000000Z")
}

// plexToJellyfin has Episodes 1 to 3 played on Plex, 1 to 3 days ago, and unplayed on Jellyfin, where item 0 is Episode 1.
func plexToJellyfin(t *testing.T, opts ...appOption) (p *app, b *browser, plex *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
	t.Helper()
	p = startApp(t, opts...)
	b, plex = animeSetup(t, p)
	for n := 1; n <= 3; n++ {
		addEpisodes(plex, "Frieren", 1, n, n, played(n))
	}
	selectFrierenOn(b, plex)
	jellyfin = newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 3, nil)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()
	return p, b, plex, jellyfin
}

// jellyfinPair has Episode 1 on two included Jellyfin servers, played by Alice on the first as given.
func jellyfinPair(t *testing.T, playedBy map[string]time.Time) (p *app, b *browser, first, second *jellyfinservertest.Server) {
	t.Helper()
	p, b, first = jellyfinOnly(t)
	second = newJellyfinWithAnime(t)
	addJellyfinEpisodes(first, "Frieren", "77", 1, 1, playedBy)
	addJellyfinEpisodes(second, "Frieren", "77", 1, 1, nil)
	b.addJellyfinAnime(first)
	b.addJellyfinAnime(second)
	b.includeAllInMirror()
	return p, b, first, second
}

func TestMirrorNowMarksEverythingItFindsWithItsRealDateWithoutAPlan(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	if before := b.lastMirrorRun(); before != nil {
		t.Errorf("before any run: %+v", before)
	}

	run := b.mustMirror()

	run.assertCounts(t, 3, 0, 0)
	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(1)}, jellyfinItem(1): {dateSent(2)}, jellyfinItem(2): {dateSent(3)}})
	if run.Trigger != "manual" || run.Failure != "" || !run.RanAt.Equal(p.clock.Now()) {
		t.Errorf("run %+v", run)
	}
	if status, _ := b.storedMirrorPlan(); status != http.StatusNotFound {
		t.Errorf("mirroring left a plan: status %d", status)
	}
}

func TestMirrorNowReadsTheServersAfreshAndNeitherUsesNorChangesThePlan(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	made := b.mustMakeMirrorPlan()
	jellyfin.PlayAt(jellyfinItem(0), "alice", testStart)
	addEpisodes(plex, "Frieren", 1, 4, 4, played(4))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)

	b.mustMirror().assertCounts(t, 3, 0, 0)
	_, stored := b.storedMirrorPlan()

	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(1): {dateSent(2)}, jellyfinItem(2): {dateSent(3)}, jellyfinItem(3): {dateSent(4)}})
	if !reflect.DeepEqual(stored, made) {
		t.Errorf("plan %+v, want still %+v", stored, made)
	}
}

func TestChosenChangesOfAPlanCannotBeApplied(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	source := b.mustMakeMirrorPlan().Shows[0].MediaSources[0]

	status, _ := b.postJSON("/api/mirror/plan/apply", map[string]any{"changes": []any{map[string]any{"mediaSourceId": source.ID, "itemIds": source.Episodes[0].ItemIDs}}})

	if status != http.StatusNotFound {
		t.Errorf("status %d, want 404", status)
	}
	assertMarks(t, jellyfin, nil)
}

func TestTheLastRunIsKeptWithWhatWasLeftUntilTheNextOneReplacesIt(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	addEpisodes(plex, "Frieren", 0, 1, 1, played(1))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 5, 5, nil)
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "x"})
	jellyfin.RefuseMarks(jellyfinItem(1))
	first := b.mustMirror()
	p.clock.Advance(time.Hour)

	kept := b.lastMirrorRun()
	jellyfin.RefuseMarks()
	b.mustMirror().assertCounts(t, 1, 0, 0)

	if kept == nil || !reflect.DeepEqual(*kept, first) {
		t.Errorf("kept %+v, want %+v", kept, first)
	}
	first.assertCounts(t, 2, 0, 1)
	first.assertFailed(t, "Frieren 1x2 on "+jellyfin.URL+": The server refused to mark it")
	want := []string{"Frieren 0x1 on " + jellyfin.URL + ": No ID in common with another server. Specials are only matched by ID"}
	if got := first.Skipped.lines(); !slices.Equal(got, want) {
		t.Errorf("skipped %q, want %q", got, want)
	}
	if last := b.lastMirrorRun(); last.Marked != 1 || len(last.Failed) != 0 || !last.RanAt.Equal(first.RanAt.Add(time.Hour)) {
		t.Errorf("last run %+v, want the second", last)
	}
}

func TestMirrorNowIsRefusedLikeAPlanAndKeepsWhy(t *testing.T) {
	t.Parallel()
	for failure, prepare := range map[string]func(t *testing.T) *browser{
		"mirror_nothing_to_copy_to": func(t *testing.T) *browser {
			_, b, _, _ := frierenToMirror(t)
			b.setMirrorDirection(b.mediaSources()[0].ID, mirrorOff)
			return b
		},
		"mirror_same_server": func(t *testing.T) *browser {
			b, plex := animeSetup(t, startApp(t))
			b.addPlexAnimeAt(plex.URL)
			b.addPlexAnimeAt(otherAddress(plex.URL))
			b.includeAllInMirror()
			return b
		},
		"too_few_reachable": func(t *testing.T) *browser {
			_, b, _, second := frierenToMirror(t)
			second.SetDown(true)
			return b
		},
	} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			b := prepare(t)

			planStatus, plan := b.makeMirrorPlan()
			status, run := b.mirrorNow()
			last := b.lastMirrorRun()

			if status != planStatus || run.Error != failure || plan.Error != failure || !reflect.DeepEqual(run.Unavailable, plan.Unavailable) {
				t.Errorf("mirroring: status %d %+v, making a plan: status %d %+v", status, run, planStatus, plan)
			}
			if last == nil || last.Failure != failure || last.RanAt.IsZero() || len(last.Unavailable) != len(plan.Unavailable) {
				t.Errorf("last run %+v, want why it couldn't happen", last)
			}
		})
	}
}

func TestTheLatestRealPlayOnAnyServerIsSent(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	other := newJellyfinWithAnime(t)
	addJellyfinEpisodes(other, "Frieren", "77", 3, 3, playedByAlice(0))
	b.addJellyfinAnime(other)
	b.includeAllInMirror()

	b.mustMirror()

	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(1)}, jellyfinItem(1): {dateSent(2)}, jellyfinItem(2): {dateSent(0)}})
}

func TestEveryCopyAndAFileHoldingSeveralEpisodesAreEachMarkedOnce(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 2, NumberEnd: 3, Title: "x"})

	run := b.mustMirror()

	assertMarks(t, jellyfin, map[string][]string{
		jellyfinItem(0): {dateSent(1)}, jellyfinItem(1): {dateSent(2)}, jellyfinItem(2): {dateSent(3)}, jellyfinItem(3): {dateSent(1)}, jellyfinItem(4): {dateSent(2)},
	})
	run.assertCounts(t, 5, 0, 0)
	b.mustMakeMirrorPlan().assertProposed(t, jellyfin.URL)
}

func TestAServerTakenOutOfMirrorWhileItIsReadIsNotChanged(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(b *browser, target mediaSource){
		"switched off":         func(b *browser, target mediaSource) { b.setMirrorDirection(target.ID, mirrorOff) },
		"mirrors no library":   func(b *browser, target mediaSource) { b.selectMirrorLibraries(target.ID, nil) },
		"removed from the app": func(b *browser, target mediaSource) { b.removeMediaSource(target.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, first, second := jellyfinPair(t, playedByAlice(1))
			target := b.mediaSources()[1]
			arrived, release := first.HoldResponses("/Items")
			defer release()
			done := b.mirrorInBackground()
			<-arrived
			b.awaitRead(second)
			leave(b, target)
			release()

			run := <-done

			run.assertFailed(t, "Frieren 1x1 on "+second.URL+": Not tried, because this server is no longer included in Mirror")
			assertMarks(t, second, nil)
		})
	}
}

func (b *browser) mirrorInBackground() <-chan mirrorRun {
	done := make(chan mirrorRun, 1)
	go func() {
		var run mirrorRun
		if resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/mirror/run", nil)); err == nil {
			_ = json.NewDecoder(resp.Body).Decode(&run)
			resp.Body.Close()
		}
		done <- run
	}()
	return done
}

// awaitRead waits until nothing more has been asked of a server for a while.
func (b *browser) awaitRead(srv *jellyfinservertest.Server) {
	b.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for before := -1; ; time.Sleep(200 * time.Millisecond) {
		now := len(srv.Requests())
		if now == before {
			return
		}
		if time.Now().After(deadline) {
			b.t.Fatal("the server is still being read")
		}
		before = now
	}
}

func TestTheOthersAreMirroredWhileAServerIsUnavailable(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 3, nil)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()
	jellyfin.SetDown(true)

	b.mustMirror().assertCounts(t, 3, 0, 0)
	last := b.lastMirrorRun()
	jellyfin.SetDown(false)
	b.mustMirror().assertCounts(t, 3, 0, 0)

	if got := last.Unavailable; len(got) != 1 || got[0].URL != jellyfin.URL {
		t.Errorf("unavailable %+v", got)
	}
	if got := len(third.Marks()); got != 3 {
		t.Errorf("%d episodes marked on the server that was up", got)
	}
}

func TestEachEpisodeSucceedsOrFailsOnItsOwnAndIsTriedAgainByTheNextRun(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	jellyfin.FailMarks(jellyfinItem(1))

	run := b.mustMirror()
	jellyfin.FailMarks()
	retried := b.mustMirror()

	run.assertCounts(t, 2, 0, 1)
	run.assertFailed(t, "Frieren 1x2 on "+jellyfin.URL+": The server gave no clear answer, so it may or may not have been marked")
	retried.assertCounts(t, 1, 0, 0)
	for n := range 3 {
		if got := jellyfin.PlaysOf(jellyfinItem(n), "alice"); got.Count != 1 {
			t.Errorf("episode %d has %d plays, want 1", n+1, got.Count)
		}
	}
}

func TestACopyThatWasMarkedIsNotMarkedAgainWhenAnotherFailed(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	jellyfin.FailMarks(jellyfinItem(3))

	b.mustMirror().assertCounts(t, 2, 0, 1)
	jellyfin.FailMarks()
	b.mustMirror().assertCounts(t, 0, 0, 0)

	if got := jellyfin.Marks()[jellyfinItem(0)]; len(got) != 1 {
		t.Errorf("the copy that worked was marked %d times", len(got))
	}
}

func TestAWriteTheServerDidNotAnswerIsNotRepeatedOnceItIsKnownToHaveWorked(t *testing.T) {
	t.Parallel()
	for name, worked := range map[string]bool{"worked": true, "did not": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, _, second := jellyfinPair(t, playedByAlice(1))
			second.GoDownOnMark(worked)

			run := b.mustMirror()
			second.SetDown(false)
			retried := b.mustMirror()

			run.assertFailed(t, "Frieren 1x1 on "+second.URL+": The server gave no clear answer, so it may or may not have been marked")
			if worked {
				retried.assertCounts(t, 0, 0, 0)
			} else {
				retried.assertCounts(t, 1, 0, 0)
			}
			if got := second.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 || !got.Last.Equal(playedDaysAgo(1)) {
				t.Errorf("plays %+v", got)
			}
		})
	}
}

func TestAServerThatStopsAnsweringIsLeftAlone(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, plex := animeSetup(t, p)
	addEpisodes(plex, "Frieren", 1, 1, 40, played(1))
	selectFrierenOn(b, plex)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 40, nil)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()
	jellyfin.GoDownOnMark(false)

	run := b.mustMirror()

	run.assertCounts(t, 0, 0, 40)
	if got := len(jellyfin.Marks()); got >= 10 {
		t.Errorf("%d episodes were tried on a server that is down", got)
	}
	if got := run.Failed.lines()[39]; !strings.HasSuffix(got, ": Not tried, because the server stopped answering") {
		t.Errorf("last failure %q", got)
	}
}

func TestARejectedSignInStopsTheWritesAndAsksToSignInAgain(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 4, 40, played(1))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 40, nil)
	var restore func()
	var once sync.Once
	jellyfin.OnMark(func() { once.Do(func() { restore = jellyfin.RevokeTokens() }) })

	run := b.mustMirror()

	run.assertCounts(t, 0, 0, 40)
	for _, failure := range run.Failed.lines() {
		if !strings.HasSuffix(failure, ": The server rejected its sign-in. Sign in to it again") {
			t.Errorf("failure %q", failure)
		}
	}
	if got := len(jellyfin.Marks()); got >= 10 {
		t.Errorf("%d episodes were tried with a rejected sign-in", got)
	}
	for _, src := range b.mediaSources() {
		if src.URL == jellyfin.URL && !src.NeedsSignIn {
			t.Error("the server is not shown as needing a sign-in")
		}
	}
	restore()
	b.mustMirror().assertCounts(t, 40, 0, 0)
}

func TestADateMirrorCreatedIsNeverSentOnAsARealOneEvenOnceTheServerIsRemovedAndAddedAgain(t *testing.T) {
	t.Parallel()
	_, b, first, second := jellyfinPair(t, map[string]time.Time{"alice": {}})
	b.mustMirror()
	stamped := second.PlaysOf(jellyfinItem(0), "alice").Last
	for _, src := range b.mediaSources() {
		b.removeMediaSource(src.ID)
	}
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 1, nil)
	b.addJellyfinAnime(second)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()

	b.mustMirror()

	assertMarks(t, first, nil)
	assertMarks(t, second, map[string][]string{jellyfinItem(0): {""}})
	assertMarks(t, third, map[string][]string{jellyfinItem(0): {""}})
	if stamped.IsZero() {
		t.Fatal("the fake did not stamp a date")
	}
}

func TestARealPlayAfterAMirrorIsSentOn(t *testing.T) {
	t.Parallel()
	_, b, _, second := jellyfinPair(t, map[string]time.Time{"alice": {}})
	b.mustMirror()
	second.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(2))
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 1, nil)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()

	b.mustMirror()

	assertMarks(t, third, map[string][]string{jellyfinItem(0): {dateSent(2)}})
}

func TestWritesAreStillRecordedOnceTheMediaSourceIsRemoved(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	b.mustMirror()
	for _, src := range b.mediaSources() {
		b.removeMediaSource(src.ID)
	}

	assertStored(t, p.dbURL, []byte(jellyfin.URL))
	assertStored(t, p.dbURL, []byte(jellyfinItem(0)))
}

func TestTheNextSyncSeesMirroredEpisodesRatherThanCachedShows(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	b.anime()
	computed, release := jellyfin.HoldResponses("/Items")
	defer release()
	staleRead := make(chan struct{})
	b.app.clock.Advance(time.Hour)
	go func() {
		defer close(staleRead)
		resp, err := http.DefaultClient.Do(b.request(http.MethodGet, "/api/anime", nil))
		if err == nil {
			resp.Body.Close()
		}
	}()
	<-computed
	<-computed
	jellyfin.StopHolding()

	b.mustMirror()
	release()
	<-staleRead
	for _, src := range b.mediaSources() {
		if src.URL == plex.URL {
			b.removeMediaSource(src.ID)
		}
	}

	_, shows := b.anime()
	for _, e := range shows[0].Seasons[0].Episodes {
		if !e.Watched {
			t.Errorf("episode %d is still shown as unwatched", e.Number)
		}
	}
}

func TestMirroringCannotOverlapAnotherRunAndFinishesWhenTheUserLeavesThePage(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	linkedToList(p, b)
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)

	listArrived, releaseList := p.anilist.HoldUserLists()
	syncDone := b.syncNowInBackground(context.Background())
	<-listArrived
	if status, refused := b.mirrorNow(); status != http.StatusConflict || refused.Error != "sync_in_progress" {
		t.Errorf("mirroring during a sync: status %d %+v", status, refused)
	}
	releaseList()
	<-syncDone
	assertMarks(t, jellyfin, nil)
	if last := b.lastMirrorRun(); last != nil {
		t.Errorf("a run that never started is kept: %+v", last)
	}

	marked, release := jellyfin.HoldResponses(jellyfinItem(0))
	ctx, leave := context.WithCancel(context.Background())
	left := make(chan struct{})
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/mirror/run", nil).WithContext(ctx)); err == nil {
			resp.Body.Close()
		}
	}()
	<-marked
	leave()
	<-left
	again, _ := b.mirrorNow()
	planning, _ := b.makeMirrorPlan()
	backingUp, _ := b.backUp(map[string]any{})
	restoring, _ := b.postJSON("/api/restore/plan/apply", map[string]any{"planMadeAt": testStart, "additions": []string{"1"}})
	for name, status := range map[string]int{
		"another mirror": again, "a plan": planning, "a backup": backingUp, "a restore": restoring, "a sync": <-b.syncNowInBackground(context.Background()),
	} {
		if status != http.StatusConflict {
			t.Errorf("%s while mirroring: status %d", name, status)
		}
	}
	release()

	deadline := time.Now().Add(5 * time.Second)
	for b.lastMirrorRun() == nil {
		if time.Now().After(deadline) {
			t.Fatal("the run was not finished")
		}
		time.Sleep(5 * time.Millisecond)
	}
	b.lastMirrorRun().assertCounts(t, 3, 0, 0)
}

func TestARunCutShortByTheAppStoppingSaysSo(t *testing.T) {
	t.Parallel()
	for name, hold := range map[string]func(*plexservertest.Server, *jellyfinservertest.Server) (<-chan struct{}, func()){
		"while reading": func(plex *plexservertest.Server, _ *jellyfinservertest.Server) (<-chan struct{}, func()) {
			return plex.HoldRequests()
		},
		"while marking": func(_ *plexservertest.Server, jellyfin *jellyfinservertest.Server) (<-chan struct{}, func()) {
			return jellyfin.HoldResponses(jellyfinItem(0))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, jellyfin := plexToJellyfin(t)
			held, release := hold(plex, jellyfin)
			defer release()
			done := b.mirrorInBackground()
			<-held

			p.stop()
			<-done
			restarted := startApp(t, restartOf(p)).signedIn("sub-alice", "Alice")

			if last := restarted.lastMirrorRun(); last == nil || last.Failure != "interrupted" || last.Marked == 3 {
				t.Errorf("last run %+v, want it interrupted", last)
			}
		})
	}
}

func (b *browser) request(method, path string, body []byte) *http.Request {
	req, _ := http.NewRequest(method, b.app.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	return req
}

func TestAnotherUserCannotStartARunOrSeeItsResult(t *testing.T) {
	t.Parallel()
	p, alice, _, jellyfin := plexToJellyfin(t)
	bob := p.signedIn("sub-bob", "Bob")

	bobs, _ := bob.mirrorNow()
	assertMarks(t, jellyfin, nil)
	if last := alice.lastMirrorRun(); last != nil {
		t.Errorf("bob's run is shown to alice: %+v", last)
	}
	alice.mustMirror()

	if bobs != http.StatusConflict {
		t.Errorf("bob mirroring: status %d", bobs)
	}
	if last := bob.lastMirrorRun(); last == nil || last.Failure != "mirror_all_off" || last.Marked != 0 {
		t.Errorf("bob sees %+v, want only their own", last)
	}
	signedOut, _ := p.browser().mirrorNow()
	if seen := p.browser().get(p.URL + "/api/mirror/last-run"); signedOut != http.StatusUnauthorized || seen.StatusCode != http.StatusUnauthorized {
		t.Errorf("signed out: mirroring %d, seeing the last run %d", signedOut, seen.StatusCode)
	}
}

func TestARunWithoutUnwatchesNeverAsksAServerToMarkAnEpisodeUnwatched(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)

	b.mustMirror()

	for _, r := range jellyfin.Requests() {
		isWrite := r.Method != http.MethodGet && !strings.HasPrefix(r.URL, "/Users/AuthenticateByName")
		if isWrite && (r.Method != http.MethodPost || !strings.HasPrefix(r.URL, "/UserPlayedItems/")) {
			t.Errorf("sent %s %s", r.Method, r.URL)
		}
	}
}

func TestARunMarksNothingForSomeoneElseWhoSignsInToTheServerMeanwhile(t *testing.T) {
	t.Parallel()
	_, b, first, second := jellyfinPair(t, playedByAlice(1))
	second.AddUser("bob", bobsPassword)
	target := b.mediaSources()[1]
	arrived, release := first.HoldResponses("/Items")
	defer release()
	done := b.mirrorInBackground()
	<-arrived
	b.awaitRead(second)
	if status, _, failure := b.signInAgain(target.ID, "bob", bobsPassword); status != http.StatusOK {
		t.Fatalf("signing in as bob: status %d %+v", status, failure)
	}
	release()
	<-done

	if got := second.PlaysOf(jellyfinItem(0), "bob"); got.Count != 0 {
		t.Errorf("bob has plays he didn't make: %+v", got)
	}
}
