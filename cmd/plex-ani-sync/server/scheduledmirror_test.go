package server_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type scheduledMirror struct {
	Enabled   bool
	Timezone  string
	NextRunAt string
	WillRetry bool
}

func (b *browser) scheduledMirror() scheduledMirror {
	b.t.Helper()
	return readJSON[scheduledMirror](b, "/api/mirror/schedule")
}

func (b *browser) putScheduledMirror(body string) int {
	b.t.Helper()
	resp, err := http.DefaultClient.Do(b.request(http.MethodPut, "/api/mirror/schedule", []byte(body)))
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (b *browser) setScheduledMirror(enabled bool) {
	b.t.Helper()
	if status := b.putScheduledMirror(fmt.Sprintf(`{"enabled": %t}`, enabled)); status != http.StatusNoContent {
		b.t.Fatalf("switching the scheduled mirror: status %d", status)
	}
}

func (b *browser) activeMirrorKind() string {
	b.t.Helper()
	active := readJSON[*struct{ Kind string }](b, "/api/mirror/run")
	if active == nil {
		return ""
	}
	return active.Kind
}

func (b *browser) awaitNoMirror() {
	b.t.Helper()
	b.app.await("mirror to be idle", func() bool { return b.activeMirrorKind() == "" })
}

// mirrorEveryNight turns the Scheduled Mirror on and waits for its starting point.
func (b *browser) mirrorEveryNight() {
	b.t.Helper()
	b.setScheduledMirror(true)
	b.awaitNoMirror()
}

func (b *browser) awaitScheduledRunAfter(at time.Time) mirrorRun {
	b.t.Helper()
	var run *mirrorRun
	b.app.await("a scheduled mirror", func() bool {
		run = b.lastMirrorRun()
		return run != nil && run.Trigger == "scheduled" && !run.RanAt.Before(at)
	})
	b.awaitNoMirror()
	return *run
}

// nextNight is midnight between the 1st and the 2nd, when a test starts at testStart.
func (b *browser) nextNight() mirrorRun {
	b.t.Helper()
	before := b.app.clock.Now()
	midnight := before.Truncate(day).Add(day)
	b.app.advance(midnight.Sub(before))
	return b.awaitScheduledRunAfter(midnight)
}

func (b *browser) assertNoRunSince(t *testing.T, last mirrorRun) {
	t.Helper()
	settle()
	if got := b.lastMirrorRun(); got == nil || !got.RanAt.Equal(last.RanAt) {
		t.Errorf("ran again: %+v, want still %+v", got, last)
	}
}

func TestTheScheduledMirrorIsOffUntilItsUserTurnsItOn(t *testing.T) {
	t.Parallel()
	p, alice, _, jellyfin := plexToJellyfin(t)
	bob := p.signedIn("sub-bob", "Bob")
	atFirst := alice.scheduledMirror()

	p.advance(2 * day)
	settle()
	assertMarks(t, jellyfin, nil)
	invalid, missing, stranger := alice.putScheduledMirror(`{"enabled": "yes"}`), alice.putScheduledMirror(`{}`), p.browser().putScheduledMirror(`{"enabled": true}`)
	stillOff := alice.scheduledMirror()
	bob.setScheduledMirror(true)

	if want := (scheduledMirror{Timezone: "UTC"}); atFirst != want || stillOff != want || alice.scheduledMirror() != want || !bob.scheduledMirror().Enabled {
		t.Errorf("at first %+v, later %+v, after bob turned his on %+v", atFirst, stillOff, alice.scheduledMirror())
	}
	if invalid != http.StatusBadRequest || missing != http.StatusBadRequest || stranger != http.StatusUnauthorized {
		t.Errorf("invalid: status %d, missing: %d, without a session: %d", invalid, missing, stranger)
	}
	if seen := p.browser().get(p.URL + "/api/mirror/schedule"); seen.StatusCode != http.StatusUnauthorized {
		t.Errorf("seen without a session: status %d", seen.StatusCode)
	}
}

func TestAScheduledMirrorStartsAtTheNextMidnightAndRunsOnceADay(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	plan := b.mustMakeMirrorPlan()
	p.advance(10 * time.Hour)
	b.mirrorEveryNight()
	p.advance(13 * time.Hour)
	settle()
	assertMarks(t, jellyfin, nil)
	if got := b.scheduledMirror(); !got.Enabled || got.NextRunAt != "2026-01-02T00:00:00Z" || b.lastMirrorRun() != nil {
		t.Errorf("before midnight: %+v, last run %+v", got, b.lastMirrorRun())
	}

	first := b.nextNight()
	addEpisodes(plex, "Frieren", 1, 4, 4, played(4))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)
	p.advance(5 * time.Hour)
	b.assertNoRunSince(t, first)
	second := b.nextNight()

	first.assertCounts(t, 3, 0, 0)
	second.assertCounts(t, 1, 0, 0)
	if _, stored := b.storedMirrorPlan(); !reflect.DeepEqual(stored, plan) {
		t.Errorf("plan %+v, want still %+v", stored, plan)
	}
}

