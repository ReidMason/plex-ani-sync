package restore_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
)

const (
	gone    = "no longer has it"
	another = "belongs to a different episode"
	regroup = "different number of episodes"
	unsure  = "could not be confirmed"
)

var sameServer = restore.Matching{IsSameServer: true}

var dayOne = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// item reads "7 1x2-3 watched tvdb=5 title=Magic file=/tv/S1/1.mkv", where "1x?" has no number.
func item(about string) backup.Item {
	fields := strings.Fields(about)
	out := backup.Item{ItemID: fields[0], Title: "x"}
	season, numbers, _ := strings.Cut(fields[1], "x")
	_, _ = fmt.Sscan(season, &out.Season)
	first, last, holdsSeveral := strings.Cut(numbers, "-")
	parse := func(s string) *int {
		var n int
		if _, err := fmt.Sscan(s, &n); err != nil {
			return nil
		}
		return &n
	}
	out.Number = parse(first)
	if holdsSeveral {
		out.LastNumber = parse(last)
	}
	for _, field := range fields[2:] {
		name, value, _ := strings.Cut(field, "=")
		if slices.Contains([]string{"tvdb", "tmdb", "imdb"}, name) && out.ExternalIDs == nil {
			out.ExternalIDs = &backup.ExternalIDs{}
		}
		switch name {
		case "watched":
			out.Watched = true
		case "started":
			out.ResumePositionMs, out.LastPlayedAt = 5000, &dayOne
		case "day":
			var day int
			_, _ = fmt.Sscan(value, &day)
			at := dayOne.AddDate(0, 0, day)
			out.LastPlayedAt = &at
		case "tvdb":
			out.ExternalIDs.TVDB = value
		case "tmdb":
			out.ExternalIDs.TMDB = value
		case "file":
			out.Files = append(out.Files, value)
		case "title":
			out.Title = value
		default:
			panic("unknown field " + name)
		}
	}
	return out
}

func show(title, tvdbID string, items ...string) backup.Show {
	out := backup.Show{Title: title}
	if tvdbID != "" {
		out.ExternalIDs = &backup.ExternalIDs{TVDB: tvdbID}
	}
	for _, about := range items {
		out.Items = append(out.Items, item(about))
	}
	return out
}

func server(shows ...backup.Show) backup.MediaSource {
	return backup.MediaSource{Libraries: []backup.Library{{Key: "1", Title: "Anime", Shows: shows}}}
}

func describe(title string, e mirror.EpisodeRef) string {
	number := "?"
	if e.Number != nil {
		number = fmt.Sprint(*e.Number)
	}
	if e.LastNumber != nil {
		number += fmt.Sprintf("-%d", *e.LastNumber)
	}
	return fmt.Sprintf("%s %dx%s", title, e.Season, number)
}

func changes(shows []restore.ShowChanges) []string {
	var out []string
	for _, s := range shows {
		for _, e := range s.Episodes {
			out = append(out, e.ItemID+" "+describe(s.Title, e.EpisodeRef))
		}
	}
	return out
}

func assertPlan(t *testing.T, p restore.MediaSourceChanges, additions, removals, skipped []string) {
	t.Helper()
	if got := changes(p.Additions); !slices.Equal(got, additions) {
		t.Errorf("additions %q, want %q", got, additions)
	}
	if got := changes(p.Removals); !slices.Equal(got, removals) {
		t.Errorf("removals %q, want %q", got, removals)
	}
	var got []string
	for _, s := range p.Skipped {
		for _, e := range s.Episodes {
			got = append(got, describe(s.Title, e.EpisodeRef)+"|"+s.Reason)
		}
	}
	if !slices.EqualFunc(got, skipped, func(got, want string) bool {
		where, reason, _ := strings.Cut(want, "|")
		return strings.HasPrefix(got, where+"|") && strings.Contains(got, reason)
	}) {
		t.Errorf("skipped %q, want %q", got, skipped)
	}
}

func TestComparingWatchedStateOfTheSameEpisode(t *testing.T) {
	t.Parallel()
	change := []string{"7 Frieren 1x1"}
	for name, c := range map[string]struct {
		saved, now          string
		additions, removals []string
	}{
		"watched in the Backup only":              {saved: "watched", now: "", additions: change},
		"watched in the Backup, started since":    {saved: "watched", now: "started", additions: change},
		"watched since":                           {saved: "", now: "watched", removals: change},
		"started in the Backup, watched since":    {saved: "started", now: "watched", removals: change},
		"watched in both":                         {saved: "watched", now: "watched"},
		"watched in both on different dates":      {saved: "watched day=1", now: "watched day=5"},
		"watched in neither":                      {saved: "", now: ""},
		"watched in neither, started since":       {saved: "", now: "started"},
		"watched in neither, started before":      {saved: "started", now: ""},
		"watched in neither, started again since": {saved: "started", now: "started day=3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			plan := restore.CompareMediaSources(
				server(show("Frieren", "77", "7 1x1 "+c.saved)),
				server(show("Frieren", "77", "7 1x1 "+c.now)),
				sameServer,
			)
			assertPlan(t, plan, c.additions, c.removals, nil)
		})
	}
}

