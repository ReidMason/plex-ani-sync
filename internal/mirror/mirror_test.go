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
	conflicting = "IDs disagree"
	numbering   = "number this show differently"
	special     = "Specials are only matched by ID"
	ambiguous   = "different episodes with this number"
	sharedFile  = "shares a file"
	playedFile  = "already played on this server"
)

const (
	watched   = true
	unwatched = false
)

// episode reads "1x2 tvdb=5 tmdb=6", where "1x?" has no number.
func episode(item, about string, played bool, files ...string) media.Season {
	fields := strings.Fields(about)
	var season media.Season
	e := media.Episode{Watched: played}
	if _, err := fmt.Sscanf(fields[0], "%dx%d", &season.Number, &e.Number); err != nil {
		e.Unnumbered = true
	}
	held := media.Copy{ItemID: item, Files: files, Watched: played}
	for _, id := range fields[1:] {
		provider, value, _ := strings.Cut(id, "=")
		switch provider {
		case "tvdb":
			held.ExternalIDs.TVDB = value
		case "tmdb":
			held.ExternalIDs.TMDB = value
		case "imdb":
			held.ExternalIDs.IMDB = value
		default:
			panic("unknown provider " + provider)
		}
	}
	e.Copies = []media.Copy{held}
	season.Episodes = []media.Episode{e}
	return season
}

func pool(servers ...[]media.Season) []mirror.Source {
	out := make([]mirror.Source, len(servers))
	for i, seasons := range servers {
		out[i] = mirror.Source{
			MediaSource: mirror.MediaSource{ID: int64(i + 1)}, CanCopyFrom: true, CanCopyTo: true,
			Shows: []mirror.Show{{Title: "Frieren", TVDBID: 77, Seasons: seasons}},
		}
	}
	return out
}

func proposedItems(p mirror.Plan) []string {
	var out []string
	for _, show := range p.Shows {
		for _, source := range show.MediaSources {
			for _, e := range source.Episodes {
				out = append(out, e.ItemIDs...)
			}
		}
	}
	slices.Sort(out)
	return out
}

func skippedEpisodes(p mirror.Plan) []string {
	var out []string
	for _, s := range p.Skipped {
		for _, e := range s.Episodes {
			number := "?"
			if e.Number != nil {
				number = fmt.Sprint(*e.Number)
			}
			out = append(out, fmt.Sprintf("%d: %dx%s %s", s.MediaSource.ID, e.Season, number, s.Reason))
		}
	}
	return out
}

func assertPlan(t *testing.T, p mirror.Plan, proposed, skipped []string) {
	t.Helper()
	if got := proposedItems(p); !slices.Equal(got, proposed) {
		t.Errorf("proposed %q, want %q", got, proposed)
	}
	got := skippedEpisodes(p)
	matches := func(got, want string) bool {
		where, reason, _ := strings.Cut(want, "|")
		return strings.HasPrefix(got, where+" ") && strings.Contains(got, reason)
	}
	if !slices.EqualFunc(got, skipped, matches) {
		t.Errorf("skipped %q, want %q", got, skipped)
	}
}

