package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
)

type scheduleSettings struct {
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"`
	Timezone string `json:"timezone"`
	NextRun  string `json:"nextRunAt"`
}

func (b *browser) schedule() scheduleSettings {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/schedule")
	defer resp.Body.Close()
	var out scheduleSettings
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

func (b *browser) setSchedule(enabled bool, mode string) (int, scheduleSettings) {
	b.t.Helper()
	payload, _ := json.Marshal(map[string]any{"enabled": enabled, "mode": mode})
	req, _ := http.NewRequest(http.MethodPut, b.app.URL+"/api/schedule", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out scheduleSettings
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (a *app) advance(d time.Duration) {
	stop, stepped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stepped)
		a.clock.RunUntil(stop)
	}()
	a.clock.Advance(d)
	close(stop)
	<-stepped
}

func (b *browser) awaitPlan(done func(storedSyncPlan) bool) storedSyncPlan {
	b.t.Helper()
	stop, stepped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stepped)
		b.app.clock.RunUntil(stop)
	}()
	defer func() {
		close(stop)
		<-stepped
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, stored := b.storedPlan()
		if status == http.StatusOK && done(stored) {
			return stored
		}
		if time.Now().After(deadline) {
			b.t.Fatalf("stored plan never reached the expected state: %+v", stored)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (b *browser) awaitStoredPlan() storedSyncPlan {
	b.t.Helper()
	return b.awaitPlan(func(storedSyncPlan) bool { return true })
}

func scheduleSetup(t *testing.T, opts ...appOption) (*app, *browser) {
	t.Helper()
	p := startApp(t, append([]appOption{withFribb(datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, Season: tvdb(1), Type: "TV"})}, opts...)...)
	b, srv := animeSetup(t, p)
	watch(srv, "Frieren", 1, true, true)
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	selectAnime(b, srv)
	linkedToList(p, b)
	return p, b
}

func TestScheduledSyncIsOffInDryRunModeByDefault(t *testing.T) {
	t.Parallel()
	_, b := scheduleSetup(t)

	got := b.schedule()

	if got.Enabled || got.Mode != "dry_run" || got.Timezone != "UTC" {
		t.Errorf("schedule %+v", got)
	}
}

func TestScheduleSettingsPersistPerUserAndRejectUnknownModes(t *testing.T) {
	t.Parallel()
	p, alice := scheduleSetup(t)
	status, saved := alice.setSchedule(true, "apply")
	badStatus, _ := alice.setSchedule(true, "yolo")
	bob := p.signedIn("sub-bob", "Bob")

	if status != http.StatusOK || !saved.Enabled || saved.Mode != "apply" {
		t.Errorf("status %d saved %+v", status, saved)
	}
	if got := alice.schedule(); !got.Enabled || got.Mode != "apply" || badStatus != http.StatusBadRequest {
		t.Errorf("alice %+v bad status %d", got, badStatus)
	}
	if got := bob.schedule(); got.Enabled {
		t.Errorf("bob %+v", got)
	}
}

func TestEnablingTheScheduleWaitsForTheNextMidnightThenReplacesThePlanWithoutWriting(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "dry_run")

	p.advance(12 * time.Hour)
	earlyStatus, _ := b.storedPlan()
	p.advance(12 * time.Hour)
	stored := b.awaitStoredPlan()

	got := stored.change(10)
	if earlyStatus != http.StatusNotFound || got == nil || got.Proposed != (planState{"CURRENT", 2}) || stored.Trigger != "scheduled" || stored.Outcome != "succeeded" || p.anilist.Writes() != 0 {
		t.Errorf("early status %d stored %+v writes %d", earlyStatus, stored, p.anilist.Writes())
	}
}

func TestADisabledScheduleNeverRuns(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)

	p.advance(48 * time.Hour)

	if status, _ := b.storedPlan(); status != http.StatusNotFound {
		t.Errorf("status %d", status)
	}
}

func TestEachScheduledRunPullsAniListAfresh(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "dry_run")
	p.advance(24 * time.Hour)
	b.awaitStoredPlan()
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 2})

	p.advance(24 * time.Hour)

	stored := b.awaitPlan(func(s storedSyncPlan) bool { return s.change(10) == nil })
	if !stored.ComputedAt.Equal(p.clock.Now()) {
		t.Errorf("stored %+v", stored)
	}
}

func TestAFailedScheduledRunRetriesOnTheNextHourlyCheckAndStopsAfterASuccess(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "dry_run")
	p.anilist.FailWith(http.StatusInternalServerError)
	p.advance(24 * time.Hour)
	failed := b.awaitPlan(func(s storedSyncPlan) bool { return s.Outcome == "failed" })
	p.anilist.FailWith(0)

	p.advance(time.Hour)
	recovered := b.awaitPlan(func(s storedSyncPlan) bool { return s.Outcome == "succeeded" })
	p.advance(3 * time.Hour)
	_, later := b.storedPlan()

	if failed.Outcome != "failed" || failed.Trigger != "scheduled" || recovered.Outcome != "succeeded" || recovered.change(10) == nil {
		t.Errorf("failed %+v recovered %+v", failed, recovered)
	}
	if !later.ComputedAt.Equal(recovered.ComputedAt) {
		t.Errorf("recomputed at %v after success at %v", later.ComputedAt, recovered.ComputedAt)
	}
}

