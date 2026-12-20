package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type applyItem struct {
	AniListID int64  `json:"anilistId"`
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
}

type applyResult struct {
	AniListID int64  `json:"anilistId"`
	Result    string `json:"result"`
	Reason    string `json:"reason"`
}

type applyResponse struct {
	Results []applyResult `json:"results"`
	Error   string        `json:"error"`
	Until   time.Time     `json:"until"`
}

func (r applyResponse) result(anilistID int64) applyResult {
	for _, x := range r.Results {
		if x.AniListID == anilistID {
			return x
		}
	}
	return applyResult{}
}

func (b *browser) applySync(items ...applyItem) (int, applyResponse) {
	b.t.Helper()
	b.app.clock.Advance(time.Minute)
	return b.applySyncWithoutAdvancing(items...)
}

func (b *browser) applySyncWithoutAdvancing(items ...applyItem) (int, applyResponse) {
	b.t.Helper()
	payload, _ := json.Marshal(map[string]any{"items": items})
	req, _ := http.NewRequest(http.MethodPost, b.app.URL+"/api/sync/apply", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out applyResponse
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

type applyReply struct {
	status int
	out    applyResponse
}

func (b *browser) applySyncInBackground(ctx context.Context, items ...applyItem) <-chan applyReply {
	done := make(chan applyReply, 1)
	go func() {
		payload, _ := json.Marshal(map[string]any{"items": items})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, b.app.URL+"/api/sync/apply", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range b.cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- applyReply{}
			return
		}
		defer resp.Body.Close()
		var out applyResponse
		_ = json.NewDecoder(resp.Body).Decode(&out)
		done <- applyReply{resp.StatusCode, out}
	}()
	return done
}

// applySyncSteppingClock advances the fake clock to each slot the request queues for.
func (b *browser) applySyncSteppingClock(items ...applyItem) (int, applyResponse) {
	b.t.Helper()
	done := b.applySyncInBackground(context.Background(), items...)
	stop := make(chan struct{})
	stepped := make(chan struct{})
	go func() {
		defer close(stepped)
		b.app.clock.RunUntil(stop)
	}()
	reply := <-done
	close(stop)
	<-stepped
	return reply.status, reply.out
}

func authorisedSetup(t *testing.T, opts ...appOption) (*app, *browser) {
	t.Helper()
	p := startApp(t, append([]appOption{withAniListCredentials()}, opts...)...)
	b, _ := animeSetup(t, p)
	return p, b
}

func authorisedOnList(p *app, b *browser, list ...anilisttest.ListEntry) {
	p.anilist.SetUserList("alice_anime", list...)
	p.anilist.ApproveAs("alice_anime")
	b.authorise()
}

func TestApplyIsRefusedUntilTheTrackerIsAuthorised(t *testing.T) {
	t.Parallel()
	p, b, _ := syncSetup(t)
	linkedToList(p, b)

	status, out := b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 2})

	if status != http.StatusConflict || out.Error != "anilist_not_authorised" || p.anilist.Writes() != 0 {
		t.Errorf("status %d %+v, writes %d", status, out, p.anilist.Writes())
	}
}

func TestApplyWritesTheProposedStatusAndProgressToAniList(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})

	status, out := b.applySync(applyItem{AniListID: 10, Status: "PAUSED", Progress: 3}, applyItem{AniListID: 20, Status: "CURRENT", Progress: 2})

	list := p.anilist.List("alice_anime")
	if status != http.StatusOK || out.result(10).Result != "synced" || out.result(20).Result != "synced" {
		t.Fatalf("status %d %+v", status, out)
	}
	if len(list) != 2 || list[0] != (anilisttest.ListEntry{MediaID: 10, Status: "PAUSED", Progress: 3}) || list[1] != (anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 2}) {
		t.Errorf("list %+v", list)
	}
}

func TestApplyWritesWithTheUsersOwnToken(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)

	b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})

	if got, want := p.anilist.WriteTokens(), p.anilist.IssuedTokens(); len(got) != 1 || len(want) != 1 || got[0] != want[0] {
		t.Errorf("write tokens %v, issued %v", got, want)
	}
}

