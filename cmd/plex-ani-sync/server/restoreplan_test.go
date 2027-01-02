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

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type restoreShow struct {
	Title    string `json:"title"`
	Library  string `json:"library"`
	Reason   string `json:"reason"`
	Episodes []struct {
		mirrorEpisode
		ItemID       string     `json:"itemId"`
		LastPlayedAt *time.Time `json:"lastPlayedAt"`
		Watched      bool       `json:"watched"`
		Failure      string     `json:"failure"`
	} `json:"episodes"`
}

type restorePlan struct {
	MadeAt time.Time `json:"madeAt"`
	Backup struct {
		ID     int64     `json:"id"`
		MadeAt time.Time `json:"madeAt"`
		Origin struct {
			Kind    string `json:"kind"`
			Address string `json:"address"`
		} `json:"origin"`
	} `json:"backup"`
	MediaSource *struct {
		Target     mediaSource   `json:"target"`
		Account    string        `json:"account"`
		SameServer bool          `json:"sameServer"`
		Additions  []restoreShow `json:"additions"`
		Removals   []restoreShow `json:"removals"`
		Skipped    []restoreShow `json:"skipped"`
	} `json:"mediaSource"`
	Error       string         `json:"error"`
	Unavailable []failedBackup `json:"unavailableMediaSources"`
}

func (b *browser) makeRestorePlan(backupID int64) (int, restorePlan) {
	b.t.Helper()
	status, raw := b.postJSON("/api/restore/plan", map[string]any{"backupId": backupID})
	var out restorePlan
	_ = json.Unmarshal(raw, &out)
	return status, out
}

func (b *browser) mustMakeRestorePlan(backupID int64) restorePlan {
	b.t.Helper()
	status, plan := b.makeRestorePlan(backupID)
	if status != http.StatusOK || plan.MediaSource == nil || plan.MediaSource.Additions == nil || plan.MediaSource.Removals == nil || plan.MediaSource.Skipped == nil {
		b.t.Fatalf("making a restore plan: status %d %+v", status, plan)
	}
	return plan
}

func (b *browser) storedRestorePlan() (int, restorePlan) {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/restore/plan")
	defer resp.Body.Close()
	var out restorePlan
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (b *browser) restoreRunKind() string {
	b.t.Helper()
	run := readJSON[*struct{ Kind string }](b, "/api/restore/run")
	if run == nil {
		return ""
	}
	return run.Kind
}

func listed(shows []restoreShow) []string {
	var out []string
	for _, s := range shows {
		for _, e := range s.Episodes {
			line := s.Title + " " + e.String()
			if s.Reason != "" {
				line += ": " + s.Reason
			}
			out = append(out, line)
		}
	}
	return out
}

func (p restorePlan) assert(t *testing.T, additions, removals, skipped []string) {
	t.Helper()
	for _, c := range []struct {
		name string
		got  []restoreShow
		want []string
	}{{"additions", p.MediaSource.Additions, additions}, {"removals", p.MediaSource.Removals, removals}, {"skipped", p.MediaSource.Skipped, skipped}} {
		if got := listed(c.got); !slices.Equal(got, c.want) {
			t.Errorf("%s %q, want %q", c.name, got, c.want)
		}
	}
}

// watchedThenBackedUp has Episodes 1 and 2 of 3 played when the Backup is made, where item 0 is Episode 1.
func watchedThenBackedUp(t *testing.T, opts ...appOption) (p *app, b *browser, srv *plexservertest.Server, made backup) {
	t.Helper()
	p = startApp(t, opts...)
	b, srv = animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 2, played(5))
	addEpisodes(srv, "Frieren", 1, 3, 3, nil)
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	b.mustAdd(srv.URL)
	return p, b, srv, b.mustBackUpAll().Backups[0]
}

func TestARestorePlanSplitsWhatHasChangedOnTheServerSinceTheBackup(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	b.anime()
	p.clock.Advance(time.Hour)
	srv.Unwatch(plexItem(0))
	srv.PlayAt(plexItem(1), p.clock.Now())
	srv.PlayAt(plexItem(2), p.clock.Now())
	addEpisodes(srv, "Frieren", 1, 4, 4, played(0))

	plan := b.mustMakeRestorePlan(made.ID)

	plan.assert(t, []string{"Frieren 1x1"}, []string{"Frieren 1x3"}, nil)
	target := plan.MediaSource.Target
	if target.URL != srv.URL || target.Kind != "plex" || target.ID != b.mediaSources()[0].ID || plan.MediaSource.Account != "same" {
		t.Errorf("planned for %+v, account %q", target, plan.MediaSource.Account)
	}
	if plan.Backup.ID != made.ID || !plan.Backup.MadeAt.Equal(made.MadeAt) || plan.Backup.Origin != made.Origin || !plan.MadeAt.Equal(testStart.Add(time.Hour)) {
		t.Errorf("plan %+v, want one of %+v made now", plan, made)
	}
	added, removed := plan.MediaSource.Additions[0].Episodes[0], plan.MediaSource.Removals[0].Episodes[0]
	if added.ItemID != plexItem(0) || !added.LastPlayedAt.Equal(playedDaysAgo(5)) || removed.ItemID != plexItem(2) || !removed.LastPlayedAt.Equal(p.clock.Now()) {
		t.Errorf("added %+v, removed %+v", added, removed)
	}
	if len(srv.Marks()) != 0 {
		t.Errorf("marked %v, want nothing written", srv.Marks())
	}
}

