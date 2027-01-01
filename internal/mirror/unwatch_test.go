package mirror_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const (
	holdsSeveral = "holds several episodes"
	unreadable   = "on a server where it can't be read now"
	sharedWith   = "shares a file with an episode that was marked unwatched"
	disagreeing  = "IDs disagree with those on another server"
)

var (
	added    = time.Date(2025, 1, 1, 10, 0, 0, 123456700, time.UTC)
	lastRead = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	before   = lastRead.AddDate(0, 0, -5)
	after    = lastRead.AddDate(0, 0, 1)
)

// on gives every item of a server an added date, and says which of them were remembered as what.
func on(remembered map[string]mirror.Remembered, seasons ...media.Season) mirror.Source {
	for _, season := range seasons {
		for _, e := range season.Episodes {
			for n := range e.Copies {
				if e.Copies[n].AddedAt == nil {
					e.Copies[n].AddedAt = &added
				}
			}
		}
	}
	return mirror.Source{Shows: []mirror.Show{{Title: "Frieren", TVDBID: 77, Seasons: seasons}}, Remembered: remembered, CanCopyFrom: true, CanCopyTo: true}
}

func numbered(servers ...mirror.Source) []mirror.Source {
	for i := range servers {
		servers[i].MediaSource.ID = int64(i + 1)
	}
	return servers
}

func seenWatched() mirror.Remembered {
	return mirror.Remembered{Watched: true, AddedAt: &added, SeenWatchedAt: &lastRead}
}

func stillWaiting() mirror.Remembered {
	r := seenWatched()
	r.Watched = false
	return r
}

func seenUnplayed() mirror.Remembered { return mirror.Remembered{AddedAt: &added} }

func items(r mirror.Remembered, ids ...string) map[string]mirror.Remembered {
	out := map[string]mirror.Remembered{}
	for _, id := range ids {
		out[id] = r
	}
	return out
}

func lastPlayed(at time.Time, season media.Season) media.Season {
	for n := range season.Episodes {
		for c := range season.Episodes[n].Copies {
			season.Episodes[n].Copies[c].LastWatchedAt = &at
		}
	}
	return season
}

func addedAt(at *time.Time, season media.Season) media.Season {
	season.Episodes[0].Copies[0].AddedAt = at
	return season
}

// several makes one item of Episodes.
func inOneItem(item string, played bool, numbers ...int) media.Season {
	season := media.Season{Number: 1}
	for n, number := range numbers {
		e := episode(item, fmt.Sprintf("1x%d", number), played).Episodes[0]
		if n == 0 {
			e.Copies[0].ExternalIDs.TVDB = fmt.Sprint(number)
		}
		season.Episodes = append(season.Episodes, e)
	}
	return season
}

