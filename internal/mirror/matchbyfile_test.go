package mirror_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

func TestMatchingAWatchedEpisodeWithAnUnplayedOneByTheirFile(t *testing.T) {
	t.Parallel()
	const file = "/tv/Frieren/Season 1/01.mkv"
	for name, c := range map[string]struct {
		watched, unplayed string
		onA, onB          string
		skipped           string
		isMatch           bool
	}{
		"no IDs and another number":            {watched: "1x13", unplayed: "2x1", onA: file, onB: file, isMatch: true},
		"no provider in common":                {watched: "1x13 tvdb=1", unplayed: "2x1 tmdb=1", onA: file, onB: file, isMatch: true},
		"specials without an ID":               {watched: "0x1", unplayed: "0x1", onA: file, onB: file, isMatch: true},
		"specials at another number":           {watched: "0x1", unplayed: "0x4", onA: file, onB: file, isMatch: true},
		"a special that is an episode":         {watched: "0x1", unplayed: "1x5", onA: file, onB: file, isMatch: true},
		"unnumbered":                           {watched: "1x?", unplayed: "1x?", onA: file, onB: file, isMatch: true},
		"IDs that disagree":                    {watched: "1x1 tvdb=1", unplayed: "1x1 tvdb=2", onA: file, onB: file, isMatch: true},
		"IDs that disagree only in part":       {watched: "1x1 tvdb=1 tmdb=1", unplayed: "1x2 tvdb=1 tmdb=2", onA: file, onB: file, isMatch: true},
		"IDs and numbers that disagree":        {watched: "1x1 tvdb=1", unplayed: "1x2 tvdb=2", onA: file, onB: file, isMatch: true},
		"another root folder":                  {watched: "1x13", unplayed: "2x1", onA: file, onB: "/mnt/media/anime/Frieren/Season 1/01.mkv", isMatch: true},
		"only the folder directly above":       {watched: "1x13", unplayed: "2x1", onA: file, onB: "Season 1/01.mkv", isMatch: true},
		"a Windows server":                     {watched: "1x13", unplayed: "2x1", onA: file, onB: `D:\Anime\Frieren\Season 1\01.mkv`, isMatch: true},
		"a Windows share":                      {watched: "1x13", unplayed: "2x1", onA: `D:\Frieren\Season 1\01.mkv`, onB: `\\nas\tv\Season 1\01.mkv`, isMatch: true},
		"another folder":                       {watched: "1x13", unplayed: "2x1", onA: file, onB: "/tv/Frieren/Season 2/01.mkv"},
		"another name":                         {watched: "1x13", unplayed: "2x1", onA: file, onB: "/tv/Frieren/Season 1/01.mp4"},
		"another case in the name":             {watched: "1x13", unplayed: "2x1", onA: file, onB: "/tv/Frieren/Season 1/01.MKV"},
		"another case in the folder":           {watched: "1x13", unplayed: "2x1", onA: file, onB: "/tv/Frieren/season 1/01.mkv"},
		"no folder on either":                  {watched: "1x13", unplayed: "2x1", onA: "01.mkv", onB: "01.mkv"},
		"no folder below the root":             {watched: "1x13", unplayed: "2x1", onA: "/01.mkv", onB: "/01.mkv"},
		"no folder below a drive":              {watched: "1x13", unplayed: "2x1", onA: `D:\01.mkv`, onB: `D:\01.mkv`},
		"no folder, but the same ID":           {watched: "1x13 tvdb=1", unplayed: "2x1 tvdb=1", onA: "/01.mkv", onB: "/01.mkv", isMatch: true},
		"no path, but the same ID":             {watched: "1x13 tvdb=1", unplayed: "2x1 tvdb=1", onA: file, isMatch: true},
		"no path, but the same number":         {watched: "1x1", unplayed: "1x1", onB: file, isMatch: true},
		"different files with the same ID":     {watched: "1x13 tvdb=1", unplayed: "2x1 tvdb=1", onA: file, onB: "/tv/Frieren/Season 2/01.mkv", isMatch: true},
		"different files with the same number": {watched: "1x1", unplayed: "1x1", onA: file, onB: "/tv/Frieren/S1/01.mkv", isMatch: true},
		"different files and IDs":              {watched: "1x1 tvdb=1", unplayed: "1x1 tvdb=2", onA: file, onB: "/tv/Frieren/S1/01.mkv", skipped: "2: 1x1|" + conflicting},
		"specials in different files":          {watched: "0x1", unplayed: "0x1", onA: file, onB: "/tv/Frieren/S1/01.mkv", skipped: "2: 0x1|" + special},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var proposed, skipped []string
			if c.isMatch {
				proposed = []string{"b"}
			}
			if c.skipped != "" {
				skipped = []string{c.skipped}
			}

			plan := mirror.NewPlan(pool([]media.Season{episode("a", c.watched, watched, c.onA)}, []media.Season{episode("b", c.unplayed, unwatched, c.onB)}))

			assertPlan(t, plan, proposed, skipped)
		})
	}
}