func TestARestorePlanOfJellyfinCoversItemsHoldingSeveralEpisodes(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 1, NumberEnd: 2, Title: "x"})
	addJellyfinEpisodes(srv, "Frieren", "77", 3, 3, playedByAlice(1))
	b.mustAddJellyfin(srv)
	made := b.mustBackUpAll().Backups[0]
	srv.PlayAt(jellyfinItem(0), "alice", testStart)

	plan := b.mustMakeRestorePlan(made.ID)

	plan.assert(t, nil, []string{"Frieren 1x1-2"}, nil)
	if plan.MediaSource.Account != "same" {
		t.Errorf("account %q, want the same, as Jellyfin's identity has the user", plan.MediaSource.Account)
	}
}

func TestARestorePlanHasNoChangesWhenNothingDiffers(t *testing.T) {
	t.Parallel()
	_, b, _, made := watchedThenBackedUp(t)
	b.mustMakeRestorePlan(made.ID).assert(t, nil, nil, nil)
}

func TestAnItemThatHasGoneOrIsAnotherEpisodeIsListedWithAReason(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, playedWithGUIDs("tvdb://1"))
	srv.AddLibrary("9", "show", "Drama")
	srv.AddEpisode("9", plexservertest.Episode{Show: "Lost", Season: 1, Number: 1, ViewCount: 1})
	b.mustAdd(srv.URL)
	made := b.mustBackUpAll().Backups[0]
	srv.RemoveLibrary("9")
	srv.Unwatch(plexItem(0))
	srv.Reidentify(plexItem(0), "tvdb://2")

	b.mustMakeRestorePlan(made.ID).assert(t, nil, nil, []string{
		"Frieren 1x1: Its ID on the server now belongs to a different episode", "Lost 1x1: The server no longer has it",
	})
}

func TestTheLatestRestorePlanIsKeptUntilANewOneReplacesItEvenWhenOneFails(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	if status, none := b.storedRestorePlan(); status != http.StatusNotFound || none.Error != "no_plan" {
		t.Errorf("before any was made: status %d %+v", status, none)
	}
	srv.Unwatch(plexItem(0))
	first := b.mustMakeRestorePlan(made.ID)
	p.clock.Advance(time.Hour)
	srv.SetDown(true)

	failed, reported := b.makeRestorePlan(made.ID)

	source := b.mediaSources()[0]
	if failed != http.StatusBadGateway || reported.Error != "restore_target_unavailable" || !reflect.DeepEqual(reported.Unavailable, []failedBackup{{source, "It could not be reached"}}) {
		t.Errorf("while down: status %d %+v", failed, reported)
	}
	b.deleteBackup(made.ID)
	if status, kept := b.storedRestorePlan(); status != http.StatusOK || !reflect.DeepEqual(kept, first) {
		t.Errorf("kept status %d\n%+v, want\n%+v", status, kept, first)
	}
	srv.SetDown(false)
	latest := b.mustMakeRestorePlan(b.mustBackUpAll().Backups[0].ID)
	latest.assert(t, nil, nil, nil)
	if _, kept := b.storedRestorePlan(); !reflect.DeepEqual(kept, latest) {
		t.Errorf("kept %+v, want the new one", kept)
	}
}

func TestAServerWithoutEpisodesIsNotTakenAsHavingLostEverything(t *testing.T) {
	t.Parallel()
	_, b, srv, made := watchedThenBackedUp(t)
	srv.RemoveLibrary("2")

	status, plan := b.makeRestorePlan(made.ID)

	if status != http.StatusBadGateway || len(plan.Unavailable) != 1 || plan.Unavailable[0].Reason != "It has no episodes, so its libraries may be missing" {
		t.Errorf("status %d %+v", status, plan)
	}
}