func TestApplyRejectsInvalidStatusAndOutOfRangeProgressWithoutWriting(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1, Episodes: ptr(12)})
	b.syncNow()
	for name, item := range map[string]applyItem{
		"status":   {AniListID: 10, Status: "WATCHING", Progress: 2},
		"negative": {AniListID: 10, Status: "CURRENT", Progress: -1},
		"too far":  {AniListID: 10, Status: "CURRENT", Progress: 13},
	} {
		status, out := b.applySync(item)
		if status != http.StatusBadRequest || out.Error == "" || p.anilist.Writes() != 0 {
			t.Errorf("%s: status %d %+v, writes %d", name, status, out, p.anilist.Writes())
		}
	}
}

func TestApplyAcceptsProgressUpToTheKnownTotal(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1, Episodes: ptr(12)})
	b.syncNow()

	status, out := b.applySync(applyItem{AniListID: 10, Status: "COMPLETED", Progress: 12})

	if status != http.StatusOK || out.result(10).Result != "synced" {
		t.Errorf("status %d %+v", status, out)
	}
}

func TestOneFailingEntryDoesNotStopTheOthersInItsRequest(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.FailSaving(20, "Media not found")

	status, out := b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1}, applyItem{AniListID: 20, Status: "CURRENT", Progress: 1}, applyItem{AniListID: 30, Status: "CURRENT", Progress: 1})

	if status != http.StatusOK || out.result(10).Result != "synced" || out.result(30).Result != "synced" {
		t.Fatalf("status %d %+v", status, out)
	}
	if got := out.result(20); got.Result != "failed" || got.Reason != "Media not found" || len(p.anilist.List("alice_anime")) != 2 {
		t.Errorf("failed entry %+v", got)
	}
}

func TestApplySendsLargeBatchesInChunks(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	var items []applyItem
	for id := 1; id <= 60; id++ {
		items = append(items, applyItem{AniListID: int64(id), Status: "CURRENT", Progress: 1})
	}

	status, out := b.applySyncSteppingClock(items...)

	synced := 0
	for _, r := range out.Results {
		if r.Result == "synced" {
			synced++
		}
	}
	if status != http.StatusOK || synced != 60 || !slices.Equal(p.anilist.WriteSizes(), []int{25, 25, 10}) {
		t.Errorf("status %d, synced %d, request sizes %v", status, synced, p.anilist.WriteSizes())
	}
}

func TestThrottlingLeavesTheRestOfTheBatchNotAttempted(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.ThrottleWritesAfter(1, 90)
	var items []applyItem
	for id := 1; id <= 60; id++ {
		items = append(items, applyItem{AniListID: int64(id), Status: "CURRENT", Progress: 1})
	}

	status, out := b.applySyncSteppingClock(items...)

	counts := map[string]int{}
	for _, r := range out.Results {
		counts[r.Result]++
	}
	if status != http.StatusOK || counts["synced"] != 25 || counts["not_attempted"] != 35 || !out.Until.After(p.clock.Now()) || len(p.anilist.List("alice_anime")) != 25 {
		t.Errorf("status %d, counts %v, until %v", status, counts, out.Until)
	}
}

func TestApplyRefreshesTheCachedAniListList(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	b.syncNow()
	b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 5})
	before := p.anilist.Requests()

	b.syncNow()

	if p.anilist.Requests() != before+1 {
		t.Errorf("anilist requests %d -> %d, want the list refetched", before, p.anilist.Requests())
	}
}

func TestApplyDuringASyncIsRejected(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.clock.Advance(10 * time.Minute)
	arrived, release := p.anilist.HoldUserLists()
	first := make(chan int)
	go func() {
		status, _ := b.syncNow()
		first <- status
	}()
	<-arrived

	status, out := b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})
	release()

	if status != http.StatusConflict || out.Error != "sync_in_progress" || <-first != http.StatusOK || p.anilist.Writes() != 0 {
		t.Errorf("status %d %+v", status, out)
	}
}

func TestApplyAfterAniListRevokesTheTokenAsksToAuthoriseAgain(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.RejectTokens()

	status, out := b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})

	if status != http.StatusConflict || out.Error != "anilist_not_authorised" {
		t.Errorf("status %d %+v", status, out)
	}
}

