package server_test

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const noLongerCopiedTo = ": Not tried, because Mirror can no longer copy to this server"

func (b *browser) setDirectionOf(url, direction string) {
	b.t.Helper()
	for _, src := range b.mediaSources() {
		if src.URL == url {
			if status := b.setMirrorDirection(src.ID, direction); status != http.StatusNoContent {
				b.t.Fatalf("saving %s: status %d", direction, status)
			}
			return
		}
	}
	b.t.Fatalf("no media source at %s", url)
}

func (b *browser) addPlexInMirror(direction string, prepare func(*plexservertest.Server)) *plexservertest.Server {
	b.t.Helper()
	srv := plexservertest.New(b.t)
	srv.Allow("tok-a")
	srv.AddLibrary("2", "show", "Anime")
	prepare(srv)
	srv.SetShowGUIDs("2", "Frieren", "tvdb://77")
	selectAnime(b, srv)
	b.includeInMirror(b.sourceAt(srv.URL), "2")
	b.setDirectionOf(srv.URL, direction)
	return srv
}

func (b *browser) sourceAt(url string) mediaSource {
	b.t.Helper()
	sources := b.mediaSources()
	at := slices.IndexFunc(sources, func(s mediaSource) bool { return s.URL == url })
	if at < 0 {
		b.t.Fatalf("no media source at %s", url)
	}
	return sources[at]
}

func assertNeverMarked(t *testing.T, servers ...*plexservertest.Server) {
	t.Helper()
	for _, srv := range servers {
		if got := append(srv.Marks(), srv.Unmarks()...); len(got) != 0 {
			t.Errorf("%s was sent marks for %q, want none", srv.URL, got)
		}
	}
}

func TestEachServerIsOnlyReadFromOrChangedAsItsDirectionAllows(t *testing.T) {
	t.Parallel()
	b, _ := animeSetup(t, startApp(t))
	// Each has the Episodes 1 to 4, and has played only the one in its turn.
	playedOnly := func(number int) func(*plexservertest.Server) {
		return func(srv *plexservertest.Server) {
			for n := 1; n <= 4; n++ {
				edit := func(*plexservertest.Episode) {}
				if n == number {
					edit = played(n)
				}
				addEpisodes(srv, "Frieren", 1, n, n, edit)
			}
		}
	}
	leading := b.addPlexInMirror(copyFrom, playedOnly(1))
	both := b.addPlexInMirror(bothWays, playedOnly(2))
	following := b.addPlexInMirror(copyTo, playedOnly(3))
	off := b.addPlexInMirror(mirrorOff, playedOnly(4))

	plan := b.mustMakeMirrorPlan()
	run := b.mustMirror()
	again := b.mustMirror()

	plan.assertProposed(t, leading.URL)
	plan.assertProposed(t, both.URL, "Frieren 1x1")
	plan.assertProposed(t, following.URL, "Frieren 1x1", "Frieren 1x2")
	plan.assertProposed(t, off.URL)
	plan.assertSkipped(t)
	run.assertCounts(t, 3, 0, 0)
	again.assertCounts(t, 0, 0, 0)
	assertNeverMarked(t, leading, off)
	if got := both.Marks(); !slices.Equal(got, []string{plexItem(0)}) {
		t.Errorf("marked %q both ways, want only the first episode", got)
	}
	if got := slices.Sorted(slices.Values(following.Marks())); !slices.Equal(got, []string{plexItem(0), plexItem(1)}) {
		t.Errorf("marked %q on the one copied to, want the first two episodes", got)
	}
}

func TestSkipsThatOnlyConcernAServerThatCannotBeChangedAreLeftOut(t *testing.T) {
	t.Parallel()
	_, b, first, second := twoMediaSources(t)
	addEpisodes(first, "Frieren", 0, 1, 1, played(1))
	addEpisodes(first, "Frieren", 0, 2, 2, nil)
	addEpisodes(second, "Frieren", 0, 1, 1, nil)
	addEpisodes(second, "Frieren", 0, 2, 2, played(1))
	selectFrierenOn(b, first, second)
	b.includeAllInMirror()
	skip := func(episode, url string) string {
		return "Frieren " + episode + " on " + url + ": No ID in common with another server. Specials are only matched by ID"
	}
	b.mustMakeMirrorPlan().assertSkipped(t, skip("0x2", first.URL), skip("0x1", second.URL))

	b.setDirectionOf(first.URL, copyFrom)
	b.mustMakeMirrorPlan().assertSkipped(t, skip("0x1", second.URL))
	b.setDirectionOf(second.URL, copyTo)
	b.mustMakeMirrorPlan().assertSkipped(t, skip("0x1", second.URL))
}

