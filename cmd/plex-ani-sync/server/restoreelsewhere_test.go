package server_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

func (b *browser) makeRestorePlanTo(made backup, target mediaSource) (int, restorePlan) {
	b.t.Helper()
	status, raw := b.postJSON("/api/restore/plan", map[string]any{"backupId": made.ID, "mediaSourceId": target.ID})
	var out restorePlan
	_ = json.Unmarshal(raw, &out)
	return status, out
}

func (b *browser) mustMakeRestorePlanTo(made backup, target mediaSource) restorePlan {
	b.t.Helper()
	status, plan := b.makeRestorePlanTo(made, target)
	if status != http.StatusOK || plan.MediaSource == nil || plan.MediaSource.Target.ID != target.ID {
		b.t.Fatalf("making a restore plan to %s: status %d %+v", target.URL, status, plan)
	}
	return plan
}

func (b *browser) mustBackUp(source mediaSource) backup {
	b.t.Helper()
	status, made := b.backUp(map[string]any{"mediaSourceId": source.ID})
	if status != http.StatusOK || len(made.Backups) != 1 {
		b.t.Fatalf("backing up %s: status %d %+v", source.URL, status, made)
	}
	return made.Backups[0]
}

// plexAndJellyfin both have the same Show, whose Episodes each test adds.
func plexAndJellyfin(t *testing.T, opts ...appOption) (p *app, b *browser, plex *plexservertest.Server, jellyfin *jellyfinservertest.Server) {
	t.Helper()
	p = startApp(t, opts...)
	b, plex = animeSetup(t, p)
	plex.SetClock(p.clock.Now)
	plex.SetShowGUIDs("2", "Frieren", "tvdb://77")
	return p, b, plex, newJellyfinWithAnime(t)
}

func TestAPlexBackupIsRestoredToJellyfinWithItsRealDates(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexAndJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 1, 1, played(60))
	addEpisodes(plex, "Frieren", 1, 2, 2, played(30))
	addEpisodes(plex, "Frieren", 1, 3, 3, nil)
	addEpisodes(plex, "Frieren", 1, 4, 4, played(3))
	addEpisodes(plex, "Lost", 1, 1, 1, played(1))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 3, nil)
	made := b.mustBackUp(b.mustAdd(plex.URL))
	target := b.mustAddJellyfin(jellyfin)

	plan := b.mustMakeRestorePlanTo(made, target)

	plan.assert(t, []string{"Frieren 1x1", "Frieren 1x2"}, nil, []string{"Frieren 1x4: The server doesn't have it", "Lost 1x1: No TVDB ID found for this show"})
	if plan.Backup.Origin.Address != plex.URL || plan.MediaSource.Target.URL != jellyfin.URL || plan.MediaSource.SameServer || plan.MediaSource.Account != "separate" {
		t.Errorf("from %+v to %+v, same server %t, account %q", plan.Backup.Origin, plan.MediaSource.Target, plan.MediaSource.SameServer, plan.MediaSource.Account)
	}
	applied := b.mustRestore(plan)
	applied.assertCounts(t, 2, 0, 0)
	if newest := b.backups()[0]; newest != applied.Backup || newest.Origin.Address != jellyfin.URL || newest.Trigger != "before_restore" {
		t.Errorf("newest backup %+v, want one of the target", newest)
	}
	for item, daysAgo := range map[int]int{0: 60, 1: 30} {
		if got := jellyfin.PlaysOf(jellyfinItem(item), "alice"); got.Count != 1 || !got.Last.Equal(playedDaysAgo(daysAgo)) {
			t.Errorf("item %d has %+v, want one play %d days ago", item, got, daysAgo)
		}
	}
	if marks := plex.Marks(); len(marks) != 0 {
		t.Errorf("marked %v on the server the backup is of", marks)
	}
	b.mustMakeRestorePlanTo(made, target).assert(t, nil, nil, []string{"Frieren 1x4: The server doesn't have it", "Lost 1x1: No TVDB ID found for this show"})
}

func TestAJellyfinBackupIsRestoredToPlexWithoutItsDatesCountingAsReal(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexAndJellyfin(t, withFribb(frierenSeasonOne))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 2, playedByAlice(60))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 3, 3, nil)
	addEpisodes(plex, "Frieren", 1, 1, 3, nil)
	made := b.mustBackUp(b.mustAddJellyfin(jellyfin))
	b.removeServer(jellyfin.URL)
	selectFrierenOn(b, plex)
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "DROPPED", Progress: 2})

	plan := b.mustMakeRestorePlanTo(made, b.mediaSources()[0])
	b.mustRestore(plan).assertCounts(t, 2, 0, 0)

	assertPlays(t, plex, map[string]plexservertest.Plays{plexItem(0): {Count: 1, Last: p.clock.Now()}, plexItem(1): {Count: 1, Last: p.clock.Now()}, plexItem(2): {}})
	b.assertLastWatched(map[string]int{"Frieren": 60})
	b.assertStaysDropped()
}

