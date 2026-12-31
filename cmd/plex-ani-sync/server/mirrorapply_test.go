package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type mirrorChange struct {
	MediaSourceID int64    `json:"mediaSourceId"`
	ItemIDs       []string `json:"itemIds"`
}

type mirrorApplied struct {
	Plan        mirrorPlan               `json:"plan"`
	Written     int                      `json:"written"`
	NotNeeded   int                      `json:"notNeeded"`
	Failed      int                      `json:"failed"`
	Unavailable []unavailableMediaSource `json:"unavailableMediaSources"`
	Error       string                   `json:"error"`
}

func (b *browser) applyMirrorPlan(changes ...mirrorChange) (int, mirrorApplied) {
	b.t.Helper()
	status, body := b.postJSON("/api/mirror/plan/apply", map[string]any{"changes": changes})
	var out mirrorApplied
	_ = json.Unmarshal(body, &out)
	return status, out
}

func (b *browser) mustApplyMirrorPlan(changes ...mirrorChange) mirrorApplied {
	b.t.Helper()
	status, applied := b.applyMirrorPlan(changes...)
	if status != http.StatusOK {
		b.t.Fatalf("applying the plan: status %d %+v", status, applied)
	}
	return applied
}

func (a mirrorApplied) assertCounts(t *testing.T, written, notNeeded, failed int) {
	t.Helper()
	if a.Written != written || a.NotNeeded != notNeeded || a.Failed != failed {
		t.Errorf("written %d, not needed %d, failed %d; want %d, %d, %d", a.Written, a.NotNeeded, a.Failed, written, notNeeded, failed)
	}
}

// changesOn lists every change the plan has for the given servers.
func (p mirrorPlan) changesOn(servers ...string) []mirrorChange {
	var out []mirrorChange
	for _, show := range p.Shows {
		for _, src := range show.MediaSources {
			for _, e := range src.Episodes {
				if slices.Contains(servers, src.URL) {
					out = append(out, mirrorChange{src.ID, e.ItemIDs})
				}
			}
		}
	}
	return out
}

// failures lists the reasons left in the plan as "1x2: reason".
func (p mirrorPlan) failures() []string {
	var out []string
	for _, show := range p.Shows {
		for _, src := range show.MediaSources {
			for _, e := range src.Episodes {
				if e.Failure != "" {
					out = append(out, e.String()+": "+e.Failure)
				}
			}
		}
	}
	return out
}

func assertFailures(t *testing.T, p mirrorPlan, want ...string) {
	t.Helper()
	if got := p.failures(); !slices.Equal(got, want) {
		t.Errorf("failures %q, want %q", got, want)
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

func TestApprovedChangesAreMarkedAsPlayedWithTheirRealDatesAndLeaveThePlan(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	made := b.mustMakeMirrorPlan()

	applied := b.mustApplyMirrorPlan(made.changesOn(jellyfin.URL)[:2]...)
	_, stored := b.storedMirrorPlan()

	applied.assertCounts(t, 2, 0, 0)
	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(1)}, jellyfinItem(1): {dateSent(2)}})
	for _, plan := range []mirrorPlan{applied.Plan, stored} {
		plan.assertProposed(t, jellyfin.URL, "Frieren 1x3")
		if !plan.MadeAt.Equal(made.MadeAt) {
			t.Errorf("made at %s, want still %s", plan.MadeAt, made.MadeAt)
		}
	}
}

func TestTheLatestRealPlayOnAnyServerIsSent(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	other := newJellyfinWithAnime(t)
	addJellyfinEpisodes(other, "Frieren", "77", 3, 3, playedByAlice(0))
	b.addJellyfinAnime(other)
	b.includeAllInMirror()

	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(jellyfin.URL)...)

	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(1)}, jellyfinItem(1): {dateSent(2)}, jellyfinItem(2): {dateSent(0)}})
}

