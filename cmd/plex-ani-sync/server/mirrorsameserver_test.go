package server_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

// otherAddress reaches the same fake server.
func otherAddress(url string) string { return strings.Replace(url, "127.0.0.1", "localhost", 1) }

func (b *browser) addPlexAnimeAt(url string) mediaSource {
	b.t.Helper()
	src := b.mustAdd(url)
	b.selectAnimeLibraries(src.ID, []string{"2"})
	return src
}

func (b *browser) addJellyfinAnimeAs(url, username, password string) mediaSource {
	b.t.Helper()
	status, src, failure := b.addJellyfin(url, username, password)
	if status != http.StatusCreated {
		b.t.Fatalf("adding %s: status %d %+v", url, status, failure)
	}
	b.selectAnimeLibraries(src.ID, []string{jellyfinAnime})
	return src
}

func assertSameServers(t *testing.T, plan mirrorPlan, want ...string) {
	t.Helper()
	var got []string
	for _, s := range plan.SameServers {
		got = append(got, s.URL+" is "+s.SameAs.URL)
	}
	if !slices.Equal(got, want) {
		t.Errorf("same servers %q, want %q", got, want)
	}
}

func TestAServerIncludedUnderTwoAddressesIsMarkedOnce(t *testing.T) {
	t.Parallel()
	t.Run("plex", func(t *testing.T) {
		t.Parallel()
		_, b, _, plex := droppedToPlex(t, playedByAlice(60))
		b.addPlexAnimeAt(otherAddress(plex.URL))
		b.includeAllInMirror()

		plan := b.mustMakeMirrorPlan()
		applied := b.mustApplyMirrorPlan(plan.changesOn(plex.URL, otherAddress(plex.URL))...)

		assertSameServers(t, plan, otherAddress(plex.URL)+" is "+plex.URL)
		applied.assertCounts(t, 2, 0, 0)
		assertPlayedOnce(t, plex, 0, 1)
	})
	t.Run("jellyfin", func(t *testing.T) {
		t.Parallel()
		_, b, _, second := jellyfinPair(t, playedByAlice(1))
		b.addJellyfinAnimeAs(otherAddress(second.URL), "alice", jellyfinPassword)
		b.includeAllInMirror()

		plan := b.mustMakeMirrorPlan()
		applied := b.mustApplyMirrorPlan(plan.changesOn(second.URL, otherAddress(second.URL))...)

		assertSameServers(t, plan, otherAddress(second.URL)+" is "+second.URL)
		applied.assertCounts(t, 1, 0, 0)
		if got := second.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 || len(second.Marks()[jellyfinItem(0)]) != 1 {
			t.Errorf("plays %+v, marks %q, want one", got, second.Marks())
		}
	})
}

func TestOneServerUnderTwoAddressesIsNotEnoughForAPlan(t *testing.T) {
	t.Parallel()
	b, plex := animeSetup(t, startApp(t))
	addEpisodes(plex, "Frieren", 1, 1, 1, played(1))
	b.addPlexAnimeAt(plex.URL)
	b.addPlexAnimeAt(otherAddress(plex.URL))
	b.includeAllInMirror()

	status, plan := b.makeMirrorPlan()

	if status != http.StatusConflict || plan.Error != "mirror_same_server" {
		t.Errorf("status %d %+v", status, plan)
	}
}

func TestTwoAccountsOnOneJellyfinServerAreMirroredToEachOther(t *testing.T) {
	t.Parallel()
	_, b, srv := jellyfinOnly(t)
	srv.AddUser("bob", "hunter3")
	addJellyfinEpisodes(srv, "Frieren", "77", 1, 1, playedByAlice(1))
	b.addJellyfinAnime(srv)
	bobs := b.addJellyfinAnimeAs(otherAddress(srv.URL), "bob", "hunter3")
	b.includeAllInMirror()

	plan := b.mustMakeMirrorPlan()

	assertSameServers(t, plan)
	plan.assertProposed(t, bobs.URL, "Frieren 1x1")
	b.mustApplyMirrorPlan(plan.changesOn(bobs.URL)...).assertCounts(t, 1, 0, 0)
	if got := srv.PlaysOf(jellyfinItem(0), "bob"); got.Count != 1 || !got.Last.Equal(playedDaysAgo(1)) {
		t.Errorf("bob's plays %+v", got)
	}
}

func TestTheAnimeLibrariesChosenAtEitherAddressAreMirrored(t *testing.T) {
	t.Parallel()
	_, b, _, plex := droppedToPlex(t, playedByAlice(60))
	plex.AddLibrary("3", "show", "Anime 4K")
	plex.AddEpisode("3", plexservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "x"})
	plex.SetShowGUIDs("3", "Frieren", "tvdb://77")
	b.selectAnimeLibraries(b.mustAdd(otherAddress(plex.URL)).ID, []string{"2", "3"})
	b.includeAllInMirror()

	b.mirrorTo(plex.URL).assertCounts(t, 2, 0, 0)

	assertPlayedOnce(t, plex, 0, 1)
	if got := plex.PlaysOf("3-episode-0"); got.Count != 1 {
		t.Errorf("the copy in the other library has %d plays, want 1", got.Count)
	}
}