func TestApplyValidationDoesNotFetchUncachedMetadataFromAniList(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t, withAniListRequestsPerMinute(1))
	authorisedOnList(p, b)
	before := p.anilist.Requests()

	status, out := b.applySync(applyItem{AniListID: 99, Status: "CURRENT", Progress: 1})
	time.Sleep(200 * time.Millisecond)
	t.Logf("req %d writes %d", p.anilist.Requests()-before, p.anilist.Writes())

	if status != http.StatusOK || out.result(99).Result != "synced" || p.anilist.Requests()-before != 1 {
		t.Errorf("status %d %+v, requests %d, want only the write", status, out, p.anilist.Requests()-before)
	}
}

func TestApplyWaitsForItsSlotInsteadOfBeingRefused(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	done := b.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})

	p.clock.AwaitWaiting(t, 1)
	queuedWrites := p.anilist.Writes()
	p.clock.Advance(2 * time.Second)
	got := <-done

	if queuedWrites != 0 || got.status != http.StatusOK || got.out.result(10).Result != "synced" || p.anilist.Writes() != 1 {
		t.Errorf("writes while queued %d, status %d %+v, writes %d", queuedWrites, got.status, got.out, p.anilist.Writes())
	}
}

func TestApplyWaitsOutAMetadataFetchThatTakesTheSlotMeanwhile(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t, withFribb(datasettest.FribbEntry{AniDBID: 1, AniListID: 11, TVDBID: 77, Season: tvdb(1), Type: "TV"}))
	p.anilist.Set(anilisttest.Media{ID: 11, Episodes: ptr(12)})
	p.plexServer.AddEpisode("2", plexservertest.Episode{Show: "Slow", Season: 1, Number: 1, Title: "x"})
	p.plexServer.SetShowGUIDs("2", "Slow", "tvdb://77")
	selectAnime(b, p.plexServer)
	authorisedOnList(p, b)
	p.clock.Advance(time.Minute)
	b.mappedShows()
	p.drainAniList()
	before := p.anilist.Requests()

	done := b.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})
	p.clock.AwaitWaiting(t, 1)
	p.clock.Advance(2 * time.Second)
	got := <-done

	if got.status != http.StatusOK || got.out.result(10).Result != "synced" || p.anilist.Writes() != 1 || p.anilist.Requests() != before+1 {
		t.Errorf("status %d %+v, writes %d, requests %d -> %d", got.status, got.out, p.anilist.Writes(), before, p.anilist.Requests())
	}
}

func TestApplyBeyondTheWaitCapIsThrottledWithoutSending(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t, withAniListRequestsPerMinute(1))
	authorisedOnList(p, b)

	status, out := b.applySyncWithoutAdvancing(applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})

	if status != http.StatusOK || out.result(10).Result != "not_attempted" || !out.Until.After(p.clock.Now().Add(30*time.Second)) || p.anilist.Writes() != 0 {
		t.Errorf("status %d %+v, writes %d", status, out, p.anilist.Writes())
	}
}

func TestApplyWaitsThroughAShortAniListPause(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.FailWithRetryAfter(http.StatusTooManyRequests, 10)
	b.syncNow()
	p.anilist.FailWith(0)
	writes := p.anilist.Writes()

	done := b.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})
	p.clock.AwaitWaiting(t, 1)
	p.clock.Advance(10 * time.Second)
	got := <-done

	if got.status != http.StatusOK || got.out.result(10).Result != "synced" || p.anilist.Writes() != writes+1 {
		t.Errorf("status %d %+v, writes %d -> %d", got.status, got.out, writes, p.anilist.Writes())
	}
}

func TestApplyDuringALongAniListPauseFailsFastWithItsEndTime(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.FailWithRetryAfter(http.StatusTooManyRequests, 120)
	b.syncNow()
	pauseEnd := p.clock.Now().Add(120 * time.Second)
	p.anilist.FailWith(0)
	writes := p.anilist.Writes()
	p.clock.Advance(5 * time.Second)

	status, out := b.applySyncWithoutAdvancing(applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})

	if status != http.StatusOK || out.result(10).Result != "not_attempted" || !out.Until.Equal(pauseEnd) || p.anilist.Writes() != writes {
		t.Errorf("status %d %+v, until want %v, writes %d -> %d", status, out, pauseEnd, writes, p.anilist.Writes())
	}
}

