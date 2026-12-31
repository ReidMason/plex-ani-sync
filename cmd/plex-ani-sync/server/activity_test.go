package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
)

type activityEvent struct {
	Type        string                   `json:"type"`
	Trigger     string                   `json:"trigger"`
	AniListID   int                      `json:"anilistId"`
	Title       string                   `json:"title"`
	Before      *planState               `json:"before"`
	After       *planState               `json:"after"`
	Changes     int                      `json:"changes"`
	Written     int                      `json:"written"`
	Failed      int                      `json:"failed"`
	Reason      string                   `json:"reason"`
	Until       *time.Time               `json:"until"`
	Unavailable []unavailableMediaSource `json:"unavailableMediaSources"`
	Raw         string                   `json:"-"`
}

type activityStream struct {
	t      *testing.T
	events chan activityEvent
}

func (b *browser) activityStream() *activityStream {
	b.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	b.t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, b.app.URL+"/api/sync/activity", nil)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		b.t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	s := &activityStream{t: b.t, events: make(chan activityEvent, 100)}
	go func() {
		defer resp.Body.Close()
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			data, ok := strings.CutPrefix(scanner.Text(), "data: ")
			if !ok {
				continue
			}
			var e activityEvent
			if json.Unmarshal([]byte(data), &e) == nil {
				e.Raw = data
				s.events <- e
			}
		}
	}()
	return s
}

func (s *activityStream) next() activityEvent {
	s.t.Helper()
	select {
	case e := <-s.events:
		return e
	case <-time.After(5 * time.Second):
		s.t.Fatal("no activity event arrived")
		return activityEvent{}
	}
}

func (s *activityStream) types(n int) []string {
	s.t.Helper()
	out := make([]string, n)
	for i := range out {
		out[i] = s.next().Type
	}
	return out
}

func (s *activityStream) expectQuiet() {
	s.t.Helper()
	select {
	case e := <-s.events:
		s.t.Fatalf("unexpected event %+v", e)
	case <-time.After(150 * time.Millisecond):
	}
}

func equalStrings(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

func TestAManualSyncReportsItsProgressInOrder(t *testing.T) {
	t.Parallel()
	p, b, srv := syncSetup(t, datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, Season: tvdb(1), Type: "TV"})
	watch(srv, "Frieren", 1, true, true)
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	selectAnime(b, srv)
	linkedToList(p, b)
	stream := b.activityStream()

	b.syncNow()

	got := stream.types(3)
	last := stream.next()
	if !equalStrings(got, []string{"started", "reading_media_sources", "reading_anilist"}) || last.Type != "finished" || last.Changes != 1 {
		t.Errorf("events %v then %+v", got, last)
	}
}

func TestStartedEventNamesTheTrigger(t *testing.T) {
	t.Parallel()
	p, b, _ := syncSetup(t)
	linkedToList(p, b)
	stream := b.activityStream()

	b.syncNow()

	if e := stream.next(); e.Type != "started" || e.Trigger != "manual" {
		t.Errorf("event %+v", e)
	}
}

func TestApplyReportsEachChangeWrittenOrFailed(t *testing.T) {
	t.Parallel()
	p := startApp(t, withAniListCredentials(), withFribb(
		datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, Season: tvdb(1), Type: "TV"},
		datasettest.FribbEntry{AniDBID: 2, AniListID: 20, TVDBID: 88, Season: tvdb(1), Type: "TV"},
	))
	b, srv := animeSetup(t, p)
	watch(srv, "Frieren", 1, true, true, true)
	watch(srv, "Bleach", 1, true, true)
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	srv.SetShowGUIDs("2", "Bleach", "tvdb://88")
	selectAnime(b, srv)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	p.anilist.FailSaving(20, "bad entry")
	b.syncNow()
	stream := b.activityStream()

	b.applySyncSteppingClock(applyItem{AniListID: 10, Status: "PAUSED", Progress: 3}, applyItem{AniListID: 20, Status: "CURRENT", Progress: 2})

	started := stream.next()
	written, failed, finished := stream.next(), stream.next(), stream.next()
	if started.Type != "started" || started.Trigger != "manual" {
		t.Errorf("started %+v", started)
	}
	if written.Type != "change_written" || written.AniListID != 10 || written.Title != "Frieren" ||
		written.Before == nil || *written.Before != (planState{"CURRENT", 1}) || written.After == nil || *written.After != (planState{"PAUSED", 3}) {
		t.Errorf("written %+v", written)
	}
	if failed.Type != "change_failed" || failed.AniListID != 20 || failed.Title != "Bleach" || failed.Before != nil || failed.Reason == "" {
		t.Errorf("failed %+v", failed)
	}
	if finished.Type != "finished" || finished.Written != 1 || finished.Failed != 1 {
		t.Errorf("finished %+v", finished)
	}
}