func TestMatchingAWatchedEpisodeWithAnUnplayedOneOnAnotherServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		watched, unplayed string
		skipped           string
		isMatch           bool
	}{
		"same ID and number":                      {watched: "1x1 tvdb=1", unplayed: "1x1 tvdb=1", isMatch: true},
		"same ID in another season":               {watched: "1x13 tvdb=1", unplayed: "2x1 tvdb=1", isMatch: true},
		"same TMDB ID":                            {watched: "1x13 tmdb=1", unplayed: "2x1 tmdb=1", isMatch: true},
		"same IMDB ID":                            {watched: "1x13 imdb=tt1", unplayed: "2x1 imdb=tt1", isMatch: true},
		"one provider in common":                  {watched: "1x1 tvdb=1 tmdb=2", unplayed: "1x2 tvdb=1 imdb=tt3", isMatch: true},
		"one ID the same and another different":   {watched: "1x1 tvdb=1 tmdb=2", unplayed: "1x1 tvdb=1 tmdb=3", isMatch: true},
		"one ID the same, in another place":       {watched: "1x1 tvdb=1 tmdb=2", unplayed: "1x2 tvdb=1 tmdb=3", skipped: "2: 1x2|" + conflicting},
		"specials with one ID the same":           {watched: "0x1 tvdb=1 tmdb=2", unplayed: "0x1 tvdb=1 tmdb=3", skipped: "2: 0x1|" + conflicting},
		"different IDs for the same number":       {watched: "1x1 tvdb=1", unplayed: "1x1 tvdb=2", skipped: "2: 1x1|" + conflicting},
		"different IDs and numbers":               {watched: "1x1 tvdb=1", unplayed: "1x2 tvdb=2"},
		"the same value from different providers": {watched: "1x1 tvdb=1", unplayed: "1x2 tmdb=1"},
		"no IDs and the same number":              {watched: "1x1", unplayed: "1x1", isMatch: true},
		"no IDs and another number":               {watched: "1x1", unplayed: "1x2"},
		"no IDs on one server":                    {watched: "1x1 tvdb=1", unplayed: "1x1", isMatch: true},
		"no provider in common":                   {watched: "1x1 tvdb=1", unplayed: "1x1 tmdb=2", isMatch: true},
		"specials with the same ID":               {watched: "0x3 tvdb=1", unplayed: "0x5 tvdb=1", isMatch: true},
		"a special that is a regular episode":     {watched: "0x3 tvdb=1", unplayed: "1x5 tvdb=1", isMatch: true},
		"specials without an ID":                  {watched: "0x1", unplayed: "0x1", skipped: "2: 0x1|" + special},
		"specials with no provider in common":     {watched: "0x1 tvdb=1", unplayed: "0x1 tmdb=1", skipped: "2: 0x1|" + special},
		"specials that only share a number":       {watched: "0x1 tvdb=1", unplayed: "0x1 tvdb=2"},
		"unnumbered with the same ID":             {watched: "1x? tvdb=1", unplayed: "1x? tvdb=1", isMatch: true},
		"unnumbered on one server":                {watched: "1x4 tvdb=1", unplayed: "1x? tvdb=1", isMatch: true},
		"both unnumbered without IDs":             {watched: "1x?", unplayed: "1x?"},
		"unnumbered and episode zero":             {watched: "1x?", unplayed: "1x0"},
		"episode zero":                            {watched: "1x0", unplayed: "1x0", isMatch: true},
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

			plan := mirror.NewPlan(pool([]media.Season{episode("a", c.watched, watched)}, []media.Season{episode("b", c.unplayed, unwatched)}))

			assertPlan(t, plan, proposed, skipped)
		})
	}
}

