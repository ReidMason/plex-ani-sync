package mirror_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

// several is one item holding the Episodes it is given, as Jellyfin lists a file with more than one.
func several(item string, played bool, file string, abouts ...string) []media.Season {
	var out []media.Season
	for _, about := range abouts {
		out = append(out, episode(item, about, played, file))
	}
	return out
}

func TestAFileHoldingSeveralEpisodesIsComparedAsAWhole(t *testing.T) {
	t.Parallel()
	const (
		f, g, h = "/tv/Frieren/Season 1/f.mkv", "/tv/Frieren/Season 1/g.mkv", "/tv/Frieren/Season 1/h.mkv"
		otherF  = "/tv4k/Frieren/Season 1/f.mkv"
	)
	both := []string{"1x5 tvdb=5", "1x6 tvdb=6"}
	perEpisode := func(firstPlayed, secondPlayed bool, abouts ...string) []media.Season {
		return []media.Season{episode("a1", abouts[0], firstPlayed, f), episode("a2", abouts[1], secondPlayed, f)}
	}
	for name, c := range map[string]struct {
		servers           [][]media.Season
		proposed, skipped []string
	}{
		"played as one item, every episode is proposed": {
			servers:  [][]media.Season{several("j", watched, f, "1x5 tvdb=5", "1x6"), perEpisode(unwatched, unwatched, both...)},
			proposed: []string{"a1", "a2"},
		},
		"played as one item that is numbered differently": {
			servers:  [][]media.Season{several("j", watched, f, "2x1", "2x2"), perEpisode(unwatched, unwatched, both...)},
			proposed: []string{"a1", "a2"},
		},
		"played as one item that only knows the first number": {
			servers:  [][]media.Season{several("j", watched, f, "1x5"), perEpisode(unwatched, unwatched, "1x5", "1x6")},
			proposed: []string{"a1", "a2"},
		},
		"played as one item that only knows the first ID": {
			servers:  [][]media.Season{several("j", watched, f, "2x1 tvdb=5"), perEpisode(unwatched, unwatched, both...)},
			proposed: []string{"a1", "a2"},
		},
		"played as one item with a wrong ID": {
			servers:  [][]media.Season{several("j", watched, f, "1x5 tvdb=99", "1x6"), perEpisode(unwatched, unwatched, both...)},
			proposed: []string{"a1", "a2"},
		},
		"played as one item without a number": {
			servers:  [][]media.Season{several("j", watched, f, "1x?"), perEpisode(unwatched, unwatched, both...)},
			proposed: []string{"a1", "a2"},
		},
		"specials without an ID": {
			servers:  [][]media.Season{several("j", watched, f, "0x9"), perEpisode(unwatched, unwatched, "0x1", "0x2")},
			proposed: []string{"a1", "a2"},
		},
		"listed per episode, the one item is proposed once all are watched": {
			servers:  [][]media.Season{several("j", unwatched, f, "1x5 tvdb=5", "1x6"), perEpisode(watched, watched, both...)},
			proposed: []string{"j"},
		},
		"all watched, numbered differently": {
			servers:  [][]media.Season{several("j", unwatched, f, "2x1", "2x2"), perEpisode(watched, watched, both...)},
			proposed: []string{"j"},
		},
		"all watched, and only the first is known": {
			servers:  [][]media.Season{several("j", unwatched, f, "1x5 tvdb=5"), perEpisode(watched, watched, both...)},
			proposed: []string{"j"},
		},
		"only the first is watched": {
			servers: [][]media.Season{several("j", unwatched, f, "1x5 tvdb=5", "1x6"), perEpisode(watched, unwatched, both...)},
		},
		"only the first is watched, and it is the only one known": {
			servers: [][]media.Season{several("j", unwatched, f, "1x5 tvdb=5"), perEpisode(watched, unwatched, both...)},
		},
		"only the second is watched, and only the first is known": {
			servers: [][]media.Season{several("j", unwatched, f, "1x5 tvdb=5"), perEpisode(unwatched, watched, both...)},
		},
		"only one is watched, numbered so that it looks like another": {
			servers: [][]media.Season{several("j", unwatched, f, "1x6", "1x7"), perEpisode(unwatched, watched, "1x5", "1x6")},
		},
		"swapped IDs don't say which is which, so both are needed": {
			servers: [][]media.Season{{episode("b1", "1x5 tvdb=6", unwatched, f), episode("b2", "1x6 tvdb=5", unwatched, f)}, perEpisode(watched, unwatched, both...)},
		},
		"partly played where it is listed per episode": {
			servers: [][]media.Season{several("j", watched, f, "1x5"), perEpisode(watched, unwatched, both...)},
			skipped: []string{"2: 1x6|" + playedFile},
		},
		"the rest is watched on a server with files of their own": {
			servers: [][]media.Season{
				several("j", unwatched, f, "1x5 tvdb=5"), perEpisode(watched, unwatched, both...), {episode("c", "1x6 tvdb=6", watched, h)},
			},
			proposed: []string{"j"},
			skipped:  []string{"2: 1x6|" + playedFile},
		},
		"an item known to hold less than its file is not marked through another server that has only that part": {
			servers: [][]media.Season{
				several("j", unwatched, f, "1x5 tvdb=5"), perEpisode(unwatched, unwatched, both...), {episode("c", "1x5 tvdb=5", watched, h)},
			},
		},
		"two items that know only the first wait for what a third server says is in the file": {
			servers: [][]media.Season{
				several("j", unwatched, f, "1x5"), several("k", unwatched, f, "1x5"), perEpisode(watched, unwatched, "1x5", "1x6"),
			},
		},
		"another server in files of its own has everything": {
			servers: [][]media.Season{
				several("j", unwatched, f, "2x1"), perEpisode(unwatched, unwatched, both...),
				{episode("c1", "1x5 tvdb=5", watched, g), episode("c2", "1x6 tvdb=6", watched, h)},
			},
			proposed: []string{"a1", "a2", "j"},
		},
		"another server's episodes are in doubt": {
			servers: [][]media.Season{
				several("j", unwatched, f, "1x5 tvdb=5"), perEpisode(unwatched, unwatched, both...),
				{episode("c1", "1x5 tvdb=5", watched, g), episode("c2", "1x6 tvdb=7", watched, h)},
			},
			skipped: []string{"1: 1x5|" + sharedFile, "2: 1x5|" + sharedFile, "2: 1x6|" + conflicting},
		},
		"all three servers list it in their own way": {
			servers: [][]media.Season{
				{episode("b", "0x6", unwatched, f)}, several("c", unwatched, f, "0x1", "0x2"), {episode("a", "0x5", watched, f)},
			},
			proposed: []string{"b", "c"},
		},
		"two servers listing it alike with IDs that disagree": {
			servers: [][]media.Season{
				{episode("b1", "0x1 tvdb=1", unwatched, f), episode("b2", "0x2 tvdb=2", unwatched, f)}, perEpisode(watched, watched, "0x1 tvdb=8", "0x2 tvdb=9"),
			},
			proposed: []string{"b1", "b2"},
		},
		"a part is never matched with an episode in another file": {
			servers: [][]media.Season{
				append(several("j", unwatched, f, "2x1", "2x2"), episode("k", "1x5", unwatched, g)), perEpisode(watched, watched, "1x5", "1x6"),
			},
			proposed: []string{"j"},
		},
		"a part has an episode of its own that the whole doesn't mention": {
			servers: [][]media.Season{
				append(several("j", unwatched, f, "1x5 tvdb=5"), episode("k", "1x6 tvdb=6", unwatched, g)), perEpisode(unwatched, watched, both...),
			},
			proposed: []string{"k"},
		},
		"a copy of one of them is played": {
			servers: [][]media.Season{
				several("j", unwatched, f, "1x5", "1x6"), append(perEpisode(unwatched, watched, both...), episode("a3", "1x5 tvdb=5", watched, g)),
			},
			proposed: []string{"j"},
		},
		"a name that fits two files": {
			servers: [][]media.Season{
				append(several("j", watched, f, "2x1", "2x2"), episode("k", "2x3", unwatched, otherF)), perEpisode(unwatched, unwatched, both...),
			},
		},
		"an item that only knows the first can have been played in a version of its own": {
			servers: [][]media.Season{
				{episode("j", "1x5 tvdb=5", watched, f, g)}, perEpisode(unwatched, unwatched, both...),
			},
		},
		"an item that only knows the first, with two versions that both hold all": {
			servers: [][]media.Season{
				{episode("j", "1x5 tvdb=5", watched, f, g)}, {episode("a1", both[0], unwatched, f, g), episode("a2", both[1], unwatched, f, g)},
			},
			proposed: []string{"a1", "a2"},
		},
		"versions that are different episodes on the other server": {
			servers: [][]media.Season{
				{episode("j", "2x1", watched, f, g), episode("j", "2x2", watched, f, g)}, append(perEpisode(unwatched, unwatched, both...), episode("a3", "1x7 tvdb=7", unwatched, g)),
			},
		},
		"an item with the same wrong ID as the file's is told apart by its own file": {
			servers: [][]media.Season{
				append(several("j", unwatched, f, "1x12 tvdb=2", "1x13"), episode("k", "1x11 tvdb=2", unwatched, g)),
				{episode("a1", "1x1 tvdb=1", unwatched, g), episode("a2", "1x2 tvdb=2", watched, f)},
			},
			proposed: []string{"j"},
		},
		"the same item listed in two libraries counts once": {
			servers: [][]media.Season{
				append(several("j", unwatched, f, "1x5", "1x6"), several("k", unwatched, f, "1x5", "1x6")...), perEpisode(watched, watched, both...),
			},
			proposed: []string{"j", "k"},
		},
		"it is in doubt when every link goes through an ID that disagrees": {
			servers: [][]media.Season{
				several("j", unwatched, f, "1x5 tvdb=8"), perEpisode(unwatched, unwatched, both...),
				{episode("c1", "1x5 tvdb=5", watched, g), episode("c2", "1x6 tvdb=6", watched, h)},
			},
			proposed: []string{"a1", "a2"},
			skipped:  []string{"1: 1x5|IDs disagree"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertPlanInAnyOrder(t, c.servers, c.proposed, c.skipped)
		})
	}
}

