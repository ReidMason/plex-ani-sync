package server_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

func plexItem(n int) string { return fmt.Sprintf("2-episode-%d", n) }

// droppedToPlex has Episodes 1 and 2 of 3 played on Jellyfin 60 days ago and unplayed on Plex, where item 0 is Episode 1. The Show is dropped on AniList.
func droppedToPlex(t *testing.T, playedBy map[string]time.Time) (p *app, b *browser, jellyfin *jellyfinservertest.Server, plex *plexservertest.Server) {
	t.Helper()
	p = startApp(t, withFribb(frierenSeasonOne))
	b, plex = animeSetup(t, p)
	jellyfin = newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 2, playedBy)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 3, 3, nil)
	b.addJellyfinAnime(jellyfin)
	addEpisodes(plex, "Frieren", 1, 1, 3, nil)
	selectFrierenOn(b, plex)
	b.includeAllInMirror()
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "DROPPED", Progress: 2})
	return p, b, jellyfin, plex
}

func (b *browser) mirrorTo(servers ...string) mirrorApplied {
	b.t.Helper()
	return b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(servers...)...)
}

func (b *browser) removeServer(url string) {
	b.t.Helper()
	for _, src := range b.mediaSources() {
		if src.URL == url {
			b.removeMediaSource(src.ID)
		}
	}
}

func (b *browser) assertStaysDropped() {
	b.t.Helper()
	b.app.clock.Advance(time.Hour)
	if status, plan := b.syncNow(); status != 200 || len(plan.Changes) != 0 {
		b.t.Errorf("status %d, changes %+v, want the Show left as dropped", status, plan.Changes)
	}
}

func (b *browser) assertBackToWatching() {
	b.t.Helper()
	b.app.clock.Advance(time.Hour)
	_, plan := b.syncNow()
	if got := plan.change(10); got == nil || got.Proposed.Status != "CURRENT" {
		b.t.Errorf("changes %+v, want the Show back to watching", plan.Changes)
	}
}

func assertPlayedOnce(t *testing.T, plex *plexservertest.Server, items ...int) {
	t.Helper()
	for _, n := range items {
		if got := plex.PlaysOf(plexItem(n)); got.Count != 1 {
			t.Errorf("item %d has %d plays, want 1", n, got.Count)
		}
	}
}

func TestMirroringAnOldPlayToPlexLeavesADroppedShowDropped(t *testing.T) {
	t.Parallel()
	for name, after := range map[string]func(b *browser, jellyfin *jellyfinservertest.Server, plex *plexservertest.Server){
		"with both servers":             func(*browser, *jellyfinservertest.Server, *plexservertest.Server) {},
		"with the original removed":     func(b *browser, j *jellyfinservertest.Server, _ *plexservertest.Server) { b.removeServer(j.URL) },
		"with the original Unavailable": func(_ *browser, j *jellyfinservertest.Server, _ *plexservertest.Server) { j.SetDown(true) },
		"with Plex removed and added again": func(b *browser, j *jellyfinservertest.Server, plex *plexservertest.Server) {
			b.removeServer(j.URL)
			b.removeServer(plex.URL)
			selectAnime(b, plex)
		},
		"with Plex added again under another address": func(b *browser, j *jellyfinservertest.Server, plex *plexservertest.Server) {
			b.removeServer(j.URL)
			b.removeServer(plex.URL)
			b.selectAnimeLibraries(b.mustAdd(strings.Replace(plex.URL, "127.0.0.1", "localhost", 1)).ID, []string{"2"})
		},
		"with an Episode identified differently since": func(b *browser, j *jellyfinservertest.Server, plex *plexservertest.Server) {
			b.removeServer(j.URL)
			plex.Reidentify(plexItem(0), "tvdb://99999")
			plex.SetShowGUIDs("2", "Frieren", "tvdb://77", "tmdb://5")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, jellyfin, plex := droppedToPlex(t, playedByAlice(60))
			mirroredAt := p.clock.Now()

			b.mirrorTo(plex.URL).assertCounts(t, 2, 0, 0)
			after(b, jellyfin, plex)

			if got := plex.PlaysOf(plexItem(0)); got.Count != 1 || !got.Last.Equal(mirroredAt) {
				t.Fatalf("plays %+v, want one stamped with the time of the Mirror", got)
			}
			assertPlayedOnce(t, plex, 1)
			b.assertStaysDropped()
		})
	}
}