func TestAClientConnectingMidRunFirstReceivesTheRunSoFar(t *testing.T) {
	t.Parallel()
	p, b, _ := syncSetup(t)
	linkedToList(p, b)
	arrived, release := p.anilist.HoldUserLists()
	done := make(chan struct{})
	go func() {
		defer close(done)
		b.syncNow()
	}()
	<-arrived

	stream := b.activityStream()
	got := stream.types(3)
	release()
	<-done
	last := stream.next()

	if !equalStrings(got, []string{"started", "reading_media_sources", "reading_anilist"}) || last.Type != "finished" {
		t.Errorf("events %v then %+v", got, last)
	}
}

func TestAThrottledRunFailsWithWhenAniListCanBeCalledAgain(t *testing.T) {
	t.Parallel()
	p, b, _ := syncSetup(t)
	linkedToList(p, b)
	p.anilist.FailWithRetryAfter(http.StatusTooManyRequests, 600)
	b.syncNow()
	stream := b.activityStream()

	_, plan := b.syncNow()

	stream.types(3)
	e := stream.next()
	if e.Type != "failed" || e.Reason != "throttled" || e.Until == nil || !e.Until.Equal(plan.Until) || !e.Until.After(p.clock.Now()) {
		t.Errorf("event %+v, plan until %v", e, plan.Until)
	}
}

func TestAUserOnlyReceivesTheirOwnActivity(t *testing.T) {
	t.Parallel()
	p, alice, _ := syncSetup(t)
	linkedToList(p, alice)
	bob := p.signedIn("sub-bob", "Bob")
	bobStream := bob.activityStream()
	aliceStream := alice.activityStream()

	alice.syncNow()

	aliceStream.types(4)
	bobStream.expectQuiet()
}

func TestTheActivityStreamRequiresSignIn(t *testing.T) {
	t.Parallel()
	p := startApp(t)

	resp := p.browser().get(p.URL + "/api/sync/activity")

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status %d", resp.StatusCode)
	}
}

func TestAFinishedEventAlwaysCarriesItsTotalsAndAStartedEventItsMode(t *testing.T) {
	t.Parallel()
	p, b, _ := syncSetup(t)
	linkedToList(p, b)
	stream := b.activityStream()

	b.syncNow()

	started := stream.next()
	stream.next()
	stream.next()
	finished := stream.next()
	if finished.Type != "finished" || !strings.Contains(finished.Raw, `"written":0`) || !strings.Contains(finished.Raw, `"failed":0`) || !strings.Contains(finished.Raw, `"changes":0`) {
		t.Errorf("finished %s", finished.Raw)
	}
	if !strings.Contains(started.Raw, `"mode":"dry_run"`) {
		t.Errorf("started %s", started.Raw)
	}
}

func lastEventOfRun(stream *activityStream) activityEvent {
	e := stream.next()
	for e.Type != "failed" && e.Type != "finished" {
		e = stream.next()
	}
	return e
}

func TestARunFailingOnAnInternalErrorIsReportedAsInternalError(t *testing.T) {
	t.Parallel()
	p, b, _ := syncSetup(t)
	linkedToList(p, b)
	p.dropTable(t, "sync_plans")
	stream := b.activityStream()

	b.syncNow()

	if e := lastEventOfRun(stream); e.Type != "failed" || e.Reason != "internal_error" {
		t.Errorf("event %+v", e)
	}
}

func TestARunFailingOnAnAniListErrorIsReportedAsAniListUnavailable(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusInternalServerError, http.StatusTooManyRequests} {
		p, b, _ := syncSetup(t)
		linkedToList(p, b)
		p.anilist.FailWith(status)
		stream := b.activityStream()

		b.syncNow()

		if e := lastEventOfRun(stream); e.Type != "failed" || e.Reason != "anilist_unavailable" {
			t.Errorf("status %d: event %+v", status, e)
		}
	}
}