func TestEveryCopyAndAFileHoldingSeveralEpisodesAreEachMarkedOnce(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 2, NumberEnd: 3, Title: "x"})

	applied := b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(jellyfin.URL)...)

	assertMarks(t, jellyfin, map[string][]string{
		jellyfinItem(0): {dateSent(1)}, jellyfinItem(1): {dateSent(2)}, jellyfinItem(2): {dateSent(3)}, jellyfinItem(3): {dateSent(1)}, jellyfinItem(4): {dateSent(2)},
	})
	applied.assertCounts(t, 5, 0, 0)
	b.mustMakeMirrorPlan().assertProposed(t, jellyfin.URL)
}

func TestOnlyChangesInTheStoredPlanCanBeApplied(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	noPlanStatus, noPlan := b.applyMirrorPlan(mirrorChange{1, []string{jellyfinItem(0)}})
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	both, single := changes[0], changes[1]
	addJellyfinEpisodes(jellyfin, "Bleach", "78", 1, 1, nil)

	if noPlanStatus != http.StatusNotFound || noPlan.Error != "no_plan" {
		t.Errorf("without a plan: status %d %+v", noPlanStatus, noPlan)
	}
	for name, c := range map[string]struct {
		change mirrorChange
		status int
		code   string
	}{
		"an item outside the plan":  {mirrorChange{single.MediaSourceID, []string{jellyfinItem(4)}}, http.StatusConflict, "changes_not_in_plan"},
		"an item of another server": {mirrorChange{single.MediaSourceID + 100, single.ItemIDs}, http.StatusConflict, "changes_not_in_plan"},
		"part of a change":          {mirrorChange{both.MediaSourceID, both.ItemIDs[:1]}, http.StatusConflict, "changes_not_in_plan"},
		"items of two changes":      {mirrorChange{both.MediaSourceID, append(slices.Clone(both.ItemIDs), single.ItemIDs...)}, http.StatusConflict, "changes_not_in_plan"},
		"no items":                  {mirrorChange{both.MediaSourceID, nil}, http.StatusBadRequest, "invalid_items"},
	} {
		status, refused := b.applyMirrorPlan(changes[2], c.change)
		if status != c.status || refused.Error != c.code {
			t.Errorf("%s: status %d %+v", name, status, refused)
		}
	}
	if status, refused := b.applyMirrorPlan(); status != http.StatusBadRequest || refused.Error != "invalid_items" {
		t.Errorf("no changes: status %d %+v", status, refused)
	}
	assertMarks(t, jellyfin, nil)
}

func TestAChangeSentTwiceIsWrittenOnce(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	change := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)[0]

	applied := b.mustApplyMirrorPlan(change, change)
	again, _ := b.applyMirrorPlan(change)

	applied.assertCounts(t, 1, 0, 0)
	if again != http.StatusConflict {
		t.Errorf("applying it again: status %d", again)
	}
	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(1)}})
}

func TestChangesForPlexAreRefusedAndStayInThePlan(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 4, 4, nil)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, playedByAlice(1))
	made := b.mustMakeMirrorPlan()

	status, refused := b.applyMirrorPlan(made.changesOn(plex.URL, jellyfin.URL)...)
	_, stored := b.storedMirrorPlan()

	if status != http.StatusUnprocessableEntity || refused.Error != "mirror_kind_unsupported" {
		t.Errorf("status %d %+v", status, refused)
	}
	assertMarks(t, jellyfin, nil)
	stored.assertProposed(t, plex.URL, "Frieren 1x4")
	stored.assertProposed(t, jellyfin.URL, "Frieren 1x1", "Frieren 1x2", "Frieren 1x3")
}

func TestAChangeIsDroppedWhenTheEpisodeHasSinceBeenPlayedOnTheServer(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	jellyfin.PlayAt(jellyfinItem(0), "alice", testStart)

	applied := b.mustApplyMirrorPlan(changes...)

	applied.assertCounts(t, 2, 1, 0)
	applied.Plan.assertProposed(t, jellyfin.URL)
	if got := jellyfin.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 || !got.Last.Equal(testStart) {
		t.Errorf("plays %+v, want the user's own only", got)
	}
}