func TestAScheduledMirrorFollowsTheMidnightOfTheConfiguredTimezone(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t, withConfigEdit(func(c *server.Config) { c.Env.ScheduleTimezone = "Pacific/Auckland" }))
	b.mirrorEveryNight()

	p.advance(10 * time.Hour)
	settle()
	assertMarks(t, jellyfin, nil)
	p.advance(time.Hour)
	b.awaitScheduledRunAfter(testStart.Add(11*time.Hour)).assertCounts(t, 3, 0, 0)

	if got := b.scheduledMirror().Timezone; got != "Pacific/Auckland" {
		t.Errorf("timezone %q", got)
	}
}

func TestRecordsSayWhetherAMirrorWasManualOrScheduled(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	b.mirrorEveryNight()
	addEpisodes(plex, "Frieren", 1, 4, 4, played(4))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)
	plex.Unwatch(plexItem(1))
	b.nextNight()

	var got []string
	for _, r := range b.mirrorRecords() {
		got = append(got, r.Episode.String()+" "+r.MarkedAs+" "+r.Trigger)
	}
	slices.Sort(got)

	if want := []string{"1x1 watched manual", "1x2 unwatched scheduled", "1x2 watched manual", "1x3 watched manual", "1x4 watched scheduled"}; !slices.Equal(got, want) {
		t.Errorf("records %q, want %q", got, want)
	}
}

// watchedOnBoth has Episodes 1 to 3 played on both servers, which Mirror has never read.
func watchedOnBoth(t *testing.T, opts ...appOption) (*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin := plexToJellyfin(t, opts...)
	for n := range 3 {
		jellyfin.PlayAt(jellyfinItem(n), "alice", playedDaysAgo(n+1))
	}
	return p, b, plex, jellyfin
}

func TestTurningItOnRemembersWhatIsWatchedWithoutChangingAnyServer(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := watchedOnBoth(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, playedByAlice(4))
	addEpisodes(plex, "Frieren", 1, 4, 4, nil)
	b.mirrorEveryNight()
	assertMarks(t, jellyfin, nil)
	if got := plex.Marks(); len(got) != 0 || b.lastMirrorRun() != nil {
		t.Errorf("turning it on marked %q, last run %+v", got, b.lastMirrorRun())
	}
	assertNothingUnwatched(t, plex, jellyfin)
	plex.Unwatch(plexItem(1))

	run := b.nextNight()

	run.assertUnwatched(t, 1, 0, 0)
	run.assertCounts(t, 1, 0, 0)
	assertUnmarks(t, jellyfin, jellyfinItem(1))
	if got := b.madeBeforeAMirror(); !slices.Equal(got, []string{jellyfin.URL}) {
		t.Errorf("backed up %q, want the server with an unwatch", got)
	}
}