func TestApplyWaitsThroughAShortFailureBackoff(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.anilist.FailWith(http.StatusInternalServerError)
	b.syncNow()
	p.anilist.FailWith(0)
	writes := p.anilist.Writes()

	done := b.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})
	p.clock.AwaitWaiting(t, 1)
	p.clock.Advance(time.Minute)
	got := <-done

	if got.status != http.StatusOK || got.out.result(10).Result != "synced" || p.anilist.Writes() != writes+1 {
		t.Errorf("status %d %+v, writes %d -> %d", got.status, got.out, writes, p.anilist.Writes())
	}
}

func TestApplyCancelledWhileQueuedIsNeverSent(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	ctx, cancel := context.WithCancel(context.Background())
	done := b.applySyncInBackground(ctx, applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})
	p.clock.AwaitWaiting(t, 1)

	cancel()
	<-done
	p.clock.AwaitWaiting(t, 0)
	p.clock.Advance(time.Minute)

	if p.anilist.Writes() != 0 {
		t.Errorf("writes = %d, want the cancelled request dropped", p.anilist.Writes())
	}
}

func TestApplyRequiresASession(t *testing.T) {
	t.Parallel()
	p := startApp(t, withAniListCredentials())

	status, _ := p.browser().applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})

	if status != http.StatusUnauthorized {
		t.Errorf("status %d", status)
	}
}

func unmappedShowNeedingMetadata(t *testing.T) (*app, *browser) {
	t.Helper()
	p, b := authorisedSetup(t, withFribb(datasettest.FribbEntry{AniDBID: 1, AniListID: 11, TVDBID: 77, Season: tvdb(1), Type: "TV"}))
	p.anilist.Set(anilisttest.Media{ID: 11, Episodes: ptr(12)})
	p.plexServer.AddEpisode("2", plexservertest.Episode{Show: "Slow", Season: 1, Number: 1, Title: "x"})
	p.plexServer.SetShowGUIDs("2", "Slow", "tvdb://77")
	selectAnime(b, p.plexServer)
	authorisedOnList(p, b)
	return p, b
}

func TestApplyWriteIsSentBeforeAQueuedBackgroundFetch(t *testing.T) {
	t.Parallel()
	p, b := unmappedShowNeedingMetadata(t)
	done := b.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 4})
	p.clock.AwaitWaiting(t, 1)
	before := p.anilist.Requests()

	b.mappedShows()
	p.drainAniList()
	duringQueue := p.anilist.Requests() - before
	p.clock.Advance(2 * time.Second)
	got := <-done
	writesAfterSlot := p.anilist.Writes()
	p.clock.Advance(2 * time.Second)
	p.drainAniList()

	if duringQueue != 0 || got.out.result(10).Result != "synced" || writesAfterSlot != 1 || p.anilist.Requests() != before+2 {
		t.Errorf("requests while write queued %d, %+v, writes %d, requests %d", duringQueue, got.out, writesAfterSlot, p.anilist.Requests()-before)
	}
}

func TestBackgroundFetchProceedsWhenNoInteractiveRequestIsWaiting(t *testing.T) {
	t.Parallel()
	p, b := unmappedShowNeedingMetadata(t)
	p.clock.Advance(time.Minute)
	before := p.anilist.Requests()

	b.mappedShows()
	p.drainAniList()

	if p.anilist.Requests() != before+1 {
		t.Errorf("requests %d -> %d, want the background fetch sent", before, p.anilist.Requests())
	}
}

func TestInteractiveRequestsAreSentInArrivalOrder(t *testing.T) {
	t.Parallel()
	p, alice := authorisedSetup(t)
	bob := p.signedIn("sub-bob", "Bob")
	p.anilist.SetUserList("bob_anime")
	p.anilist.ApproveAs("bob_anime")
	bob.authorise()
	authorisedOnList(p, alice)

	first := alice.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})
	p.clock.AwaitWaiting(t, 1)
	second := bob.applySyncInBackground(context.Background(), applyItem{AniListID: 12, Status: "CURRENT", Progress: 2})
	p.clock.AwaitWaiting(t, 2)
	p.clock.Advance(2 * time.Second)
	r1 := <-first
	writesAfterFirstSlot := p.anilist.Writes()
	p.clock.Advance(2 * time.Second)
	r2 := <-second

	if writesAfterFirstSlot != 1 || r1.out.result(10).Result != "synced" || r2.out.result(12).Result != "synced" || p.anilist.Writes() != 2 {
		t.Errorf("writes after first slot %d, %+v, %+v", writesAfterFirstSlot, r1.out, r2.out)
	}
}

