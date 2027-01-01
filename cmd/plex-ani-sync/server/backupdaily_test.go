package server_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const day = 24 * time.Hour

// await passes the time AniList requests are spaced by until done reports true.
func (p *app) await(what string, done func() bool) {
	p.t.Helper()
	stop, stepped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stepped)
		p.clock.RunUntil(stop)
	}()
	defer func() {
		close(stop)
		<-stepped
	}()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			p.t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (b *browser) awaitBackups(n int) []backup {
	b.t.Helper()
	var got []backup
	b.app.await(fmt.Sprintf("%d backups", n), func() bool {
		got = b.backups()
		return len(got) == n && b.backupStatus().Run == nil
	})
	return got
}

type datedFailure struct {
	URL, Username, Reason string
	FailedAt              time.Time
}

func (b *browser) failures() (sources, trackers []datedFailure) {
	b.t.Helper()
	status := readJSON[struct {
		Unavailable    []datedFailure `json:"unavailableMediaSources"`
		FailedTrackers []datedFailure
	}](b, "/api/backups/status")
	return status.Unavailable, status.FailedTrackers
}

// settle gives background work that shouldn't happen the time to.
func settle() { time.Sleep(100 * time.Millisecond) }

func plexToBackUp(t *testing.T, opts ...appOption) (*app, *browser, *plexservertest.Server) {
	t.Helper()
	p := startApp(t, append([]appOption{withDailyBackups}, opts...)...)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 2, played(1))
	b.mustAdd(srv.URL)
	return p, b, srv
}

func madeAt(backups []backup) []time.Time {
	out := make([]time.Time, len(backups))
	for i, b := range backups {
		out[i] = b.MadeAt
	}
	return out
}

func TestEverythingIsBackedUpOnceADayWithoutSettingAnythingUp(t *testing.T) {
	t.Parallel()
	p, b, srv := plexToBackUp(t)
	linkedToList(p, b, privateAndPublic()...)
	p.advance(day)
	first := b.awaitBackups(2)
	p.advance(3 * time.Hour)
	settle()

	if got := b.backups(); len(got) != 2 {
		t.Errorf("listed %+v later that day, want no more", got)
	}
	var addresses []string
	for _, made := range first {
		addresses = append(addresses, made.Origin.Address)
		if made.Trigger != "daily" || made.MadeAt.Before(testStart.Add(day)) {
			t.Errorf("made %+v, want a daily one after midnight", made)
		}
	}
	slices.Sort(addresses)
	if want := []string{"alice_anime", srv.URL}; !slices.Equal(addresses, want) {
		t.Errorf("backed up %v, want %v", addresses, want)
	}
	p.advance(21 * time.Hour)
	b.awaitBackups(4)
}

func (b *browser) dailyBackups() (out struct {
	Enabled  bool
	Timezone string
}) {
	b.t.Helper()
	return readJSON[struct {
		Enabled  bool
		Timezone string
	}](b, "/api/backups/daily")
}