func TestTurningItOnKeepsAnUnwatchMadeSinceTheLastRun(t *testing.T) {
	t.Parallel()
	for name, duringTheRead := range map[string]func(jellyfin *jellyfinservertest.Server, down bool){
		"with every server read": func(*jellyfinservertest.Server, bool) {},
		"with the other server down": func(jellyfin *jellyfinservertest.Server, down bool) {
			jellyfin.SetDown(down)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, plex, jellyfin := mirroredToJellyfin(t)
			plex.Unwatch(plexItem(1))
			duringTheRead(jellyfin, true)
			b.mirrorEveryNight()
			assertNothingUnwatched(t, plex, jellyfin)
			duringTheRead(jellyfin, false)

			b.nextNight().assertUnwatched(t, 1, 0, 0)

			assertUnmarks(t, jellyfin, jellyfinItem(1))
		})
	}
}

func TestTurningItOnKeepsAnUnwatchThatOnlyAServerNeverReadStillShows(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 3, playedByAlice(50))
	b.includeInMirror(b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
	plex.Unwatch(plexItem(1))
	jellyfin.Unwatch(jellyfinItem(1), "alice")
	third.SetDown(true)
	b.mirrorEveryNight()
	third.SetDown(false)

	b.nextNight().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, third, jellyfinItem(1))
}

func TestTurningItOnKeepsAnUnwatchThatIsWaiting(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(1))
	b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
	sent := len(jellyfin.Unmarks())
	b.mirrorEveryNight()
	if got := len(jellyfin.Unmarks()); got != sent {
		t.Errorf("turning it on sent %d more unwatches", got-sent)
	}

	b.nextNight().assertUnwatched(t, 1, 0, 0)
}

func TestAPlaySinceAnUnwatchStillCancelsItOnceItIsTurnedOn(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(1))
	p.clock.Advance(time.Hour)
	jellyfin.PlayAt(jellyfinItem(1), "alice", p.clock.Now())
	b.mirrorEveryNight()

	run := b.nextNight()

	assertNothingUnwatched(t, plex, jellyfin)
	run.assertCounts(t, 1, 0, 0)
}

func TestAServerThatCanBeReadGetsItsStartingPointWhileTheOthersAreDown(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := watchedOnBoth(t)
	jellyfin.SetDown(true)
	b.mirrorEveryNight()
	jellyfin.SetDown(false)
	plex.Unwatch(plexItem(1))
	jellyfin.Unwatch(jellyfinItem(2), "alice")

	run := b.nextNight()

	run.assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, jellyfin, jellyfinItem(1))
	assertUnmarks(t, plex)
	run.assertCounts(t, 1, 0, 0)
}

func TestNoStartingPointIsSetForAServerWhoseAccountIsUnsure(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := watchedOnBoth(t)
	p.tv.SetDown(true)
	b.mirrorEveryNight()
	p.tv.SetDown(false)
	plex.Unwatch(plexItem(1))

	b.nextNight().assertUnwatched(t, 0, 0, 0)

	assertNothingUnwatched(t, plex, jellyfin)
}

func TestTurningItOnWhileTheAccountIsUnsureKeepsWhatIsRemembered(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(1))
	p.tv.SetDown(true)
	b.mirrorEveryNight()
	p.tv.SetDown(false)

	b.nextNight().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, jellyfin, jellyfinItem(1))
}

func TestTurningItOnDuringAnotherRunIsSavedAtOnceAndTheReadingWaits(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := watchedOnBoth(t)
	arrived, release := plex.HoldRequests()
	defer release()
	backedUp := make(chan struct{})
	go func() { defer close(backedUp); b.backUp(map[string]any{}) }()
	<-arrived

	b.setScheduledMirror(true)
	b.setScheduledMirror(true)
	settle()
	if !b.scheduledMirror().Enabled || b.activeMirrorKind() != "" {
		t.Errorf("setting %+v, active %q while backing up", b.scheduledMirror(), b.activeMirrorKind())
	}
	release()
	<-backedUp
	settle()
	b.awaitNoMirror()
	plex.Unwatch(plexItem(1))

	b.nextNight().assertUnwatched(t, 1, 0, 0)

	assertUnmarks(t, jellyfin, jellyfinItem(1))
}

