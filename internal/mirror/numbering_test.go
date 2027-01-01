package mirror_test

import (
	"slices"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

func TestSharedFilesSayWhetherTheOtherEpisodesCanBeMatchedByNumber(t *testing.T) {
	t.Parallel()
	const f, g, h, k = "/tv/S1/f.mkv", "/tv/S1/g.mkv", "/tv/S1/h.mkv", "/tv/S1/k.mkv"
	for name, c := range map[string]struct {
		servers           [][]media.Season
		proposed, skipped []string
	}{
		"the same numbers": {
			servers: [][]media.Season{
				{episode("a1", "1x1", unwatched, f), episode("a2", "1x2", watched, g)},
				{episode("b1", "1x1", unwatched, f), episode("b2", "1x2", unwatched, h)},
			},
			proposed: []string{"b2"},
		},
		"different numbers": {
			servers: [][]media.Season{
				{episode("a1", "1x13", unwatched, f), episode("a2", "1x2", watched, g)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "1x2", unwatched, h)},
			},
			skipped: []string{"2: 1x2|" + numbering},
		},
		"one file that differs among several that don't": {
			servers: [][]media.Season{
				{episode("a1", "1x1", unwatched, f), episode("a2", "1x2", unwatched, g), episode("a3", "1x3", watched)},
				{episode("b1", "1x1", unwatched, f), episode("b2", "1x4", unwatched, g), episode("b3", "1x3", unwatched)},
			},
			skipped: []string{"2: 1x3|" + numbering},
		},
		"a file that is numbered alike and an ID that isn't": {
			servers: [][]media.Season{
				{episode("a1", "1x1", unwatched, f), episode("a2", "1x13 tvdb=13", unwatched), episode("a3", "1x3", watched)},
				{episode("b1", "1x1", unwatched, f), episode("b2", "2x1 tvdb=13", unwatched), episode("b3", "1x3", unwatched)},
			},
			skipped: []string{"2: 1x3|" + numbering},
		},
		"an ID that is numbered alike and a file that isn't": {
			servers: [][]media.Season{
				{episode("a1", "1x13", unwatched, f), episode("a2", "1x1 tvdb=1", unwatched), episode("a3", "1x3", watched)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "1x1 tvdb=1", unwatched), episode("b3", "1x3", unwatched)},
			},
			skipped: []string{"2: 1x3|" + numbering},
		},
		"episodes matched by ID are still matched where the files differ": {
			servers: [][]media.Season{
				{episode("a1", "1x13", unwatched, f), episode("a2", "1x2 tvdb=2", watched, g)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "1x2 tvdb=2", unwatched, h)},
			},
			proposed: []string{"b2"},
		},
		"a file without a number says nothing": {
			servers: [][]media.Season{
				{episode("a1", "1x?", unwatched, f), episode("a2", "1x2", watched)},
				{episode("b1", "1x4", unwatched, f), episode("b2", "1x2", unwatched)},
			},
			proposed: []string{"b2"},
		},
		"a file holding several that the servers list differently says nothing": {
			servers: [][]media.Season{
				{episode("a1", "1x5", unwatched, f), episode("a2", "1x6", unwatched, f), episode("a3", "1x2", watched)},
				{episode("b1", "1x6", unwatched, f), episode("b2", "1x2", unwatched)},
			},
			proposed: []string{"b2"},
		},
		"a file two servers number differently says nothing when a third lists more in it": {
			servers: [][]media.Season{
				{episode("a1", "1x5", unwatched, f), episode("a2", "1x2", watched)},
				{episode("b1", "1x6", unwatched, f), episode("b2", "1x2", unwatched)},
				{episode("c", "1x5", unwatched, f), episode("c", "1x6", unwatched, f)},
			},
			proposed: []string{"b2"},
		},
		"a file holding several that the servers list alike counts": {
			servers: [][]media.Season{
				{episode("a1", "1x13 tvdb=13", unwatched, f), episode("a2", "1x14 tvdb=14", unwatched, f), episode("a3", "1x2", watched)},
				{episode("b1", "2x1 tvdb=13", unwatched, f), episode("b2", "2x2 tvdb=14", unwatched, f), episode("b3", "1x2", unwatched)},
			},
			skipped: []string{"2: 1x2|" + numbering},
		},
		"a name that fits two files says nothing": {
			servers: [][]media.Season{
				{episode("a1", "1x13", unwatched, f), episode("a2", "1x2", watched)},
				{episode("b1", "2x1", unwatched, f), episode("b2", "2x2", unwatched, "/4k/S1/f.mkv"), episode("b3", "1x2", unwatched)},
			},
			proposed: []string{"b3"},
		},
		"specials are not matched by number, however the files are": {
			servers: [][]media.Season{
				{episode("a1", "0x1", unwatched, f), episode("a2", "1x1", unwatched, g), episode("a3", "0x2", watched)},
				{episode("b1", "0x1", unwatched, f), episode("b2", "1x1", unwatched, g), episode("b3", "0x2", unwatched)},
			},
			skipped: []string{"2: 0x2|" + special},
		},
		"two servers that are only known to agree with each other are not guessed for": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", unwatched), episode("a2", "1x3", watched)},
				{episode("b1", "1x2 tvdb=1", unwatched)},
				{episode("c1", "1x5", unwatched, k), episode("c2", "1x3", unwatched)},
				{episode("d1", "1x5", unwatched, k), episode("d2", "1x3", unwatched)},
			},
			skipped: []string{"3: 1x3|" + numbering, "4: 1x3|" + numbering},
		},
		"a special in the same place doesn't say which of two servers that differ another is like": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", unwatched), episode("a2", "1x3", watched), episode("a3", "0x1", unwatched, k)},
				{episode("b1", "1x2 tvdb=1", unwatched)},
				{episode("c1", "0x1", unwatched, k), episode("c2", "1x3", unwatched)},
			},
			skipped: []string{"3: 1x3|" + numbering},
		},
		"an episode in the same place does": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", unwatched), episode("a2", "1x3", watched), episode("a3", "1x5", unwatched, k)},
				{episode("b1", "1x2 tvdb=1", unwatched)},
				{episode("c1", "1x5", unwatched, k), episode("c2", "1x3", unwatched)},
			},
			proposed: []string{"c2"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertPlanInAnyOrder(t, c.servers, c.proposed, c.skipped)
		})
	}
}

