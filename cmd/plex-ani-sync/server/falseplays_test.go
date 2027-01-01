package server_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

// assertLastWatched takes the days since each Show's first Episode was last watched, or -1 for watched without a date.
func (b *browser) assertLastWatched(want map[string]int) {
	b.t.Helper()
	_, shows := b.anime()
	if len(shows) != len(want) {
		b.t.Errorf("%d shows, want %d", len(shows), len(want))
	}
	for _, s := range shows {
		got, wantDate := "none", "none"
		if days := want[s.Title]; days >= 0 {
			wantDate = playedDaysAgo(days).Format(time.RFC3339)
		}
		e := s.Seasons[0].Episodes[0]
		if e.LastWatchedAt != nil {
			got = *e.LastWatchedAt
		}
		if !e.Watched || got != wantDate {
			b.t.Errorf("%s: watched %v, last on %s, want %s", s.Title, e.Watched, got, wantDate)
		}
	}
}

func (b *browser) addPlexWith(p *app, show, guid string, edit func(*plexservertest.Episode)) *plexservertest.Server {
	b.t.Helper()
	srv := plexservertest.New(b.t)
	srv.SetClock(p.clock.Now)
	srv.Allow("tok-a")
	srv.AddLibrary("2", "show", "Anime")
	srv.SetShowGUIDs("2", show, guid)
	addEpisodes(srv, show, 1, 1, 1, edit)
	selectAnime(b, srv)
	return srv
}

func TestFalseDatesMadeInTheSameSecondOnServersThatReuseItemIDsAreKeptApart(t *testing.T) {
	t.Parallel()
	for name, bleachFirst := range map[string]bool{"frieren first": false, "bleach first": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startApp(t)
			b, _ := animeSetup(t, p)
			jellyfin := newJellyfinWithAnime(t)
			addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, playedByAlice(60))
			addJellyfinEpisodes(jellyfin, "Bleach", "78", 1, 1, playedByAlice(1))
			b.addJellyfinAnime(jellyfin)
			first := b.addPlexWith(p, "Frieren", "tvdb://77", nil)
			second := b.addPlexWith(p, "Bleach", "tvdb://78", nil)
			b.includeAllInMirror()
			if bleachFirst {
				first, second = second, first
			}

			included := map[string]int64{}
			for _, src := range b.mediaSources() {
				included[src.URL] = src.ID
			}
			b.setMirrorDirection(included[second.URL], mirrorOff)
			b.mustMirror().assertCounts(t, 1, 0, 0)
			b.setMirrorDirection(included[second.URL], bothWays)
			b.mustMirror().assertCounts(t, 1, 0, 0)
			b.removeServer(jellyfin.URL)

			b.assertLastWatched(map[string]int{"Frieren": 60, "Bleach": 1})
		})
	}
}

func TestARealPlayInTheSecondOfAMarkOnAnotherServerThatReusesItsItemIDCounts(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, _ := animeSetup(t, p)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, playedByAlice(60))
	b.addJellyfinAnime(jellyfin)
	b.addPlexWith(p, "Frieren", "tvdb://77", nil)
	b.includeAllInMirror()
	b.addPlexWith(p, "Bleach", "tvdb://78", played(0))

	b.mustMirror().assertCounts(t, 1, 0, 0)

	b.assertLastWatched(map[string]int{"Frieren": 60, "Bleach": 0})
}

func TestTheFalseDateOfAnEpisodeIdentifiedDifferentlySinceIsReplacedOnlyWhileItIsCertainlyTheSame(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(plex *plexservertest.Server)
		want   int
	}{
		"an ID it did not have":        {func(plex *plexservertest.Server) { plex.Reidentify(plexItem(0), "tvdb://1", "imdb://tt1") }, 60},
		"no IDs any more":              {func(plex *plexservertest.Server) { plex.Reidentify(plexItem(0)) }, 60},
		"another ID":                   {func(plex *plexservertest.Server) { plex.Reidentify(plexItem(0), "tvdb://2") }, -1},
		"one ID the same, one not":     {func(plex *plexservertest.Server) { plex.Reidentify(plexItem(0), "tvdb://1", "tmdb://11") }, -1},
		"another show":                 {func(plex *plexservertest.Server) { plex.SetShowGUIDs("2", "Frieren", "tvdb://500") }, -1},
		"no IDs, server not known":     {func(plex *plexservertest.Server) { plex.Reidentify(plexItem(0)); forgetIdentity(plex) }, 60},
		"another ID, server not known": {func(plex *plexservertest.Server) { plex.Reidentify(plexItem(0), "tvdb://2"); forgetIdentity(plex) }, -1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startApp(t)
			b, _ := animeSetup(t, p)
			jellyfin := newJellyfinWithAnime(t)
			jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
			ids := map[string]string{"Tvdb": "1", "Tmdb": "10"}
			jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "x", PlayedBy: playedByAlice(60), ProviderIDs: ids})
			b.addJellyfinAnime(jellyfin)
			plex := b.addPlexWith(p, "Frieren", "tvdb://77", withGUIDs("tvdb://1", "tmdb://10"))
			b.includeAllInMirror()
			b.mustMirror().assertCounts(t, 1, 0, 0)

			for _, src := range b.mediaSources() {
				b.removeMediaSource(src.ID)
			}
			b.addPlexAnimeAt(otherAddress(plex.URL))
			c.change(plex)

			b.assertLastWatched(map[string]int{"Frieren": c.want})
		})
	}
}

func forgetIdentity(plex *plexservertest.Server) {
	plex.SetMachineIdentifier(func(string) string { return "" })
}