func TestTurningItOffAgainBeforeTheReadingStartsReadsNothing(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := watchedOnBoth(t)
	arrived, release := plex.HoldRequests()
	defer release()
	backedUp := make(chan struct{})
	go func() { defer close(backedUp); b.backUp(map[string]any{}) }()
	<-arrived
	b.setScheduledMirror(true)
	b.setScheduledMirror(false)
	release()
	<-backedUp
	settle()
	b.awaitNoMirror()
	plex.Unwatch(plexItem(1))
	b.app.advance(day)
	settle()

	b.mustMirror().assertUnwatched(t, 0, 0, 0)

	assertNothingUnwatched(t, plex, jellyfin)
}

func TestAReadingTheAppStoppedBeforeIsDoneAfterARestart(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := watchedOnBoth(t)
	arrived, release := plex.HoldRequests()
	b.setScheduledMirror(true)
	<-arrived
	if got := b.activeMirrorKind(); got != "starting_point" {
		t.Errorf("active %q while reading the servers", got)
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); p.stop() }()
	settle()
	release()
	<-stopped

	restarted := startApp(t, restartOf(p))
	b = restarted.signedIn("sub-alice", "Alice")
	settle()
	b.awaitNoMirror()
	plex.Unwatch(plexItem(1))

	b.nextNight().assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, jellyfin, jellyfinItem(1))
}

func TestTurningOnOneThatIsOnReadsNothingAgain(t *testing.T) {
	t.Parallel()
	_, b, plex, _ := watchedOnBoth(t)
	b.mirrorEveryNight()
	before := plex.Requests()

	b.mirrorEveryNight()
	settle()

	if got := plex.Requests(); got != before {
		t.Errorf("%d more requests", got-before)
	}
}

// nightlyEverything has daily Backups, the Scheduled Mirror and an Apply Scheduled Sync on, with Episodes 1 to 3 to mirror from Plex to Jellyfin and to sync.
func nightlyEverything(t *testing.T, opts ...appOption) (*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin := plexToJellyfin(t, append([]appOption{withDailyBackups, withAniListCredentials(), withFribb(frierenSeasonOne)}, opts...)...)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	b.setSchedule(true, "apply")
	b.mirrorEveryNight()
	return p, b, plex, jellyfin
}

func (p *app) progress() int { return p.anilist.List("alice_anime")[0].Progress }

func TestBackupMirrorAndSyncRunInThatOrderWithNothingElseInBetween(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := nightlyEverything(t)
	backingUp, releaseBackup := plex.HoldRequests()
	defer releaseBackup()
	marking, releaseMarks := jellyfin.HoldResponses(jellyfinItem(0))
	defer releaseMarks()
	listing, releaseList := p.anilist.HoldUserLists()
	defer releaseList()
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)
	p.clock.Advance(day)
	<-backingUp
	if run := b.backupStatus().Run; run == nil || b.lastMirrorRun() != nil {
		t.Errorf("backup %+v, last mirror %+v, want only the backup", run, b.lastMirrorRun())
	}
	started := make(chan string, 1)
	hammering, stopHammering := context.WithCancel(context.Background())
	hammered := make(chan struct{})
	go func() {
		defer close(hammered)
		for hammering.Err() == nil {
			if resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/mirror/plan", nil)); err == nil {
				resp.Body.Close()
				if resp.StatusCode != http.StatusConflict && hammering.Err() == nil {
					started <- resp.Status
					return
				}
			}
		}
	}()
	releaseBackup()
	<-listing
	releaseList()
	<-marking
	if got := len(b.backups()); got != 3 || b.activeMirrorKind() != "mirror" || p.progress() != 1 {
		t.Errorf("%d backups, active %q, progress %d while mirroring", got, b.activeMirrorKind(), p.progress())
	}
	if status := <-b.syncNowInBackground(context.Background()); status != http.StatusConflict {
		t.Errorf("syncing while mirroring: status %d", status)
	}
	arrivedForSync, releaseSync := p.anilist.HoldUserLists()
	defer releaseSync()
	releaseMarks()
	<-arrivedForSync
	stopHammering()
	<-hammered
	b.lastMirrorRun().assertCounts(t, 3, 0, 0)
	if p.progress() != 1 {
		t.Error("synced before the mirror was done")
	}
	releaseSync()
	p.await("the sync", func() bool { return p.progress() == 3 })

	select {
	case status := <-started:
		t.Errorf("a plan could start in between: %s", status)
	default:
	}
}