func TestTheReportSaysHowEachPairOfServersNumbersAShow(t *testing.T) {
	t.Parallel()
	const f, g, h = "/tv/S1/f.mkv", "/tv/S1/g.mkv", "/tv/S1/h.mkv"
	plan := mirror.NewPlan(pool(
		[]media.Season{episode("a1", "1x1 tvdb=1 tmdb=1", unwatched, f), episode("a2", "1x2", unwatched, g), episode("a3", "1x3 tvdb=3", unwatched)},
		[]media.Season{episode("b1", "1x1 tvdb=1 tmdb=1", unwatched, f), episode("b2", "1x2", unwatched, g), episode("b3", "1x3 tvdb=3", unwatched)},
		[]media.Season{episode("c1", "1x1", unwatched, f), episode("c2", "2x1", unwatched, g), episode("c3", "2x2 tvdb=3", unwatched), episode("c4", "1x9", unwatched, h)},
		nil,
	))

	about := func(other int64, isAlike bool, alike, different mirror.EvidenceCount) mirror.Numbering {
		return mirror.Numbering{ShowTitle: "Frieren", TVDBID: 77, MediaSourceIDs: [2]int64{1, other}, IsAlike: isAlike, Alike: alike, Different: different}
	}
	want := []mirror.Numbering{
		about(2, true, mirror.EvidenceCount{Files: 2, IDs: 2}, mirror.EvidenceCount{}),
		about(3, false, mirror.EvidenceCount{Files: 1}, mirror.EvidenceCount{Files: 1, IDs: 1}),
	}
	if got := plan.Report.Numberings; len(got) != 3 || !slices.Equal(got[:2], want) {
		t.Errorf("got %+v, want %+v and the other pair", got, want)
	}
}
