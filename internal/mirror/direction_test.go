package mirror_test

import (
	"slices"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

type direction struct{ from, to bool }

var (
	bothWays = direction{from: true, to: true}
	copyFrom = direction{from: true}
	copyTo   = direction{to: true}
)

func (d direction) server(seasons ...media.Season) mirror.Source {
	source := pool(seasons)[0]
	source.CanCopyFrom, source.CanCopyTo = d.from, d.to
	return source
}

func directed(servers ...mirror.Source) []mirror.Source {
	for i := range servers {
		servers[i].MediaSource.ID = int64(i + 1)
	}
	return servers
}

func TestWhatEachDirectionProposesAndSkips(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		servers           []mirror.Source
		proposed, skipped []string
	}{
		"only servers that can be copied to are changed": {
			servers: directed(
				copyFrom.server(episode("a", "1x1", watched)), copyFrom.server(episode("b", "1x1", unwatched)),
				copyTo.server(episode("c", "1x1", unwatched)), bothWays.server(episode("d", "1x1", unwatched)),
			),
			proposed: []string{"c", "d"},
		},
		"watched only where it can't be copied from": {
			servers: directed(copyTo.server(episode("a", "1x1", watched)), bothWays.server(episode("b", "1x1", unwatched)), copyFrom.server(episode("c", "1x1", unwatched))),
		},
		"played already where it is copied to": {
			servers: directed(copyFrom.server(episode("a", "1x1", watched)), copyTo.server(episode("b", "1x1", watched), episode("c", "1x1", unwatched))),
		},
		"another copy played where it is only copied to": {
			servers:  directed(copyTo.server(episode("a", "1x1", watched)), copyTo.server(episode("b", "1x1", unwatched)), copyFrom.server(episode("c", "1x1", watched))),
			proposed: []string{"b"},
		},
		"a doubt about a server that can't be changed": {
			servers: directed(copyFrom.server(episode("a", "0x1", watched)), copyFrom.server(episode("b", "0x1", unwatched)), copyTo.server(episode("c", "0x1", unwatched))),
			skipped: []string{"3: 0x1|" + special},
		},
		"a doubt about what is watched only where it can't be copied from": {
			servers: directed(copyTo.server(episode("a", "0x1", watched)), bothWays.server(episode("b", "0x1", unwatched))),
		},
		"linked through an unplayed server that can't be changed": {
			servers:  directed(copyFrom.server(episode("a", "1x5 tvdb=1", watched)), copyFrom.server(episode("b", "1x6 tvdb=1 tmdb=1", unwatched)), copyTo.server(episode("c", "1x7 tmdb=1", unwatched))),
			proposed: []string{"c"},
		},
		"linked through a played server that can't be copied from": {
			servers:  directed(copyFrom.server(episode("a", "1x5 tvdb=1", watched)), copyTo.server(episode("b", "1x6 tvdb=1 tmdb=1", watched)), copyTo.server(episode("c", "1x7 tmdb=1", unwatched))),
			proposed: []string{"c"},
		},
		"linked through a played server to what is another episode": {
			servers: directed(
				copyFrom.server(episode("a", "1x5 tvdb=1 imdb=1", watched)), copyTo.server(episode("b", "1x6 tvdb=1 tmdb=1", watched)),
				copyTo.server(episode("c", "1x7 tmdb=1 imdb=2", unwatched)),
			),
			skipped: []string{"3: 1x7|" + conflicting},
		},
		"numbered differently only by a server that is copied to": {
			servers: directed(
				copyFrom.server(episode("a1", "1x1 tvdb=1", watched), episode("a2", "1x2", watched)),
				copyTo.server(episode("b1", "1x3 tvdb=1", watched), episode("b2", "1x2", unwatched)),
			),
			skipped: []string{"2: 1x2|" + numbering},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assertPlan(t, mirror.NewPlan(c.servers), c.proposed, c.skipped)
		})
	}
}

func TestPlayDatesOnlyComeFromServersThatCanBeCopiedFrom(t *testing.T) {
	t.Parallel()
	for name, servers := range map[string][]mirror.Source{
		"a later play where it is only copied to": directed(
			copyFrom.server(playedOn(3, episode("a", "1x1", watched))), copyTo.server(playedOn(9, episode("b", "1x1", watched))), copyTo.server(episode("c", "1x1", unwatched)),
		),
		"through a server played later that it is only copied to": directed(
			copyFrom.server(playedOn(3, episode("a", "1x5 tvdb=1", watched))), copyTo.server(playedOn(9, episode("b", "1x6 tvdb=1 tmdb=1", watched))),
			copyTo.server(episode("c", "1x7 tmdb=1", unwatched)),
		),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			plan := mirror.NewPlan(servers)

			if !slices.Equal(proposedItems(plan), []string{"c"}) {
				t.Fatalf("plan %+v", plan)
			}
			if last := plan.Shows[0].MediaSources[0].Episodes[0].Details["c"].LastPlayedAt; last == nil || last.Day() != 3 {
				t.Errorf("last played %v, want day 3", last)
			}
		})
	}
}

func TestAShowWithoutAnIDIsOnlySkippedWhereItCouldHaveChangedAnotherServer(t *testing.T) {
	t.Parallel()
	const reason = "no ID"
	for name, c := range map[string]struct {
		directions []direction
		wantOn     []int64
	}{
		"both ways":                {[]direction{bothWays, bothWays}, []int64{1, 2}},
		"copied across":            {[]direction{copyFrom, copyTo}, []int64{1}},
		"the only one to copy to":  {[]direction{bothWays, copyFrom}, []int64{2}},
		"several to copy to":       {[]direction{copyTo, bothWays, copyTo}, []int64{2}},
		"one that can't be copied": {[]direction{copyTo, copyFrom, copyFrom}, []int64{2, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var servers []mirror.Source
			for _, d := range c.directions {
				source := d.server(episode("a", "1x1", watched))
				source.Shows[0].TVDBID, source.Shows[0].NoTVDBIDReason = 0, reason
				servers = append(servers, source)
			}

			plan := mirror.NewPlan(directed(servers...))

			var got []int64
			for _, s := range plan.Skipped {
				got = append(got, s.MediaSource.ID)
			}
			if !slices.Equal(got, c.wantOn) || len(plan.Report.SkippedShows) != len(c.wantOn) {
				t.Errorf("skipped on %v, want %v", got, c.wantOn)
			}
		})
	}
}