func TestAnEpisodeThatIsNotInTheBackupIsLeftAlone(t *testing.T) {
	t.Parallel()
	plan := restore.CompareMediaSources(
		server(show("Frieren", "77", "7 1x1")),
		server(show("Frieren", "77", "7 1x1", "8 1x2 watched"), show("Bleach", "5", "9 1x1 watched")),
		sameServer,
	)
	assertPlan(t, plan, nil, nil, nil)
}

func TestAnItemIsOnlyChangedWhileItHoldsTheEpisodeInTheBackup(t *testing.T) {
	t.Parallel()
	same := []string{"7"}
	for name, c := range map[string]struct {
		saved, now       string
		savedIn, nowIn   string
		savedTVDB, tvdb  string
		additions        []string
		reason           string
		withoutShowTitle bool
	}{
		"same ID":                                   {saved: "1x1 tvdb=1", now: "1x1 tvdb=1", additions: same},
		"same ID, renumbered":                       {saved: "1x13 tvdb=1", now: "2x1 tvdb=1", additions: same},
		"same ID, in a Show matched again":          {saved: "1x1 tvdb=1", now: "1x1 tvdb=1", nowIn: "Bleach", tvdb: "5", additions: same},
		"same ID for a special":                     {saved: "0x1 tvdb=1", now: "0x4 tvdb=1", additions: same},
		"one wrong ID and the same number":          {saved: "1x1 tvdb=1 tmdb=2", now: "1x1 tvdb=1 tmdb=3", additions: same},
		"one wrong ID and another number":           {saved: "1x1 tvdb=1 tmdb=2", now: "1x2 tvdb=1 tmdb=3", reason: another},
		"another ID at the same number":             {saved: "1x1 tvdb=1", now: "1x1 tvdb=2", reason: another},
		"another ID elsewhere":                      {saved: "1x1 tvdb=1", now: "4x9 tvdb=2", nowIn: "Bleach", tvdb: "5", reason: another},
		"no IDs at the same number":                 {saved: "1x1", now: "1x1", additions: same},
		"no IDs, retitled":                          {saved: "1x1 title=TBA", now: "1x1 title=Magic", additions: same},
		"IDs found since":                           {saved: "1x1", now: "1x1 tvdb=1", additions: same},
		"no provider in common":                     {saved: "1x1 tvdb=1", now: "1x1 tmdb=1", additions: same},
		"no IDs in another Show":                    {saved: "1x1", now: "1x1", nowIn: "Bleach", tvdb: "5", reason: another},
		"no IDs in another Show of the same name":   {saved: "1x1", now: "1x1", tvdb: "5", reason: another},
		"no IDs in a Show without IDs":              {saved: "1x1", now: "1x1", savedTVDB: "none", additions: same},
		"no IDs in a Show without IDs, retitled":    {saved: "1x1 title=Pilot", now: "1x1 title=Magic", savedTVDB: "none", reason: unsure},
		"no IDs in another Show without IDs":        {saved: "1x1", now: "1x1", nowIn: "Bleach", savedTVDB: "none", reason: another},
		"no IDs in Shows that weren't named":        {saved: "1x1", now: "1x1", savedTVDB: "none", withoutShowTitle: true, reason: unsure},
		"no IDs at another number":                  {saved: "1x1", now: "1x2", reason: unsure},
		"no IDs in another season":                  {saved: "1x1", now: "2x1", reason: unsure},
		"a special without IDs":                     {saved: "0x1 title=Recap", now: "0x1 title=Recap", additions: same},
		"a special without IDs, with another title": {saved: "0x1 title=Recap", now: "0x1 title=OVA", reason: unsure},
		"unnumbered without IDs":                    {saved: "1x? title=Recap", now: "1x? title=Recap", additions: same},
		"unnumbered with another title":             {saved: "1x? title=Recap", now: "1x? title=OVA", reason: unsure},
		"no longer numbered":                        {saved: "1x1", now: "1x?", reason: unsure},
		"the same several Episodes":                 {saved: "1x5-6 tvdb=5", now: "1x5-6 tvdb=5", additions: same},
		"the same several Episodes without IDs":     {saved: "1x5-6", now: "1x5-6", additions: same},
		"more Episodes than before":                 {saved: "1x5 tvdb=5", now: "1x5-6 tvdb=5", reason: regroup},
		"fewer Episodes than before":                {saved: "1x5-6 tvdb=5", now: "1x5 tvdb=5", reason: regroup},
		"several other Episodes without IDs":        {saved: "1x5-6", now: "1x7-8", reason: unsure},
		"several other Episodes":                    {saved: "1x5-6 tvdb=5", now: "1x7-8 tvdb=7", reason: another},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			name := func(s string) string {
				if c.withoutShowTitle {
					return ""
				}
				if s == "" {
					return "Frieren"
				}
				return s
			}
			savedTVDB, tvdb := "77", "77"
			if c.savedTVDB == "none" {
				savedTVDB, tvdb = "", ""
			}
			if c.tvdb != "" {
				tvdb = c.tvdb
			}
			now := func(state string) backup.MediaSource { return server(show(name(c.nowIn), tvdb, "7 "+c.now+state)) }

			adding := restore.CompareMediaSources(server(show(name(""), savedTVDB, "7 "+c.saved+" watched")), now(""), sameServer)
			removing := restore.CompareMediaSources(server(show(name(""), savedTVDB, "7 "+c.saved)), now(" watched"), sameServer)

			for kind, got := range map[string][]restore.ShowChanges{"additions": adding.Additions, "removals": removing.Removals} {
				var ids []string
				for _, change := range changes(got) {
					id, _, _ := strings.Cut(change, " ")
					ids = append(ids, id)
				}
				if !slices.Equal(ids, c.additions) {
					t.Errorf("%s %q, want %q", kind, ids, c.additions)
				}
			}
			for _, plan := range []restore.MediaSourceChanges{adding, removing} {
				if c.reason == "" {
					if len(plan.Skipped) != 0 {
						t.Errorf("skipped %+v", plan.Skipped)
					}
				} else if len(plan.Skipped) != 1 || !strings.Contains(plan.Skipped[0].Reason, c.reason) {
					t.Errorf("skipped %+v, want one that %q", plan.Skipped, c.reason)
				}
			}
		})
	}
}