func markedAs(p mirror.Plan, as mirror.MarkAs) []string {
	var out []string
	for _, show := range p.Shows {
		for _, source := range show.MediaSources {
			for _, e := range source.Episodes {
				if e.MarkAs == as {
					out = append(out, e.ItemIDs...)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

type wantedUnwatches struct {
	unwatched, played, skipped []string
	// outcomes reads "item outcome".
	outcomes []string
}

func assertUnwatches(t *testing.T, p mirror.Plan, want wantedUnwatches) {
	t.Helper()
	if got := markedAs(p, mirror.MarkAsUnwatched); !slices.Equal(got, want.unwatched) {
		t.Errorf("to unwatch %q, want %q", got, want.unwatched)
	}
	if got := markedAs(p, mirror.MarkAsWatched); !slices.Equal(got, want.played) {
		t.Errorf("to mark as played %q, want %q", got, want.played)
	}
	matches := func(got, want string) bool {
		where, reason, _ := strings.Cut(want, "|")
		return strings.HasPrefix(got, where+" ") && strings.Contains(got, reason)
	}
	if got := skippedEpisodes(p); !slices.EqualFunc(got, want.skipped, matches) {
		t.Errorf("skipped %q, want %q", got, want.skipped)
	}
	var outcomes []string
	for _, u := range p.Unwatches {
		outcomes = append(outcomes, u.ItemID+" "+string(u.Outcome))
	}
	if !slices.Equal(outcomes, want.outcomes) {
		t.Errorf("outcomes %q, want %q", outcomes, want.outcomes)
	}
}

func TestAnEpisodeUnwatchedOnOneServer(t *testing.T) {
	t.Parallel()
	const first = "1x1 tvdb=1"
	otherDate, sameMicrosecond := added.Add(time.Second), added.Add(200*time.Nanosecond)
	const second = time.Second
	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"is unwatched on every other server that has it watched, and isn't played where it is unplayed": {
			servers: numbered(
				on(items(seenWatched(), "a"), episode("a", first, unwatched)),
				on(items(seenWatched(), "b"), episode("b", first, watched)),
				on(nil, episode("c", first, watched)),
				on(items(seenUnplayed(), "d"), episode("d", first, unwatched)),
			),
			want: wantedUnwatches{unwatched: []string{"b", "c"}, outcomes: []string{"a waiting"}},
		},
		"keeps waiting": {
			servers: numbered(
				on(items(stillWaiting(), "a"), episode("a", first, unwatched)),
				on(items(seenWatched(), "b"), lastPlayed(before, episode("b", first, watched))),
			),
			want: wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}},
		},
		"with nothing remembered is played again": {
			servers: numbered(on(nil, episode("a", first, unwatched)), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"when it was remembered as unplayed is played again": {
			servers: numbered(on(items(seenUnplayed(), "a"), episode("a", first, unwatched)), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"under another item ID is played again": {
			servers: numbered(on(items(seenWatched(), "old"), episode("a", first, unwatched)), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"that was added again is played again": {
			servers: numbered(on(items(seenWatched(), "a"), addedAt(&otherDate, episode("a", first, unwatched))), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"that was added again while it was waiting is played again": {
			servers: numbered(on(items(stillWaiting(), "a"), addedAt(&otherDate, episode("a", first, unwatched))), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"has the same added date when the database kept it less exactly": {
			servers: numbered(on(items(seenWatched(), "a"), addedAt(&sameMicrosecond, episode("a", first, unwatched))), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}},
		},
		"without an added date remembered is played again": {
			servers: numbered(on(items(mirror.Remembered{Watched: true, SeenWatchedAt: &lastRead}, "a"), episode("a", first, unwatched)), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"is left alone where only another server's item has its ID": {
			servers: numbered(on(nil, episode("a", first, unwatched)), on(items(seenWatched(), "a"), episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"is played again once it was played elsewhere since": {
			servers: numbered(on(items(seenWatched(), "a"), episode("a", first, unwatched)), on(nil, lastPlayed(after, episode("b", first, watched)))),
			want:    wantedUnwatches{played: []string{"a"}, outcomes: []string{"a cancelled"}},
		},
		"is played again once it was played in the same second": {
			servers: numbered(
				on(items(mirror.Remembered{Watched: true, AddedAt: &added, SeenWatchedAt: ptr(lastRead.Add(second / 2))}, "a"), episode("a", first, unwatched)),
				on(nil, lastPlayed(lastRead, episode("b", first, watched))),
			),
			want: wantedUnwatches{played: []string{"a"}, outcomes: []string{"a cancelled"}},
		},
		"is played again once the user marked it elsewhere without a date": {
			servers: numbered(on(items(stillWaiting(), "a"), episode("a", first, unwatched)), on(items(seenUnplayed(), "b"), episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}, outcomes: []string{"a cancelled"}},
		},
		"stays unwatched when the only later play is one Mirror made": {
			servers: numbered(on(items(stillWaiting(), "a"), episode("a", first, unwatched)), on(items(seenUnplayed(), "b"), mirrored(episode("b", first, watched)))),
			want:    wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}},
		},
		"where it is played again is no longer waiting": {
			servers: numbered(on(items(stillWaiting(), "a"), episode("a", first, watched)), on(items(seenUnplayed(), "b"), episode("b", first, unwatched))),
			want:    wantedUnwatches{played: []string{"b"}},
		},
		"is finished once no server has it watched": {
			servers: numbered(on(items(seenWatched(), "a"), episode("a", first, unwatched)), on(items(stillWaiting(), "b"), episode("b", first, unwatched))),
			want:    wantedUnwatches{outcomes: []string{"a finished", "b finished"}},
		},
		"and then on another only counts where it wasn't played since": {
			servers: numbered(
				on(items(stillWaiting(), "a"), episode("a", first, unwatched)),
				on(items(mirror.Remembered{Watched: true, AddedAt: &added, SeenWatchedAt: ptr(after.Add(time.Hour))}, "b"), episode("b", first, unwatched)),
				on(nil, lastPlayed(after, episode("c", first, watched))),
			),
			want: wantedUnwatches{unwatched: []string{"c"}, outcomes: []string{"a cancelled", "b waiting"}},
		},
		"is found through a server that shares no ID with it": {
			servers: numbered(
				on(items(seenWatched(), "a"), episode("a", "0x1 tvdb=1", unwatched)),
				on(nil, episode("b", "0x2 tvdb=1 tmdb=2", watched)),
				on(nil, episode("c", "0x3 tmdb=2", watched)),
			),
			want: wantedUnwatches{unwatched: []string{"b", "c"}, outcomes: []string{"a waiting"}},
		},
		"that certainly is another episode than one matched with it is skipped": {
			servers: numbered(
				on(items(seenWatched(), "a"), episode("a", "0x1 tvdb=1", unwatched)),
				on(nil, episode("b", "0x2 tvdb=1 tmdb=2", watched)),
				on(nil, episode("c", "0x3 tmdb=2 imdb=tt3", watched)),
				on(nil, episode("d", "0x4 tvdb=9 imdb=tt3", watched)),
			),
			want: wantedUnwatches{outcomes: []string{"a waiting"}, skipped: []string{"2: 0x2|" + disagreeing, "3: 0x3|" + disagreeing, "4: 0x4|" + disagreeing}},
		},
		"that can't be told from another is neither played nor unwatched": {
			servers: numbered(on(items(seenWatched(), "a"), episode("a", "0x1", unwatched)), on(nil, episode("b", "0x1", watched))),
			want:    wantedUnwatches{outcomes: []string{"a waiting"}, skipped: []string{"1: 0x1|" + special}},
		},
		"leaves its neighbours alone": {
			servers: numbered(
				on(items(seenWatched(), "a1", "a2"), episode("a1", first, unwatched), episode("a2", "1x2 tvdb=2", watched), episode("a3", "1x3", unwatched)),
				on(nil, episode("b1", first, watched), episode("b2", "1x2 tvdb=2", unwatched), episode("b3", "1x3", watched)),
			),
			want: wantedUnwatches{unwatched: []string{"b1"}, played: []string{"a3", "b2"}, outcomes: []string{"a1 waiting"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func ptr[T any](v T) *T { return &v }

func mirrored(season media.Season) media.Season {
	season.Episodes[0].Copies[0].Mirrored = true
	return season
}

func TestAnEpisodeWithSeveralCopiesIsUnwatchedOnlyOnceNoneIsWatched(t *testing.T) {
	t.Parallel()
	const first = "1x1 tvdb=1"
	elsewhere := func() mirror.Source { return on(nil, episode("b1", first, watched), episode("b2", first, watched)) }
	for name, c := range map[string]struct {
		server mirror.Source
		want   wantedUnwatches
	}{
		"one is still watched": {
			server: on(items(seenWatched(), "a1", "a2"), episode("a1", first, unwatched), episode("a2", first, watched)),
			want:   wantedUnwatches{outcomes: []string{"a1 not_counted"}},
		},
		"none is watched": {
			server: on(items(seenWatched(), "a1", "a2"), episode("a1", first, unwatched), episode("a2", first, unwatched)),
			want:   wantedUnwatches{unwatched: []string{"b1", "b2"}, outcomes: []string{"a1 waiting", "a2 waiting"}},
		},
		"the other was never watched": {
			server: on(items(seenWatched(), "a1"), episode("a1", first, unwatched), episode("a2", first, unwatched)),
			want:   wantedUnwatches{unwatched: []string{"b1", "b2"}, outcomes: []string{"a1 waiting"}},
		},
		"the watched one was played again": {
			server: on(items(stillWaiting(), "a1"), episode("a1", first, unwatched), episode("a2", first, watched)),
			want:   wantedUnwatches{outcomes: []string{"a1 not_counted"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := mirror.NewPlan(numbered(c.server, elsewhere()))

			assertUnwatches(t, plan, c.want)
			if len(c.want.unwatched) > 0 && len(plan.Shows[0].MediaSources[0].Episodes) != 1 {
				t.Errorf("changes %+v, want the copies in one", plan.Shows[0].MediaSources[0].Episodes)
			}
		})
	}
}

func TestAnItemHoldingSeveralEpisodesIsSkippedWhenAnUnwatchInvolvesIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"it was unwatched itself": {
			servers: numbered(
				on(items(seenWatched(), "file"), inOneItem("file", unwatched, 1, 2)),
				on(nil, episode("b1", "1x1 tvdb=1", watched), episode("b2", "1x2 tvdb=2", watched)),
				on(nil, episode("c1", "1x1 tvdb=1", unwatched)),
			),
			want: wantedUnwatches{outcomes: []string{"file waiting"}, skipped: []string{"1: 1x1|" + holdsSeveral}},
		},
		"one of its episodes was unwatched elsewhere": {
			servers: numbered(
				on(items(seenWatched(), "a1", "a2"), episode("a1", "1x1 tvdb=1", unwatched), episode("a2", "1x2 tvdb=2", watched)),
				on(nil, inOneItem("file", watched, 1, 2)),
				on(nil, episode("c1", "1x1 tvdb=1", watched), episode("c2", "1x2 tvdb=2", unwatched)),
			),
			want: wantedUnwatches{unwatched: []string{"c1"}, played: []string{"c2"}, outcomes: []string{"a1 waiting"}, skipped: []string{"2: 1x1|" + holdsSeveral}},
		},
		"it is unplayed and one of its episodes was unwatched elsewhere": {
			servers: numbered(
				on(items(seenWatched(), "a1", "a2"), episode("a1", "1x1 tvdb=1", unwatched), episode("a2", "1x2 tvdb=2", watched)),
				on(nil, inOneItem("file", unwatched, 1, 2)),
				on(nil, episode("c1", "1x1 tvdb=1", watched), episode("c2", "1x2 tvdb=2", watched)),
			),
			want: wantedUnwatches{unwatched: []string{"c1"}, outcomes: []string{"a1 waiting"}, skipped: []string{"2: 1x1|" + holdsSeveral}},
		},
		"one of its episodes was played since": {
			servers: numbered(
				on(items(seenWatched(), "file"), inOneItem("file", unwatched, 1, 2)),
				on(nil, episode("b1", "1x1 tvdb=1", watched), lastPlayed(after, episode("b2", "1x2 tvdb=2", watched))),
			),
			want: wantedUnwatches{played: []string{"file"}, outcomes: []string{"file cancelled"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func TestAnEpisodeSharingAFileWithAnUnwatchedOneIsNotPlayedWithIt(t *testing.T) {
	t.Parallel()
	const file = "/tv/Frieren/both.mkv"
	plan := mirror.NewPlan(numbered(
		on(items(seenWatched(), "a1"), episode("a1", "1x1 tvdb=1", unwatched, file), episode("a2", "1x2 tvdb=2", unwatched, file)),
		on(nil, episode("b1", "1x1 tvdb=1", watched), episode("b2", "1x2 tvdb=2", watched)),
	))

	assertUnwatches(t, plan, wantedUnwatches{unwatched: []string{"b1"}, outcomes: []string{"a1 waiting"}, skipped: []string{"1: 1x2|" + sharedWith}})
}

func waitingItem(about string, seenAt time.Time) mirror.Remembered {
	server := on(items(mirror.Remembered{Watched: true, AddedAt: &added, SeenWatchedAt: &seenAt}, "a"), episode("a", about, unwatched))
	plan := mirror.NewPlan(numbered(server, on(nil, episode("b", about, watched))))
	return mirror.Remembered{AddedAt: &added, SeenWatchedAt: &seenAt, Waiting: plan.Unwatches[0].Episodes}
}

func TestAnUnwatchWaitingOnAnUnavailableServerProposesNothingButKeepsTheEpisodeFromBeingPlayed(t *testing.T) {
	t.Parallel()
	const first = "1x1 tvdb=1"
	down := func() mirror.Source {
		return mirror.WaitingOn(mirror.MediaSource{}, items(waitingItem(first, lastRead), "a"))
	}
	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"watched on one and unplayed on another": {
			servers: numbered(on(nil, episode("b", first, watched)), on(nil, episode("c", first, unwatched), episode("c2", "1x2", unwatched)), down()),
			want:    wantedUnwatches{outcomes: []string{"a waiting"}, skipped: []string{"2: 1x1|" + unreadable}},
		},
		"played since": {
			servers: numbered(on(nil, lastPlayed(after, episode("b", first, watched))), on(nil, episode("c", first, unwatched)), down()),
			want:    wantedUnwatches{played: []string{"c"}, outcomes: []string{"a cancelled"}},
		},
		"unwatched on another server too": {
			servers: numbered(on(nil, episode("b", first, watched)), on(items(seenWatched(), "c"), episode("c", first, unwatched)), down()),
			want:    wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"c waiting", "a waiting"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func TestAnUnwatchWaitsForAnUnavailableServerThatHadSomethingWatched(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		remembered mirror.Remembered
		want       string
	}{
		"watched":   {seenWatched(), "a waiting"},
		"unplayed":  {seenUnplayed(), "a finished"},
		"unwatched": {stillWaiting(), "a finished"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := mirror.NewPlan(numbered(
				on(items(seenWatched(), "a"), episode("a", "1x1", unwatched)),
				on(nil, episode("b", "1x1", unwatched)),
				mirror.WaitingOn(mirror.MediaSource{}, items(c.remembered, "x")),
			))

			assertUnwatches(t, plan, wantedUnwatches{outcomes: []string{c.want}})
		})
	}
}

func TestAnUnwatchInAShowWithoutATVDBIDKeepsWaiting(t *testing.T) {
	t.Parallel()
	server := on(items(seenWatched(), "a"), episode("a", "1x1", unwatched))
	server.Shows[0].TVDBID, server.Shows[0].NoTVDBIDReason = 0, "No TVDB ID found"

	plan := mirror.NewPlan(numbered(server, on(nil, episode("b", "1x1", watched))))

	assertUnwatches(t, plan, wantedUnwatches{outcomes: []string{"a waiting"}})
}

func TestTheReportSaysWhyAnItemsStartingPointIsNew(t *testing.T) {
	t.Parallel()
	other := added.Add(time.Hour)
	server := on(items(seenWatched(), "moved", "undated"), addedAt(&other, episode("moved", "1x1", unwatched)), episode("undated", "1x2", unwatched), episode("new", "1x3", unwatched), episode("unplayed", "1x4", unwatched))
	server.Shows[0].Seasons[1].Episodes[0].Copies[0].AddedAt = nil

	plan := mirror.NewPlan(numbered(server, on(nil, episode("b1", "1x1", watched), episode("b3", "1x3", watched))))

	var got []string
	for _, s := range plan.Report.NewStarts {
		got = append(got, fmt.Sprintf("%d: %dx%d %s", s.MediaSourceID, s.Season, *s.Number, s.Reason))
	}
	want := []string{"1: 1x1 Its added date changed", "1: 1x2 The server gave no added date", "1: 1x3 Nothing was remembered about it"}
	if !slices.Equal(got, want) {
		t.Errorf("new starts %q, want %q", got, want)
	}
}

func (d direction) remembering(source mirror.Source) mirror.Source {
	source.CanCopyFrom, source.CanCopyTo = d.from, d.to
	return source
}

func TestAnUnwatchIsNeverProposedOnAServerThatCannotBeCopiedToNorFromOneThatCannotBeCopiedFrom(t *testing.T) {
	t.Parallel()
	const first = "1x1 tvdb=1"
	unwatchedOnA := func() mirror.Source { return on(items(seenWatched(), "a"), episode("a", first, unwatched)) }
	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"from and to servers that allow it": {
			servers: numbered(copyFrom.remembering(unwatchedOnA()), copyTo.remembering(on(nil, episode("b", first, watched))), copyTo.remembering(on(nil, episode("c", first, unwatched)))),
			want:    wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}},
		},
		"watched on one that can't be copied to": {
			servers: numbered(unwatchedOnA(), copyFrom.remembering(on(nil, episode("b", first, watched))), on(nil, episode("c", first, unwatched))),
			want:    wantedUnwatches{outcomes: []string{"a waiting"}},
		},
		"unwatched on one that can't be copied from": {
			servers: numbered(copyTo.remembering(unwatchedOnA()), on(nil, episode("b", first, watched))),
			want:    wantedUnwatches{played: []string{"a"}},
		},
		"played since on one that can't be copied from": {
			servers: numbered(unwatchedOnA(), copyTo.remembering(on(nil, lastPlayed(after, episode("b", first, watched))))),
			want:    wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}},
		},
		"played without a date on one that can't be copied from": {
			servers: numbered(unwatchedOnA(), copyTo.remembering(on(items(seenUnplayed(), "b"), episode("b", first, watched))), on(nil, episode("c", first, unwatched))),
			want:    wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func TestAnUnwatchInAFileTheServersListDifferentlyIsSkippedAndNothingInItIsPlayed(t *testing.T) {
	t.Parallel()
	const f = "/tv/Frieren/Season 1/f.mkv"
	perEpisode := func(server string, firstPlayed, secondPlayed bool) []media.Season {
		return []media.Season{episode(server+"1", "1x5 tvdb=5", firstPlayed, f), episode(server+"2", "1x6 tvdb=6", secondPlayed, f)}
	}
	whole := func(item string, played bool) []media.Season { return several(item, played, f, "2x1") }
	for name, c := range map[string]struct {
		servers []mirror.Source
		want    wantedUnwatches
	}{
		"one of its episodes": {
			servers: numbered(on(items(seenWatched(), "a1", "a2"), perEpisode("a", unwatched, watched)...), on(nil, whole("j", watched)...), on(nil, whole("k", unwatched)...)),
			want:    wantedUnwatches{outcomes: []string{"a1 waiting"}, skipped: []string{"1: 1x5|" + holdsSeveral, "2: 2x1|" + holdsSeveral, "3: 2x1|" + holdsSeveral}},
		},
		"the item holding it whole": {
			servers: numbered(on(items(seenWatched(), "j"), whole("j", unwatched)...), on(nil, perEpisode("a", watched, watched)...), on(nil, perEpisode("b", unwatched, unwatched)...)),
			want: wantedUnwatches{outcomes: []string{"j waiting"}, skipped: []string{
				"1: 2x1|" + holdsSeveral, "2: 1x5|" + holdsSeveral, "2: 1x6|" + holdsSeveral, "3: 1x5|" + holdsSeveral, "3: 1x6|" + holdsSeveral,
			}},
		},
		"played whole since": {
			servers: numbered(on(items(seenWatched(), "a1", "a2"), perEpisode("a", unwatched, unwatched)...), on(nil, lastPlayed(after, whole("j", watched)[0]))),
			want:    wantedUnwatches{played: []string{"a1", "a2"}, outcomes: []string{"a1 cancelled", "a2 cancelled"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertUnwatches(t, mirror.NewPlan(c.servers), c.want)
		})
	}
}

func BenchmarkUnwatchingALongShow(b *testing.B) {
	first, second := media.Season{Number: 1}, media.Season{Number: 1}
	remembered := map[string]mirror.Remembered{}
	for n := range 1500 {
		about := fmt.Sprintf("1x%d tvdb=%d", n+1, n+1)
		id := fmt.Sprintf("a%d", n)
		remembered[id] = seenWatched()
		first.Episodes = append(first.Episodes, episode(id, about, unwatched).Episodes...)
		second.Episodes = append(second.Episodes, episode(fmt.Sprintf("b%d", n), about, watched).Episodes...)
	}
	servers := numbered(on(remembered, first), on(nil, second))
	for b.Loop() {
		if got := len(mirror.NewPlan(servers).Unwatches); got != 1500 {
			b.Fatalf("%d unwatches, want 1500", got)
		}
	}
}