func TestARestorePlanFindsTheServerByItsOwnIDAtAnyAddress(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 1, played(1))
	addEpisodes(second, "Frieren", 1, 1, 1, nil)
	first.SetMachineIdentifier(func(string) string { return "machine-1" })
	source := b.mustAdd(first.URL)
	made := b.mustBackUpAll().Backups[0]
	b.removeMediaSource(source.ID)

	missing, refused := b.makeRestorePlan(made.ID)
	b.mustAdd(second.URL)
	other, alsoRefused := b.makeRestorePlan(made.ID)
	if missing != http.StatusConflict || refused.Error != "restore_target_missing" || other != http.StatusConflict || alsoRefused.Error != "restore_target_missing" {
		t.Errorf("without the server: status %d %+v, then %d %+v", missing, refused, other, alsoRefused)
	}

	second.SetMachineIdentifier(func(string) string { return "machine-1" })
	plan := b.mustMakeRestorePlan(made.ID)
	plan.assert(t, []string{"Frieren 1x1"}, nil, nil)
	if plan.MediaSource.Target.URL != second.URL || plan.Backup.Origin.Address != first.URL {
		t.Errorf("plan from %q to %q, want the new address", plan.Backup.Origin.Address, plan.MediaSource.Target.URL)
	}
}

func TestARestorePlanIsNotMadeForAnotherJellyfinUser(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddUser("bea", jellyfinPassword)
	addJellyfinEpisodes(srv, "Frieren", "77", 1, 1, playedByAlice(1))
	source := b.mustAddJellyfin(srv)
	made := b.mustBackUpAll().Backups[0]
	b.removeMediaSource(source.ID)
	if status, _, e := b.addJellyfin(srv.URL, "bea", jellyfinPassword); status != http.StatusCreated {
		t.Fatalf("adding as another user: status %d %+v", status, e)
	}

	if status, plan := b.makeRestorePlan(made.ID); status != http.StatusConflict || plan.Error != "restore_target_missing" {
		t.Errorf("status %d %+v", status, plan)
	}
}

func TestARestorePlanSaysWhetherTheBackupIsOfTheLinkedPlexAccount(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		beforeBackup, afterBackup func(*app, *browser)
		want                      string
	}{
		"signed in again": {afterBackup: func(p *app, b *browser) { b.link(p, "tok-b", "alice_plex") }, want: "same"},
		"renamed":         {afterBackup: func(p *app, _ *browser) { p.tv.SetUsername("tok-a", "alice_again") }, want: "same"},
		"another account": {afterBackup: func(p *app, b *browser) { b.link(p, "tok-b", "bea_plex") }, want: "different"},
		"not known when backing up": {
			beforeBackup: func(p *app, _ *browser) { p.tv.SetDown(true) },
			afterBackup:  func(p *app, _ *browser) { p.tv.SetDown(false) }, want: "unknown",
		},
		"not known now": {afterBackup: func(p *app, _ *browser) { p.tv.SetDown(true) }, want: "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startApp(t)
			b, srv := animeSetup(t, p)
			addEpisodes(srv, "Frieren", 1, 1, 1, played(1))
			srv.Allow("tok-b")
			b.mustAdd(srv.URL)
			if c.beforeBackup != nil {
				c.beforeBackup(p, b)
			}
			made := b.mustBackUpAll().Backups[0]
			c.afterBackup(p, b)
			srv.Unwatch(plexItem(0))

			plan := b.mustMakeRestorePlan(made.ID)

			plan.assert(t, []string{"Frieren 1x1"}, nil, nil)
			if got := plan.MediaSource.Account; got != c.want {
				t.Errorf("account %q, want %q", got, c.want)
			}
		})
	}
}

func TestARestorePlanIsPrivateAndEncryptedAtRest(t *testing.T) {
	t.Parallel()
	const private = "An Episode Nobody Should See"
	p := startApp(t)
	alice, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, titled(private))
	alice.mustAdd(srv.URL)
	made := alice.mustBackUpAll().Backups[0]
	srv.PlayAt(plexItem(0), testStart)
	alice.mustMakeRestorePlan(made.ID)
	bob := p.signedIn("sub-bob", "Bob")

	seen, _ := bob.storedRestorePlan()
	planned, _ := bob.makeRestorePlan(made.ID)
	invalid, _ := alice.postJSON("/api/restore/plan", map[string]any{"backupId": "first"})

	if seen != http.StatusNotFound || planned != http.StatusNotFound || invalid != http.StatusBadRequest {
		t.Errorf("bob seeing: status %d, making: %d, an invalid Backup: %d", seen, planned, invalid)
	}
	assertNotStored(t, p.dbURL, []byte(private))
	signedOut := p.browser()
	seen, _ = signedOut.storedRestorePlan()
	planned, _ = signedOut.makeRestorePlan(made.ID)
	if run := signedOut.do(http.MethodGet, p.URL+"/api/restore/run"); seen != http.StatusUnauthorized || planned != http.StatusUnauthorized || run.StatusCode != http.StatusUnauthorized {
		t.Errorf("signed out: status %d, %d and %d, want 401", seen, planned, run.StatusCode)
	}
}