func TestAChangeIsDroppedWhenTheEpisodeIsNoLongerWatchedElsewhere(t *testing.T) {
	t.Parallel()
	_, b, first, second := jellyfinPair(t, playedByAlice(1))
	changes := b.mustMakeMirrorPlan().changesOn(second.URL)
	first.Unwatch(jellyfinItem(0), "alice")

	applied := b.mustApplyMirrorPlan(changes...)

	applied.assertCounts(t, 0, 1, 0)
	applied.Plan.assertProposed(t, second.URL)
	assertMarks(t, second, nil)
}

func TestAChangeIsDroppedWhenAServerHasLeftThePool(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(b *browser, watchedOn, target mediaSource){
		"the server to change was switched off":      func(b *browser, _, target mediaSource) { b.setIncludedInMirror(target.ID, false) },
		"the server to change was removed":           func(b *browser, _, target mediaSource) { b.removeMediaSource(target.ID) },
		"the server it was watched on was left out":  func(b *browser, watchedOn, _ mediaSource) { b.setIncludedInMirror(watchedOn.ID, false) },
		"the server to change has no anime library ": func(b *browser, _, target mediaSource) { b.selectAnimeLibraries(target.ID, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, _, second := jellyfinPair(t, playedByAlice(1))
			changes := b.mustMakeMirrorPlan().changesOn(second.URL)
			sources := b.mediaSources()
			leave(b, sources[0], sources[1])

			applied := b.mustApplyMirrorPlan(changes...)

			applied.assertCounts(t, 0, 1, 0)
			assertMarks(t, second, nil)
			if len(applied.Plan.Shows) != 0 {
				t.Errorf("left in the plan: %+v", applied.Plan.Shows)
			}
		})
	}
}

func TestAChangeWhoseItemNowHoldsAnotherEpisodeIsNotWritten(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	jellyfin.Renumber(jellyfinItem(0), 1, 2)

	applied := b.mustApplyMirrorPlan(changes[0])

	applied.assertCounts(t, 0, 1, 0)
	assertMarks(t, jellyfin, nil)
}

func TestChangesThatCannotBeCheckedStayInThePlan(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 3, nil)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL, third.URL)
	third.PlayAt(jellyfinItem(0), "alice", testStart)
	plex.SetDown(true)
	jellyfin.SetDown(true)

	applied := b.mustApplyMirrorPlan(changes...)

	applied.assertCounts(t, 0, 1, 5)
	if got := applied.Unavailable; len(got) != 2 || got[0].URL != plex.URL || got[1].URL != jellyfin.URL {
		t.Errorf("unavailable %+v", got)
	}
	applied.Plan.assertProposed(t, jellyfin.URL, "Frieren 1x1", "Frieren 1x2", "Frieren 1x3")
	applied.Plan.assertProposed(t, third.URL, "Frieren 1x2", "Frieren 1x3")
	const unreadable = "Not tried, because this server could not be read"
	const unchecked = "Not tried, because a server it may have been watched on could not be read"
	assertFailures(t, applied.Plan, "1x1: "+unreadable, "1x2: "+unreadable, "1x3: "+unreadable, "1x2: "+unchecked, "1x3: "+unchecked)

	plex.SetDown(false)
	jellyfin.SetDown(false)
	retried := b.mustApplyMirrorPlan(applied.Plan.changesOn(jellyfin.URL, third.URL)...)

	retried.assertCounts(t, 5, 0, 0)
	assertFailures(t, retried.Plan)
}