func TestABackupIsRestoredToARebuiltPlexServerWhoseItemIDsNowMeanOtherEpisodes(t *testing.T) {
	t.Parallel()
	_, b, old, rebuilt := twoMediaSources(t)
	addEpisodes(old, "Frieren", 1, 1, 1, played(5))
	addEpisodes(old, "Frieren", 1, 2, 2, nil)
	addEpisodes(old, "Frieren", 1, 3, 3, played(3))
	addEpisodes(rebuilt, "Frieren", 1, 3, 3, nil)
	addEpisodes(rebuilt, "Frieren", 1, 2, 2, played(1))
	addEpisodes(rebuilt, "Frieren", 1, 1, 1, nil)
	old.SetShowGUIDs("2", "Frieren", "tvdb://77")
	rebuilt.SetShowGUIDs("2", "Frieren", "tvdb://77")
	source := b.mustAdd(old.URL)
	made := b.mustBackUp(source)
	b.removeMediaSource(source.ID)
	target := b.mustAdd(rebuilt.URL)

	plan := b.mustMakeRestorePlanTo(made, target)

	plan.assert(t, []string{"Frieren 1x1", "Frieren 1x3"}, []string{"Frieren 1x2"}, nil)
	if got := plan.MediaSource.Additions[0].Episodes[0].ItemID; got != plexItem(2) || plan.MediaSource.SameServer || plan.MediaSource.Account != "same" {
		t.Errorf("episode 1 is %q, same server %t, account %q", got, plan.MediaSource.SameServer, plan.MediaSource.Account)
	}
	b.mustRestore(plan).assertCounts(t, 2, 0, 0)
	if marks := slices.Sorted(slices.Values(rebuilt.Marks())); !slices.Equal(marks, []string{plexItem(0), plexItem(2)}) {
		t.Errorf("marked %v", marks)
	}
}

func TestAnotherServerIsWarnedAboutWhenItsPlexAccountIsNotTheOneOfTheBackup(t *testing.T) {
	t.Parallel()
	p, b, old, other := twoMediaSources(t)
	other.Allow("tok-b")
	addEpisodes(old, "Frieren", 1, 1, 1, played(1))
	addEpisodes(other, "Frieren", 1, 1, 1, nil)
	made := b.mustBackUp(b.mustAdd(old.URL))
	target := b.mustAdd(other.URL)
	b.link(p, "tok-b", "bea_plex")

	if got := b.mustMakeRestorePlanTo(made, target).MediaSource.Account; got != "different" {
		t.Errorf("account %q, want different", got)
	}
}

func TestTheOriginalServerIsRecognisedWhenChosenAtANewAddress(t *testing.T) {
	t.Parallel()
	_, b, srv, made := watchedThenBackedUp(t)
	srv.SetShowGUIDs("2", "Frieren")
	srv.Unwatch(plexItem(0))
	b.removeServer(srv.URL)
	target := b.mustAdd(otherAddress(srv.URL))

	plan := b.mustMakeRestorePlanTo(made, target)

	// Without a TVDB ID now, its items can only be found by their own IDs.
	plan.assert(t, []string{"Frieren 1x1"}, nil, nil)
	if !plan.MediaSource.SameServer || plan.MediaSource.Target.URL != target.URL || plan.Backup.Origin.Address != srv.URL {
		t.Errorf("plan from %q to %+v, want the same server at its new address", plan.Backup.Origin.Address, plan.MediaSource)
	}
}

func TestAnotherUserOfTheSameJellyfinServerCanBeChosenButIsAnotherPersonsHistory(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddUser("bea", jellyfinPassword)
	addJellyfinEpisodes(srv, "Without IDs", "", 1, 1, playedByAlice(1))
	source := b.mustAddJellyfin(srv)
	made := b.mustBackUp(source)
	b.removeMediaSource(source.ID)
	_, target, _ := b.addJellyfin(srv.URL, "bea", jellyfinPassword)

	plan := b.mustMakeRestorePlanTo(made, target)

	plan.assert(t, []string{"Without IDs 1x1"}, nil, nil)
	if !plan.MediaSource.SameServer || plan.MediaSource.Account != "different" {
		t.Errorf("same server %t, account %q", plan.MediaSource.SameServer, plan.MediaSource.Account)
	}
}

func TestAnItemElsewhereHoldingSeveralEpisodesIsOnlyMarkedWhenAllWereWatched(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexAndJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 1, 3, played(5))
	addEpisodes(plex, "Frieren", 1, 4, 4, nil)
	for _, first := range []int{1, 3} {
		jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: first, NumberEnd: first + 1, Title: "x"})
	}
	jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	made := b.mustBackUp(b.mustAdd(plex.URL))

	plan := b.mustMakeRestorePlanTo(made, b.mustAddJellyfin(jellyfin))

	plan.assert(t, []string{"Frieren 1x1-2"}, nil,
		[]string{"Frieren 1x3: The server holds it together with other episodes, which the backup doesn't have or has with another watched state"})
	b.mustRestore(plan).assertCounts(t, 2, 0, 0)
	if got := jellyfin.PlaysOf(jellyfinItem(1), "alice"); got.Count != 0 {
		t.Errorf("the item holding one that wasn't watched has %+v", got)
	}
}