func TestMatchingWithinAWholeShow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		servers           [][]media.Season
		proposed, skipped []string
	}{
		"numbers are not trusted once an ID shows the servers number the show differently": {
			servers: [][]media.Season{
				{episode("a1", "1x13 tvdb=13", unwatched), episode("a2", "1x2", watched)},
				{episode("b1", "2x1 tvdb=13", unwatched), episode("b2", "1x2", unwatched)},
			},
			skipped: []string{"2: 1x2|" + numbering},
		},
		"numbers are trusted when IDs show the servers number the show alike": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", unwatched), episode("a2", "1x2", watched)},
				{episode("b1", "1x1 tvdb=1", unwatched), episode("b2", "1x2", unwatched)},
			},
			proposed: []string{"b2"},
		},
		"an ID of an episode in another file says nothing about how the servers number the show": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=2", unwatched, "/tv/S1/f.mkv"), episode("a2", "1x3", watched)},
				{episode("b1", "1x1 tvdb=1", unwatched, "/tv/S1/f.mkv"), episode("b2", "1x2 tvdb=2", unwatched, "/tv/S1/g.mkv"), episode("b3", "1x3", unwatched)},
			},
			proposed: []string{"b3"},
		},
		"an episode without a number says nothing about how a server numbers the show": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", unwatched), episode("a2", "1x2", watched)},
				{episode("b1", "1x? tvdb=1", unwatched), episode("b2", "1x2", unwatched)},
			},
			proposed: []string{"b2"},
		},
		"differently numbered episodes with the same number are not in doubt when both are found by ID": {
			servers: [][]media.Season{
				{episode("a1", "1x1 tvdb=1", watched), episode("a2", "1x2 tvdb=2", unwatched)},
				{episode("b1", "1x2 tvdb=1", unwatched), episode("b2", "1x1 tvdb=2", unwatched)},
			},
			proposed: []string{"b1"},
		},
		"an episode found by ID is not in doubt because of another with its number": {
			servers: [][]media.Season{
				{episode("a1", "0x1", watched), episode("a2", "0x3 tvdb=1", unwatched)},
				{episode("b", "0x1 tvdb=1", unwatched)},
			},
		},
		"different numbering on one server doesn't affect the others": {
			servers: [][]media.Season{
				{episode("a1", "1x13 tvdb=13", unwatched), episode("a2", "1x2", watched)},
				{episode("b1", "2x1 tvdb=13", unwatched), episode("b2", "1x2", unwatched)},
				{episode("c1", "1x13 tvdb=13", unwatched), episode("c2", "1x2", unwatched)},
			},
			proposed: []string{"c2"},
			skipped:  []string{"2: 1x2|" + numbering},
		},
		"a server that could be numbered like either of two that differ is not guessed for": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched)},
				{episode("b", "1x2 tvdb=1", unwatched)},
				{episode("c1", "1x1", unwatched), episode("c2", "1x2", unwatched)},
			},
			proposed: []string{"b"},
			skipped:  []string{"3: 1x1|" + numbering, "3: 1x2|" + numbering},
		},
		"an episode without IDs is not guessed when servers have different episodes there": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", unwatched)},
				{episode("b", "1x1 tvdb=2", unwatched)},
				{episode("c", "1x1", watched)},
			},
			skipped: []string{"1: 1x1|" + ambiguous, "2: 1x1|" + ambiguous},
		},
		"a match by ID is enough when another server has a different episode there": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched)},
				{episode("b", "1x1 tvdb=2", unwatched)},
				{episode("c", "1x1 tvdb=1", unwatched)},
			},
			proposed: []string{"c"},
			skipped:  []string{"2: 1x1|" + conflicting},
		},
		"a wrong ID belonging to the next episode puts neither in doubt": {
			servers: [][]media.Season{
				{episode("a1", "1x12 tvdb=12 imdb=12", watched), episode("a2", "1x13 tvdb=13 imdb=13", watched)},
				{episode("b1", "1x12 tvdb=12 imdb=13", unwatched), episode("b2", "1x13 tvdb=13 imdb=13", unwatched)},
			},
			proposed: []string{"b1", "b2"},
		},
		"a wrong ID belonging to a watched episode does not make an unwatched one watched": {
			servers: [][]media.Season{
				{episode("a1", "1x12 tvdb=12 imdb=12", unwatched), episode("a2", "1x13 tvdb=13 imdb=13", watched)},
				{episode("b1", "1x12 tvdb=12 imdb=13", unwatched), episode("b2", "1x13 tvdb=13 imdb=13", unwatched)},
			},
			proposed: []string{"b2"},
		},
		"a disagreeing ID on a third server is outweighed by one that matches": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched)},
				{episode("b", "1x1 tvdb=1 tmdb=2", watched)},
				{episode("c", "1x1 tvdb=1 tmdb=3", unwatched)},
			},
			proposed: []string{"c"},
		},
		"servers that share no provider are matched through one that has both": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched)},
				{episode("b", "1x2 tvdb=1 tmdb=2", unwatched)},
				{episode("c", "1x3 tmdb=2", unwatched)},
			},
			proposed: []string{"b", "c"},
		},
		"an episode is in doubt when it disagrees with the watched one it is linked to through another server": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1 imdb=9", watched)},
				{episode("b", "1x1 imdb=9 tmdb=4", unwatched)},
				{episode("c", "1x1 tvdb=2 tmdb=4", unwatched)},
			},
			proposed: []string{"b"},
			skipped:  []string{"3: 1x1|" + conflicting},
		},
		"an episode is in doubt when it disagrees with one several links away": {
			servers: [][]media.Season{
				{episode("d", "1x4 tvdb=2", unwatched)},
				{episode("c", "1x3 tmdb=4 tvdb=2", unwatched)},
				{episode("b", "1x2 imdb=9 tmdb=4", unwatched)},
				{episode("a", "1x1 tvdb=1 imdb=9", watched)},
			},
			proposed: []string{"b"},
			skipped:  []string{"2: 1x3|" + conflicting},
		},
		"a watched episode that agrees is enough when another link disagrees": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1 imdb=9", watched)},
				{episode("b", "1x1 imdb=9 tmdb=4", unwatched)},
				{episode("c", "1x2 tvdb=2 tmdb=4", unwatched)},
				{episode("d", "1x2 tvdb=2", watched)},
			},
			proposed: []string{"b", "c"},
		},
		"several episodes without a number are not copies of each other": {
			servers: [][]media.Season{
				{episode("a1", "1x? tvdb=1", watched), episode("a2", "1x?", watched)},
				{episode("b1", "1x? tvdb=1", unwatched), episode("b2", "1x? tvdb=2", unwatched), episode("b3", "1x?", unwatched)},
			},
			proposed: []string{"b1"},
		},
		"a played copy means the server is up to date": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched)},
				{episode("b1", "1x1 tvdb=1", watched), episode("b2", "1x1", unwatched)},
			},
		},
		"copies with different IDs are different episodes": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched)},
				{episode("b1", "1x1 tvdb=1", unwatched), episode("b2", "1x1 tvdb=2", unwatched)},
			},
			proposed: []string{"b1"},
			skipped:  []string{"2: 1x1|" + conflicting},
		},
		"an item listed twice is proposed once": {
			servers: [][]media.Season{
				{episode("a", "1x1 tvdb=1", watched)},
				{episode("b", "1x1 tvdb=1", unwatched), episode("b", "1x1 tvdb=1", unwatched)},
			},
			proposed: []string{"b"},
		},
		"an item holding two episodes is matched when only the first has an ID": {
			servers: [][]media.Season{
				{episode("a1", "1x5 tvdb=5", watched), episode("a2", "1x6 tvdb=6", watched)},
				{episode("b", "1x5 tvdb=5", unwatched), episode("b", "1x6", unwatched)},
			},
			proposed: []string{"b"},
		},
		"an item holding two episodes waits until both are watched": {
			servers: [][]media.Season{
				{episode("a1", "1x5 tvdb=5", watched), episode("a2", "1x6 tvdb=6", unwatched)},
				{episode("b", "1x5 tvdb=5", unwatched), episode("b", "1x6", unwatched)},
			},
		},
		"an item is skipped when one of its two episodes is in doubt": {
			servers: [][]media.Season{
				{episode("a1", "2x5 tvdb=5", watched), episode("a2", "1x6 tvdb=6", watched)},
				{episode("b", "1x5 tvdb=5", unwatched), episode("b", "1x6", unwatched)},
			},
			skipped: []string{"2: 1x5|" + numbering},
		},
		"a played item holding two episodes counts for both": {
			servers: [][]media.Season{
				{episode("a", "1x5 tvdb=5", watched), episode("a", "1x6", watched)},
				{episode("b1", "1x5 tvdb=5", unwatched), episode("b2", "1x6 tvdb=6", unwatched)},
			},
			proposed: []string{"b1", "b2"},
		},
		"items sharing a file are proposed once all are watched": {
			servers: [][]media.Season{
				{episode("a1", "1x5 tvdb=5", watched), episode("a2", "1x6 tvdb=6", watched)},
				{episode("b1", "1x5 tvdb=5", unwatched, "/f"), episode("b2", "1x6 tvdb=6", unwatched, "/f")},
			},
			proposed: []string{"b1", "b2"},
		},
		"items sharing a file wait until all are watched": {
			servers: [][]media.Season{
				{episode("a1", "1x5 tvdb=5", watched), episode("a2", "1x6 tvdb=6", unwatched)},
				{episode("b1", "1x5 tvdb=5", unwatched, "/f"), episode("b2", "1x6 tvdb=6", unwatched, "/f")},
			},
		},
		"an item sharing a file with a played one is skipped": {
			servers: [][]media.Season{
				{episode("a1", "1x5 tvdb=5", unwatched), episode("a2", "1x6 tvdb=6", watched)},
				{episode("b1", "1x5 tvdb=5", watched, "/f"), episode("b2", "1x6 tvdb=6", unwatched, "/f")},
			},
			proposed: []string{"a1"},
			skipped:  []string{"2: 1x6|" + playedFile},
		},
		"items linked through a third one's files wait until all are watched": {
			servers: [][]media.Season{
				{episode("a1", "1x5", watched), episode("a2", "1x6", watched), episode("a3", "1x7", unwatched)},
				{episode("b1", "1x5", unwatched, "/f"), episode("b2", "1x6", unwatched, "/f", "/g"), episode("b3", "1x7", unwatched, "/g")},
			},
		},
		"an item sharing a file with one in doubt is skipped": {
			servers: [][]media.Season{
				{episode("a1", "1x5 tvdb=5", watched), episode("a2", "1x6 tvdb=6", watched)},
				{episode("b1", "1x5 tvdb=5", unwatched, "/f"), episode("b2", "1x6 tvdb=7", unwatched, "/f")},
			},
			skipped: []string{"2: 1x5|" + sharedFile, "2: 1x6|" + conflicting},
		},
		"the same path on another server is another file": {
			servers: [][]media.Season{
				{episode("a1", "1x5 tvdb=5", watched, "/f")},
				{episode("b1", "1x5 tvdb=5", unwatched, "/g")},
				{episode("c1", "1x6 tvdb=6", unwatched, "/g")},
			},
			proposed: []string{"b1"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assertPlan(t, mirror.NewPlan(pool(c.servers...)), c.proposed, c.skipped)
		})
	}
}

