package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type mirrorEpisode struct {
	Season     int      `json:"season"`
	Number     *int     `json:"number"`
	LastNumber *int     `json:"lastNumber"`
	Title      string   `json:"title"`
	ItemIDs    []string `json:"itemIds"`
	SharedFile int      `json:"sharedFile"`
	MarkAs     string   `json:"markAs"`
}

// String reads "1x2", "1x5-6" for a file holding several, or "1x?" without a number.
func (e mirrorEpisode) String() string {
	number := "?"
	if e.Number != nil {
		number = strconv.Itoa(*e.Number)
	}
	if e.LastNumber != nil {
		number += "-" + strconv.Itoa(*e.LastNumber)
	}
	return fmt.Sprintf("%dx%s", e.Season, number)
}

type mirrorSource struct {
	ID       int64           `json:"id"`
	URL      string          `json:"url"`
	Kind     string          `json:"kind"`
	Episodes []mirrorEpisode `json:"episodes"`
}

// mirrorLeft has Episodes that aren't marked, or a whole Show when it has none.
type mirrorLeft []struct {
	Title       string          `json:"title"`
	Reason      string          `json:"reason"`
	MarkAs      string          `json:"markAs"`
	MediaSource mediaSource     `json:"mediaSource"`
	Episodes    []mirrorEpisode `json:"episodes"`
}

func (l mirrorLeft) lines() []string {
	var out []string
	for _, s := range l {
		for _, e := range s.Episodes {
			out = append(out, fmt.Sprintf("%s %s on %s: %s", s.Title, e, s.MediaSource.URL, s.Reason))
		}
	}
	return out
}

type mirrorPlan struct {
	MadeAt time.Time `json:"madeAt"`
	Shows  []struct {
		TVDBID       int64          `json:"tvdbId"`
		Title        string         `json:"title"`
		MediaSources []mirrorSource `json:"mediaSources"`
	} `json:"shows"`
	Skipped          mirrorLeft               `json:"skipped"`
	Unavailable      []unavailableMediaSource `json:"unavailableMediaSources"`
	WithoutLibraries []mediaSource            `json:"mediaSourcesWithoutLibraries"`
	SameServers      []struct {
		mediaSource
		SameAs mediaSource `json:"sameAs"`
	} `json:"sameServers"`
	Error string `json:"error"`
}

