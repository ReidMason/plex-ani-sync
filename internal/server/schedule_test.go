package server_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/datasettest"
	"github.com/ReidMason/plex-ani-sync/internal/server"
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

func (b *browser) awaitStoredPlan() storedSyncPlan {
	b.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if status, stored := b.storedPlan(); status == http.StatusOK {
			return stored
		}
		if time.Now().After(deadline) {
			b.t.Fatal("no stored plan appeared")
		}
		time.Sleep(5 * time.Millisecond)
	}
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

	if _, stored := b.storedPlan(); stored.change(10) != nil || !stored.ComputedAt.Equal(p.clock.Now()) {
		t.Errorf("stored %+v", stored)
	}
}

func TestAFailedScheduledRunRetriesOnTheNextHourlyCheckAndStopsAfterASuccess(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "dry_run")
	p.anilist.FailWith(http.StatusInternalServerError)
	p.advance(24 * time.Hour)
	_, failed := b.storedPlan()
	p.anilist.FailWith(0)

	p.advance(time.Hour)
	_, recovered := b.storedPlan()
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
	time.Sleep(200 * time.Millisecond)

	if status, _ := restarted.signedIn("sub-alice", "Alice").storedPlan(); status != http.StatusNotFound {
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