func TestAPlanOrRunWithoutAServerToCopyFromAndADifferentOneToCopyToSaysWhichIsMissing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		first, second string
		want          string
	}{
		"both off":             {mirrorOff, mirrorOff, "mirror_all_off"},
		"one both ways":        {bothWays, mirrorOff, "mirror_nothing_to_copy_to"},
		"one copied from":      {mirrorOff, copyFrom, "mirror_nothing_to_copy_to"},
		"both copied from":     {copyFrom, copyFrom, "mirror_nothing_to_copy_to"},
		"one copied to":        {copyTo, mirrorOff, "mirror_nothing_to_copy_from"},
		"both only copied to":  {copyTo, copyTo, "mirror_nothing_to_copy_from"},
		"copied both ways":     {bothWays, bothWays, ""},
		"copied across":        {copyFrom, copyTo, ""},
		"copied back":          {copyTo, copyFrom, ""},
		"one only copied from": {bothWays, copyFrom, ""},
		"one only copied to":   {copyTo, bothWays, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, first, second := frierenToMirror(t)
			kept := b.mustMakeMirrorPlan()
			b.setDirectionOf(first.URL, c.first)
			b.setDirectionOf(second.URL, c.second)

			status, plan := b.makeMirrorPlan()

			if c.want == "" {
				if status != http.StatusOK {
					t.Errorf("status %d %+v", status, plan)
				}
				return
			}
			runStatus, run := b.mirrorNow()
			if status != http.StatusConflict || plan.Error != c.want || runStatus != http.StatusConflict || run.Error != c.want {
				t.Errorf("plan: status %d %q, run: status %d %q, want %q", status, plan.Error, runStatus, run.Error, c.want)
			}
			if _, stored := b.storedMirrorPlan(); !reflect.DeepEqual(stored, kept) {
				t.Errorf("stored %+v, want the earlier plan", stored)
			}
			if last := b.lastMirrorRun(); last == nil || last.Failure != c.want {
				t.Errorf("last run %+v, want why it couldn't happen", last)
			}
			assertNeverMarked(t, first, second)
		})
	}
}

func TestOnlyTheUnavailableServersThatAreNeededStopAPlanAndAreNamed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		directions [3]string
		down       []int
		wantNamed  []int
	}{
		"the only one to copy from":           {[3]string{copyFrom, copyTo, copyTo}, []int{0}, []int{0}},
		"the only one to copy to":             {[3]string{copyFrom, copyFrom, copyTo}, []int{2}, []int{2}},
		"one that couldn't have helped":       {[3]string{copyFrom, copyFrom, copyTo}, []int{1, 2}, []int{2}},
		"either would do":                     {[3]string{bothWays, copyFrom, copyTo}, []int{1, 2}, []int{1, 2}},
		"all of them":                         {[3]string{bothWays, copyFrom, copyTo}, []int{0, 1, 2}, []int{0, 1, 2}},
		"another can be copied from":          {[3]string{copyFrom, copyFrom, copyTo}, []int{0}, nil},
		"another can be copied to":            {[3]string{copyFrom, copyTo, copyTo}, []int{1}, nil},
		"the others are copied both ways":     {[3]string{bothWays, bothWays, copyFrom}, []int{2}, nil},
		"one that is off is never needed":     {[3]string{copyFrom, copyTo, mirrorOff}, []int{2}, nil},
		"one that is off is never named":      {[3]string{copyFrom, copyTo, mirrorOff}, []int{1, 2}, []int{1}},
		"the one both ways is the one needed": {[3]string{copyTo, bothWays, copyTo}, []int{1}, []int{1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, _ := animeSetup(t, startApp(t))
			var servers []*plexservertest.Server
			for _, direction := range c.directions {
				servers = append(servers, b.addPlexInMirror(direction, func(srv *plexservertest.Server) { addEpisodes(srv, "Frieren", 1, 1, 1, nil) }))
			}
			kept := len(c.wantNamed) > 0
			var before mirrorPlan
			if kept {
				before = b.mustMakeMirrorPlan()
			}
			for _, n := range c.down {
				servers[n].SetDown(true)
			}

			status, plan := b.makeMirrorPlan()
			runStatus, run := b.mirrorNow()

			if !kept {
				if status != http.StatusOK || runStatus != http.StatusOK {
					t.Errorf("plan: status %d %+v, run: status %d %+v", status, plan, runStatus, run)
				}
				return
			}
			if status != http.StatusBadGateway || plan.Error != "too_few_reachable" || runStatus != status || run.Error != plan.Error {
				t.Errorf("plan: status %d %+v, run: status %d %+v", status, plan, runStatus, run)
			}
			var want []string
			for _, n := range c.wantNamed {
				want = append(want, servers[n].URL)
			}
			assertUnavailable(t, plan.Unavailable, want...)
			assertUnavailable(t, b.lastMirrorRun().Unavailable, want...)
			if _, stored := b.storedMirrorPlan(); !reflect.DeepEqual(stored, before) {
				t.Errorf("stored %+v, want the earlier plan", stored)
			}
		})
	}
}