func TestAnItemThatHasGoneIsListedWithWhetherItWasWatched(t *testing.T) {
	t.Parallel()
	plan := restore.CompareMediaSources(
		server(show("Frieren", "77", "7 1x1 watched", "8 1x2", "9 1x3 watched")),
		server(show("Frieren", "77", "9 1x3 watched", "10 1x1")),
		sameServer,
	)
	assertPlan(t, plan, nil, nil, []string{"Frieren 1x1|" + gone, "Frieren 1x2|" + gone})
	if episodes := plan.Skipped[0].Episodes; !episodes[0].Watched || episodes[1].Watched {
		t.Errorf("skipped %+v, want only the first watched", episodes)
	}
}

func TestReusedItemIDsNeverChangeTheEpisodesTheyNowBelongTo(t *testing.T) {
	t.Parallel()
	plan := restore.CompareMediaSources(
		server(show("Frieren", "77", "1 1x1 watched", "2 1x2"), show("Bleach", "5", "3 1x1 watched")),
		server(show("Bleach", "5", "1 1x1"), show("Frieren", "77", "2 1x1 watched", "3 1x2")),
		sameServer,
	)
	assertPlan(t, plan, nil, nil, []string{"Bleach 1x1|" + another, "Frieren 1x1|" + another, "Frieren 1x2|" + unsure})
}

func TestAnItemIsFoundInWhicheverLibraryItIsNow(t *testing.T) {
	t.Parallel()
	moved := backup.MediaSource{Libraries: []backup.Library{{Title: "Empty"}, {Title: "Finished", Shows: []backup.Show{show("Frieren", "77", "7 1x1")}}}}
	plan := restore.CompareMediaSources(server(show("Frieren", "77", "7 1x1 watched")), moved, sameServer)
	assertPlan(t, plan, []string{"7 Frieren 1x1"}, nil, nil)
	if got := plan.Additions[0].Library; got != "Finished" {
		t.Errorf("library %q, want the one it is in now", got)
	}
}

func TestChangesAreGroupedByShowInOrderWithWhenTheyWerePlayed(t *testing.T) {
	t.Parallel()
	plan := restore.CompareMediaSources(
		server(show("frieren", "77", "3 2x1 watched day=3", "2 1x10 watched", "1 1x9 watched day=1", "4 1x11"), show("Bleach", "5", "5 1x1 watched")),
		server(show("frieren", "77", "3 2x1 day=9", "2 1x10", "1 1x9", "4 1x11 watched day=4"), show("Bleach", "5", "5 1x1")),
		sameServer,
	)
	assertPlan(t, plan, []string{"5 Bleach 1x1", "1 frieren 1x9", "2 frieren 1x10", "3 frieren 2x1"}, []string{"4 frieren 1x11"}, nil)
	dates := plan.Additions[1].Episodes
	if !dates[0].LastPlayedAt.Equal(dayOne.AddDate(0, 0, 1)) || dates[1].LastPlayedAt != nil || !dates[2].LastPlayedAt.Equal(dayOne.AddDate(0, 0, 3)) {
		t.Errorf("additions %+v, want the Backup's dates", dates)
	}
	if got := plan.Removals[0].Episodes[0].LastPlayedAt; got == nil || !got.Equal(dayOne.AddDate(0, 0, 4)) {
		t.Errorf("removal last played %v, want the server's date", got)
	}
}