func (b *browser) mirrorPlanRequest(method string) (int, mirrorPlan) {
	b.t.Helper()
	resp := b.do(method, b.app.URL+"/api/mirror/plan")
	defer resp.Body.Close()
	var out mirrorPlan
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (b *browser) makeMirrorPlan() (int, mirrorPlan) {
	b.t.Helper()
	return b.mirrorPlanRequest(http.MethodPost)
}

func (b *browser) storedMirrorPlan() (int, mirrorPlan) {
	b.t.Helper()
	return b.mirrorPlanRequest(http.MethodGet)
}

func (b *browser) mustMakeMirrorPlan() mirrorPlan {
	b.t.Helper()
	status, plan := b.makeMirrorPlan()
	if status != http.StatusOK {
		b.t.Fatalf("making a plan: status %d %+v", status, plan)
	}
	return plan
}

// proposed lists what the plan marks as played on one Media Source as "Show 1x2".
func (p mirrorPlan) proposed(sourceURL string) []string { return p.markedAs(sourceURL, "watched") }

func (p mirrorPlan) markedAs(sourceURL, markAs string) []string {
	var out []string
	for _, show := range p.Shows {
		for _, src := range show.MediaSources {
			if src.URL != sourceURL {
				continue
			}
			for _, e := range src.Episodes {
				if e.MarkAs == markAs {
					out = append(out, show.Title+" "+e.String())
				}
			}
		}
	}
	return out
}

func (p mirrorPlan) assertProposed(t *testing.T, sourceURL string, want ...string) {
	t.Helper()
	if got := p.proposed(sourceURL); !slices.Equal(got, want) {
		t.Errorf("proposed on %s: %q, want %q", sourceURL, got, want)
	}
}

func (p mirrorPlan) assertSkipped(t *testing.T, want ...string) {
	t.Helper()
	if got := p.Skipped.lines(); !slices.Equal(got, want) {
		t.Errorf("skipped %q, want %q", got, want)
	}
}

func withGUIDs(guids ...string) func(*plexservertest.Episode) {
	return func(e *plexservertest.Episode) { e.GUIDs = guids }
}

func playedWithGUIDs(guids ...string) func(*plexservertest.Episode) {
	return func(e *plexservertest.Episode) {
		played(1)(e)
		e.GUIDs = guids
	}
}

func (b *browser) includeInMirror(src mediaSource, libraryKeys ...string) {
	b.t.Helper()
	if status := b.setMirrorDirection(src.ID, bothWays); status != http.StatusNoContent {
		b.t.Fatalf("include %s: status %d", src.URL, status)
	}
	if status := b.selectMirrorLibraries(src.ID, libraryKeys); status != http.StatusNoContent {
		b.t.Fatalf("mirror libraries of %s: status %d", src.URL, status)
	}
}

// includeAllInMirror mirrors the Libraries each Media Source syncs.
func (b *browser) includeAllInMirror() {
	b.t.Helper()
	for _, src := range b.mediaSources() {
		var keys []string
		_, libraries := b.libraries(src.ID)
		for _, l := range libraries {
			if l.Selected {
				keys = append(keys, l.Key)
			}
		}
		b.includeInMirror(src, keys...)
	}
}

func TestEpisodesWatchedOnAnyIncludedServerAreProposedForTheOthersThatHaveThemUnplayed(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 2, played(1))
	addEpisodes(first, "Frieren", 1, 3, 5, nil)
	addEpisodes(second, "Frieren", 1, 2, 3, nil)
	addEpisodes(second, "Frieren", 1, 4, 4, played(1))
	addEpisodes(second, "Frieren", 2, 1, 1, played(1))
	selectFrierenOn(b, first, second)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Sousou no Frieren", "77", 1, 5, nil)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, first.URL, "Frieren 1x4")
	plan.assertProposed(t, second.URL, "Frieren 1x2")
	plan.assertProposed(t, jellyfin.URL, "Frieren 1x1", "Frieren 1x2", "Frieren 1x4")
	if len(plan.Shows) != 1 || plan.Shows[0].TVDBID != 77 || len(plan.Skipped) != 0 || len(plan.Unavailable) != 0 {
		t.Errorf("plan %+v", plan)
	}
}

func TestAServerLeftOutOfMirrorIsNeitherReadNorProposedFor(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 1, played(1))
	addEpisodes(first, "Frieren", 1, 2, 2, nil)
	addEpisodes(second, "Frieren", 1, 1, 2, nil)
	selectFrierenOn(b, first, second)
	b.includeAllInMirror()
	leftOut := plexservertest.New(t)
	leftOut.Allow("tok-a")
	leftOut.AddLibrary("2", "show", "Anime")
	addEpisodes(leftOut, "Frieren", 1, 1, 1, nil)
	addEpisodes(leftOut, "Frieren", 1, 2, 2, played(1))
	selectFrierenOn(b, leftOut)
	before := leftOut.Requests()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, first.URL)
	plan.assertProposed(t, second.URL, "Frieren 1x1")
	plan.assertProposed(t, leftOut.URL)
	if got := leftOut.Requests(); got != before {
		t.Errorf("the server left out had %d requests", got-before)
	}
}

func TestAPlanNeedsAtLeastTwoIncludedServers(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	selectFrierenOn(b, first, second)
	sources := b.mediaSources()
	for included, want := range []string{"mirror_all_off", "mirror_nothing_to_copy_to"} {
		if included > 0 {
			b.setMirrorDirection(sources[0].ID, bothWays)
		}

		status, plan := b.makeMirrorPlan()

		if status != http.StatusConflict || plan.Error != want {
			t.Errorf("with %d included: status %d %+v", included, status, plan)
		}
	}
}