func TestARunMissedDuringDowntimeRunsOnceOnStartup(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "dry_run")
	p.stop()
	p.clock.Advance(30 * time.Hour)

	restarted := startApp(t, restartOf(p))
	stored := restarted.signedIn("sub-alice", "Alice").awaitStoredPlan()
	restarted.advance(3 * time.Hour)
	_, later := restarted.signedIn("sub-alice", "Alice").storedPlan()

	if stored.Trigger != "scheduled" || !later.ComputedAt.Equal(stored.ComputedAt) {
		t.Errorf("stored %+v later %+v", stored, later)
	}
}

func TestAUserWhoEnabledAfterTheLatestMidnightIsNotCaughtUpOnStartup(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	p.clock.Advance(6 * time.Hour)
	b.setSchedule(true, "dry_run")
	p.stop()

	restarted := startApp(t, restartOf(p))
	restarted.stop()
	again := startApp(t, restartOf(restarted))

	if status, _ := again.signedIn("sub-alice", "Alice").storedPlan(); status != http.StatusNotFound {
		t.Errorf("status %d", status)
	}
}

func TestMidnightFollowsTheConfiguredTimezone(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t, withConfigEdit(func(c *server.Config) { c.Env.ScheduleTimezone = "Pacific/Auckland" }))
	b.setSchedule(true, "dry_run")

	p.advance(10 * time.Hour)
	earlyStatus, _ := b.storedPlan()
	p.advance(2 * time.Hour)
	stored := b.awaitStoredPlan()

	if earlyStatus != http.StatusNotFound || stored.Trigger != "scheduled" || b.schedule().Timezone != "Pacific/Auckland" {
		t.Errorf("early status %d stored %+v", earlyStatus, stored)
	}
}

func TestScheduleReportsTheNextMidnightOnlyWhileEnabled(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	off := b.schedule()
	b.setSchedule(true, "dry_run")
	p.advance(13 * time.Hour)
	on := b.schedule()

	if off.NextRun != "" || on.NextRun != "2026-01-02T00:00:00Z" {
		t.Errorf("off %q on %q", off.NextRun, on.NextRun)
	}
}

func TestOneUsersHungScheduledRunDoesNotHoldUpAnotherUsers(t *testing.T) {
	t.Parallel()
	p, alice := scheduleSetup(t)
	p.anilist.SetUserList("bob_anime")
	bob := p.signedIn("sub-bob", "Bob")
	bob.linkAniList("bob_anime")
	alice.setSchedule(true, "dry_run")
	bob.setSchedule(true, "dry_run")
	_, release := p.anilist.HoldUserLists("alice_anime")
	defer release()

	p.advance(24 * time.Hour)
	stored := bob.awaitStoredPlan()
	aliceStatus, _ := alice.storedPlan()

	if stored.Trigger != "scheduled" || aliceStatus != http.StatusNotFound {
		t.Errorf("bob %+v alice status %d", stored, aliceStatus)
	}
}

func TestAnHourlyCheckDuringAUsersRunningScheduledSyncDoesNotStartAnother(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "dry_run")
	arrived, release := p.anilist.HoldUserLists()
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)
	p.clock.Advance(24 * time.Hour)
	<-arrived

	p.clock.Advance(time.Hour)
	time.Sleep(100 * time.Millisecond)
	release()

	stored := b.awaitStoredPlan()
	if extra := len(arrived); extra != 0 || stored.Trigger != "scheduled" {
		t.Errorf("%d further list pulls during the run, stored %+v", extra, stored)
	}
}

func TestAManualSyncDuringAScheduledRunJoinsItInsteadOfPullingAgain(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	p.settledShows(t, b)
	b.setSchedule(true, "dry_run")
	arrived, release := p.anilist.HoldUserLists()
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)
	p.clock.Advance(24 * time.Hour)
	<-arrived
	pulls := p.anilist.ListPulls()

	manual := b.syncNowInBackground(context.Background())
	time.Sleep(100 * time.Millisecond)
	release()

	status := <-manual
	_, stored := b.storedPlan()
	if status != http.StatusOK || stored.Trigger != "scheduled" || p.anilist.ListPulls() != pulls {
		t.Errorf("status %d stored %+v, extra list pulls %d", status, stored, p.anilist.ListPulls()-pulls)
	}
}

func TestAFailedScheduledRunKeepsTheLastGoodPlanAndWhenItWasComputed(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.syncNow()
	_, good := b.storedPlan()
	b.setSchedule(true, "dry_run")
	p.anilist.FailWith(http.StatusInternalServerError)

	p.advance(24 * time.Hour)
	failed := b.awaitPlan(func(s storedSyncPlan) bool { return s.Outcome == "failed" })

	if !failed.ComputedAt.Equal(good.ComputedAt) || failed.Trigger != "manual" || failed.change(10) == nil {
		t.Errorf("good %+v failed %+v", good, failed)
	}
}

func TestARetryThatRunsPastMidnightDoesNotCountForTheNextDay(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "dry_run")
	p.anilist.FailWith(http.StatusInternalServerError)
	p.advance(24 * time.Hour)
	b.awaitPlan(func(s storedSyncPlan) bool { return s.Outcome == "failed" })
	p.anilist.FailWith(0)
	arrived, release := p.anilist.HoldUserLists()
	stop := make(chan struct{})
	go p.clock.RunUntil(stop)
	p.clock.Advance(23*time.Hour - time.Minute)
	<-arrived
	close(stop)
	p.clock.Advance(90 * time.Minute)
	release()

	p.await("the next day's run", func() bool { return len(arrived) == 1 })
}
