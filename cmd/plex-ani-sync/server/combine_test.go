package server_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/datasettest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

func twoMediaSources(t *testing.T, opts ...appOption) (p *app, b *browser, first, second *plexservertest.Server) {
	t.Helper()
	p = startApp(t, opts...)
	b, first = animeSetup(t, p)
	second = plexservertest.New(t)
	second.SetClock(p.clock.Now)
	second.Allow("tok-a")
	second.AddLibrary("2", "show", "Anime")
	return p, b, first, second
}

func selectFrierenOn(b *browser, servers ...*plexservertest.Server) {
	for _, srv := range servers {
		srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
		selectAnime(b, srv)
	}
}

func addEpisodes(srv *plexservertest.Server, show string, season, from, to int, edit func(*plexservertest.Episode)) {
	for n := from; n <= to; n++ {
		e := plexservertest.Episode{Show: show, Season: season, Number: n, Title: "x"}
		if edit != nil {
			edit(&e)
		}
		srv.AddEpisode("2", e)
	}
}

func played(daysAgo int) func(*plexservertest.Episode) {
	return func(e *plexservertest.Episode) {
		e.ViewCount = 1
		e.LastViewedAt = testStart.AddDate(0, 0, -daysAgo).Unix()
	}
}

var frierenSeasonOne = datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 77, TMDBID: 5, Season: tvdb(1), Type: "TV"}

func TestEpisodesWatchedOnTwoMediaSourcesAreCountedOnce(t *testing.T) {
	t.Parallel()
	p, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
	addEpisodes(first, "Frieren", 1, 1, 12, played(0))
	addEpisodes(second, "Frieren", 1, 1, 12, played(0))
	selectFrierenOn(b, first, second)
	linkedToList(p, b)

	_, plan := b.syncNow()

	if len(plan.Changes) != 1 || plan.Changes[0].AniListID != 10 || plan.Changes[0].Proposed.Progress != 12 {
		t.Fatalf("plan %+v", plan)
	}
	if runs := plan.Changes[0].Runs; len(runs) != 1 || runs[0] != (seasonRun{Season: 1, First: 1, Last: 12}) {
		t.Errorf("runs %+v", runs)
	}
}

var withFourEntries = withFribb(
	datasettest.FribbEntry{AniDBID: 1, AniListID: 10, TVDBID: 1, Season: tvdb(1), Type: "TV"},
	datasettest.FribbEntry{AniDBID: 2, AniListID: 20, TVDBID: 2, Season: tvdb(1), Type: "TV"},
	datasettest.FribbEntry{AniDBID: 3, AniListID: 30, TVDBID: 3, Season: tvdb(1), Type: "TV"},
	datasettest.FribbEntry{AniDBID: 4, AniListID: 40, TVDBID: 4, Season: tvdb(1), Type: "TV"},
)

func TestTheLatestPlayOnAnyMediaSourceDecidesWhetherAnEntryIsPausedOrDropped(t *testing.T) {
	t.Parallel()
	p, b, first, second := twoMediaSources(t, withFourEntries)
	for _, c := range []struct {
		title, guid       string
		onFirst, onSecond int
	}{
		{"Current Elsewhere", "tvdb://1", 60, 1},
		{"Current Here", "tvdb://2", 1, 60},
		{"Stalled", "tvdb://3", 60, 15},
		{"Abandoned", "tvdb://4", 60, 31},
	} {
		addEpisodes(first, c.title, 1, 1, 2, played(c.onFirst))
		first.SetShowGUIDs("2", c.title, c.guid)
		addEpisodes(second, c.title, 1, 1, 2, played(c.onSecond))
		second.SetShowGUIDs("2", c.title, c.guid)
	}
	selectAnime(b, first)
	selectAnime(b, second)
	linkedToList(p, b)

	_, plan := b.syncNow()

	for id, want := range map[int]string{10: "CURRENT", 20: "CURRENT", 30: "PAUSED", 40: "DROPPED"} {
		if got := plan.change(id); got == nil || got.Proposed != (planState{want, 2}) {
			t.Errorf("entry %d: %+v, want %s with 2 episodes", id, got, want)
		}
	}
}

func titled(title string) func(*plexservertest.Episode) {
	return func(e *plexservertest.Episode) { e.Title = title }
}