func TestLibrariesAreMirroredIndependentlyOfWhetherTheySync(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 1, played(1))
	addEpisodes(second, "Frieren", 1, 1, 1, nil)
	selectFrierenOn(b, first, second)
	for srv, views := range map[*plexservertest.Server]int{first: 1, second: 0} {
		srv.AddLibrary("9", "show", "Drama")
		srv.AddEpisode("9", plexservertest.Episode{Show: "Drama", Season: 1, Number: 1, Title: "x", ViewCount: views})
		srv.SetShowGUIDs("9", "Drama", "tvdb://99")
	}

	for _, c := range []struct {
		mirrored []string
		want     []string
	}{
		{[]string{"9"}, []string{"Drama 1x1"}},
		{[]string{"2"}, []string{"Frieren 1x1"}},
		{[]string{"2", "9"}, []string{"Drama 1x1", "Frieren 1x1"}},
	} {
		for _, src := range b.mediaSources() {
			b.includeInMirror(src, c.mirrored...)
		}

		plan := b.mustMakeMirrorPlan()

		plan.assertProposed(t, first.URL)
		plan.assertProposed(t, second.URL, c.want...)
		for _, src := range b.mediaSources() {
			_, libraries := b.libraries(src.ID)
			want := []library{
				{Key: "2", Title: "Anime", Selected: true, Mirrored: slices.Contains(c.mirrored, "2")},
				{Key: "9", Title: "Drama", Mirrored: slices.Contains(c.mirrored, "9")},
			}
			if !slices.Equal(libraries, want) {
				t.Errorf("mirroring %v: libraries %+v, want %+v", c.mirrored, libraries, want)
			}
		}
	}
}

func TestAMirroredLibraryThatDisappearsIsListedAsMissingUntilItIsLeftOut(t *testing.T) {
	t.Parallel()
	b, srv := animeSetup(t, startApp(t))
	srv.AddLibrary("9", "show", "Drama")
	src := b.mustAdd(srv.URL)
	b.includeInMirror(src, "9")
	srv.RemoveLibrary("9")

	_, listed := b.libraries(src.ID)
	if want := []library{{Key: "2", Title: "Anime"}, {Key: "9", Title: "Drama", Mirrored: true, Missing: true}}; !slices.Equal(listed, want) {
		t.Errorf("libraries %+v, want %+v", listed, want)
	}
	b.includeInMirror(src)
	if _, listed = b.libraries(src.ID); !slices.Equal(listed, []library{{Key: "2", Title: "Anime"}}) {
		t.Errorf("once left out: libraries %+v", listed)
	}
}

func TestOnlyTheUsersOwnKnownLibrariesCanBeMirrored(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice, srv := animeSetup(t, p)
	src := alice.mustAdd(srv.URL)

	if status := alice.selectMirrorLibraries(src.ID, []string{"404"}); status != http.StatusUnprocessableEntity {
		t.Errorf("unknown library: status %d, want 422", status)
	}
	if status := p.signedIn("sub-bob", "Bob").selectMirrorLibraries(src.ID, []string{"2"}); status != http.StatusNotFound {
		t.Errorf("another user: status %d, want 404", status)
	}
	if _, listed := alice.libraries(src.ID); !slices.Equal(listed, []library{{Key: "2", Title: "Anime"}}) {
		t.Errorf("libraries %+v", listed)
	}
}