func TestAnItemListedTwiceDoesNotHoldSeveralEpisodes(t *testing.T) {
	t.Parallel()
	plan := mirror.NewPlan(pool(
		[]media.Season{episode("a", "1x1", watched)},
		[]media.Season{episode("b", "1x1", unwatched), episode("b", "1x1", unwatched)},
	))

	assertPlan(t, plan, []string{"b"}, nil)
	if last := plan.Shows[0].MediaSources[0].Episodes[0].LastNumber; last != nil {
		t.Errorf("last number %d, want none", *last)
	}
}

func TestAnItemHoldingSeveralEpisodesIsOneChangeNamingTheFirstAndLast(t *testing.T) {
	t.Parallel()
	plan := mirror.NewPlan(pool(
		[]media.Season{episode("a1", "1x5", watched), episode("a2", "1x6", watched)},
		[]media.Season{episode("both", "1x5", unwatched), episode("both", "1x6", unwatched), episode("only", "1x5", unwatched)},
	))

	if len(plan.Shows) != 1 || len(plan.Shows[0].MediaSources) != 1 {
		t.Fatalf("plan %+v", plan)
	}
	changes := plan.Shows[0].MediaSources[0].Episodes
	if len(changes) != 2 || changes[0].LastNumber != nil || changes[1].LastNumber == nil {
		t.Fatalf("changes %+v, want the single Episode, then the item holding two", changes)
	}
	if both := changes[1]; *both.Number != 5 || *both.LastNumber != 6 || !slices.Equal(both.ItemIDs, []string{"both"}) {
		t.Errorf("item holding two: %d to %d, items %q", *both.Number, *both.LastNumber, both.ItemIDs)
	}
}