func TestADateMirrorHadTheServerCreateIsShownAsUnknown(t *testing.T) {
	t.Parallel()
	_, b, first, plex := droppedToPlex(t, map[string]time.Time{"alice": {}})
	second := newJellyfinWithAnime(t)
	addJellyfinEpisodes(second, "Frieren", "77", 1, 3, nil)
	b.addJellyfinAnime(second)
	b.includeAllInMirror()

	b.mirrorTo(plex.URL, second.URL)
	b.removeServer(first.URL)

	_, shows := b.anime()
	for _, e := range shows[0].Seasons[0].Episodes[:2] {
		if !e.Watched || e.LastWatchedAt != nil {
			t.Errorf("episode %+v, want watched without a date", e)
		}
	}
}

func TestARealPlayOnPlexAfterAMirrorCounts(t *testing.T) {
	t.Parallel()
	p, b, _, plex := droppedToPlex(t, playedByAlice(60))
	b.mirrorTo(plex.URL)
	p.clock.Advance(24 * time.Hour)

	plex.PlayAt(plexItem(0), p.clock.Now())

	b.assertBackToWatching()
}

func TestARealPlayInTheSameSecondAsAMirroredOneOfAnotherEpisodeCounts(t *testing.T) {
	t.Parallel()
	_, b, _, plex := droppedToPlex(t, playedByAlice(60))
	b.mirrorTo(plex.URL)

	plex.PlayAt(plexItem(2), plex.PlaysOf(plexItem(0)).Last)

	b.assertBackToWatching()
}

func TestAMarkThatLandedButCouldNotBeReadBackDoesNotAffectAniList(t *testing.T) {
	t.Parallel()
	for name, clockOffset := range map[string]time.Duration{"clocks agree": 0, "Plex is behind": -3 * time.Minute, "Plex is ahead": 3 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, jellyfin, plex := droppedToPlex(t, playedByAlice(60))
			plex.SetClock(func() time.Time { return p.clock.Now().Add(clockOffset) })
			plex.GoDownOnMark(true)
			first := b.mustMakeMirrorPlan().changesOn(plex.URL)[0]

			b.mustApplyMirrorPlan(first).assertCounts(t, 0, 0, 1)
			plex.SetDown(false)
			b.removeServer(jellyfin.URL)

			assertPlayedOnce(t, plex, 0)
			assertRecords(t, b.mirrorRecords(), "Frieren 1x1 unconfirmed: The server gave no clear answer, so it may or may not have been marked")
			b.assertStaysDropped()

			p.clock.Advance(20 * time.Minute)
			plex.PlayAt(plexItem(0), p.clock.Now())
			b.assertBackToWatching()
		})
	}
}

func TestAMarkThatLandsAfterPlexAnsweredWithAnErrorDoesNotAffectAniList(t *testing.T) {
	t.Parallel()
	p, b, jellyfin, plex := droppedToPlex(t, playedByAlice(60))
	plex.FailMarks(plexItem(0))

	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(plex.URL)[0]).assertCounts(t, 0, 0, 1)
	p.clock.Advance(5 * time.Second)
	plex.PlayAt(plexItem(0), p.clock.Now())
	b.removeServer(jellyfin.URL)

	b.assertStaysDropped()
}

func TestARealPlayCountsAfterAMarkThatNeverLanded(t *testing.T) {
	t.Parallel()
	p, b, _, plex := droppedToPlex(t, playedByAlice(60))
	plex.GoDownOnMark(false)
	b.mustApplyMirrorPlan(b.mustMakeMirrorPlan().changesOn(plex.URL)[0]).assertCounts(t, 0, 0, 1)
	plex.SetDown(false)
	p.clock.Advance(20 * time.Minute)

	plex.PlayAt(plexItem(0), p.clock.Now())

	b.assertBackToWatching()
}