func TestEpisodesMatchByTheirOwnIDsWhenServersNumberAShowDifferently(t *testing.T) {
	t.Parallel()
	b, plex := animeSetup(t, startApp(t))
	addEpisodes(plex, "Frieren", 1, 13, 13, playedWithGUIDs("imdb://tt13", "tvdb://13"))
	addEpisodes(plex, "Frieren", 1, 1, 1, played(1))
	addEpisodes(plex, "Frieren", 0, 4, 4, playedWithGUIDs("tvdb://900"))
	addEpisodes(plex, "Frieren", 0, 5, 5, played(1))
	addEpisodes(plex, "Frieren", 1, 2, 2, withGUIDs("tmdb://2"))
	selectFrierenOn(b, plex)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	for _, e := range []jellyfinservertest.Episode{
		{Season: 2, Number: 1, ProviderIDs: map[string]string{"Tvdb": "13"}},
		{Season: 2, Number: 2, ProviderIDs: map[string]string{"Tmdb": "2"}, PlayedBy: playedByAlice(1)},
		{Season: 0, Number: 1, ProviderIDs: map[string]string{"Tvdb": "900"}},
		{Season: 0, Number: 5, ProviderIDs: map[string]string{"Tmdb": "5"}},
	} {
		e.Show, e.Title = "Frieren", "x"
		jellyfin.AddEpisode(jellyfinAnime, e)
	}
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, plex.URL, "Frieren 1x2")
	plan.assertProposed(t, jellyfin.URL, "Frieren 0x1", "Frieren 2x1")
	plan.assertSkipped(t,
		"Frieren 0x5 on "+jellyfin.URL+": No ID in common with another server. Specials are only matched by ID",
		"Frieren 1x1 on "+jellyfin.URL+": No ID in common with another server, and the servers number this show differently",
	)
}

func TestAnEpisodeWhoseIDsDisagreeIsSkippedWithAReason(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 1, playedWithGUIDs("tvdb://1", "tmdb://10"))
	addEpisodes(second, "Frieren", 1, 1, 1, withGUIDs("tvdb://3", "tmdb://11"))
	addEpisodes(first, "Frieren", 1, 2, 2, playedWithGUIDs("tvdb://2", "tmdb://20"))
	addEpisodes(second, "Frieren", 1, 2, 2, withGUIDs("tvdb://2", "tmdb://21"))
	selectFrierenOn(b, first, second)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, second.URL, "Frieren 1x2")
	plan.assertSkipped(t, "Frieren 1x1 on "+second.URL+": The TVDB and TMDB IDs disagree with those on another server")
}

func TestAFileHoldingSeveralEpisodesIsProposedOnlyOnceAllAreWatched(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	jellyfin := newJellyfinWithAnime(t)
	for _, start := range []int{1, 3} {
		for n := start; n <= start+1; n++ {
			id := fmt.Sprintf("tvdb://%d", n)
			addEpisodes(second, "Frieren", 1, n, n, func(e *plexservertest.Episode) {
				e.GUIDs, e.File = []string{id}, fmt.Sprintf("/media/from-%d.mkv", start)
			})
			if n == 4 {
				addEpisodes(first, "Frieren", 1, n, n, withGUIDs(id))
				continue
			}
			addEpisodes(first, "Frieren", 1, n, n, playedWithGUIDs(id))
		}
		jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{
			Show: "Frieren", Season: 1, Number: start, NumberEnd: start + 1, Title: "x", ProviderIDs: map[string]string{"Tvdb": strconv.Itoa(start)},
		})
	}
	jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	selectFrierenOn(b, first, second)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, first.URL)
	plan.assertProposed(t, second.URL, "Frieren 1x1", "Frieren 1x2")
	plan.assertProposed(t, jellyfin.URL, "Frieren 1x1-2")
	plan.assertSkipped(t)
}

func TestEpisodesWithoutANumberAreMatchedOnlyByID(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	unnumbered := func(edit func(*plexservertest.Episode)) func(*plexservertest.Episode) {
		return func(e *plexservertest.Episode) {
			edit(e)
			e.WithoutNumber = true
		}
	}
	addEpisodes(first, "Frieren", 1, 0, 0, unnumbered(playedWithGUIDs("tvdb://1")))
	addEpisodes(first, "Frieren", 1, 0, 0, unnumbered(played(1)))
	addEpisodes(second, "Frieren", 1, 0, 0, unnumbered(withGUIDs("tvdb://1")))
	addEpisodes(second, "Frieren", 1, 0, 0, unnumbered(withGUIDs("tvdb://2")))
	addEpisodes(second, "Frieren", 1, 0, 0, unnumbered(withGUIDs()))
	selectFrierenOn(b, first, second)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, second.URL, "Frieren 1x?")
}