func TestABackupThatCannotBeDecryptedIsNotPlanned(t *testing.T) {
	t.Parallel()
	p, _, _, made := watchedThenBackedUp(t)
	p.stop()
	rotated := startApp(t, restartOf(p), withEncryptionKey([]byte("another-key-another-key-another!")))
	b := rotated.signedIn("sub-alice", "Alice")

	if status, plan := b.makeRestorePlan(made.ID); status != http.StatusUnprocessableEntity || plan.Error != "backup_unreadable" {
		t.Errorf("status %d %+v", status, plan)
	}
}

func TestARestorePlanCannotOverlapAnotherRunAndIsReportedToItsUserUntilItEnds(t *testing.T) {
	t.Parallel()
	p, b, srv, made := watchedThenBackedUp(t)
	bob := p.signedIn("sub-bob", "Bob")
	arrived, release := srv.HoldRequests()
	backedUp := make(chan int, 1)
	go func() { status, _ := b.backUp(map[string]any{}); backedUp <- status }()
	<-arrived
	if status, refused := b.makeRestorePlan(made.ID); status != http.StatusConflict || refused.Error != "sync_in_progress" {
		t.Errorf("during a backup: status %d %+v", status, refused)
	}
	release()
	<-backedUp

	arrived, release = srv.HoldRequests()
	ctx, leave := context.WithCancel(context.Background())
	left := make(chan struct{})
	body, _ := json.Marshal(map[string]any{"backupId": made.ID})
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/restore/plan", body).WithContext(ctx)); err == nil {
			resp.Body.Close()
		}
	}()
	<-arrived
	leave()
	<-left
	backingUp, _ := b.backUp(map[string]any{})
	if alices, bobs := b.restoreRunKind(), bob.restoreRunKind(); alices != "plan" || bobs != "" || backingUp != http.StatusConflict {
		t.Errorf("reported %q to its user and %q to another, backing up during it: status %d", alices, bobs, backingUp)
	}
	release()

	deadline := time.Now().Add(5 * time.Second)
	for b.restoreRunKind() != "" {
		if time.Now().After(deadline) {
			t.Fatal("still running")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if status, _ := b.storedRestorePlan(); status != http.StatusOK {
		t.Errorf("status %d, want the plan kept after leaving the page", status)
	}
}

func TestAnUploadedBackupThatClaimsToBeOfAnotherServerOnlyChangesTheSameEpisodes(t *testing.T) {
	t.Parallel()
	p, b, srv, _ := watchedThenBackedUp(t)
	srv.SetMachineIdentifier(func(string) string { return "machine-1" })
	srv.AddEpisode("2", plexservertest.Episode{Show: "The Office", Season: 1, Number: 1, Title: "Pilot"})
	srv.Unwatch(plexItem(0))
	other := startApp(t)
	elsewhere, otherServer := animeSetup(t, other)
	otherServer.SetMachineIdentifier(func(string) string { return "machine-2" })
	addEpisodes(otherServer, "Frieren", 1, 1, 1, played(1))
	otherServer.SetShowGUIDs("2", "Frieren", "tvdb://77")
	addEpisodes(otherServer, "Bleach", 1, 2, 2, nil)
	addEpisodes(otherServer, "Bleach", 1, 3, 3, played(1))
	otherServer.AddEpisode("2", plexservertest.Episode{Show: "The Office", Season: 1, Number: 1, Title: "Downsize", ViewCount: 1})
	elsewhere.mustAdd(otherServer.URL)
	file := elsewhere.mustDownloadBackup(elsewhere.mustBackUpAll().Backups[0].ID)
	claimed := strings.Replace(unpacked(t, file), "plex:machine-2", "plex:machine-1", 1)
	status, uploaded, code := b.uploadBackup(packed(t, claimed))
	if status != http.StatusOK {
		t.Fatalf("uploading to %s: status %d %s", p.URL, status, code)
	}

	const another = ": Its ID on the server now belongs to a different episode"
	b.mustMakeRestorePlan(uploaded.ID).assert(t, []string{"Frieren 1x1"}, nil, []string{
		"Bleach 1x2" + another, "Bleach 1x3" + another,
		"The Office 1x1: It could not be confirmed as still the same episode, as no ID in common shows that it is",
	})
}