func playedOn(day int, season media.Season) media.Season {
	at := time.Date(2025, 1, day, 0, 0, 0, 0, time.UTC)
	e := &season.Episodes[0]
	e.Watched, e.LastWatchedAt = true, &at
	e.Copies[0].Watched, e.Copies[0].LastWatchedAt = true, &at
	return season
}

func TestAProposedItemCarriesTheLatestPlayOfItsOwnEpisodes(t *testing.T) {
	t.Parallel()
	const file = "file"
	for name, c := range map[string]struct {
		servers [][]media.Season
		wantDay int
	}{
		"the latest of several servers": {[][]media.Season{
			{playedOn(3, episode("a", "1x1", watched))}, {playedOn(9, episode("b", "1x1", watched))}, {episode(file, "1x1", unwatched)},
		}, 9},
		"a play without a date is not the latest": {[][]media.Season{
			{playedOn(3, episode("a", "1x1", watched))}, {episode("b", "1x1", watched)}, {episode(file, "1x1", unwatched)},
		}, 3},
		"no known date": {[][]media.Season{{episode("a", "1x1", watched)}, {episode(file, "1x1", unwatched)}}, 0},
		"not another episode with the same number": {[][]media.Season{
			{playedOn(3, episode("a", "1x1 tvdb=1", watched)), playedOn(9, episode("b", "1x1 tvdb=2", watched))}, {episode(file, "1x1 tvdb=1", unwatched)},
		}, 3},
		"the latest in a file holding several": {[][]media.Season{
			{playedOn(3, episode("a", "1x1", watched)), playedOn(9, episode("b", "1x2", watched))}, {episode(file, "1x1", unwatched), episode(file, "1x2", unwatched)},
		}, 9},
		"through servers that only link in between": {[][]media.Season{
			{episode(file, "1x5 tvdb=1", unwatched)},
			{episode("b", "1x6 tvdb=1 tmdb=1", unwatched)},
			{episode("c", "1x7 tmdb=1 imdb=1", unwatched)},
			{playedOn(9, episode("d", "1x8 imdb=1", watched))},
		}, 9},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			plan := mirror.NewPlan(pool(c.servers...))

			if !slices.Contains(proposedItems(plan), file) {
				t.Fatalf("plan %+v, want the item proposed", plan)
			}
			at := 0
			for _, source := range plan.Shows[0].MediaSources {
				for _, e := range source.Episodes {
					if last := e.Details[file].LastPlayedAt; last != nil {
						at = last.Day()
					}
				}
			}
			if at != c.wantDay {
				t.Errorf("last played on day %d, want %d", at, c.wantDay)
			}
		})
	}
}