func TestAShowWithOnlyATMDBIDIsMatchedElsewhereThroughTheDataset(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexAndJellyfin(t, withFribb(frierenSeasonOne))
	plex.SetShowGUIDs("2", "Frieren", "tmdb://5")
	addEpisodes(plex, "Frieren", 1, 1, 1, played(5))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	made := b.mustBackUp(b.mustAdd(plex.URL))

	b.mustMakeRestorePlanTo(made, b.mustAddJellyfin(jellyfin)).assert(t, []string{"Frieren 1x1"}, nil, nil)
}

func TestAnItemThatNoLongerMatchesTheBackupIsNotMarked(t *testing.T) {
	t.Parallel()
	_, b, old, other := twoMediaSources(t)
	for _, srv := range []*plexservertest.Server{old, other} {
		srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	}
	addEpisodes(old, "Frieren", 1, 1, 1, playedWithGUIDs("tvdb://1"))
	addEpisodes(old, "Frieren", 1, 2, 2, playedWithGUIDs("tvdb://2"))
	addEpisodes(old, "Frieren", 1, 3, 3, playedWithGUIDs("tvdb://3"))
	addEpisodes(other, "Frieren", 1, 1, 3, nil)
	made := b.mustBackUp(b.mustAdd(old.URL))
	plan := b.mustMakeRestorePlanTo(made, b.mustAdd(other.URL))
	plan.assert(t, []string{"Frieren 1x1", "Frieren 1x2", "Frieren 1x3"}, nil, nil)
	if status := b.deleteBackup(made.ID); status != http.StatusNoContent {
		t.Fatalf("deleting the backup: status %d", status)
	}
	// Its own place hasn't changed, but it is now known to be an Episode the Backup doesn't have.
	other.Reidentify(plexItem(0), "tvdb://9")
	other.PlayAt(plexItem(1), testStart)

	applied := b.mustRestore(plan)

	applied.assertCounts(t, 1, 1, 1)
	applied.Plan.assertFailures(t, "Frieren 1x1: It no longer matches an episode in the backup")
	if marks := other.Marks(); !slices.Equal(marks, []string{plexItem(2)}) {
		t.Errorf("marked %v, want only the one that still matches", marks)
	}
}

func TestARestoreGoesToTheServerThePlanNamesEvenWhenOthersAreAvailable(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexAndJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 1, 1, played(5))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	made := b.mustBackUp(b.mustAdd(plex.URL))
	target := b.mustAddJellyfin(jellyfin)
	another := newJellyfinWithAnime(t)
	addJellyfinEpisodes(another, "Frieren", "77", 1, 1, nil)
	b.mustAddJellyfin(another)
	plan := b.mustMakeRestorePlanTo(made, target)
	if _, stored := b.storedRestorePlan(); !reflect.DeepEqual(stored, plan) {
		t.Errorf("stored %+v, want %+v", stored, plan)
	}
	b.removeMediaSource(target.ID)
	if status, applied := b.applyRestorePlan(additionsOf(plan)); status != http.StatusConflict || applied.Error != "restore_target_missing" {
		t.Errorf("once removed: status %d %+v", status, applied)
	}
	p.clock.Advance(time.Minute)
	b.mustAddJellyfin(jellyfin)

	b.mustRestore(plan).assertCounts(t, 1, 0, 0)

	if jellyfin.PlaysOf(jellyfinItem(0), "alice").Count != 1 || another.PlaysOf(jellyfinItem(0), "alice").Count != 0 {
		t.Error("want only the planned server marked")
	}
}

func TestOnlyAUsersOwnReadableMediaSourceCanBeRestoredTo(t *testing.T) {
	t.Parallel()
	p, alice, _, made := watchedThenBackedUp(t)
	bob := p.signedIn("sub-bob", "Bob")
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	bobs := bob.mustAddJellyfin(jellyfin)
	own := alice.mustAddJellyfin(jellyfin)

	if status, plan := alice.makeRestorePlanTo(made, bobs); status != http.StatusConflict || plan.Error != "restore_target_missing" {
		t.Errorf("to another user's: status %d %+v", status, plan)
	}
	jellyfin.SetDown(true)
	status, plan := alice.makeRestorePlanTo(made, own)
	if status != http.StatusBadGateway || plan.Error != "restore_target_unavailable" || len(plan.Unavailable) != 1 || plan.Unavailable[0].URL != jellyfin.URL {
		t.Errorf("to one that is down: status %d %+v", status, plan)
	}
}