func TestEachOfTheThreeGoesAheadWhenTheOneBeforeFailedOrIsOff(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		prepare func(b *browser, jellyfin *jellyfinservertest.Server)
		marked  int
		failure string
	}{
		"backup failed": {func(_ *browser, jellyfin *jellyfinservertest.Server) {
			jellyfin.AddLibrary("other", "tvshows", "Drama")
			jellyfin.FailLibrary("other")
		}, 3, ""},
		"backup off":    {func(b *browser, _ *jellyfinservertest.Server) { b.setDailyBackups(false) }, 3, ""},
		"mirror failed": {func(_ *browser, jellyfin *jellyfinservertest.Server) { jellyfin.SetDown(true) }, 0, "too_few_reachable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, _, jellyfin := nightlyEverything(t)
			c.prepare(b, jellyfin)

			run := b.nextNight()
			p.await("the sync", func() bool { return p.progress() == 3 })

			if run.Marked != c.marked || run.Failure != c.failure {
				t.Errorf("run %+v, want %d marked and failure %q", run, c.marked, c.failure)
			}
		})
	}
}

func TestWithTheScheduledMirrorOffTheSyncStillRunsAfterTheBackup(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := nightlyEverything(t)
	b.setScheduledMirror(false)

	p.advance(day)
	p.await("the sync", func() bool { return p.progress() == 3 })

	if b.lastMirrorRun() != nil || len(b.backups()) != 3 {
		t.Errorf("last mirror %+v, %d backups", b.lastMirrorRun(), len(b.backups()))
	}
	assertMarks(t, jellyfin, nil)
}

func TestARunThatCouldNotHappenIsRetriedEveryHourWithoutSyncingAgain(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := nightlyEverything(t)
	jellyfin.SetDown(true)
	failed := b.nextNight()
	p.await("the sync", func() bool { return p.progress() == 3 })
	_, synced := b.storedPlan()
	p.advance(time.Hour)
	b.awaitScheduledRunAfter(failed.RanAt.Add(time.Hour))
	jellyfin.SetDown(false)

	p.advance(time.Hour)
	worked := b.awaitScheduledRunAfter(failed.RanAt.Add(2 * time.Hour))
	p.advance(3 * time.Hour)
	b.assertNoRunSince(t, worked)
	_, later := b.storedPlan()

	if failed.Failure != "too_few_reachable" || worked.Marked != 3 || !later.ComputedAt.Equal(synced.ComputedAt) {
		t.Errorf("failed %+v, then %+v, synced at %v and %v", failed, worked, synced.ComputedAt, later.ComputedAt)
	}
}

func TestAScheduledMirrorMissedDuringDowntimeIsMadeUpOnce(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	b.mirrorEveryNight()
	p.stop()
	p.clock.Advance(30 * time.Hour)
	addEpisodes(plex, "Frieren", 1, 4, 4, played(4))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)

	restarted := startApp(t, restartOf(p))
	b = restarted.signedIn("sub-alice", "Alice")
	run := b.awaitScheduledRunAfter(testStart.Add(30 * time.Hour))
	restarted.advance(3 * time.Hour)

	run.assertCounts(t, 4, 0, 0)
	b.assertNoRunSince(t, run)
}

func TestAScheduledMirrorCutShortIsMadeUpWithAFreshRead(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	b.mirrorEveryNight()
	marking, release := jellyfin.HoldResponses(jellyfinItem(0))
	defer release()
	p.advance(day)
	<-marking
	p.stop()
	release()
	jellyfin.StopHolding()
	addEpisodes(plex, "Frieren", 1, 4, 4, played(4))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)
	p.clock.Advance(time.Minute)

	restarted := startApp(t, restartOf(p))
	b = restarted.signedIn("sub-alice", "Alice")
	run := b.awaitScheduledRunAfter(testStart.Add(day + time.Minute))

	if run.Failure != "" || len(jellyfin.Marks()) != 4 {
		t.Errorf("run %+v, marked %q, want all four by now", run, jellyfin.Marks())
	}
}