func TestTwoMediaSourcesForOneServerDoWhateverEitherAllows(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		first, second string
		wantMarked    int
		wantError     string
	}{
		"copied from and to":   {copyFrom, copyTo, 1, ""},
		"copied to and from":   {copyTo, copyFrom, 1, ""},
		"off and copied to":    {mirrorOff, copyTo, 1, ""},
		"copied from and off":  {copyFrom, mirrorOff, 0, "mirror_nothing_to_copy_to"},
		"copied from at both":  {copyFrom, copyFrom, 0, "mirror_nothing_to_copy_to"},
		"both off":             {mirrorOff, mirrorOff, 0, "mirror_nothing_to_copy_to"},
		"both ways and a from": {bothWays, copyFrom, 1, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, first, second := frierenToMirror(t)
			b.addPlexAnimeAt(otherAddress(second.URL))
			b.includeAllInMirror()
			b.setDirectionOf(first.URL, copyFrom)
			b.setDirectionOf(second.URL, c.first)
			b.setDirectionOf(otherAddress(second.URL), c.second)

			_, run := b.mirrorNow()

			if got := len(second.Marks()); run.Marked != c.wantMarked || got != c.wantMarked || run.Error != c.wantError {
				t.Errorf("run %+v, server sent %d marks, want %d and %q", run, got, c.wantMarked, c.wantError)
			}
			assertNeverMarked(t, first)
		})
	}
}

func TestOneServerToCopyFromAndToUnderTwoAddressesIsNotEnough(t *testing.T) {
	t.Parallel()
	b, plex := animeSetup(t, startApp(t))
	addEpisodes(plex, "Frieren", 1, 1, 1, played(1))
	b.addPlexAnimeAt(plex.URL)
	b.addPlexAnimeAt(otherAddress(plex.URL))
	b.includeAllInMirror()
	b.setDirectionOf(plex.URL, copyFrom)
	b.setDirectionOf(otherAddress(plex.URL), copyTo)

	if status, plan := b.makeMirrorPlan(); status != http.StatusConflict || plan.Error != "mirror_same_server" {
		t.Errorf("status %d %+v", status, plan)
	}
}

func TestAMediaSourceThatIsOffAddsNoLibrariesToItsServer(t *testing.T) {
	t.Parallel()
	_, b, _, second := frierenToMirror(t)
	second.AddLibrary("3", "show", "Anime 4K")
	second.AddEpisode("3", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "x"})
	second.SetShowGUIDs("3", "Frieren", "tvdb://77")
	b.includeInMirror(b.mustAdd(otherAddress(second.URL)), "3")
	b.setDirectionOf(otherAddress(second.URL), mirrorOff)

	b.mustMirror().assertCounts(t, 1, 0, 0)

	if got := second.Marks(); !slices.Equal(got, []string{plexItem(0)}) {
		t.Errorf("marked %q, want only the copy in the library of the one taking part", got)
	}
}

func TestAccountsOnOneServerKeepTheirOwnDirections(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddUser("bob", "hunter3")
	addJellyfinEpisodes(srv, "Frieren", "77", 1, 1, playedByAlice(1))
	addJellyfinEpisodes(srv, "Frieren", "77", 2, 2, map[string]time.Time{"bob": playedDaysAgo(2)})
	alices := b.addJellyfinAnime(srv)
	bobs := b.addJellyfinAnimeAs(otherAddress(srv.URL), "bob", "hunter3")
	b.includeAllInMirror()
	b.setMirrorDirection(alices.ID, copyFrom)
	b.setMirrorDirection(bobs.ID, copyTo)

	b.mustMirror().assertCounts(t, 1, 0, 0)

	if got := srv.PlaysOf(jellyfinItem(0), "bob"); got.Count != 1 {
		t.Errorf("bob's plays %+v, want one", got)
	}
	if got := srv.PlaysOf(jellyfinItem(1), "alice"); got.Count != 0 {
		t.Errorf("alice's plays %+v, want none", got)
	}
}