func TestMatchingAWholeShowByItsFiles(t *testing.T) {
	t.Parallel()
	const (
		f, g, h    = "/tv/Frieren/Season 1/f.mkv", "/tv/Frieren/Season 1/g.mkv", "/tv/Frieren/Season 1/h.mkv"
		otherRootF = "/tv4k/Frieren/Season 1/f.mkv"
	)
	for name, c := range map[string]struct {
		servers           [][]media.Season
		proposed, skipped []string
	}{
		"an ID of an episode in another file is not followed": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=2", watched, f)},
				{episode("b1", "1x1 tvdb=1", unwatched, f), episode("b2", "1x2 tvdb=2", unwatched, g)},
			},
			proposed: []string{"b1"},
		},
		"an ID of a watched episode in another file does not make this one watched": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", unwatched, f), episode("a2", "1x2 tvdb=2", watched, g)},
				{episode("b", "1x1 tvdb=2", unwatched, f)},
			},
		},
		"a file there decides even when the episode's own file is not on the other server": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", watched, h), episode("a2", "1x2 tvdb=2", unwatched, f)},
				{episode("b", "1x2 tvdb=1", unwatched, f)},
			},
		},
		"a number of an episode in another file is not followed": {
			servers: [][]media.Season{
				{episode("a", "1x1", watched, f)},
				{episode("b1", "1x2", unwatched, f), episode("b2", "1x1", unwatched, g)},
			},
			proposed: []string{"b1"},
		},
		"every episode is found when the servers number them in reverse": {
			servers: [][]media.Season{
				{episode("a1", "1x1", watched, f), episode("a2", "1x2", unwatched, g), episode("a3", "1x3", watched, h)},
				{episode("b1", "1x3", unwatched, f), episode("b2", "1x2", unwatched, g), episode("b3", "1x1", unwatched, h)},
			},
			proposed: []string{"b1", "b3"},
		},
		"two episodes given the same ID are told apart by their files": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", watched, f), episode("a2", "1x2 tvdb=1", unwatched, g)},
				{episode("b1", "1x1 tvdb=1", unwatched, f), episode("b2", "1x2 tvdb=1", unwatched, g)},
			},
			proposed: []string{"b1"},
		},
		"a played episode with the same wrong ID does not hide one that isn't played": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", watched, f), episode("a2", "1x2 tvdb=1", unwatched, g)},
				{episode("b1", "1x1 tvdb=1", watched, f), episode("b2", "1x2 tvdb=2", watched, g)},
			},
			proposed: []string{"a2"},
		},
		"an episode is in doubt when it is only linked to another file's through a wrong ID": {
			servers: [][]media.Season{
				{episode("a1", "1x1", unwatched, f), episode("a2", "1x2 tvdb=1", unwatched, h)},
				{episode("b1", "1x1 tvdb=9", watched, f)},
				{episode("c1", "1x1 tvdb=1", unwatched, f)},
			},
			proposed: []string{"a1", "c1"},
		},
		"a name that fits two files on one server is not used": {
			servers: [][]media.Season{
				{episode("a", "1x13", watched, f)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "2x2", unwatched, otherRootF)},
			},
		},
		"a name that fits two files is not used for those either": {
			servers: [][]media.Season{
				{episode("a1", "1x13", watched, f), episode("a2", "1x14", unwatched, otherRootF)},
				{episode("b", "2x1", unwatched, f)},
			},
		},
		"episodes whose name fits two files are still matched by ID": {
			servers: [][]media.Season{
				{episode("a", "1x13 tvdb=14", watched, f)},
				{episode("b1", "2x1 tvdb=13", unwatched, f), episode("b2", "2x2 tvdb=14", unwatched, otherRootF)},
			},
			proposed: []string{"b2"},
		},
		"a name that fits two files on one server is still used between the others": {
			servers: [][]media.Season{
				{episode("a", "1x13", watched, f)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "2x2", unwatched, otherRootF)},
				{episode("c", "3x1", unwatched, f)},
			},
			proposed: []string{"c"},
		},
		"the same name in two season folders is two files": {
			servers: [][]media.Season{
				{episode("a1", "1x1", watched, "/tv/Season 1/01.mkv"), episode("a2", "2x1", unwatched, "/tv/Season 2/01.mkv")},
				{episode("b1", "1x1", unwatched, "/tv/Season 1/01.mkv"), episode("b2", "1x13", unwatched, "/tv/Season 2/01.mkv")},
			},
			proposed: []string{"b1"},
		},
		"one shared version is enough": {
			servers: [][]media.Season{
				{episode("a", "1x13", watched, g, f)},
				{episode("b", "2x1", unwatched, h, f)},
			},
			proposed: []string{"b"},
		},
		"versions listed apart on another server are all matched when they are copies": {
			servers: [][]media.Season{
				{episode("a", "1x13", watched, f, g)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "2x1", unwatched, g)},
			},
			proposed: []string{"b1", "b2"},
		},
		"versions that are different episodes on another server are not used": {
			servers: [][]media.Season{
				{episode("a", "0x1", watched, f, g)},
				{episode("b1", "0x1", unwatched, f), episode("b2", "0x2", unwatched, g)},
			},
			skipped: []string{"2: 0x1|" + special},
		},
		"versions that are different episodes elsewhere leave the one with the same ID": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched, f, g)},
				{episode("b1", "1x1 tvdb=1", unwatched, f), episode("b2", "0x1 tvdb=9", unwatched, g)},
			},
			proposed: []string{"b1"},
		},
		"a special is not marked through a server that lists it as a version of another": {
			servers: [][]media.Season{
				{episode("a", "0x1", unwatched, f, g)},
				{episode("b1", "0x1", watched, f), episode("b2", "0x1", unwatched, g)},
			},
			skipped: []string{"1: 0x1|" + special},
		},
		"one file under two items is one file, and both are marked": {
			servers: [][]media.Season{
				{episode("a", "0x3", watched, f)},
				{episode("b1", "0x1", unwatched, f), episode("b2", "0x1", unwatched, f)},
			},
			proposed: []string{"b1", "b2"},
		},
		"one file under two items is up to date when either is played": {
			servers: [][]media.Season{
				{episode("a", "0x3", unwatched, f)},
				{episode("b1", "0x1", watched, f), episode("b2", "0x1", unwatched, f)},
			},
			proposed: []string{"a"},
		},
		"a copy in a file only one server has still counts": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", unwatched, f), episode("a2", "1x1 tvdb=1", watched, g)},
				{episode("b", "2x1", unwatched, f)},
			},
			proposed: []string{"b"},
		},
		"a copy in a file only one server has is marked too": {
			servers: [][]media.Season{
				{episode("a", "2x1", watched, f)},
				{episode("b1", "1x1 tvdb=1", unwatched, f), episode("b2", "1x1 tvdb=1", unwatched, g)},
			},
			proposed: []string{"b1", "b2"},
		},
		"copies that only share a number are matched as they are without files": {
			servers: [][]media.Season{
				{episode("a1", "1x1", unwatched, f), episode("a2", "1x1", watched, g)},
				{episode("b1", "1x1", unwatched, f), episode("b2", "0x1", unwatched, h)},
			},
			proposed: []string{"b1"},
		},
		"an episode with the number of two different ones is not guessed": {
			servers: [][]media.Season{
				{episode("a1", "1x1", watched, f)},
				{episode("b1", "1x2", unwatched, f), episode("b2", "1x1", unwatched, g)},
				{episode("c", "1x1", unwatched, h)},
			},
			proposed: []string{"b1"},
			skipped:  []string{"3: 1x1|" + ambiguous},
		},
		"a server holding neither file is matched through IDs of one that has both": {
			servers: [][]media.Season{
				{episode("a", "0x1", watched, f)},
				{episode("b", "0x2 tvdb=5", unwatched, f)},
				{episode("c", "0x3 tvdb=5", unwatched, h)},
			},
			proposed: []string{"b", "c"},
		},
		"an episode is in doubt when its file's other holder is only known from IDs that disagree with its own": {
			servers: [][]media.Season{
				{episode("a", "1x5 tvdb=5", watched, f)},
				{episode("b", "1x5 tvdb=5", unwatched, g)},
				{episode("c", "1x6 tvdb=6", unwatched, g)},
			},
			proposed: []string{"b"},
			skipped:  []string{"3: 1x6|" + conflicting},
		},
		"a file holding several episodes is matched by number": {
			servers: [][]media.Season{
				{episode("a", "1x5", watched, f), episode("a", "1x6", watched, f)},
				{episode("b1", "1x5", unwatched, f), episode("b2", "1x6", unwatched, f), episode("b3", "1x7", unwatched, g)},
			},
			proposed: []string{"b1", "b2"},
		},
		"a file holding several episodes is not matched as a whole when one server only knows the first": {
			servers: [][]media.Season{
				{episode("a", "1x5", watched, f)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "2x2", unwatched, f)},
			},
		},
		"a file holding several episodes on one server is not used between the others": {
			servers: [][]media.Season{
				{episode("a", "0x5", watched, f)},
				{episode("b", "0x6", unwatched, f)},
				{episode("c", "0x1", unwatched, f), episode("c", "0x2", unwatched, f)},
			},
		},
		"a file holding several episodes does not rule out an ID": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", watched, f), episode("a2", "1x2 tvdb=2", watched, f)},
				{episode("b1", "2x1 tvdb=1", unwatched, f), episode("b2", "2x2 tvdb=2", unwatched, g)},
			},
			proposed: []string{"b1", "b2"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertPlan(t, mirror.NewPlan(pool(c.servers...)), c.proposed, c.skipped)

			reversed := slices.Clone(c.servers)
			slices.Reverse(reversed)
			if got := proposedItems(mirror.NewPlan(pool(reversed...))); !slices.Equal(got, c.proposed) {
				t.Errorf("proposed %q with the servers in reverse, want %q", got, c.proposed)
			}
		})
	}
}