func TestEachEpisodeSucceedsOrFailsOnItsOwnAndCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	jellyfin.FailMarks(jellyfinItem(1))

	b.mustApplyMirrorPlan(changes...).assertCounts(t, 2, 0, 1)
	_, stored := b.storedMirrorPlan()
	jellyfin.FailMarks()
	retried := b.mustApplyMirrorPlan(stored.changesOn(jellyfin.URL)...)

	stored.assertProposed(t, jellyfin.URL, "Frieren 1x2")
	assertFailures(t, stored, "1x2: The server answered with an error")
	retried.assertCounts(t, 1, 0, 0)
	retried.Plan.assertProposed(t, jellyfin.URL)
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
	change := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)[0]
	jellyfin.FailMarks(jellyfinItem(3))

	applied := b.mustApplyMirrorPlan(change)
	jellyfin.FailMarks()
	left := applied.Plan.changesOn(jellyfin.URL)[0]
	retried := b.mustApplyMirrorPlan(left)

	applied.assertCounts(t, 0, 0, 1)
	if !slices.Equal(left.ItemIDs, []string{jellyfinItem(3)}) {
		t.Errorf("left in the plan %q, want only the failed copy", left.ItemIDs)
	}
	retried.assertCounts(t, 0, 1, 0)
	if got := jellyfin.Marks()[jellyfinItem(0)]; len(got) != 1 {
		t.Errorf("the copy that worked was marked %d times", len(got))
	}
}

func TestAWriteTheServerDidNotAnswerIsNotRepeatedOnceItIsKnownToHaveWorked(t *testing.T) {
	t.Parallel()
	for name, worked := range map[string]bool{"worked": true, "did not": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, _, second := jellyfinPair(t, playedByAlice(1))
			second.GoDownOnMark(worked)

			applied := b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(second.URL)...)
			second.SetDown(false)
			retried := b.mustApplyMirrorPlan(applied.Plan.changesOn(second.URL)...)

			const reason = "The server gave no answer, so it may or may not have been marked"
			applied.assertCounts(t, 0, 0, 1)
			assertFailures(t, applied.Plan, "1x1: "+reason)
			assertStored(t, p.dbURL, []byte(reason))
			if worked {
				retried.assertCounts(t, 0, 1, 0)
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
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	jellyfin.GoDownOnMark(false)

	applied := b.mustApplyMirrorPlan(changes...)

	applied.assertCounts(t, 0, 0, 40)
	if got := len(jellyfin.Marks()); got >= 10 {
		t.Errorf("%d episodes were tried on a server that is down", got)
	}
	if got := applied.Plan.failures()[39]; got != "1x40: Not tried, because the server stopped answering" {
		t.Errorf("last failure %q", got)
	}
}

func TestARejectedSignInStopsTheWritesAndAsksToSignInAgain(t *testing.T) {
	t.Parallel()
	_, b, plex, jellyfin := plexToJellyfin(t)
	addEpisodes(plex, "Frieren", 1, 4, 40, played(1))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 40, nil)
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	computed, release := jellyfin.HoldResponses("/Items")
	defer release()
	done := make(chan mirrorApplied, 1)
	go func() {
		_, applied := b.applyMirrorPlan(changes...)
		done <- applied
	}()
	<-computed
	<-computed
	restore := jellyfin.RevokeTokens()
	release()

	applied := <-done

	applied.assertCounts(t, 0, 0, 40)
	for _, failure := range applied.Plan.failures() {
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
	b.mustApplyMirrorPlan(applied.Plan.changesOn(jellyfin.URL)...).assertCounts(t, 40, 0, 0)
}

func TestADateMirrorCreatedIsNeverSentOnAsARealOneEvenOnceTheServerIsRemovedAndAddedAgain(t *testing.T) {
	t.Parallel()
	_, b, first, second := jellyfinPair(t, map[string]time.Time{"alice": {}})
	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(second.URL)...)
	stamped := second.PlaysOf(jellyfinItem(0), "alice").Last
	for _, src := range b.mediaSources() {
		b.removeMediaSource(src.ID)
	}
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 1, nil)
	b.addJellyfinAnime(second)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()

	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(third.URL)...)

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
	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(second.URL)...)
	second.PlayAt(jellyfinItem(0), "alice", playedDaysAgo(2))
	third := newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 1, nil)
	b.addJellyfinAnime(third)
	b.includeAllInMirror()

	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(third.URL)...)

	assertMarks(t, third, map[string][]string{jellyfinItem(0): {dateSent(2)}})
}

