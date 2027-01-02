package mirror_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

func TestTheReportSaysHowAnEpisodeWasMatched(t *testing.T) {
	t.Parallel()
	const f, g = "/tv/S1/f.mkv", "/tv/S1/g.mkv"
	for name, c := range map[string]struct {
		servers [][]media.Season
		want    string
	}{
		"by ID":     {[][]media.Season{{episode("a", "1x1 tvdb=1", watched, f)}, {episode("b", "1x1 tvdb=1", unwatched, g)}}, "id "},
		"by number": {[][]media.Season{{episode("a", "1x1", watched)}, {episode("b", "1x1", unwatched)}}, "number "},
		"by file, as by ID": {
			[][]media.Season{{episode("a", "1x1 tvdb=1", watched, f)}, {episode("b", "1x2 tvdb=1", unwatched, f)}}, "file the IDs match too",
		},
		"by file, as by number": {
			[][]media.Season{{episode("a", "1x1", watched, f)}, {episode("b", "1x1", unwatched, f)}}, "file the number matches too",
		},
		"by file, despite the IDs": {
			[][]media.Season{{episode("a", "1x1 tvdb=1", watched, f)}, {episode("b", "1x1 tvdb=2", unwatched, f)}}, "file the IDs disagree",
		},
		"by file, despite an ID of another file": {
			[][]media.Season{{episode("a1", "1x1 tvdb=2", watched, f), episode("a2", "1x2", unwatched, g)}, {episode("b1", "1x1 tvdb=1", unwatched, f), episode("b2", "1x2 tvdb=2", unwatched, g)}},
			"file the IDs match an episode in another file",
		},
		"by file, despite the numbers": {
			[][]media.Season{{episode("a", "1x13", watched, f)}, {episode("b", "2x1", unwatched, f)}}, "file no ID in common and the numbers disagree",
		},
		"by file alone": {
			[][]media.Season{{episode("a", "0x1", watched, f)}, {episode("b", "0x1", unwatched, f)}}, "file no ID in common and no number to match by",
		},
		"by file with one of two servers": {
			[][]media.Season{{episode("a", "1x1 tvdb=1", watched, g)}, {episode("b", "1x1 tvdb=1", unwatched, f)}, {episode("c", "2x1", watched, f)}},
			"file no ID in common and the numbers disagree",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, e := range mirror.NewPlan(pool(c.servers...)).Report.Matched {
				if e.MediaSourceID == 2 {
					got = append(got, fmt.Sprintf("%s %s", e.By, e.WithoutFile))
				}
			}
			if !slices.Equal(got, []string{c.want}) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheReportSaysWhyAFileDidNotHelpOnEachOtherServer(t *testing.T) {
	t.Parallel()
	const f, otherF, g = "/tv/S0/f.mkv", "/4k/S0/f.mkv", "/tv/S0/g.mkv"
	plan := mirror.NewPlan(pool(
		[]media.Season{episode("a", "0x1", unwatched, f)},
		[]media.Season{episode("b", "0x1", watched, g)},
		[]media.Season{episode("c", "0x1", watched)},
		[]media.Season{episode("d1", "0x1", watched, f), episode("d2", "0x2", unwatched, otherF)},
	))
	servers := pool(
		[]media.Season{episode("a", "0x1", unwatched, f), episode("a2", "0x2", unwatched, f)},
		[]media.Season{episode("e", "0x1", watched, f, g)},
	)
	servers[0].ListsFilesWhole = true
	several := mirror.NewPlan(servers)

	skipped := append(plan.Report.Skipped, several.Report.Skipped...)

	if len(skipped) != 2 {
		t.Fatalf("skipped %+v, want the same Episode in both plans", skipped)
	}
	want := [][]mirror.FileNote{
		{{2, "no such file on the other server"}, {3, "no path returned by the other server"}, {4, "more than one fits"}},
		{{2, "the file holds several episodes"}},
	}
	for i := range want {
		if !slices.Equal(skipped[i].Files, want[i]) {
			t.Errorf("notes %+v, want %+v", skipped[i].Files, want[i])
		}
	}
}

func TestTheReportCountsAnEpisodeWithSeveralCopiesOnce(t *testing.T) {
	t.Parallel()
	report := mirror.NewPlan(pool(
		[]media.Season{episode("a", "1x1", watched), episode("a2", "0x1", watched)},
		[]media.Season{episode("b1", "1x1", unwatched), episode("b2", "1x1", unwatched), episode("b3", "0x1", unwatched), episode("b4", "0x1", unwatched)},
	)).Report

	if len(report.Matched) != 1 || len(report.Skipped) != 1 {
		t.Errorf("report %+v, want one matched and one skipped", report)
	}
}