func TestADatePlexStampedIsNeverSentOn(t *testing.T) {
	t.Parallel()
	for name, unanswered := range map[string]bool{"confirmed": false, "unconfirmed": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, first, plex := droppedToPlex(t, playedByAlice(60))
			change := b.mustMakeMirrorPlan().changesOn(plex.URL)[0]
			if unanswered {
				plex.GoDownOnMark(true)
			}
			b.mustApplyMirrorPlan(change)
			plex.SetDown(false)
			b.removeServer(first.URL)
			second := newJellyfinWithAnime(t)
			addJellyfinEpisodes(second, "Frieren", "77", 1, 1, nil)
			b.addJellyfinAnime(second)
			b.includeAllInMirror()

			b.mirrorTo(second.URL)

			assertMarks(t, second, map[string][]string{jellyfinItem(0): {dateSent(60)}})
		})
	}
}

func TestARewatchThenAnotherMirrorKeepsTheRewatchDate(t *testing.T) {
	t.Parallel()
	p, b, jellyfin, plex := droppedToPlex(t, playedByAlice(60))
	b.mirrorTo(plex.URL)
	p.clock.Advance(24 * time.Hour)
	rewatchedAt := p.clock.Now()
	jellyfin.PlayAt(jellyfinItem(0), "alice", rewatchedAt)
	p.clock.Advance(24 * time.Hour)
	plex.Unwatch(plexItem(0))

	b.mirrorTo(plex.URL).assertCounts(t, 1, 0, 0)
	b.removeServer(jellyfin.URL)

	_, shows := b.anime()
	if got := shows[0].Seasons[0].Episodes[0].LastWatchedAt; got == nil || *got != rewatchedAt.Format(time.RFC3339) {
		t.Errorf("last watched %v, want the rewatch at %s", got, rewatchedAt)
	}
}

func TestTheSameEpisodeMirroredToTwoPlexServersStaysDropped(t *testing.T) {
	t.Parallel()
	p, b, jellyfin, first := droppedToPlex(t, playedByAlice(60))
	second := plexservertest.New(t)
	second.SetClock(func() time.Time { return p.clock.Now().Add(time.Second) })
	second.Allow("tok-a")
	second.AddLibrary("2", "show", "Anime")
	addEpisodes(second, "Frieren", 1, 1, 3, nil)
	selectFrierenOn(b, second)
	b.includeAllInMirror()

	b.mirrorTo(first.URL, second.URL).assertCounts(t, 4, 0, 0)
	b.removeServer(jellyfin.URL)

	assertPlayedOnce(t, first, 0, 1)
	assertPlayedOnce(t, second, 0, 1)
	b.assertStaysDropped()
}

func TestAnEpisodePlayedOnPlexSinceThePlanIsNotMarkedAgain(t *testing.T) {
	t.Parallel()
	_, b, _, plex := droppedToPlex(t, playedByAlice(60))
	changes := b.mustMakeMirrorPlan().changesOn(plex.URL)
	plex.PlayAt(plexItem(0), testStart)

	b.mustApplyMirrorPlan(changes...).assertCounts(t, 1, 1, 0)

	assertPlayedOnce(t, plex, 0, 1)
	if got := plex.Marks(); !slices.Equal(got, []string{plexItem(1)}) {
		t.Errorf("marked %q", got)
	}
	b.assertBackToWatching()
}

func TestAnEpisodePlayedOnPlexWhileOthersAreBeingMarkedIsNotMarkedAgain(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, plex := animeSetup(t, p)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 20, playedByAlice(60))
	b.addJellyfinAnime(jellyfin)
	addEpisodes(plex, "Frieren", 1, 1, 20, nil)
	selectFrierenOn(b, plex)
	b.includeAllInMirror()
	var once sync.Once
	plex.OnMark(func(string) { once.Do(func() { plex.PlayAt(plexItem(19), testStart.Add(time.Minute)) }) })

	b.mirrorTo(plex.URL).assertCounts(t, 19, 1, 0)

	if got := plex.PlaysOf(plexItem(19)); got.Count != 1 || !got.Last.Equal(testStart.Add(time.Minute)) {
		t.Errorf("plays %+v, want the user's own only", got)
	}
	if got := len(b.mirrorRecords()); got != 19 {
		t.Errorf("%d records, want none for the episode that wasn't tried", got)
	}
}

func TestAPlexEpisodeThatFailedCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	_, b, _, plex := droppedToPlex(t, playedByAlice(60))
	plex.FailMarks(plexItem(1))

	applied := b.mirrorTo(plex.URL)
	plex.FailMarks()

	applied.assertCounts(t, 1, 0, 1)
	assertFailures(t, applied.Plan, "1x2: The server gave no clear answer, so it may or may not have been marked")
	b.mustApplyMirrorPlan(applied.Plan.changesOn(plex.URL)...).assertCounts(t, 1, 0, 0)
	assertPlayedOnce(t, plex, 0, 1)
	assertRecords(t, b.mirrorRecords()[:1], "Frieren 1x2 succeeded")
}

func TestARejectedPlexAccountStopsTheWritesAndAsksToSignInAgain(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, plex := animeSetup(t, p)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 40, playedByAlice(60))
	b.addJellyfinAnime(jellyfin)
	addEpisodes(plex, "Frieren", 1, 1, 40, nil)
	selectFrierenOn(b, plex)
	b.includeAllInMirror()
	plex.OnMark(func(string) {
		p.tv.RevokeToken("tok-a")
		plex.Reject("tok-a")
	})

	applied := b.mirrorTo(plex.URL)

	applied.assertCounts(t, 0, 0, 40)
	for _, failure := range applied.Plan.failures()[4:] {
		if !strings.HasSuffix(failure, ": The server rejected its sign-in. Sign in to it again") {
			t.Errorf("failure %q", failure)
		}
	}
	if got := len(plex.Marks()); got > 4 {
		t.Errorf("%d episodes were tried with a rejected sign-in", got)
	}
}

func inFile(path string) func(*plexservertest.Episode) {
	return func(e *plexservertest.Episode) { e.File = path }
}

// sharedFileOnPlex has Episodes 1 to 3 played on Jellyfin 60 days ago and unplayed on Plex, where 1 and 2 are in one file. The Show is dropped on AniList.
func sharedFileOnPlex(t *testing.T) (p *app, b *browser, jellyfin *jellyfinservertest.Server, plex *plexservertest.Server) {
	t.Helper()
	p = startApp(t, withFribb(frierenSeasonOne))
	b, plex = animeSetup(t, p)
	jellyfin = newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 3, playedByAlice(60))
	b.addJellyfinAnime(jellyfin)
	addEpisodes(plex, "Frieren", 1, 1, 2, inFile("/media/both.mkv"))
	addEpisodes(plex, "Frieren", 1, 3, 3, nil)
	selectFrierenOn(b, plex)
	b.includeAllInMirror()
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "DROPPED", Progress: 3})
	return p, b, jellyfin, plex
}

var plexMarksWholeFiles = map[string]bool{"Plex marks one": false, "Plex marks all": true}

func TestEpisodesSharingAPlexFileCanOnlyBeApprovedTogether(t *testing.T) {
	t.Parallel()
	_, b, _, plex := sharedFileOnPlex(t)
	plan := b.mustMakeMirrorPlan()
	changes := plan.changesOn(plex.URL)

	for _, part := range [][]mirrorChange{changes[:1], changes[1:]} {
		if status, refused := b.applyMirrorPlan(part...); status != 422 || refused.Error != "shared_file_split" {
			t.Errorf("approving %+v: status %d %+v", part, status, refused)
		}
	}
	b.mustApplyMirrorPlan(changes[2]).assertCounts(t, 1, 0, 0)

	var shared []int
	for _, e := range plan.Shows[0].MediaSources[0].Episodes {
		shared = append(shared, e.SharedFile)
	}
	if !slices.Equal(shared, []int{1, 1, 0}) {
		t.Errorf("shared files %v", shared)
	}
	if got := plex.Marks(); !slices.Equal(got, []string{plexItem(2)}) {
		t.Errorf("marked %q", got)
	}
}