func (b *browser) putDailyBackups(body string) int {
	b.t.Helper()
	resp, err := http.DefaultClient.Do(b.request(http.MethodPut, "/api/backups/daily", []byte(body)))
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (b *browser) setDailyBackups(enabled bool) {
	b.t.Helper()
	if status := b.putDailyBackups(fmt.Sprintf(`{"enabled": %t}`, enabled)); status != http.StatusNoContent {
		b.t.Fatalf("switching daily backups: status %d", status)
	}
}

func TestDailyBackupsAreOnUntilTheirUserSwitchesThemOff(t *testing.T) {
	t.Parallel()
	p, alice, _ := plexToBackUp(t)
	bob := p.signedIn("sub-bob", "Bob")
	atFirst := alice.dailyBackups()

	alice.setDailyBackups(false)
	p.advance(2 * day)
	settle()

	if off, bobs := alice.dailyBackups(), bob.dailyBackups(); !atFirst.Enabled || atFirst.Timezone != "UTC" || off.Enabled || !bobs.Enabled {
		t.Errorf("at first %+v, then %+v, bob's %+v", atFirst, off, bobs)
	}
	if got := alice.backups(); len(got) != 0 {
		t.Errorf("made %+v while off", got)
	}
	alice.setDailyBackups(true)
	p.advance(time.Hour)
	alice.awaitBackups(1)
}

func TestSwitchingDailyBackupsNeedsASessionAndAValue(t *testing.T) {
	t.Parallel()
	p := startApp(t, withDailyBackups)
	b := p.signedIn("sub-alice", "Alice")

	invalid, missing, stranger := b.putDailyBackups(`{"enabled": "no"}`), b.putDailyBackups(`{}`), p.browser().putDailyBackups(`{"enabled": false}`)

	if invalid != http.StatusBadRequest || missing != http.StatusBadRequest || stranger != http.StatusUnauthorized || !b.dailyBackups().Enabled {
		t.Errorf("invalid: status %d, missing: %d, without a session: %d", invalid, missing, stranger)
	}
}

func TestDailyBackupsFollowTheMidnightOfTheConfiguredTimezone(t *testing.T) {
	t.Parallel()
	p, b, _ := plexToBackUp(t, withConfigEdit(func(c *server.Config) { c.Env.ScheduleTimezone = "Pacific/Auckland" }))
	b.mustBackUpAll()

	p.advance(10 * time.Hour)
	settle()
	early := len(b.backups())
	p.advance(time.Hour)
	b.awaitBackups(2)

	if early != 1 || b.dailyBackups().Timezone != "Pacific/Auckland" {
		t.Errorf("%d backups before midnight in Auckland, want only the one by hand", early)
	}
}

func applyingEveryNight(t *testing.T, opts ...appOption) (*app, *browser, *plexservertest.Server) {
	t.Helper()
	p := startApp(t, append([]appOption{withDailyBackups, withAniListCredentials(), withFribb(frierenSeasonOne)}, opts...)...)
	b, srv := animeSetup(t, p)
	watch(srv, "Frieren", 1, true, true)
	selectFrierenOn(b, srv)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	b.setSchedule(true, "apply")
	return p, b, srv
}

func (b *browser) backupOf(kind string) backup {
	b.t.Helper()
	i := slices.IndexFunc(b.backups(), func(made backup) bool { return made.Origin.Kind == kind })
	if i < 0 {
		b.t.Fatalf("no backup of %s in %+v", kind, b.backups())
	}
	return b.backups()[i]
}

func TestTheDailyBackupHoldsTheListAsItWasBeforeThatDaysSync(t *testing.T) {
	t.Parallel()
	p, b, _ := applyingEveryNight(t)

	p.advance(day)
	stored := b.awaitApplied()

	document := unpacked(t, b.mustDownloadBackup(b.backupOf("anilist").ID))
	if stored.Written != 1 || p.anilist.List("alice_anime")[0].Progress != 2 || !strings.Contains(document, `"progress":1`) {
		t.Errorf("stored %+v, backed up %s, want the progress before the sync", stored, document)
	}
}

func TestAFailedDailyBackupDoesNotStopTheSync(t *testing.T) {
	t.Parallel()
	p, b, srv := applyingEveryNight(t)
	srv.AddLibrary("9", "show", "Drama")
	srv.FailLibrary("9")

	p.advance(day)
	stored := b.awaitApplied()

	if failed := b.backupStatus().Unavailable; stored.Written != 1 || len(failed) != 1 || failed[0].Reason != "Its answer could not be read" {
		t.Errorf("stored %+v, failed %+v", stored, failed)
	}
}

func TestOnlyWhatFailedIsRetriedEveryHourAndItsFailureSurvivesARestart(t *testing.T) {
	t.Parallel()
	p, b, srv := plexToBackUp(t)
	linkedToList(p, b, privateAndPublic()...)
	p.advance(time.Hour)
	b.awaitBackups(2)
	srv.SetDown(true)
	p.advance(day)
	b.awaitBackups(3)
	failedAt := p.clock.Now()
	p.stop()

	restarted := startApp(t, restartOf(p))
	b = restarted.signedIn("sub-alice", "Alice")
	settle()
	failed, _ := b.failures()
	srv.SetDown(false)
	restarted.advance(time.Hour)
	b.awaitBackups(4)

	if len(failed) != 1 || failed[0].URL != srv.URL || failed[0].Reason != "It could not be reached" || failed[0].FailedAt.After(failedAt) || failedAt.Sub(failed[0].FailedAt) > time.Hour {
		t.Errorf("failed %+v after a restart, want the server at about %v", failed, failedAt)
	}
	if left := b.backupStatus().Unavailable; len(left) != 0 || b.backups()[0].Origin.Kind != "plex" {
		t.Errorf("failed %+v, newest %+v, want the server backed up", left, b.backups()[0])
	}
}

func TestADownSourceIsRetriedWithoutRepeatingTheWarning(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	p, b, srv := plexToBackUp(t, captured)
	srv.SetDown(true)
	for range 3 {
		before := p.clock.Now()
		p.advance(time.Hour)
		p.await("another attempt", func() bool {
			failed, _ := b.failures()
			return len(failed) == 1 && failed[0].FailedAt.After(before)
		})
	}

	if got := strings.Count(logs.String(), "could not be backed up"); got != 1 {
		t.Errorf("warned %d times, want once:\n%s", got, logs.String())
	}
}

func TestADailyBackupMissedDuringDowntimeIsMadeOnStartupWhateverTheTime(t *testing.T) {
	t.Parallel()
	p, _, _ := plexToBackUp(t)
	p.stop()
	p.clock.Advance(38 * time.Hour)

	restarted := startApp(t, restartOf(p))
	b := restarted.signedIn("sub-alice", "Alice")
	made := b.awaitBackups(1)
	restarted.advance(3 * time.Hour)
	settle()

	if !made[0].MadeAt.Equal(testStart.Add(38*time.Hour)) || len(b.backups()) != 1 {
		t.Errorf("made %v, want one at startup", madeAt(b.backups()))
	}
}

func TestABackupMadeByHandCountsForThatDay(t *testing.T) {
	t.Parallel()
	p, b, _ := plexToBackUp(t)
	b.mustBackUpAll()

	p.advance(5 * time.Hour)
	settle()
	sameDay := len(b.backups())
	p.advance(20 * time.Hour)
	b.awaitBackups(2)

	if sameDay != 1 {
		t.Errorf("%d backups that day, want the one by hand", sameDay)
	}
}

func TestADailyBackupDeletedByItsUserIsNotMadeAgainThatDay(t *testing.T) {
	t.Parallel()
	p, b, _ := plexToBackUp(t)
	p.advance(time.Hour)
	b.deleteBackup(b.awaitBackups(1)[0].ID)

	p.advance(2 * time.Hour)
	settle()

	if got := b.backups(); len(got) != 0 {
		t.Errorf("listed %+v, want the deletion to last", got)
	}
}

func TestASlowServerHoldsUpItsOwnUsersSyncOnlyForSoLongAndNoOneElses(t *testing.T) {
	t.Parallel()
	p, alice, srv := applyingEveryNight(t, withConfigEdit(func(c *server.Config) { c.DailyBackupLimit = 2 * time.Second }))
	p.anilist.SetUserList("bob_anime", anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	bob := p.signedIn("sub-bob", "Bob")
	bob.linkAniList("bob_anime")
	arrived, release := srv.HoldRequests()
	defer release()
	p.advance(day)
	<-arrived

	bob.awaitBackups(1)
	alicesDuringBobs := alice.backupStatus().Run
	p.await("the failure", func() bool { return len(alice.backupStatus().Unavailable) == 1 })
	release()
	stored := alice.awaitApplied()

	if got := alice.backupStatus().Unavailable[0].Reason; alicesDuringBobs == nil || got != "It took too long to read" || stored.Written != 1 {
		t.Errorf("run when bob was done %+v, reason %q, stored %+v", alicesDuringBobs, got, stored)
	}
}

func TestADailyBackupWaitsForAnotherRunOfTheSameUserAndStillComesBeforeTheSync(t *testing.T) {
	t.Parallel()
	p, b, srv := applyingEveryNight(t)
	_, made := b.backUp(map[string]any{"mediaSourceId": b.mediaSources()[0].ID})
	restored := made.Backups[0]
	arrived, release := srv.HoldRequests()
	defer release()
	planned := make(chan struct{})
	go func() { defer close(planned); b.makeRestorePlan(restored.ID) }()
	<-arrived

	p.advance(day)
	settle()
	during := len(b.backups())
	release()
	<-planned
	stored := b.awaitApplied()

	document := unpacked(t, b.mustDownloadBackup(b.backupOf("anilist").ID))
	if during != 1 || stored.Written != 1 || !strings.Contains(document, `"progress":1`) {
		t.Errorf("%d listed during the other run, want only the earlier one, stored %+v, backed up %s", during, stored, document)
	}
}

func TestManyUsersAreNotAllBackedUpAtOnceAndTheAppStaysUsable(t *testing.T) {
	t.Parallel()
	p := startApp(t, withDailyBackups)
	var users []*browser
	for i := range 6 {
		b := p.signedIn(fmt.Sprintf("sub-%d", i), "User")
		token := fmt.Sprintf("tok-%d", i)
		b.link(p, token, "user")
		p.plexServer.Allow(token)
		users = append(users, b)
	}
	p.plexServer.AddLibrary("2", "show", "Anime")
	addEpisodes(p.plexServer, "Frieren", 1, 1, 1, nil)
	for _, b := range users {
		b.mustAdd(p.plexServer.URL)
	}
	p.stop()
	arrived, release := p.plexServer.HoldRequests()

	restarted := startApp(t, restartOf(p))
	restarted.await("3 users being backed up", func() bool { return len(arrived) >= 3 })
	settle()
	if got := len(arrived); got != 3 {
		t.Errorf("%d users are being backed up at once, want 3", got)
	}
	if got := restarted.signedIn("sub-0", "User").backups(); len(got) != 0 {
		t.Errorf("listed %+v before any was made", got)
	}
	release()
	go func() {
		for {
			select {
			case <-arrived:
			case <-t.Context().Done():
				return
			}
		}
	}()
	for i := range users {
		restarted.signedIn(fmt.Sprintf("sub-%d", i), "User").awaitBackups(1)
	}
}

func TestAClockSetBackNeitherStopsDailyBackupsNorDeletesAny(t *testing.T) {
	t.Parallel()
	p, _, _ := plexToBackUp(t)
	p.stop()
	p.clock.Advance(100 * day)
	wrong := startApp(t, restartOf(p))
	wrong.signedIn("sub-alice", "Alice").awaitBackups(1)
	wrong.stop()
	wrong.clock.Advance(-98 * day)

	right := startApp(t, restartOf(wrong))
	b := right.signedIn("sub-alice", "Alice")
	b.awaitBackups(2)
	right.advance(40 * day)
	b = right.signedIn("sub-alice", "Alice")
	b.awaitBackups(3)
	right.advance(time.Hour)
	settle()

	// The one 40 days old has a newer one. The one dated in the future stays until then.
	if got := madeAt(b.backups()); len(got) != 2 || !got[0].Equal(testStart.Add(100*day)) || got[1].Before(testStart.Add(42*day)) {
		t.Errorf("left %v, want the one dated in the future and the newest", got)
	}
}

func TestChangingTheTimezoneDeletesNothingEarlyAndKeepsDailyBackupsGoing(t *testing.T) {
	t.Parallel()
	p, b, _ := plexToBackUp(t)
	p.advance(day)
	b.awaitBackups(1)
	p.advance(29 * day)
	b = p.signedIn("sub-alice", "Alice")
	b.awaitBackups(2)
	p.stop()

	moved := startApp(t, restartOf(p), withConfigEdit(func(c *server.Config) { c.Env.ScheduleTimezone = "Pacific/Auckland" }))
	b = moved.signedIn("sub-alice", "Alice")
	settle()
	atFirst := len(b.backups())
	moved.advance(11 * time.Hour)
	b.awaitBackups(3)

	if atFirst != 2 {
		t.Errorf("%d backups after the change, want both kept and no other", atFirst)
	}
}

func TestDailyBackupsAreDeletedAfter30DaysButNeverTheNewestNorThoseMadeByHandOrUploaded(t *testing.T) {
	t.Parallel()
	p, b, srv := plexToBackUp(t)
	removed := plexservertest.New(t)
	removed.Allow("tok-a")
	removed.AddLibrary("2", "show", "Anime")
	addEpisodes(removed, "Bleach", 1, 1, 1, nil)
	removedSource := b.mustAdd(removed.URL)
	linkedToList(p, b, privateAndPublic()...)
	p.advance(time.Hour)
	b.awaitBackups(3)
	byHand := b.mustBackUpAll().Backups
	_, uploaded, _ := b.uploadBackup(b.mustDownloadBackup(byHand[0].ID))
	p.advance(day)
	lastOfRemoved := b.awaitBackups(10)
	b.removeMediaSource(removedSource.ID)
	b.trackerRequest(http.MethodDelete, "")
	b.setDailyBackups(false)
	p.advance(60 * day)
	b = p.signedIn("sub-alice", "Alice")

	left := b.backups()
	kept := map[int64]bool{uploaded.ID: true}
	for _, made := range byHand {
		kept[made.ID] = true
	}
	for _, made := range lastOfRemoved[:3] {
		kept[made.ID] = true
	}
	if len(left) != len(kept) {
		t.Errorf("left %+v, want %v", left, kept)
	}
	for _, made := range left {
		if !kept[made.ID] {
			t.Errorf("%+v is left of %s", made, srv.URL)
		}
	}
}

func TestIncompleteDailyBackupsNeverPushOutTheLastWholeOne(t *testing.T) {
	t.Parallel()
	p := startApp(t, withDailyBackups, withAniListCredentials())
	b := p.signedIn("sub-alice", "Alice")
	authorisedOnList(p, b, privateAndPublic()...)
	p.advance(time.Hour)
	whole := b.awaitBackups(1)[0]
	p.anilist.RejectTokens()
	p.advance(40 * day)
	b = p.signedIn("sub-alice", "Alice")
	b.awaitBackups(2)
	p.advance(40 * day)
	b = p.signedIn("sub-alice", "Alice")
	b.awaitBackups(3)
	p.advance(time.Hour)

	left := b.awaitBackups(2)

	if left[0].IncompleteReason == "" || !left[0].MadeAt.After(whole.MadeAt.Add(79*day)) || left[1].ID != whole.ID || whole.IncompleteReason != "" {
		t.Errorf("left %+v, want the newest and the whole one %+v", left, whole)
	}
}

func TestABackupMadeBeforeARestoreCountsForThatDayAndIsDeletedLikeADailyOne(t *testing.T) {
	t.Parallel()
	p, b, srv := plexToBackUp(t)
	byHand := b.mustBackUpAll().Backups[0]
	srv.Unwatch(plexItem(0))
	p.clock.Advance(23*time.Hour + 30*time.Minute)
	p.stop()
	p.clock.Advance(time.Hour)
	srv.SetDown(true)
	p = startApp(t, restartOf(p))
	b = p.signedIn("sub-alice", "Alice")
	p.await("the failed daily backup", func() bool { return len(b.backupStatus().Unavailable) == 1 && b.backupStatus().Run == nil })
	srv.SetDown(false)
	before := b.mustRestore(b.mustMakeRestorePlan(byHand.ID)).Backup

	p.advance(2 * time.Hour)
	settle()
	sameDay, failed := len(b.backups()), b.backupStatus().Unavailable
	p.advance(31 * day)
	b = p.signedIn("sub-alice", "Alice")
	p.await("the one before the restore to be deleted", func() bool {
		p.clock.Advance(time.Hour)
		return !slices.ContainsFunc(b.backups(), func(made backup) bool { return made.ID == before.ID })
	})

	if before.Trigger != "before_restore" || sameDay != 2 || len(failed) != 0 {
		t.Errorf("made %+v, %d that day, failed %+v; want no daily one and no failure left", before, sameDay, failed)
	}
	if left := b.backups(); left[0].Trigger != "daily" || left[len(left)-1].ID != byHand.ID {
		t.Errorf("left %+v, want the newest and the one by hand", left)
	}
}
