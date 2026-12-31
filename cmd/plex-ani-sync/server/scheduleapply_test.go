package server_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
)

func (b *browser) awaitApplied() storedSyncPlan {
	b.t.Helper()
	return b.awaitPlan(func(s storedSyncPlan) bool {
		return s.Written > 0 || len(s.Failed) > 0 || s.Notice != "" || s.Outcome == "failed"
	})
}

func applyScheduleSetup(t *testing.T) (*app, *browser) {
	t.Helper()
	p := startApp(t, withAniListCredentials(),
		withFribb(
			datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, Season: tvdb(1), Type: "TV"},
			datasettest.FribbEntry{AniDBID: 2, AniListID: 20, TVDBID: 88, Season: tvdb(1), Type: "TV"},
		))
	b, srv := animeSetup(t, p)
	watch(srv, "Frieren", 1, true, true)
	watchedDaysAgo(srv, "Dungeon", 1, 40, true)
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	srv.SetShowGUIDs("2", "Dungeon", "tvdb://88")
	selectAnime(b, srv)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 0})
	return p, b
}

func TestAnApplyRunWritesEveryChangeAndAuditsEachAsScheduled(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	b.setSchedule(true, "apply")

	p.advance(24 * time.Hour)
	stored := b.awaitApplied()

	_, records := b.auditRecords()
	added, dropped := auditFor(records, 10), auditFor(records, 20)
	if stored.Mode != "apply" || stored.Written != 2 || len(stored.Failed) != 0 || stored.Notice != "" {
		t.Errorf("stored %+v", stored)
	}
	if added == nil || added.Trigger != "scheduled" || added.Outcome != "succeeded" || added.Before != nil || added.After.Status != "CURRENT" || added.After.Progress != 2 {
		t.Errorf("added %+v", added)
	}
	if dropped == nil || dropped.Trigger != "scheduled" || dropped.After.Status != "DROPPED" {
		t.Errorf("dropped %+v", dropped)
	}
}

func TestAFailedEntryInAnApplyRunDoesNotBlockTheOthers(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	p.anilist.FailSaving(20, "bad entry")
	b.setSchedule(true, "apply")

	p.advance(24 * time.Hour)
	stored := b.awaitApplied()

	_, records := b.auditRecords()
	if stored.Outcome != "succeeded" || stored.Written != 1 || len(stored.Failed) != 1 || stored.Failed[0].AniListID != 20 || stored.Failed[0].Reason == "" {
		t.Errorf("stored %+v", stored)
	}
	if r := auditFor(records, 20); r == nil || r.Outcome != "failed" {
		t.Errorf("failed record %+v", r)
	}
	if r := auditFor(records, 10); r == nil || r.Outcome != "succeeded" {
		t.Errorf("ok record %+v", r)
	}
}

func TestAnApplyRunWithoutAuthorisationBehavesAsADryRunWithANotice(t *testing.T) {
	t.Parallel()
	p, b := scheduleSetup(t)
	b.setSchedule(true, "apply")

	p.advance(24 * time.Hour)
	stored := b.awaitApplied()

	_, records := b.auditRecords()
	if stored.Mode != "dry_run" || stored.Notice != "not_authorised" || stored.Written != 0 || stored.Outcome != "succeeded" || stored.change(10) == nil {
		t.Errorf("stored %+v", stored)
	}
	if p.anilist.Writes() != 0 || len(records) != 0 {
		t.Errorf("writes %d records %v", p.anilist.Writes(), records)
	}
}

func TestAThrottledApplyRunRetriesAtTheNextHourlyCheck(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	p.anilist.ThrottleWritesAfter(0, 60)
	b.setSchedule(true, "apply")
	p.advance(24 * time.Hour)
	first := b.awaitApplied()
	p.anilist.ThrottleWritesAfter(1000, 60)

	p.advance(time.Hour)
	second := b.awaitPlan(func(s storedSyncPlan) bool { return s.Outcome == "succeeded" && s.Written > 0 })

	if first.Outcome != "failed" || second.Outcome != "succeeded" || second.Written != 2 {
		t.Errorf("first %+v second %+v", first, second)
	}
}

func TestAScheduledApplyRunReportsItsWritesAsActivity(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	p.anilist.FailSaving(20, "bad entry")
	b.setSchedule(true, "apply")
	stream := b.activityStream()

	p.advance(24 * time.Hour)
	b.awaitApplied()

	got := stream.types(6)
	writes := got[3:5]
	inOrder := equalStrings(writes, []string{"change_written", "change_failed"}) || equalStrings(writes, []string{"change_failed", "change_written"})
	if !equalStrings(got[:3], []string{"started", "reading_media_sources", "reading_anilist"}) || !inOrder || got[5] != "finished" {
		t.Errorf("events %v", got)
	}
}

func TestAnApplyRunReportsApplyModeWhileItIsStillWriting(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	b.setSchedule(true, "apply")
	arrived, release := p.anilist.HoldWrites()
	defer release()
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)

	p.clock.Advance(24 * time.Hour)
	<-arrived
	_, stored := b.storedPlan()

	if stored.Mode != "apply" || stored.Written != 0 {
		t.Errorf("stored %+v", stored)
	}
}

func TestAnApplyRunWhoseTokenAniListRejectsDegradesToADryRunWithANotice(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	p.anilist.RejectTokens()
	b.setSchedule(true, "apply")
	stream := b.activityStream()

	p.advance(24 * time.Hour)
	stored := b.awaitApplied()

	got := stream.types(4)
	if stored.Mode != "dry_run" || stored.Notice != "not_authorised" || stored.Outcome != "succeeded" || got[3] != "finished" {
		t.Errorf("stored %+v events %v", stored, got)
	}
}

func TestManualApplyAuditsTheListAsItWasEvenWhenTheCachedListHasExpired(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	b.syncNow()
	p.clock.Advance(time.Hour)

	status, _ := b.applySyncSteppingClock(applyItem{AniListID: 20, Status: "PAUSED", Progress: 1})

	_, records := b.auditRecords()
	got := auditFor(records, 20)
	if status != http.StatusOK || got == nil || got.Before == nil || *got.Before != (auditState{"CURRENT", 0}) {
		t.Errorf("status %d record %+v", status, got)
	}
}

func TestManualApplyRecordsItsOutcomeOnTheStoredPlan(t *testing.T) {
	t.Parallel()
	p, b := applyScheduleSetup(t)
	p.anilist.FailSaving(20, "bad entry")
	b.syncNow()

	b.applySyncSteppingClock(applyItem{AniListID: 10, Status: "CURRENT", Progress: 2}, applyItem{AniListID: 20, Status: "DROPPED", Progress: 1})

	_, stored := b.storedPlan()
	if stored.change(10) != nil || stored.change(20) == nil || stored.Written != 1 || len(stored.Failed) != 1 || stored.Failed[0].AniListID != 20 {
		t.Errorf("stored %+v", stored)
	}
}
