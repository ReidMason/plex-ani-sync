package server_test

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const (
	doubleOnPlex     = plexRoot + "/Season 01/05-06.mkv"
	doubleOnJellyfin = jellyfinRoot + `\Season 01\05-06.mkv`
)

// jellyfinListings are of a file Plex has as Episodes 1x5 and 1x6.
var jellyfinListings = map[string]jellyfinservertest.Episode{
	"1x5":     {Season: 1, Number: 5},
	"1x5-6":   {Season: 1, Number: 5, NumberEnd: 6},
	"2x1-2":   {Season: 2, Number: 1, NumberEnd: 2},
	"2x1":     {Season: 2, Number: 1, ProviderIDs: map[string]string{"Tvdb": "5"}},
	"special": {Season: 0, Number: 3},
}

func listedEpisodes(e jellyfinservertest.Episode) int { return max(1, e.NumberEnd-e.Number+1) }

func inDoubleFile(guid string, edit func(*plexservertest.Episode)) func(*plexservertest.Episode) {
	return func(e *plexservertest.Episode) {
		atPath(doubleOnPlex, edit)(e)
		e.GUIDs = []string{guid}
	}
}

func assertLogged(t *testing.T, out string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
	for _, secret := range []string{".mkv", "-root", "Season 01"} {
		if strings.Contains(out, secret) {
			t.Errorf("log has %q:\n%s", secret, out)
		}
	}
}

func TestPlayingAFileOnJellyfinMarksEveryEpisodeInItOnPlexTogether(t *testing.T) {
	t.Parallel()
	for name, listed := range jellyfinListings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			listed.Path, listed.PlayedBy = doubleOnJellyfin, playedByAlice(4)
			_, b, plex, _ := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{listed}, func(plex *plexservertest.Server) {
				addEpisodes(plex, "Frieren", 1, 5, 5, inDoubleFile("tvdb://5", nil))
				addEpisodes(plex, "Frieren", 1, 6, 6, inDoubleFile("tvdb://6", nil))
			})

			plan := b.mustMakeMirrorPlan()

			plan.assertProposed(t, plex.URL, "Frieren 1x5", "Frieren 1x6")
			plan.assertSkipped(t)
			changes := plan.changesOn(plex.URL)
			if status, refused := b.applyMirrorPlan(changes[0]); status != 422 || refused.Error != "shared_file_split" {
				t.Errorf("approving one: status %d %+v", status, refused)
			}
			b.mustApplyMirrorPlan(changes...).assertCounts(t, 2, 0, 0)
			assertPlayedOnce(t, plex, 0, 1)
			if again := b.mustMakeMirrorPlan(); len(again.Shows) != 0 || len(again.Skipped) != 0 {
				t.Errorf("afterwards %+v, want nothing left", again)
			}
		})
	}
}

func TestAFileOnJellyfinIsMarkedOnceEveryEpisodeInItIsWatchedOnPlex(t *testing.T) {
	t.Parallel()
	for name, listed := range jellyfinListings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opt, logs := withLogsAt(slog.LevelDebug)
			listed.Path = doubleOnJellyfin
			_, b, plex, jellyfin := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{listed}, func(plex *plexservertest.Server) {
				addEpisodes(plex, "Frieren", 1, 5, 5, inDoubleFile("tvdb://5", played(4)))
				addEpisodes(plex, "Frieren", 1, 6, 6, inDoubleFile("tvdb://6", nil))
			}, opt)

			if plan := b.mustMakeMirrorPlan(); len(plan.Shows) != 0 || len(plan.Skipped) != 0 {
				t.Errorf("with one Watched %+v, want it to wait", plan)
			}
			assertLogged(t, logs.String(), `msg="file compared as a whole"`, `media_source_id=2 stopped_by.media_source_1=1x6`)
			plex.PlayAt(plexItem(1), playedDaysAgo(2))
			plan := b.mustMakeMirrorPlan()

			b.mustApplyMirrorPlan(plan.changesOn(jellyfin.URL)...).assertCounts(t, listedEpisodes(listed), 0, 0)
			assertMarks(t, jellyfin, map[string][]string{jellyfinItem(0): {dateSent(2)}})
		})
	}
}

func TestAFilePartlyPlayedOnPlexIsSkippedWithTheReasonForSharedFiles(t *testing.T) {
	t.Parallel()
	opt, logs := withLogsAt(slog.LevelDebug)
	_, b, plex, _ := plexAndJellyfinToMirror(t, []jellyfinservertest.Episode{{Season: 2, Number: 1, Path: doubleOnJellyfin, PlayedBy: playedByAlice(4)}}, func(plex *plexservertest.Server) {
		addEpisodes(plex, "Frieren", 1, 5, 5, inDoubleFile("tvdb://5", played(4)))
		addEpisodes(plex, "Frieren", 1, 6, 6, inDoubleFile("tvdb://6", nil))
	}, opt)

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, plex.URL)
	plan.assertSkipped(t, "Frieren 1x6 on "+plex.URL+": It shares a file with an episode already played on this server, which marking it could play again")
	assertLogged(t, logs.String(), `season=1 number=6 media_source_id=1 stopped_by.media_source_1=1x5`)
}

func TestABackupOfAFileHoldingSeveralEpisodesIsRestoredAsAWhole(t *testing.T) {
	t.Parallel()
	for name, listed := range jellyfinListings {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opt, logs := withLogsAt(slog.LevelDebug)
			_, b, plex, jellyfin := plexAndJellyfin(t, opt)
			addEpisodes(plex, "Frieren", 1, 5, 5, inDoubleFile("tvdb://5", played(4)))
			addEpisodes(plex, "Frieren", 1, 6, 6, inDoubleFile("tvdb://6", nil))
			listed.Show, listed.Title, listed.Path = "Frieren", "x", doubleOnJellyfin
			jellyfin.AddEpisode(jellyfinAnime, listed)
			jellyfin.SetProviderIDs(jellyfinAnime, "Frieren", map[string]string{"Tvdb": "77"})
			source, target := b.mustAdd(plex.URL), b.mustAddJellyfin(jellyfin)
			half := b.mustBackUp(source)
			plex.PlayAt(plexItem(1), playedDaysAgo(2))
			all := b.mustBackUp(source)

			b.mustMakeRestorePlanTo(half, target).assert(t, nil, nil,
				[]string{"Frieren 1x5: The server holds it together with other episodes, which the backup doesn't have or has with another watched state"})
			assertLogged(t, logs.String(), `msg="file compared as a whole"`, `stopped_by.other=1x6`)
			plan := b.mustMakeRestorePlanTo(all, target)

			b.mustRestore(plan).assertCounts(t, listedEpisodes(listed), 0, 0)
			if got := jellyfin.PlaysOf(jellyfinItem(0), "alice"); got.Count != 1 || !got.Last.Equal(playedDaysAgo(2)) {
				t.Errorf("plays %+v, want one 2 days ago", got)
			}
			onJellyfin := b.mustBackUp(target)
			plex.Unwatch(plexItem(0))
			plex.Unwatch(plexItem(1))
			b.mustMakeRestorePlanTo(onJellyfin, source).assert(t, []string{"Frieren 1x5", "Frieren 1x6"}, nil, nil)
		})
	}
}