func TestAServerWhoseIdentityCannotBeReadIsUnavailableAndNeverMarked(t *testing.T) {
	t.Parallel()
	_, b, _, plex := droppedToPlex(t, playedByAlice(60))
	other := b.addPlexAnimeAt(otherAddress(plex.URL))
	b.includeAllInMirror()
	plex.SetMachineIdentifier(func(host string) string {
		if strings.HasPrefix(host, "localhost") {
			return ""
		}
		return "machine-1"
	})

	plan := b.mustMakeMirrorPlan()
	plex.SetMachineIdentifier(func(string) string { return "" })
	applied := b.mustApplyMirrorPlan(plan.changesOn(plex.URL)...)

	assertUnavailable(t, plan.Unavailable, other.URL)
	plan.assertProposed(t, other.URL)
	applied.assertCounts(t, 0, 0, 2)
	assertFailures(t, applied.Plan, "1x1: Not tried, because this server could not be read", "1x2: Not tried, because this server could not be read")
	if got := plex.Marks(); len(got) != 0 {
		t.Errorf("marked %q", got)
	}
}

func TestAPlanMadeBeforeTwoAddressesWereKnownToBeOneServerMarksEachEpisodeOnce(t *testing.T) {
	t.Parallel()
	_, b, _, plex := droppedToPlex(t, playedByAlice(60))
	b.addPlexAnimeAt(otherAddress(plex.URL))
	b.includeAllInMirror()
	plex.SetMachineIdentifier(func(host string) string { return host })
	changes := b.mustMakeMirrorPlan().changesOn(plex.URL, otherAddress(plex.URL))
	plex.SetMachineIdentifier(func(string) string { return "machine-1" })

	applied := b.mustApplyMirrorPlan(changes...)

	if len(changes) != 4 {
		t.Fatalf("changes %+v, want both addresses in the plan", changes)
	}
	applied.assertCounts(t, 2, 2, 0)
	assertPlayedOnce(t, plex, 0, 1)
}

func TestAChangeStillAppliesOnceItsServerIsAlsoIncludedUnderAnEarlierAddress(t *testing.T) {
	t.Parallel()
	_, b, _, plex := droppedToPlex(t, playedByAlice(60))
	first := b.mediaSources()[1]
	other := b.addPlexAnimeAt(otherAddress(plex.URL))
	b.includeAllInMirror()
	b.setIncludedInMirror(first.ID, false)
	changes := b.mustMakeMirrorPlan().changesOn(other.URL)
	b.setIncludedInMirror(first.ID, true)

	applied := b.mustApplyMirrorPlan(changes...)

	applied.assertCounts(t, 2, 0, 0)
	assertPlayedOnce(t, plex, 0, 1)
}

func TestMarksShowAtEveryAddressOfTheServer(t *testing.T) {
	t.Parallel()
	_, b, watchedOn, second := jellyfinPair(t, playedByAlice(1))
	b.addJellyfinAnimeAs(otherAddress(second.URL), "alice", jellyfinPassword)
	b.includeAllInMirror()
	b.anime()

	b.mirrorTo(second.URL).assertCounts(t, 1, 0, 0)
	b.removeServer(watchedOn.URL)
	b.removeServer(second.URL)

	if _, shows := b.anime(); len(shows) != 1 || !shows[0].Seasons[0].Episodes[0].Watched {
		t.Errorf("shows %+v, want the episode watched at the other address", shows)
	}
}

func TestAServerIsStillMirroredThroughItsOtherAddressWhenOneSignInIsRejected(t *testing.T) {
	t.Parallel()
	_, b, _, second := jellyfinPair(t, playedByAlice(1))
	second.RevokeTokens()
	other := b.addJellyfinAnimeAs(otherAddress(second.URL), "alice", jellyfinPassword)
	b.includeInMirror(other, jellyfinAnime)

	plan := b.mustMakeMirrorPlan()
	applied := b.mustApplyMirrorPlan(plan.changesOn(other.URL)...)

	if got := plan.Unavailable; len(got) != 1 || got[0].URL != second.URL || !got[0].NeedsSignIn {
		t.Errorf("unavailable %+v, want only the rejected address", got)
	}
	applied.assertCounts(t, 1, 0, 0)
	if got := len(second.Marks()[jellyfinItem(0)]); got != 1 {
		t.Errorf("marked %d times, want once", got)
	}
}