func TestEverythingDueWaitsForTheNextCheckWhileAnotherRunIsActive(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := nightlyEverything(t)
	arrived, release := jellyfin.HoldResponses("/Items")
	defer release()
	planned := make(chan struct{})
	go func() { defer close(planned); b.makeMirrorPlan() }()
	<-arrived

	p.advance(day)
	settle()
	release()
	jellyfin.StopHolding()
	<-planned
	settle()
	if got := len(b.backups()); got != 0 || b.lastMirrorRun() != nil || p.progress() != 1 {
		t.Errorf("%d backups, last mirror %+v, progress %d, want nothing before the next check", got, b.lastMirrorRun(), p.progress())
	}
	p.advance(time.Hour)
	run := b.awaitScheduledRunAfter(testStart.Add(day + time.Hour))
	p.await("the sync", func() bool { return p.progress() == 3 })

	run.assertCounts(t, 3, 0, 0)
	if got := b.awaitBackups(3); slices.ContainsFunc(got, func(made backup) bool { return made.MadeAt.After(run.RanAt) }) {
		t.Errorf("backed up at %v, mirrored at %v", madeAt(got), run.RanAt)
	}
}

func TestARunThatMissedAServerOrFailedSomeChangesCountsAsDone(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 3, nil)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()
	b.mirrorEveryNight()
	third.SetDown(true)
	jellyfin.RefuseMarks(jellyfinItem(1))

	first := b.nextNight()
	third.SetDown(false)
	jellyfin.RefuseMarks()
	p.advance(2 * time.Hour)
	b.assertNoRunSince(t, first)
	second := b.nextNight()

	first.assertCounts(t, 2, 0, 1)
	if first.Failure != "" || len(first.Unavailable) != 1 {
		t.Errorf("first run %+v, want it done without one server", first)
	}
	second.assertCounts(t, 4, 0, 0)
}

func TestTurningItOffLetsTheRunUnderWayFinishAndStopsLaterOnes(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	b.mirrorEveryNight()
	marking, release := jellyfin.HoldResponses(jellyfinItem(0))
	defer release()
	p.advance(day)
	<-marking
	b.setScheduledMirror(false)
	release()
	run := b.awaitScheduledRunAfter(testStart.Add(day))
	addEpisodes(plex, "Frieren", 1, 4, 4, played(4))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)
	p.advance(2 * day)

	run.assertCounts(t, 3, 0, 0)
	b.assertNoRunSince(t, run)
	if got := b.scheduledMirror(); got.Enabled || got.NextRunAt != "" {
		t.Errorf("setting %+v", got)
	}
}

func TestPlansAndMirrorNowStillWorkWhileItIsOn(t *testing.T) {
	t.Parallel()
	_, b, _, _ := plexToJellyfin(t)
	b.mirrorEveryNight()

	b.mustMakeMirrorPlan()
	b.mustMirror().assertCounts(t, 3, 0, 0)

	if run := b.nextNight(); run.Trigger != "scheduled" || run.Marked != 0 {
		t.Errorf("run %+v, want the night's own with nothing left", run)
	}
}

func TestAScheduledMirrorFollowsDirectionsAndBacksUpBeforeUnwatching(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := mirroredToJellyfin(t)
	b.setMirrorDirection(b.sourceAt(plex.URL).ID, copyFrom)
	b.mirrorEveryNight()
	plex.Unwatch(plexItem(1))
	jellyfin.Unwatch(jellyfinItem(2), "alice")
	jellyfin.OnMark(func() {
		if len(b.madeBeforeAMirror()) != 1 {
			t.Error("unwatched before the server was backed up")
		}
	})

	run := b.nextNight()

	run.assertUnwatched(t, 1, 0, 0)
	assertUnmarks(t, jellyfin, jellyfinItem(1))
	if got := append(plex.Marks(), plex.Unmarks()...); len(got) != 0 {
		t.Errorf("changed %q on a server only copied from", got)
	}
}

