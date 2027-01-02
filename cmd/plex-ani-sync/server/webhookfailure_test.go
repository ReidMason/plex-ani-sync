package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
)

type webhookFailure struct {
	ShowTitle   string
	Episode     *mirrorEpisode
	MarkAs      string
	MediaSource struct{ URL, Kind string }
	Reason      string
	FailedAt    time.Time
}

func (b *browser) webhookFailure() *webhookFailure {
	b.t.Helper()
	return readJSON[*webhookFailure](b, "/api/mirror/webhooks/last-failure")
}

func (w *webhookMirror) assertFailure(want string) {
	w.t.Helper()
	got := "none"
	if f := w.b.webhookFailure(); f != nil {
		episode := "-"
		if f.Episode != nil {
			episode = fmt.Sprintf("%dx%d", f.Episode.Season, *f.Episode.Number)
		}
		got = fmt.Sprintf("%s %s %s on %s: %s", f.ShowTitle, episode, f.MarkAs, f.MediaSource.Kind, f.Reason)
	}
	if got != want {
		w.t.Errorf("last failure %q, want %q", got, want)
	}
}

const (
	noFailure      = "none"
	refusedEpisode = "Frieren 1x1 watched on jellyfin: The server gave no clear answer, so it may or may not have been marked"
)

func withFailedChange(t *testing.T) *webhookMirror {
	t.Helper()
	w := startWebhookMirror(t)
	w.assertFailure(noFailure)
	w.jellyfin.FailMarks(jellyfinID(21))
	w.playOnPlex(21)
	w.quiet()
	w.assertFailure(refusedEpisode)
	return w
}

func TestAWebhookChangeThatFailedIsShownToItsUserOnly(t *testing.T) {
	t.Parallel()
	w := withFailedChange(t)

	if f := w.b.webhookFailure(); !f.FailedAt.Equal(w.clock.Now()) || f.MediaSource.URL != w.jellyfin.URL {
		t.Errorf("failure %+v, want it at %v", f, w.clock.Now())
	}
	if last := w.b.lastMirrorRun(); last != nil {
		t.Errorf("last run %+v, want it left alone", last)
	}
	if got := w.signedIn("sub-bob", "Bob").webhookFailure(); got != nil {
		t.Errorf("bob sees %+v", got)
	}
	if resp := w.browser().get(w.URL + "/api/mirror/webhooks/last-failure"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session: status %d", resp.StatusCode)
	}
}

func TestANewerWebhookFailureReplacesTheEarlierOne(t *testing.T) {
	t.Parallel()
	w := withFailedChange(t)
	w.jellyfin.FailMarks(jellyfinID(33))

	w.playOnPlex(33)
	w.quiet()

	w.assertFailure("Mushishi 1x3 watched on jellyfin: The server gave no clear answer, so it may or may not have been marked")
}

func TestAWebhookFailureGoesOnceALaterRunForThatShowSucceeds(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(w *webhookMirror){
		"webhook": func(w *webhookMirror) { w.send(finishedOnPlex, 21); w.quiet() },
		"manual":  func(w *webhookMirror) { w.b.mustMirror() },
		"scheduled": func(w *webhookMirror) {
			if !w.b.scheduledMirror().Enabled {
				w.b.setScheduledMirror(true)
				w.awaitStartingPoints(2)
			}
			w.b.nextNight()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := withFailedChange(t)

			w.playOnPlex(33)
			w.quiet()
			w.assertFailure(refusedEpisode)
			run(w)
			w.assertFailure(refusedEpisode)
			w.jellyfin.FailMarks()
			run(w)

			w.assertFailure(noFailure)
		})
	}
}

func TestAWebhookFailureIsKeptWhenItIsTurnedOffAndTheAppRestarts(t *testing.T) {
	t.Parallel()
	w := withFailedChange(t)
	w.b.setWebhookMirror(false)
	w.assertFailure(refusedEpisode)

	w.app = startApp(t, restartOf(w.app))
	w.b = w.signedIn("sub-alice", "Alice")

	w.assertFailure(refusedEpisode)
}

func TestAFailedBackupThatStoppedAnUnwatchIsShown(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.plex.AddLibrary("9", "show", "Other")
	w.plex.FailLibrary("9")

	w.unwatchOnJellyfin(23)
	w.quiet()

	w.assertNothingChanged()
	if f := w.b.webhookFailure(); f == nil || f.MarkAs != "unwatched" || f.MediaSource.Kind != "plex" || *f.Episode.Number != 3 || !strings.HasPrefix(f.Reason, notBackedUp+". ") {
		t.Errorf("failure %+v", f)
	}
}

func TestAnUnavailableServerThatStoppedAShowIsShownUntilItIsMirrored(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.SetDown(true)
	w.send(finishedOnPlex, 22)
	w.quiet()
	w.assertFailure(noFailure)

	w.playOnPlex(21)
	w.quiet()
	w.assertFailure("Frieren 1x1 watched on jellyfin: Not tried, because this server could not be read")
	w.jellyfin.SetDown(false)
	w.send(finishedOnPlex, 21)
	w.quiet()

	w.assertFailure(noFailure)
	w.assertChanged(nil, nil, []int{21}, nil)
}

func TestAnUnavailableServerIsShownWhenTheOthersWereMirrored(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		direction string
		hasShow   bool
		want      string
	}{
		"both ways":               {bothWays, true, "Frieren 1x1 watched on jellyfin: Not tried, because this server could not be read"},
		"only copied from":        {copyFrom, true, noFailure},
		"without the show so far": {bothWays, false, noFailure},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := startWebhookMirror(t)
			var third *jellyfinservertest.Server
			if c.hasShow {
				third = w.addThird(true)
			} else {
				third = newJellyfinWithAnime(t)
				addJellyfinEpisodes(third, "Bleach", "80", 1, 2, nil)
				w.b.includeInMirror(w.b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
			}
			w.b.setDirectionOf(third.URL, c.direction)
			w.b.mustMirror()
			third.SetDown(true)

			w.playOnPlex(21)
			w.quiet()

			w.assertChanged(nil, nil, []int{21}, nil)
			w.assertFailure(c.want)
			w.playOnPlex(24)
			w.quiet()
			if c.want != noFailure {
				w.assertFailure("Frieren 1x4 watched on jellyfin: Not tried, because this server could not be read")
			}
			w.send(finishedOnPlex, 24)
			w.quiet()
			if (w.b.webhookFailure() == nil) != (c.want == noFailure) {
				t.Errorf("failure %+v while the server is still unavailable", w.b.webhookFailure())
			}
			third.SetDown(false)
			w.b.mustMirror()
			w.assertFailure(noFailure)
		})
	}
}

func TestAServerThatCannotBeReadAboutItsOwnMessageIsShown(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.PlayAt(jellyfinID(21), "alice", w.clock.Now())
	w.send(finishedOnJellyfin, 21)
	w.jellyfin.SetDown(true)
	w.quiet()
	w.assertFailure(" -  on jellyfin: Not tried, because this server could not be read")
	w.jellyfin.SetDown(false)

	w.playOnPlex(33)
	w.quiet()
	w.assertFailure(" -  on jellyfin: Not tried, because this server could not be read")
	w.send(finishedOnJellyfin, 21)
	w.quiet()

	w.assertFailure(noFailure)
	w.assertChanged([]int{21}, nil, []int{33}, nil)
}
