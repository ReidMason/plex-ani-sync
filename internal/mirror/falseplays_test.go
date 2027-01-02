package mirror_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

func TestTheRealDateOfAnEpisodeWithoutANumberOrIDsIsOnlyKeptWhileItIsCertainlyTheSame(t *testing.T) {
	t.Parallel()
	const server, item, tvdbID = "server", "7", int64(77)
	shown, realDate := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	type read struct {
		server, item, title string
		tvdbID              int64
		season              int
		numbered            bool
		tvdb                string
	}
	same := read{server: server, item: item, title: "Recap", tvdbID: tvdbID, season: 1}
	for name, c := range map[string]struct {
		change       func(*read)
		withoutTitle bool
		isKept       bool
	}{
		"the same item":                      {change: func(*read) {}, isKept: true},
		"a show without a TVDB ID":           {change: func(r *read) { r.tvdbID = 0 }, isKept: true},
		"an ID found since":                  {change: func(r *read) { r.tvdb = "5" }, isKept: true},
		"another title":                      {change: func(r *read) { r.title = "Preview" }},
		"no title now":                       {change: func(r *read) { r.title = "" }},
		"no title then or now":               {change: func(r *read) { r.title = "" }, withoutTitle: true},
		"another season":                     {change: func(r *read) { r.season = 2 }},
		"another show":                       {change: func(r *read) { r.tvdbID = 78 }},
		"a number now":                       {change: func(r *read) { r.numbered = true }},
		"another item":                       {change: func(r *read) { r.item = "8" }},
		"the same item ID on another server": {change: func(r *read) { r.server = "other" }},
		"a server that isn't known":          {change: func(r *read) { r.server = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			now := same
			c.change(&now)
			title := same.title
			if c.withoutTitle {
				title = ""
			}
			plays := mirror.NewFalsePlays([]mirror.FalsePlay{{
				TVDBID: tvdbID, EpisodeRef: mirror.EpisodeRef{Season: 1, Title: title}, ServerIdentity: server, ItemID: item, AttemptedAt: shown, ShownPlayedAt: &shown, RealPlayedAt: &realDate,
			}})
			seasons := []media.Season{{Number: now.season, Episodes: []media.Episode{{
				Title: now.title, Unnumbered: !now.numbered, Watched: true, LastWatchedAt: &shown,
				Copies: []media.Copy{{ItemID: now.item, Watched: true, LastWatchedAt: &shown, ExternalIDs: media.ExternalIDs{TVDB: now.tvdb}}},
			}}}}

			plays.Correct(now.server, now.tvdbID, seasons)

			got := seasons[0].Episodes[0].LastWatchedAt
			if isKept := got != nil && got.Equal(realDate); isKept != c.isKept {
				t.Errorf("last played %v, want the real date: %v", got, c.isKept)
			}
		})
	}
}

func TestAPlayOfUnknownDateOnlyCountsAsFalseWhereItWasMade(t *testing.T) {
	t.Parallel()
	attempted := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	played := attempted.Add(time.Minute)
	for name, c := range map[string]struct {
		markedOn, readFrom string
		isFalse            bool
	}{
		"the same server":                  {markedOn: "a", readFrom: "a", isFalse: true},
		"another server":                   {markedOn: "a", readFrom: "b"},
		"marked on a server not known":     {readFrom: "b", isFalse: true},
		"read from a server not known now": {markedOn: "a", isFalse: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ids := media.ExternalIDs{TVDB: "5"}
			plays := mirror.NewFalsePlays([]mirror.FalsePlay{{TVDBID: 77, EpisodeRef: mirror.EpisodeRef{Season: 1, Number: ptr(1)}, ServerIdentity: c.markedOn, ItemID: "7", ExternalIDs: ids, AttemptedAt: attempted}})
			seasons := []media.Season{{Number: 1, Episodes: []media.Episode{{Number: 1, Watched: true, LastWatchedAt: &played, Copies: []media.Copy{{ItemID: "7", Watched: true, LastWatchedAt: &played, ExternalIDs: ids}}}}}}

			plays.Correct(c.readFrom, 77, seasons)

			if got := seasons[0].Episodes[0].Copies[0].Mirrored; got != c.isFalse {
				t.Errorf("taken as false: %v, want %v", got, c.isFalse)
			}
		})
	}
}