func TestCombinedShowListsItsMediaSourcesAndTakesTitlesAndIDsFromTheEarliestThatHasThem(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
	addEpisodes(first, "Frieren", 1, 1, 1, titled("First Server's Title"))
	addEpisodes(first, "Frieren", 1, 2, 2, titled(""))
	first.SetShowGUIDs("2", "Frieren", "tvdb://77")
	addEpisodes(second, "Sousou no Frieren", 1, 1, 3, titled("Second Server's Title"))
	second.SetShowGUIDs("2", "Sousou no Frieren", "tvdb://77", "tmdb://5", "imdb://tt1")
	selectAnime(b, first)
	selectAnime(b, second)

	shows := b.mappedShows()
	_, anime := b.anime()

	got := shows["Frieren"]
	if len(anime) != 1 || !slices.Equal(got.Sources, b.mediaSources()) || len(got.Sources) != 2 {
		t.Fatalf("shows %+v", shows)
	}
	if want := map[string]string{"tvdb": "77", "tmdb": "5", "imdb": "tt1"}; !maps.Equal(got.ExternalIDs, want) {
		t.Errorf("external ids %v, want %v", got.ExternalIDs, want)
	}
	var titles []string
	for _, e := range anime[0].Seasons[0].Episodes {
		titles = append(titles, e.Title)
	}
	if want := []string{"First Server's Title", "Second Server's Title", "Second Server's Title"}; !slices.Equal(titles, want) {
		t.Errorf("episode titles %q, want %q", titles, want)
	}
}

func TestShowTitleComesFromTheNextMediaSourceWhenTheEarliestHasNone(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
	for srv, title := range map[*plexservertest.Server]string{first: "", second: "Frieren"} {
		addEpisodes(srv, title, 1, 1, 1, nil)
		srv.SetShowGUIDs("2", title, "tvdb://77")
	}
	selectAnime(b, first)
	selectAnime(b, second)

	if shows := b.mappedShows(); len(shows) != 1 || shows["Frieren"].Status != "mapped" {
		t.Errorf("shows %+v", shows)
	}
}

func TestEpisodesWatchedAcrossMediaSourcesAddUpToOneProgress(t *testing.T) {
	t.Parallel()
	p, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
	addEpisodes(first, "Frieren", 1, 1, 6, played(0))
	addEpisodes(first, "Frieren", 1, 7, 12, nil)
	addEpisodes(second, "Frieren", 1, 1, 4, nil)
	addEpisodes(second, "Frieren", 1, 5, 8, played(0))
	addEpisodes(second, "Frieren", 1, 9, 12, nil)
	selectFrierenOn(b, first, second)
	linkedToList(p, b)

	_, plan := b.syncNow()

	if len(plan.Changes) != 1 || plan.Changes[0].Proposed != (planState{"CURRENT", 8}) {
		t.Errorf("plan %+v", plan)
	}
}

func TestShowSplitAcrossMediaSourcesIsMappedAndSyncedWhenTheCopiesTogetherAreComplete(t *testing.T) {
	t.Parallel()
	p, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
	p.anilist.Set(anilisttest.Media{ID: 10, Episodes: ptr(12), Title: anilisttest.Title{Romaji: "Frieren"}})
	addEpisodes(first, "Frieren", 1, 7, 12, played(0))
	addEpisodes(second, "Frieren", 1, 1, 6, played(0))
	selectFrierenOn(b, first, second)
	linkedToList(p, b)

	shows := p.settledShows(t, b)
	_, anime := b.anime()
	_, plan := b.syncNow()

	if len(anime) != 1 || shows["Frieren"].Status != "mapped" {
		t.Fatalf("shows %+v", anime)
	}
	var numbers []int
	for _, e := range anime[0].Seasons[0].Episodes {
		numbers = append(numbers, e.Number)
	}
	if want := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}; !slices.Equal(numbers, want) {
		t.Errorf("episodes %v, want %v", numbers, want)
	}
	if len(plan.Changes) != 1 || plan.Changes[0].Proposed != (planState{"COMPLETED", 12}) || len(plan.Skipped) != 0 {
		t.Errorf("plan %+v", plan)
	}
}