func TestWritesAreStillRecordedOnceTheMediaSourceIsRemoved(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(jellyfin.URL)...)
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

	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(jellyfin.URL)...)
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

func TestApplyingCannotOverlapASyncAndFinishesWhenTheUserLeavesThePage(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	linkedToList(p, b)
	changes := b.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)

	listArrived, releaseList := p.anilist.HoldUserLists()
	syncDone := b.syncNowInBackground(context.Background())
	<-listArrived
	if status, refused := b.applyMirrorPlan(changes...); status != http.StatusConflict || refused.Error != "sync_in_progress" {
		t.Errorf("applying during a sync: status %d %+v", status, refused)
	}
	releaseList()
	<-syncDone
	assertMarks(t, jellyfin, nil)

	marked, release := jellyfin.HoldResponses(jellyfinItem(0))
	ctx, leave := context.WithCancel(context.Background())
	body, _ := json.Marshal(map[string]any{"changes": changes})
	left := make(chan struct{})
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(b.request(http.MethodPost, "/api/mirror/plan/apply", body).WithContext(ctx)); err == nil {
			resp.Body.Close()
		}
	}()
	<-marked
	leave()
	<-left
	if status := <-b.syncNowInBackground(context.Background()); status != http.StatusConflict {
		t.Errorf("sync while applying: status %d", status)
	}
	release()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, stored := b.storedMirrorPlan(); len(stored.Shows) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the plan was not finished")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := len(jellyfin.Marks()); got != 3 {
		t.Errorf("%d episodes marked, want 3", got)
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

func TestAnotherUserCannotApplyThePlan(t *testing.T) {
	t.Parallel()
	p, alice, _, jellyfin := plexToJellyfin(t)
	changes := alice.mustMakeMirrorPlan().changesOn(jellyfin.URL)
	bob := p.signedIn("sub-bob", "Bob")

	withoutPlan, _ := bob.applyMirrorPlan(changes...)
	bobsPlex, bobsJellyfin := plexservertest.New(t), newJellyfinWithAnime(t)
	bob.link(p, "tok-b", "bob_plex")
	bobsPlex.Allow("tok-b")
	bobsPlex.AddLibrary("2", "show", "Anime")
	addEpisodes(bobsPlex, "Frieren", 1, 1, 1, played(1))
	selectFrierenOn(bob, bobsPlex)
	addJellyfinEpisodes(bobsJellyfin, "Frieren", "77", 1, 1, nil)
	bob.addJellyfinAnime(bobsJellyfin)
	bob.includeAllInMirror()
	bob.mustMakeMirrorPlan()
	withOwnPlan, _ := bob.applyMirrorPlan(changes...)
	signedOut, _ := p.browser().applyMirrorPlan(changes...)

	if withoutPlan != http.StatusNotFound || withOwnPlan != http.StatusConflict || signedOut != http.StatusUnauthorized {
		t.Errorf("without a plan %d, with their own %d, signed out %d", withoutPlan, withOwnPlan, signedOut)
	}
	assertMarks(t, jellyfin, nil)
	assertMarks(t, bobsJellyfin, nil)
}

func TestMirrorNeverAsksAServerToMarkAnEpisodeUnwatched(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)

	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(jellyfin.URL)...)

	for _, r := range jellyfin.Requests() {
		isWrite := r.Method != http.MethodGet && !strings.HasPrefix(r.URL, "/Users/AuthenticateByName")
		if isWrite && (r.Method != http.MethodPost || !strings.HasPrefix(r.URL, "/UserPlayedItems/")) {
			t.Errorf("sent %s %s", r.Method, r.URL)
		}
	}
}