func TestTheScheduledMirrorIsLoggedWithoutAddresses(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	_, b, plex, jellyfin := plexToJellyfin(t, captured)
	b.mirrorEveryNight()
	b.nextNight()

	got := logs.String()
	for _, want := range []string{"scheduled mirror switched", "starting_point", "remembered", "scheduled"} {
		if !strings.Contains(got, want) {
			t.Errorf("logs lack %q", want)
		}
	}
	for _, secret := range []string{plex.URL, jellyfin.URL} {
		for line := range strings.Lines(got) {
			if strings.Contains(line, "mirror") && strings.Contains(line, secret) {
				t.Errorf("logged an address: %s", line)
			}
		}
	}
}

func TestTheLastRunShowsWhatAScheduledMirrorDidAndLeft(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	third := newJellyfinWithAnime(t)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()
	b.mirrorEveryNight()
	third.SetDown(true)
	addEpisodes(plex, "Frieren", 0, 1, 1, played(1))
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "x"})
	addEpisodes(plex, "Frieren", 1, 4, 5, played(4))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 5, nil)
	plex.Unwatch(plexItem(1))
	jellyfin.RefuseMarks(jellyfinItem(5))

	run := b.nextNight()

	run.assertCounts(t, 1, 0, 1)
	run.assertUnwatched(t, 1, 0, 0)
	run.assertFailed(t, "Frieren 1x5 on "+jellyfin.URL+": The server refused to mark it")
	if len(run.Skipped.lines()) != 1 || len(run.Unavailable) != 1 || run.Unavailable[0].URL != third.URL || run.Failure != "" {
		t.Errorf("run %+v, want the special skipped and one server unavailable", run)
	}
	if p.clock.Now().Sub(run.RanAt) > time.Minute || b.scheduledMirror().WillRetry {
		t.Errorf("ran at %v, setting %+v, want it done tonight", run.RanAt, b.scheduledMirror())
	}
}

func TestARunThatCouldNotHappenIsShownAsToBeRetriedUntilOneSucceedsOrItIsTurnedOff(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	b.mirrorEveryNight()
	before := b.scheduledMirror().WillRetry
	jellyfin.SetDown(true)

	failed := b.nextNight()
	_, byHand := b.mirrorNow()
	replaced := b.lastMirrorRun()
	p.advance(time.Hour)
	b.awaitScheduledRunAfter(failed.RanAt.Add(time.Hour))
	retrying := b.scheduledMirror().WillRetry
	jellyfin.SetDown(false)
	p.advance(time.Hour)
	worked := b.awaitScheduledRunAfter(failed.RanAt.Add(2 * time.Hour))

	if failed.Failure != "too_few_reachable" || byHand.Error != failed.Failure || len(failed.Unavailable) != 1 || replaced.Trigger != "manual" {
		t.Errorf("failed %+v, by hand %+v, then kept %+v", failed, byHand, replaced)
	}
	if before || !retrying || worked.Failure != "" || b.scheduledMirror().WillRetry {
		t.Errorf("to be retried before %t, after it failed %t, after %+v %t", before, retrying, worked, b.scheduledMirror().WillRetry)
	}
}

func TestTheLastRunIsStillShownOnceItIsTurnedOffButNotAsToBeRetried(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	b.mirrorEveryNight()
	jellyfin.SetDown(true)
	failed := b.nextNight()
	jellyfin.SetDown(false)

	b.setScheduledMirror(false)
	p.advance(2 * time.Hour)
	b.assertNoRunSince(t, failed)
	off := b.scheduledMirror()
	b.mustMakeMirrorPlan()

	if last := b.lastMirrorRun(); off.WillRetry || !reflect.DeepEqual(*last, failed) {
		t.Errorf("setting %+v, last run %+v, want still %+v after a dry run", off, last, failed)
	}
	if last := p.signedIn("sub-bob", "Bob").lastMirrorRun(); last != nil {
		t.Errorf("bob sees %+v", last)
	}
}