func TestItemsSharingAFileAreOnlyMarkedTogetherWhereAServerListsThemApart(t *testing.T) {
	t.Parallel()
	servers := pool(
		[]media.Season{episode("a1", "1x5", watched), episode("a2", "1x6", unwatched)},
		[]media.Season{episode("b1", "1x5", unwatched, "/tv/S1/f.mkv"), episode("b2", "1x6", unwatched, "/tv/S1/f.mkv")},
	)
	assertPlan(t, mirror.NewPlan(servers), nil, nil)
	servers[1].ListsFilesWhole = true

	plan := mirror.NewPlan(servers)

	assertPlan(t, plan, []string{"b1"}, nil)
	if change := plan.Shows[0].MediaSources[0].Episodes[0]; change.SharedFile != 0 || len(change.Details["b1"].SharesFileWith) != 0 {
		t.Errorf("change %+v, want it on its own", change)
	}
}

func TestAnEpisodeMatchedByFileCarriesTheLatestPlay(t *testing.T) {
	t.Parallel()
	plan := mirror.NewPlan(pool(
		[]media.Season{playedOn(3, episode("a1", "1x1 tvdb=1", watched, "/tv/S1/f.mkv")), playedOn(9, episode("a2", "1x2 tvdb=2", watched, "/tv/S1/g.mkv"))},
		[]media.Season{episode("b", "1x2 tvdb=2", unwatched, "/tv/S1/f.mkv")},
	))

	assertPlan(t, plan, []string{"b"}, nil)
	if last := plan.Shows[0].MediaSources[0].Episodes[0].Details["b"].LastPlayedAt; last == nil || last.Day() != 3 {
		t.Errorf("last played %v, want the play of the same file on day 3", last)
	}
}

func BenchmarkAPlanOfALongShow(b *testing.B) {
	var servers [3][]media.Season
	for n := 1; n <= 2000; n++ {
		for s := range servers {
			servers[s] = append(servers[s], episode(fmt.Sprint(n), fmt.Sprintf("1x%d tvdb=%d", n, n), s == 0, fmt.Sprintf("/tv/S1/%d.mkv", n)))
		}
	}
	for b.Loop() {
		mirror.NewPlan(pool(servers[:]...))
	}
}