func conflictingCopies(t *testing.T, opts ...appOption) (*app, *browser) {
	t.Helper()
	p, b, first, second := twoMediaSources(t, append(opts, withFribb(
		frierenSeasonOne,
		datasettest.FribbEntry{AniDBID: 2, AniListID: 20, TVDBID: 77, Season: tvdb(2), Type: "TV"},
	))...)
	p.anilist.Set(anilisttest.Media{ID: 10, Episodes: ptr(12), Title: anilisttest.Title{Romaji: "Frieren"}})
	p.anilist.Set(anilisttest.Media{ID: 20, Episodes: ptr(12), Title: anilisttest.Title{Romaji: "Frieren"}})
	addEpisodes(first, "Frieren", 1, 1, 12, played(0))
	addEpisodes(first, "Frieren", 2, 1, 12, played(0))
	addEpisodes(second, "Frieren", 1, 1, 24, played(0))
	selectFrierenOn(b, first, second)
	return p, b
}

func assertSkippedForReview(t *testing.T, plan syncPlan) {
	t.Helper()
	if len(plan.Changes) != 0 || len(plan.Skipped) != 1 || plan.Skipped[0].Status != "needs_review" || plan.Skipped[0].Reason == "" {
		t.Errorf("plan %+v", plan)
	}
}

func TestCopiesWithConflictingNumberingBecomeOneSkippedNeedsReviewShow(t *testing.T) {
	t.Parallel()
	p, b := conflictingCopies(t)
	linkedToList(p, b)

	p.settledShows(t, b)
	_, plan := b.syncNow()

	assertSkippedForReview(t, plan)
}

func TestConflictingCopiesAreSkippedByTheFirstSyncBeforeAniListTotalsAreCached(t *testing.T) {
	t.Parallel()
	for name, list := range map[string][]anilisttest.ListEntry{
		"not on the list": nil,
		"on the list":     {{MediaID: 10, Status: "CURRENT", Progress: 1, Episodes: ptr(12)}, {MediaID: 20, Status: "CURRENT", Progress: 1, Episodes: ptr(12)}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b := conflictingCopies(t)
			linkedToList(p, b, list...)

			_, plan := b.syncNow()

			assertSkippedForReview(t, plan)
		})
	}
}

func TestConflictingCopiesAreNotWrittenByAScheduledSyncBeforeAniListTotalsAreCached(t *testing.T) {
	t.Parallel()
	p, b := conflictingCopies(t, withAniListCredentials())
	authorisedOnList(p, b)
	b.setSchedule(true, "apply")

	p.advance(24 * time.Hour)
	stored := b.awaitPlan(func(s storedSyncPlan) bool { return s.Trigger == "scheduled" })

	assertSkippedForReview(t, stored.syncPlan)
	if p.anilist.Writes() != 0 {
		t.Errorf("writes = %d", p.anilist.Writes())
	}
}

func TestConflictingCopiesAreSkippedUsingTheListsTotalsWhenTheAniListCacheIsUnreadable(t *testing.T) {
	t.Parallel()
	p, b := conflictingCopies(t)
	linkedToList(p, b,
		anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1, Episodes: ptr(12)},
		anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 1, Episodes: ptr(12)},
	)
	p.breakAniListCache(t)

	_, plan := b.syncNow()

	assertSkippedForReview(t, plan)
}

func TestACompleteShowIsWrittenByAScheduledSyncBeforeAniListTotalsAreCached(t *testing.T) {
	t.Parallel()
	p := startApp(t, withAniListCredentials(), withFribb(frierenSeasonOne))
	b, srv := animeSetup(t, p)
	p.anilist.Set(anilisttest.Media{ID: 10, Episodes: ptr(12), Title: anilisttest.Title{Romaji: "Frieren"}})
	addEpisodes(srv, "Frieren", 1, 1, 12, played(0))
	selectFrierenOn(b, srv)
	authorisedOnList(p, b)
	b.setSchedule(true, "apply")

	p.advance(24 * time.Hour)
	stored := b.awaitApplied()

	list := p.anilist.List("alice_anime")
	if stored.Written != 1 || len(list) != 1 || list[0].Status != "COMPLETED" || list[0].Progress != 12 {
		t.Errorf("stored %+v list %+v", stored, list)
	}
}

