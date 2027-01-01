package mirror_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

func TestAPlayARestoreMadeCancelsAnUnwatchOfItsEpisode(t *testing.T) {
	restored := func(change func(*mirror.RestoredPlay)) mirror.RestoredPlay {
		r := mirror.RestoredPlay{TVDBID: 77, EpisodeRef: mirror.EpisodeRef{Season: 1, Number: ptr(1)}, ServerIdentity: "elsewhere", ItemID: "x", At: after}
		change(&r)
		return r
	}
	for name, c := range map[string]struct {
		restored  mirror.RestoredPlay
		cancelled bool
	}{
		"on any server":                     {restored(func(*mirror.RestoredPlay) {}), true},
		"at the moment it was last seen":    {restored(func(r *mirror.RestoredPlay) { r.At = lastRead }), true},
		"but not one made before":           {restored(func(r *mirror.RestoredPlay) { r.At = before }), false},
		"but not of another number":         {restored(func(r *mirror.RestoredPlay) { r.Number = ptr(2) }), false},
		"but not of another show":           {restored(func(r *mirror.RestoredPlay) { r.TVDBID = 78 }), false},
		"by its ID whatever its number":     {restored(func(r *mirror.RestoredPlay) { r.Number, r.ExternalIDs.TVDB = ptr(9), "1" }), true},
		"but not with another ID":           {restored(func(r *mirror.RestoredPlay) { r.ExternalIDs.TVDB = "9" }), false},
		"in a file of several with its own": {restored(func(r *mirror.RestoredPlay) { r.Number, r.LastNumber, r.ExternalIDs.TVDB = ptr(0), ptr(1), "9" }), true},
		"of the same item, identified anew": {restored(func(r *mirror.RestoredPlay) { r.ServerIdentity, r.ItemID, r.Number, r.TVDBID = "b", "b1", ptr(9), 9 }), true},
		"but not of its item ID on another": {restored(func(r *mirror.RestoredPlay) { r.ItemID, r.Number = "b1", ptr(9) }), false},
	} {
		t.Run(name, func(t *testing.T) {
			pool := numbered(
				on(items(seenWatched(), "a1"), withTVDB(episode("a1", "1x1", false), "1")),
				on(items(seenWatched(), "b1"), withTVDB(lastPlayed(before, episode("b1", "1x1", true)), "1")),
			)
			pool[0].ServerIdentity, pool[1].ServerIdentity = "a", "b"
			want := wantedUnwatches{unwatched: []string{"b1"}, outcomes: []string{"a1 waiting"}}
			if c.cancelled {
				want = wantedUnwatches{played: []string{"a1"}, outcomes: []string{"a1 cancelled"}}
			}
			assertUnwatches(t, mirror.NewPlan(pool, c.restored), want)
		})
	}
}

func withTVDB(season media.Season, id string) media.Season {
	season.Episodes[0].Copies[0].ExternalIDs.TVDB = id
	return season
}

func TestAnUnwatchCarriedOutIsFinishedOnlyOnceNoServerHasTheEpisodeWatched(t *testing.T) {
	pool := func(unwatched ...map[string]bool) []mirror.Source {
		out := numbered(
			on(items(seenWatched(), "a1"), episode("a1", "1x1", false)),
			on(items(seenWatched(), "b1"), lastPlayed(before, episode("b1", "1x1", true))),
			on(items(seenWatched(), "c1"), lastPlayed(before, episode("c1", "1x1", true))),
		)
		for i, u := range unwatched {
			out[i+1].Unwatched = u
		}
		return out
	}
	done := map[string]bool{"b1": true}

	assertUnwatches(t, mirror.NewPlan(pool(done)), wantedUnwatches{unwatched: []string{"c1"}, outcomes: []string{"a1 waiting"}})
	assertUnwatches(t, mirror.NewPlan(pool(done, map[string]bool{"c1": true})), wantedUnwatches{outcomes: []string{"a1 finished"}})
}

func TestTheDateAServerShowsIsKeptWhenAFalsePlayIsCorrected(t *testing.T) {
	shown, real := after, before
	season := lastPlayed(shown, episode("b1", "1x1", true))
	seasons := []media.Season{season}
	plays := mirror.NewFalsePlays([]mirror.FalsePlay{{
		ServerIdentity: "b", ItemID: "b1", TVDBID: 77, EpisodeRef: mirror.EpisodeRef{Season: 1, Number: ptr(1)}, AttemptedAt: shown.Add(-time.Second), ShownPlayedAt: &shown, RealPlayedAt: &real,
	}})
	plays.Correct("b", 77, seasons)
	pool := numbered(on(items(seenWatched(), "a1"), episode("a1", "1x1", false)), on(nil, seasons...))

	plan := mirror.NewPlan(pool)

	assertUnwatches(t, plan, wantedUnwatches{unwatched: []string{"b1"}, outcomes: []string{"a1 waiting"}})
	got := plan.Shows[0].MediaSources[0].Episodes[0].Details["b1"]
	if got.ShownPlayedAt == nil || !got.ShownPlayedAt.Equal(shown) || got.LastPlayedAt == nil || !got.LastPlayedAt.Equal(real) {
		t.Errorf("details %+v, want it shown at %s and really played at %s", got, shown, real)
	}
}