func TestJellyfinEpisodesWithoutANumberAreMirroredLikePlexOnes(t *testing.T) {
	t.Parallel()
	b, plex := animeSetup(t, startApp(t))
	addEpisodes(plex, "Frieren", 1, 7, 7, playedWithGUIDs("tvdb://7"))
	addEpisodes(plex, "Frieren", 1, 8, 8, playedWithGUIDs("tvdb://8", "tmdb://80"))
	addEpisodes(plex, "Frieren", 1, 9, 9, withGUIDs("tvdb://9"))
	selectFrierenOn(b, plex)
	jellyfin := newJellyfinWithAnime(t)
	jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
	for _, e := range []jellyfinservertest.Episode{
		{ProviderIDs: map[string]string{"Tvdb": "7"}},
		{ProviderIDs: map[string]string{"Tvdb": "8", "Tmdb": "81"}},
		{ProviderIDs: map[string]string{"Tvdb": "9"}, PlayedBy: playedByAlice(1)},
	} {
		e.Show, e.Season, e.WithoutNumber, e.Title = "Frieren", 1, true, "x"
		jellyfin.AddEpisode(jellyfinAnime, e)
	}
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, plex.URL, "Frieren 1x9")
	plan.assertProposed(t, jellyfin.URL, "Frieren 1x?")
	plan.assertSkipped(t, "Frieren 1x? on "+jellyfin.URL+": The TMDB IDs disagree with those on another server, though the TVDB IDs match")
	b.mustMirror().assertCounts(t, 2, 0, 0)
	assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(1)}})
}

func TestUnmappedAndNeedsReviewShowsAndPartWatchedEpisodesAreProposedLikeAnyOther(t *testing.T) {
	t.Parallel()
	p := startApp(t, withFribb(frierenSeasonOne))
	p.anilist.Set(anilisttest.Media{ID: 10, Episodes: ptr(28), Title: anilisttest.Title{Romaji: "Frieren"}})
	b, plex := animeSetup(t, p)
	addEpisodes(plex, "Frieren", 1, 1, 1, played(1))
	addEpisodes(plex, "Unmapped", 1, 1, 1, played(1))
	plex.SetShowGUIDs("2", "Unmapped", "tvdb://500")
	selectFrierenOn(b, plex)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Unmapped", Season: 1, Number: 1, Title: "x", StartedBy: playedByAlice(1)})
	jellyfin.SetProviderIDs(jellyfinAnime, "Unmapped", map[string]string{"Tvdb": "500"})
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()
	if shows := p.settledShows(t, b); shows["Frieren"].Status != "needs_review" || shows["Unmapped"].Status != "unmapped" {
		t.Fatalf("shows %+v", shows)
	}

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, jellyfin.URL, "Frieren 1x1", "Unmapped 1x1")
}

func TestAServerWithSeveralCopiesIsUpToDateIfAnyIsPlayedAndOtherwiseEveryCopyIsProposed(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, plex := animeSetup(t, p)
	plex.AddLibrary("3", "show", "Anime 4K")
	for _, key := range []string{"2", "3"} {
		plex.AddEpisode(key, plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "x"})
		plex.SetShowGUIDs(key, "Frieren", "tvdb://77")
	}
	plex.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 2, Title: "x", ViewCount: 1})
	plex.AddEpisode("3", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 2, Title: "x"})
	plex.AddEpisode("2", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 3, Title: "x", ViewCount: 1})
	b.selectAnimeLibraries(b.mustAdd(plex.URL).ID, []string{"2", "3"})
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 2, playedByAlice(1))
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 3, 3, nil)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 3, 3, nil)
	b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, plex.URL, "Frieren 1x1")
	plan.assertProposed(t, jellyfin.URL, "Frieren 1x3")
	for _, src := range plan.Shows[0].MediaSources {
		if ids := src.Episodes[0].ItemIDs; len(ids) != 2 || ids[0] == ids[1] {
			t.Errorf("copies proposed on %s: %q, want both", src.Kind, ids)
		}
	}
}