func TestTheOneItemOfAFileTakesTheLatestPlayInIt(t *testing.T) {
	t.Parallel()
	const f = "/tv/S1/f.mkv"
	for name, servers := range map[string][][]media.Season{
		"from each episode": {{episode("j", "2x1", unwatched, f)}, {playedOn(3, episode("a", "1x5", watched, f)), playedOn(9, episode("b", "1x6", watched, f))}},
		"to each episode":   {{episode("j", "1x5", unwatched, f), episode("k", "1x6", unwatched, f)}, {playedOn(9, episode("a", "2x1", watched, f))}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, e := range mirror.NewPlan(pool(servers...)).Shows[0].MediaSources[0].Episodes {
				if last := e.Details[e.ItemIDs[0]].LastPlayedAt; last == nil || last.Day() != 9 {
					t.Errorf("%v last played %v, want day 9", e.ItemIDs, last)
				}
			}
		})
	}
}

func TestPlexEpisodesMatchedAsAWholeAreStillMarkedTogether(t *testing.T) {
	t.Parallel()
	const f = "/tv/S1/f.mkv"
	plan := mirror.NewPlan(pool(
		[]media.Season{episode("j", "2x1", watched, f)},
		[]media.Season{episode("a", "1x5", unwatched, f), episode("b", "1x6", unwatched, f)},
	))

	var shared []string
	for _, e := range plan.Shows[0].MediaSources[0].Episodes {
		shared = append(shared, fmt.Sprintf("%d %v", e.SharedFile, e.Details[e.ItemIDs[0]].SharesFileWith))
	}
	if !slices.Equal(shared, []string{"1 [b]", "1 [a]"}) {
		t.Errorf("shared files %q", shared)
	}
}