func TestAServerThatCanNoLongerBeCopiedToOnceItIsReadIsNotChanged(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		atFirst, atOther string
		protect          func(b *browser, target, other mediaSource)
		wantReason       string
	}{
		"its only entry": {bothWays, mirrorOff, func(b *browser, target, _ mediaSource) { b.setMirrorDirection(target.ID, copyFrom) }, noLongerCopiedTo},
		"the entry that allowed it": {
			copyFrom, copyTo, func(b *browser, _, other mediaSource) { b.setMirrorDirection(other.ID, mirrorOff) }, noLongerCopiedTo,
		},
		"the entry that allowed it is someone else's now": {copyFrom, copyTo, func(b *browser, _, other mediaSource) {
			if status, _, failure := b.signInAgain(other.ID, "bob", bobsPassword); status != http.StatusOK {
				b.t.Errorf("signing in as bob: status %d %+v", status, failure)
			}
		}, noLongerCopiedTo},
		"the entry it was read by is off": {
			copyTo, copyTo, func(b *browser, target, _ mediaSource) { b.setMirrorDirection(target.ID, mirrorOff) },
			": Not tried, because this server is no longer included in Mirror",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, first, second := jellyfinPair(t, playedByAlice(1))
			second.AddUser("bob", bobsPassword)
			target := b.sourceAt(second.URL)
			other := b.addJellyfinAnimeAs(otherAddress(second.URL), "alice", jellyfinPassword)
			b.includeAllInMirror()
			b.setMirrorDirection(target.ID, c.atFirst)
			b.setMirrorDirection(other.ID, c.atOther)
			arrived, release := first.HoldResponses("/Items")
			defer release()
			done := b.mirrorInBackground()
			<-arrived
			b.awaitRead(second)
			c.protect(b, target, other)
			release()

			run := <-done

			run.assertCounts(t, 0, 0, 1)
			run.assertFailed(t, "Frieren 1x1 on "+second.URL+c.wantReason)
			assertMarks(t, second, nil)
		})
	}
}

func TestAnAccountThatLeftMirrorByAnotherSigningInIsNotChangedEvenIfItsOldSignInStillWorks(t *testing.T) {
	t.Parallel()
	_, b, first, second := jellyfinPair(t, playedByAlice(1))
	second.AddUser("bob", bobsPassword)
	second.FailSignOuts()
	target := b.sourceAt(second.URL)
	arrived, release := first.HoldResponses("/Items")
	defer release()
	done := b.mirrorInBackground()
	<-arrived
	b.awaitRead(second)
	if status, _, failure := b.signInAgain(target.ID, "bob", bobsPassword); status != http.StatusOK {
		t.Fatalf("signing in as bob: status %d %+v", status, failure)
	}
	release()

	(<-done).assertCounts(t, 0, 0, 1)
	assertMarks(t, second, nil)
}

func TestADirectionThatStillAllowsItDoesNotStopARunUnderWay(t *testing.T) {
	t.Parallel()
	_, b, first, second := jellyfinPair(t, playedByAlice(1))
	arrived, release := first.HoldResponses("/Items")
	defer release()
	done := b.mirrorInBackground()
	<-arrived
	b.awaitRead(second)
	b.setDirectionOf(second.URL, copyTo)
	release()

	(<-done).assertCounts(t, 1, 0, 0)
}

func TestAServerProtectedWhileItIsBeingChangedIsLeftAloneFromThenOn(t *testing.T) {
	t.Parallel()
	b, plex := animeSetup(t, startApp(t))
	addEpisodes(plex, "Frieren", 1, 1, 40, played(1))
	selectFrierenOn(b, plex)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 40, nil)
	target := b.addJellyfinAnime(jellyfin)
	b.includeAllInMirror()
	var once sync.Once
	jellyfin.OnMark(func() { once.Do(func() { b.setMirrorDirection(target.ID, copyFrom) }) })

	run := b.mustMirror()

	if got := len(jellyfin.Marks()); got == 0 || got >= 10 || run.Marked != got || len(run.Failed.lines()) != 40-got {
		t.Errorf("sent %d marks, run marked %d and failed %d", got, run.Marked, len(run.Failed.lines()))
	}
	if got := run.Failed.lines()[0]; !strings.HasSuffix(got, noLongerCopiedTo) {
		t.Errorf("failure %q", got)
	}
}

func TestABackupCanBeRestoredToAServerWhateverItsDirection(t *testing.T) {
	t.Parallel()
	for _, direction := range []string{mirrorOff, copyFrom, copyTo} {
		t.Run(direction, func(t *testing.T) {
			t.Parallel()
			_, b, srv, made := watchedThenBackedUp(t)
			srv.Unwatch(plexItem(0))
			b.setDirectionOf(srv.URL, direction)

			b.mustRestore(b.mustMakeRestorePlan(made.ID)).assertCounts(t, 1, 0, 0)

			if got := srv.Marks(); !slices.Equal(got, []string{plexItem(0)}) {
				t.Errorf("marked %q, want the episode restored", got)
			}
		})
	}
}