func TestShowsMatchByTVDBIDFoundFromTheirTMDBID(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t, withFribb(frierenSeasonOne))
	addEpisodes(first, "Frieren", 1, 1, 1, played(1))
	first.SetShowGUIDs("2", "Frieren", "tmdb://5")
	addEpisodes(second, "Sousou no Frieren", 1, 1, 1, nil)
	second.SetShowGUIDs("2", "Sousou no Frieren", "tvdb://77")
	selectAnime(b, first)
	selectAnime(b, second)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, second.URL, "Frieren 1x1")
	if len(plan.Skipped) != 0 {
		t.Errorf("skipped %+v", plan.Skipped)
	}
}

func TestAWatchedShowWithNoTVDBIDIsSkippedWithAReasonAndTheServerItIsOn(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	for _, srv := range []*plexservertest.Server{first, second} {
		selectAnime(b, srv)
		addEpisodes(srv, "Unwatched", 1, 1, 1, nil)
		addEpisodes(srv, "Only a Special", 0, 1, 1, played(1))
	}
	addEpisodes(first, "Unknown TMDB", 1, 1, 1, played(1))
	first.SetShowGUIDs("2", "Unknown TMDB", "tmdb://404")
	addEpisodes(second, "No IDs", 1, 1, 1, played(1))
	addEpisodes(first, "No IDs", 1, 1, 1, nil)
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	var got []string
	for _, s := range plan.Skipped {
		got = append(got, s.Title+" on "+s.MediaSource.URL+": "+s.Reason)
	}
	want := []string{
		"No IDs on " + second.URL + ": No TVDB ID found for this show",
		"Only a Special on " + first.URL + ": No TVDB ID found for this show",
		"Only a Special on " + second.URL + ": No TVDB ID found for this show",
		"Unknown TMDB on " + first.URL + ": No TVDB ID found for TMDB ID 404",
	}
	if !slices.Equal(got, want) || len(plan.Shows) != 0 {
		t.Errorf("skipped %q, want %q; shows %+v", got, want, plan.Shows)
	}
}

func TestMakingAPlanReadsTheServersAfresh(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 1, 1, 1, played(1))
	addEpisodes(second, "Frieren", 1, 1, 2, nil)
	selectFrierenOn(b, first, second)
	b.includeAllInMirror()
	b.anime()
	b.mustMakeMirrorPlan()
	addEpisodes(first, "Frieren", 1, 2, 2, played(0))

	b.mustMakeMirrorPlan().assertProposed(t, second.URL, "Frieren 1x1", "Frieren 1x2")
}

// frierenToMirror has two included servers, with one Episode played on the first and unplayed on the second.
func frierenToMirror(t *testing.T, opts ...appOption) (p *app, b *browser, first, second *plexservertest.Server) {
	t.Helper()
	p, b, first, second = twoMediaSources(t, opts...)
	addEpisodes(first, "Frieren", 1, 1, 1, played(1))
	addEpisodes(second, "Frieren", 1, 1, 2, nil)
	selectFrierenOn(b, first, second)
	b.includeAllInMirror()
	return p, b, first, second
}

func TestTheLatestPlanIsKeptWithWhenItWasMadeUntilANewOneReplacesIt(t *testing.T) {
	t.Parallel()
	p, b, first, second := frierenToMirror(t)
	if status, plan := b.storedMirrorPlan(); status != http.StatusNotFound || plan.Error != "no_plan" {
		t.Errorf("before any plan: status %d %+v", status, plan)
	}

	made := b.mustMakeMirrorPlan()
	madeAt := p.clock.Now()
	p.clock.Advance(time.Hour)
	_, kept := b.storedMirrorPlan()
	addEpisodes(first, "Frieren", 1, 2, 2, played(0))
	b.mustMakeMirrorPlan()
	_, replaced := b.storedMirrorPlan()

	if !made.MadeAt.Equal(madeAt) || !reflect.DeepEqual(kept, made) {
		t.Errorf("kept %+v, want %+v made at %s", kept, made, madeAt)
	}
	replaced.assertProposed(t, second.URL, "Frieren 1x1", "Frieren 1x2")
	if !replaced.MadeAt.Equal(madeAt.Add(time.Hour)) {
		t.Errorf("replaced plan made at %s", replaced.MadeAt)
	}
}

