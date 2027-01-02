package mirror_test

import (
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

func knownAs(tvdbID int64, number int, ids media.ExternalIDs) []mirror.KnownEpisode {
	return []mirror.KnownEpisode{{TVDBID: tvdbID, Season: 1, Number: number, ExternalIDs: &ids}}
}

func TestAnUnwatchNeedsTheItemToHoldWhatItWasRememberedWith(t *testing.T) {
	t.Parallel()
	const counts, isNewStart = true, false
	for name, c := range map[string]struct {
		then  []mirror.KnownEpisode
		now   string
		count bool
	}{
		"the same ID":                       {knownAs(77, 1, media.ExternalIDs{TVDB: "1"}), "1x1 tvdb=1", counts},
		"the same ID at another number":     {knownAs(77, 2, media.ExternalIDs{TVDB: "1"}), "1x1 tvdb=1", counts},
		"an ID found since":                 {knownAs(77, 1, media.ExternalIDs{}), "1x1 tvdb=1", counts},
		"an ID lost since":                  {knownAs(77, 1, media.ExternalIDs{TVDB: "1"}), "1x1", counts},
		"an ID of another provider":         {knownAs(77, 1, media.ExternalIDs{IMDB: "tt1"}), "1x1 tvdb=1", counts},
		"one of two IDs corrected":          {knownAs(77, 1, media.ExternalIDs{TVDB: "1", IMDB: "tt1"}), "1x1 tvdb=1 imdb=tt2", counts},
		"no TVDB ID of the show then":       {knownAs(0, 1, media.ExternalIDs{}), "1x1", counts},
		"one fewer episode":                 {append(knownAs(77, 1, media.ExternalIDs{}), knownAs(77, 2, media.ExternalIDs{})...), "1x1", counts},
		"another ID":                        {knownAs(77, 1, media.ExternalIDs{TVDB: "9"}), "1x1 tvdb=1", isNewStart},
		"another number without IDs":        {knownAs(77, 2, media.ExternalIDs{}), "1x1", isNewStart},
		"another show without IDs":          {knownAs(78, 1, media.ExternalIDs{}), "1x1", isNewStart},
		"one that wasn't kept before 00049": {[]mirror.KnownEpisode{}, "1x1", isNewStart},
	} {
		for state, r := range map[string]mirror.Remembered{"watched": seenWatched(), "waiting": stillWaiting()} {
			t.Run(name+" "+state, func(t *testing.T) {
				t.Parallel()
				r.Episodes = c.then
				plan := mirror.NewPlan(numbered(on(items(r, "a"), episode("a", c.now, unwatched)), on(nil, episode("b", c.now, watched))))

				want := wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}}
				if isKnown := len(c.then) > 0; !c.count && (isKnown || state == "watched") {
					want = wantedUnwatches{played: []string{"a"}}
				}
				assertUnwatches(t, plan, want)
			})
		}
	}
}

func TestAnItemKeepsTheShowItWasRememberedWithWhileThatIsNotFound(t *testing.T) {
	t.Parallel()
	then := knownAs(77, 1, media.ExternalIDs{TVDB: "1"})
	server := on(items(mirror.Remembered{Watched: true, Episodes: then}, "a"), episode("a", "1x1", unwatched))
	server.Shows[0].TVDBID = 0

	if got := server.ToRemember(server.Shows[0])["a"].Episodes; len(got) != 1 || got[0] != then[0] {
		t.Errorf("known as %+v, want %+v", got, then)
	}
}