func TestEveryEpisodeSharingAPlexFileIsPlayedOnceWithoutAffectingAniList(t *testing.T) {
	t.Parallel()
	for name, wholeFiles := range plexMarksWholeFiles {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, jellyfin, plex := sharedFileOnPlex(t)
			if wholeFiles {
				plex.MarkWholeFiles()
			}

			applied := b.mirrorTo(plex.URL)
			b.removeServer(jellyfin.URL)

			applied.assertCounts(t, 3, 0, 0)
			assertPlayedOnce(t, plex, 0, 1, 2)
			if got := b.mirrorRecords(); len(got) != 3 || got[0].Outcome != "succeeded" || got[1].Outcome != "succeeded" || got[2].Outcome != "succeeded" {
				t.Errorf("records %q", summaries(got))
			}
			b.assertStaysDropped()
		})
	}
}

func TestAnUnansweredMarkInASharedPlexFileNeverAffectsAniList(t *testing.T) {
	t.Parallel()
	for name, wholeFiles := range plexMarksWholeFiles {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, jellyfin, plex := sharedFileOnPlex(t)
			if wholeFiles {
				plex.MarkWholeFiles()
			}
			changes := b.mustMakeMirrorPlan().changesOn(plex.URL)
			plex.GoDownOnMark(true)

			applied := b.mustApplyMirrorPlan(changes[:2]...)
			plex.SetDown(false)
			applied.assertCounts(t, 0, 0, 2)
			b.assertStaysDropped()

			retried := b.mustApplyMirrorPlan(applied.Plan.changesOn(plex.URL)[:2]...)
			if wholeFiles {
				retried.assertCounts(t, 0, 2, 0)
			} else {
				retried.assertCounts(t, 1, 1, 0)
			}
			b.removeServer(jellyfin.URL)
			assertPlayedOnce(t, plex, 0, 1)
			b.assertStaysDropped()
		})
	}
}

func TestAFailedEpisodeInASharedPlexFileCanBeTriedAgainOnItsOwn(t *testing.T) {
	t.Parallel()
	_, b, _, plex := sharedFileOnPlex(t)
	changes := b.mustMakeMirrorPlan().changesOn(plex.URL)
	plex.FailMarks(plexItem(1))

	applied := b.mustApplyMirrorPlan(changes[:2]...)
	plex.FailMarks()
	b.mustMakeMirrorPlan().assertProposed(t, plex.URL, "Frieren 1x2", "Frieren 1x3")
	retried := b.mustApplyMirrorPlan(applied.Plan.changesOn(plex.URL)[0])

	applied.assertCounts(t, 1, 0, 1)
	retried.assertCounts(t, 1, 0, 0)
	assertPlayedOnce(t, plex, 0, 1)
}

func TestAnEpisodeSharingAPlexFileWithOneTheUserPlayedIsNotMarked(t *testing.T) {
	t.Parallel()
	_, b, _, plex := sharedFileOnPlex(t)
	changes := b.mustMakeMirrorPlan().changesOn(plex.URL)
	plex.PlayAt(plexItem(0), testStart)

	b.mustApplyMirrorPlan(changes[:2]...).assertCounts(t, 0, 2, 0)
	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, plex.URL, "Frieren 1x3")
	plan.assertSkipped(t, "Frieren 1x2 on "+plex.URL+": It shares a file with an episode already played on this server, which marking it could play again")
	if got := plex.Marks(); len(got) != 0 {
		t.Errorf("marked %q", got)
	}
}

func TestAnEpisodeWhoseFileCameToHoldARejectedOneIsNotMarked(t *testing.T) {
	t.Parallel()
	_, b, _, plex := sharedFileOnPlex(t)
	changes := b.mustMakeMirrorPlan().changesOn(plex.URL)
	plex.MoveToFile(plexItem(2), "/media/both.mkv")

	applied := b.mustApplyMirrorPlan(changes[2])

	applied.assertCounts(t, 0, 0, 1)
	assertFailures(t, applied.Plan, "1x3: Not tried, because its file also holds an episode that was not approved. Make a new plan to see both")
	if got := plex.Marks(); len(got) != 0 {
		t.Errorf("marked %q", got)
	}
}