func TestAPlanIsMadeFromTheReachableServersAndNamesTheUnavailableOnes(t *testing.T) {
	t.Parallel()
	_, b, first, second := frierenToMirror(t)
	down := plexservertest.New(t)
	down.Allow("tok-a")
	jellyfin := newJellyfinWithAnime(t)
	b.setMirrorDirection(b.mustAdd(down.URL).ID, bothWays)
	b.setMirrorDirection(b.addJellyfinAnime(jellyfin).ID, bothWays)
	down.SetDown(true)
	jellyfin.RevokeTokens()

	b.mustMakeMirrorPlan()
	_, plan := b.storedMirrorPlan()

	plan.assertProposed(t, first.URL)
	plan.assertProposed(t, second.URL, "Frieren 1x1")
	needsSignIn := map[string]bool{}
	for _, u := range plan.Unavailable {
		needsSignIn[u.URL] = u.NeedsSignIn
	}
	if want := map[string]bool{down.URL: false, jellyfin.URL: true}; !maps.Equal(needsSignIn, want) {
		t.Errorf("unavailable %+v, want %v", plan.Unavailable, want)
	}
}

func TestMakingAPlanFailsAndTheLastOneIsGoneWithFewerThanTwoReachableServers(t *testing.T) {
	t.Parallel()
	_, b, _, second := frierenToMirror(t)
	b.mustMakeMirrorPlan()
	second.SetDown(true)

	status, failed := b.makeMirrorPlan()
	storedStatus, stored := b.storedMirrorPlan()

	if status != http.StatusBadGateway || failed.Error != "too_few_reachable" {
		t.Errorf("status %d %+v", status, failed)
	}
	assertUnavailable(t, failed.Unavailable, second.URL)
	if storedStatus != http.StatusNotFound || stored.Error != "no_plan" {
		t.Errorf("stored status %d %+v, want none", storedStatus, stored)
	}
}

func TestTheLastPlanIsGoneOnceAnotherIsBeingMadeButNotWhenThatIsRefused(t *testing.T) {
	t.Parallel()
	_, b, _, second := frierenToMirror(t)
	b.mustMakeMirrorPlan()
	arrived, release := second.HoldRequests()
	defer release()
	backedUp := make(chan int, 1)
	go func() { status, _ := b.backUp(map[string]any{}); backedUp <- status }()
	<-arrived

	refused, _ := b.makeMirrorPlan()
	if kept, _ := b.storedMirrorPlan(); refused != http.StatusConflict || kept != http.StatusOK {
		t.Errorf("made during a backup: status %d, then stored status %d, want it refused and the last one kept", refused, kept)
	}
	release()
	<-backedUp

	arrived, release = second.HoldRequests()
	defer release()
	made := make(chan int, 1)
	go func() { status, _ := b.makeMirrorPlan(); made <- status }()
	<-arrived
	if during, plan := b.storedMirrorPlan(); during != http.StatusNotFound {
		t.Errorf("stored status %d %+v while another is made, want none", during, plan)
	}
	release()
	if status := <-made; status != http.StatusOK {
		t.Errorf("status %d", status)
	}
	if after, _ := b.storedMirrorPlan(); after != http.StatusOK {
		t.Errorf("stored status %d afterwards", after)
	}
}

func TestAPlanNamesReachableServersWithNoMirroredLibraries(t *testing.T) {
	t.Parallel()
	_, b, _, _ := frierenToMirror(t)
	unchosen := b.mustAddJellyfin(newJellyfinWithAnime(t))
	b.setMirrorDirection(unchosen.ID, bothWays)
	down := plexservertest.New(t)
	down.Allow("tok-a")
	b.setMirrorDirection(b.mustAdd(down.URL).ID, bothWays)
	down.SetDown(true)

	plan := b.mustMakeMirrorPlan()

	if got := plan.WithoutLibraries; len(got) != 1 || got[0].ID != unchosen.ID {
		t.Errorf("without Libraries %+v, want %+v", got, unchosen)
	}
}

