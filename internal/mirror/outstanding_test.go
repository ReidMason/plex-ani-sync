package mirror_test

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const firstEpisode = "1x1 tvdb=1"

func outstandingIDs(p mirror.Plan) []string {
	var out []string
	for _, o := range p.Outstanding {
		out = append(out, o.ItemID)
	}
	return out
}

func assertOutstanding(t *testing.T, p mirror.Plan, want ...string) {
	t.Helper()
	if got := outstandingIDs(p); !slices.Equal(got, want) {
		t.Errorf("outstanding on %q, want %q", got, want)
	}
}

// outstandingOn is what is remembered of an item still showing the Episode once its unwatch is done elsewhere.
func outstandingOn(t *testing.T, item, about string) map[string]mirror.Remembered {
	t.Helper()
	plan := mirror.NewPlan(numbered(
		on(items(seenWatched(), "a"), episode("a", about, unwatched)),
		copyFrom.remembering(on(items(seenWatched(), item), episode(item, about, watched))),
	))
	if len(plan.Outstanding) != 1 {
		t.Fatalf("plan %+v, want one outstanding", plan)
	}
	r := seenWatched()
	r.Outstanding = &plan.Outstanding[0].Outstanding
	return items(r, item)
}

func TestAnUnwatchFinishesWithoutServersThatCannotBeCopiedTo(t *testing.T) {
	t.Parallel()
	unwatchedOnA := func() mirror.Source { return on(items(seenWatched(), "a"), episode("a", firstEpisode, unwatched)) }
	for name, c := range map[string]struct {
		servers     []mirror.Source
		want        wantedUnwatches
		outstanding []string
	}{
		"each of them keeps it outstanding": {
			servers: numbered(
				unwatchedOnA(),
				copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", firstEpisode, watched))),
				copyFrom.remembering(on(items(seenWatched(), "c"), episode("c", "1x1", watched))),
				on(nil, episode("d", firstEpisode, unwatched)),
			),
			want:        wantedUnwatches{outcomes: []string{"a finished"}},
			outstanding: []string{"b", "c"},
		},
		"but not while another has yet to be changed": {
			servers: numbered(
				unwatchedOnA(), copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", firstEpisode, watched))), copyTo.remembering(on(nil, episode("c", firstEpisode, watched))),
			),
			want: wantedUnwatches{unwatched: []string{"c"}, outcomes: []string{"a waiting"}},
		},
		"but not when it isn't known whose play it is": {
			servers: numbered(unwatchedOnA(), copyFrom.remembering(on(nil, episode("b", firstEpisode, watched)))),
			want:    wantedUnwatches{outcomes: []string{"a waiting"}},
		},
		"but not when the item can't be told from one added later": {
			servers: numbered(unwatchedOnA(), func() mirror.Source {
				s := copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", firstEpisode, watched)))
				s.Shows[0].Seasons[0].Episodes[0].Copies[0].AddedAt = nil
				return s
			}()),
			want: wantedUnwatches{outcomes: []string{"a waiting"}},
		},
		"but not when the play is of several episodes": {
			servers: numbered(unwatchedOnA(), copyFrom.remembering(on(items(seenWatched(), "file"), inOneItem("file", watched, 1, 2)))),
			want:    wantedUnwatches{outcomes: []string{"a waiting"}},
		},
		"but not when one may be another episode": {
			servers: numbered(
				on(items(seenWatched(), "a"), episode("a", "0x1 tvdb=1", unwatched)),
				copyFrom.remembering(on(items(seenWatched(), "b"), episode("b", "0x2 tvdb=1 tmdb=2", watched))),
				copyFrom.remembering(on(items(seenWatched(), "c"), episode("c", "0x3 tmdb=2 imdb=tt3", watched))),
				copyFrom.remembering(on(items(seenWatched(), "d"), episode("d", "0x4 tvdb=9 imdb=tt3", watched))),
			),
			want: wantedUnwatches{outcomes: []string{"a waiting"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := mirror.NewPlan(c.servers)

			assertUnwatches(t, plan, c.want)
			assertOutstanding(t, plan, c.outstanding...)
		})
	}
}

func TestAPlayWithAnOutstandingUnwatch(t *testing.T) {
	t.Parallel()
	restored := mirror.RestoredPlay{TVDBID: 77, EpisodeRef: mirror.EpisodeRef{Season: 1, Number: ptr(1)}, At: after}
	otherDate := added.Add(time.Hour)
	unplayed := func() mirror.Source { return on(items(seenUnplayed(), "a"), episode("a", firstEpisode, unwatched)) }
	for name, c := range map[string]struct {
		about       string
		others      []mirror.Source
		leader      mirror.Source
		restored    []mirror.RestoredPlay
		want        wantedUnwatches
		outstanding []string
	}{
		"doesn't count": {
			others: []mirror.Source{unplayed()}, leader: copyFrom.server(episode("b", firstEpisode, watched)), outstanding: []string{"b"},
		},
		"is unwatched once that is possible": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(lastPlayed(before, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{unwatched: []string{"b"}}, outstanding: []string{"b"},
		},
		"is unwatched even if played later where plays don't count": {
			others: []mirror.Source{unplayed()}, leader: copyTo.server(lastPlayed(after, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{unwatched: []string{"b"}}, outstanding: []string{"b"},
		},
		"counts once played later": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(lastPlayed(after, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once watched elsewhere, even long ago": {
			others: []mirror.Source{unplayed(), on(nil, lastPlayed(before, episode("c", firstEpisode, watched)))}, leader: bothWays.server(episode("b", firstEpisode, watched)),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once restored anywhere": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(episode("b", firstEpisode, watched)), restored: []mirror.RestoredPlay{restored},
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once its item was added again": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(addedAt(&otherDate, episode("b", firstEpisode, watched))),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"counts once its item holds several episodes": {
			others: []mirror.Source{unplayed()}, leader: bothWays.server(inOneItem("b", watched, 1, 2)),
			want: wantedUnwatches{played: []string{"a"}},
		},
		"is left alone where the episode may be watched elsewhere": {
			about:  "0x1 tvdb=1",
			others: []mirror.Source{on(nil, episode("c", "0x1", watched))}, leader: bothWays.server(episode("b", "0x1 tvdb=1", watched)),
			want: wantedUnwatches{skipped: []string{"2: 0x1|" + special}}, outstanding: []string{"b"},
		},
		"is no unwatch of its own once it is unplayed": {
			others: []mirror.Source{on(nil, lastPlayed(before, episode("c", firstEpisode, watched)))}, leader: bothWays.server(episode("b", firstEpisode, unwatched)),
			want: wantedUnwatches{played: []string{"b"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			leader := c.leader
			known := leader.Shows[0].Seasons[0].Episodes[0].Copies[0].AddedAt
			leader = direction{leader.CanCopyFrom, leader.CanCopyTo}.remembering(on(outstandingOn(t, "b", cmp.Or(c.about, firstEpisode)), leader.Shows[0].Seasons...))
			if known != nil {
				leader.Shows[0].Seasons[0].Episodes[0].Copies[0].AddedAt = known
			}

			plan := mirror.NewPlan(numbered(append(c.others, leader)...), c.restored...)

			assertUnwatches(t, plan, c.want)
			assertOutstanding(t, plan, c.outstanding...)
		})
	}
}

func TestAnOutstandingUnwatchIsKeptWhileItsShowHasNoTVDBID(t *testing.T) {
	t.Parallel()
	leader := bothWays.remembering(on(outstandingOn(t, "b", firstEpisode), episode("b", firstEpisode, watched)))
	leader.Shows[0].TVDBID, leader.Shows[0].NoTVDBIDReason = 0, "No TVDB ID found"

	plan := mirror.NewPlan(numbered(on(nil, episode("a", firstEpisode, unwatched)), leader))

	assertUnwatches(t, plan, wantedUnwatches{})
	assertOutstanding(t, plan, "b")
}