func within(t *testing.T, done <-chan applyReply) (applyReply, bool) {
	t.Helper()
	select {
	case got := <-done:
		return got, true
	case <-time.After(2 * time.Second):
		return applyReply{}, false
	}
}

func (a *app) drainQueued(pending ...<-chan applyReply) {
	stop := make(chan struct{})
	stepped := make(chan struct{})
	go func() {
		defer close(stepped)
		a.clock.RunUntil(stop)
	}()
	for _, done := range pending {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
	close(stop)
	<-stepped
}

func TestQueuedApplyKeepsArrivalOrderThroughAPause(t *testing.T) {
	t.Parallel()
	p, alice := authorisedSetup(t)
	bob := p.signedIn("sub-bob", "Bob")
	p.anilist.SetUserList("bob_anime")
	p.anilist.ApproveAs("bob_anime")
	bob.authorise()
	authorisedOnList(p, alice)
	p.anilist.ThrottleWritesAfter(0, 10)
	first := alice.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})
	p.clock.AwaitWaiting(t, 1)
	second := bob.applySyncInBackground(context.Background(), applyItem{AniListID: 12, Status: "CURRENT", Progress: 2})
	p.clock.AwaitWaiting(t, 2)

	p.clock.Advance(2 * time.Second)
	<-first
	p.anilist.ThrottleWritesAfter(1000, 10)
	p.clock.Advance(time.Second)
	late := alice.applySyncInBackground(context.Background(), applyItem{AniListID: 14, Status: "CURRENT", Progress: 3})
	p.clock.AwaitWaiting(t, 2)
	p.clock.Advance(2 * time.Second)
	p.clock.AwaitWaiting(t, 2)
	p.clock.Advance(7 * time.Second)

	got, ok := within(t, second)
	if !ok {
		defer p.drainQueued(second, late)
	} else {
		defer p.drainQueued(late)
	}
	if !ok || got.out.result(12).Result != "synced" || p.anilist.Writes() != 2 {
		t.Errorf("earlier request sent first: %v, %+v, writes %d", ok, got.out, p.anilist.Writes())
	}
}

func TestCancellingAQueuedApplyFreesItsSlotForTheOnesBehindIt(t *testing.T) {
	t.Parallel()
	p, alice := authorisedSetup(t)
	bob := p.signedIn("sub-bob", "Bob")
	p.anilist.SetUserList("bob_anime")
	p.anilist.ApproveAs("bob_anime")
	bob.authorise()
	carol := p.signedIn("sub-carol", "Carol")
	p.anilist.SetUserList("carol_anime")
	p.anilist.ApproveAs("carol_anime")
	carol.authorise()
	authorisedOnList(p, alice)
	first := alice.applySyncInBackground(context.Background(), applyItem{AniListID: 10, Status: "CURRENT", Progress: 1})
	p.clock.AwaitWaiting(t, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancelled := bob.applySyncInBackground(ctx, applyItem{AniListID: 12, Status: "CURRENT", Progress: 2})
	p.clock.AwaitWaiting(t, 2)
	third := carol.applySyncInBackground(context.Background(), applyItem{AniListID: 14, Status: "CURRENT", Progress: 3})
	p.clock.AwaitWaiting(t, 3)

	cancel()
	<-cancelled
	p.clock.AwaitWaiting(t, 2)
	p.clock.Advance(2 * time.Second)
	<-first
	p.clock.AwaitWaiting(t, 1)
	p.clock.Advance(2 * time.Second)

	got, ok := within(t, third)
	if !ok {
		defer p.drainQueued(third)
	}
	if !ok || got.out.result(14).Result != "synced" || p.anilist.Writes() != 2 {
		t.Errorf("third sent in the cancelled slot: %v, %+v, writes %d", ok, got.out, p.anilist.Writes())
	}
}

func TestApplyIsRefusedWhenTheAniListCacheIsUnreadable(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b)
	p.breakAniListCache(t)

	status, out := b.applySync(applyItem{AniListID: 10, Status: "CURRENT", Progress: 2})

	if status != http.StatusServiceUnavailable || out.Error != "anilist_unavailable" || p.anilist.Writes() != 0 {
		t.Errorf("status %d %+v, writes %d", status, out, p.anilist.Writes())
	}
}