func TestCopyKnownOnlyByTMDBIDCombinesWithATVDBCopy(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
	addEpisodes(first, "Frieren", 1, 1, 2, nil)
	first.SetShowGUIDs("2", "Frieren", "tmdb://5")
	addEpisodes(second, "Sousou no Frieren", 1, 1, 2, nil)
	second.SetShowGUIDs("2", "Sousou no Frieren", "tvdb://77")
	selectAnime(b, first)
	selectAnime(b, second)

	shows := b.mappedShows()

	got := shows["Frieren"]
	if want := map[string]string{"tvdb": "77", "tmdb": "5"}; len(shows) != 1 || got.Status != "mapped" || !maps.Equal(got.ExternalIDs, want) {
		t.Errorf("shows %+v", shows)
	}
}

func TestShowsWithNoTVDBIDAreNeverCombinedWhateverTheirTitles(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	for _, srv := range []*plexservertest.Server{first, second} {
		addEpisodes(srv, "No IDs", 1, 1, 1, nil)
		addEpisodes(srv, "Unknown TMDB", 1, 1, 1, nil)
		srv.SetShowGUIDs("2", "Unknown TMDB", "tmdb://404")
		selectAnime(b, srv)
	}

	_, anime := b.anime()

	var titles []string
	for _, s := range anime {
		titles = append(titles, s.Title)
	}
	if want := []string{"No IDs", "No IDs", "Unknown TMDB", "Unknown TMDB"}; !slices.Equal(titles, want) {
		t.Errorf("shows %q, want %q", titles, want)
	}
}

func TestCopiesInTwoAnimeLibrariesOnOneMediaSourceAreCombinedUnderIt(t *testing.T) {
	t.Parallel()
	p := startApp(t, withFribb(frierenSeasonOne))
	b, srv := animeSetup(t, p)
	srv.AddLibrary("3", "show", "Anime 4K")
	for _, key := range []string{"2", "3"} {
		srv.AddEpisode(key, plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "x", ViewCount: 1})
		srv.SetShowGUIDs(key, "Frieren", "tvdb://77")
	}
	src := b.mustAdd(srv.URL)
	b.selectAnimeLibraries(src.ID, []string{"2", "3"})
	linkedToList(p, b)

	_, anime := b.anime()
	shows := b.mappedShows()
	_, plan := b.syncNow()

	if len(anime) != 1 || !slices.Equal(shows["Frieren"].Sources, []mediaSource{src}) {
		t.Errorf("shows %+v", shows)
	}
	if len(plan.Changes) != 1 || plan.Changes[0].Proposed.Progress != 1 {
		t.Errorf("plan %+v", plan)
	}
}

func TestTwoUsersHoldingTheSameShowNeverHaveTheirHistoryCombined(t *testing.T) {
	t.Parallel()
	p, alice, alices, bobs := twoMediaSources(t, withFribb(frierenSeasonOne))
	bob := p.signedIn("sub-bob", "Bob")
	bob.link(p, "tok-b", "bob_plex")
	bobs.Allow("tok-b")
	addEpisodes(alices, "Frieren", 1, 1, 6, played(0))
	addEpisodes(alices, "Frieren", 1, 7, 12, nil)
	addEpisodes(bobs, "Frieren", 1, 1, 4, nil)
	addEpisodes(bobs, "Frieren", 1, 5, 8, played(0))
	selectFrierenOn(alice, alices)
	selectFrierenOn(bob, bobs)
	linkedToList(p, alice)
	p.anilist.SetUserList("bob_anime")
	bob.linkAniList("bob_anime")

	for _, c := range []struct {
		name               string
		user               *browser
		episodes, progress int
	}{{"alice", alice, 12, 6}, {"bob", bob, 8, 4}} {
		_, anime := c.user.anime()
		sources := c.user.mappedShows()["Frieren"].Sources
		_, plan := c.user.syncNow()

		if len(anime) != 1 || len(anime[0].Seasons[0].Episodes) != c.episodes {
			t.Errorf("%s shows %+v, want one with %d episodes", c.name, anime, c.episodes)
		}
		if len(sources) != 1 || !slices.Equal(sources, c.user.mediaSources()) {
			t.Errorf("%s sources %+v", c.name, sources)
		}
		if len(plan.Changes) != 1 || plan.Changes[0].Proposed != (planState{"CURRENT", c.progress}) {
			t.Errorf("%s plan %+v, want progress %d", c.name, plan, c.progress)
		}
	}
}