func TestAPlanCannotBeMadeDuringASyncNorASyncDuringAPlan(t *testing.T) {
	t.Parallel()
	p, b, first, _ := frierenToMirror(t)
	linkedToList(p, b)
	stop := make(chan struct{})
	defer close(stop)
	go p.clock.RunUntil(stop)
	listArrived, releaseList := p.anilist.HoldUserLists()
	syncDone := b.syncNowInBackground(context.Background())
	<-listArrived

	status, plan := b.makeMirrorPlan()

	if status != http.StatusConflict || plan.Error != "sync_in_progress" {
		t.Errorf("plan during a sync: status %d %+v", status, plan)
	}
	releaseList()
	if status := <-syncDone; status != http.StatusOK {
		t.Fatalf("sync status %d", status)
	}

	plexArrived, releasePlex := first.HoldRequests()
	planDone := make(chan int, 1)
	go func() {
		status, _ := b.makeMirrorPlan()
		planDone <- status
	}()
	<-plexArrived

	syncStatus := <-b.syncNowInBackground(context.Background())

	releasePlex()
	if syncStatus != http.StatusConflict {
		t.Errorf("sync during a plan: status %d", syncStatus)
	}
	if status := <-planDone; status != http.StatusOK {
		t.Errorf("plan status %d", status)
	}
	if status := <-b.syncNowInBackground(context.Background()); status != http.StatusOK {
		t.Errorf("sync after the plan: status %d", status)
	}
}

func TestLeavingThePageDoesNotStopAPlanBeingMade(t *testing.T) {
	t.Parallel()
	p, b, first, _ := frierenToMirror(t)
	arrived, release := first.HoldRequests()
	ctx, leave := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+"/api/mirror/plan", nil)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	left := make(chan struct{})
	go func() {
		defer close(left)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	<-arrived
	leave()
	<-left
	release()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if status, _ := b.storedMirrorPlan(); status == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no plan was kept")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (b *browser) mirrorRunKind() string {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/mirror/run")
	defer resp.Body.Close()
	var run struct {
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&run); err != nil || resp.StatusCode != http.StatusOK {
		b.t.Fatalf("mirror run: status %d %v", resp.StatusCode, err)
	}
	return run.Kind
}

func TestAMirrorPlanBeingMadeAndARunAreReportedToTheirUserUntilTheyEnd(t *testing.T) {
	t.Parallel()
	p, b, first, _ := frierenToMirror(t)
	bob := p.signedIn("sub-bob", "Bob")
	assertReportedWhile := func(want string, run func() int) {
		t.Helper()
		arrived, release := first.HoldRequests()
		done := make(chan int, 1)
		go func() { done <- run() }()
		<-arrived
		alices, bobs := b.mirrorRunKind(), bob.mirrorRunKind()
		release()
		if status := <-done; status != http.StatusOK {
			t.Errorf("%s: status %d", want, status)
		}
		if after := b.mirrorRunKind(); alices != want || bobs != "" || after != "" {
			t.Errorf("reported %q to its user, %q to another and %q afterwards, want only %q to its user", alices, bobs, after, want)
		}
	}

	assertReportedWhile("plan", func() int { status, _ := b.makeMirrorPlan(); return status })
	assertReportedWhile("mirror", func() int { status, _ := b.mirrorNow(); return status })
}

func TestAnotherUserCannotSeeTheMirrorPlan(t *testing.T) {
	t.Parallel()
	p, alice, _, _ := frierenToMirror(t)
	alice.mustMakeMirrorPlan()
	bob := p.signedIn("sub-bob", "Bob")

	seen, _ := bob.storedMirrorPlan()
	made, _ := bob.makeMirrorPlan()

	if seen != http.StatusNotFound || made != http.StatusConflict {
		t.Errorf("bob seeing: status %d, making: status %d", seen, made)
	}
}

func TestMirrorPlansRequireASession(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if status, _ := p.browser().mirrorPlanRequest(method); status != http.StatusUnauthorized {
			t.Errorf("%s status %d, want 401", method, status)
		}
	}
}
