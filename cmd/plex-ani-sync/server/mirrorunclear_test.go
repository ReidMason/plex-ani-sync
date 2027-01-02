package server_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

// startUnclearMark finishes the first Episode on Plex, which is mirrored to Jellyfin at once. The third server goes down as it is marked.
func startUnclearMark(t *testing.T) (*webhookMirror, *jellyfinservertest.Server) {
	t.Helper()
	w := startWebhookMirror(t)
	third := w.addThird(true)
	w.b.mustMirror()
	w.clock.Advance(time.Hour)
	third.GoDownOnMark(false)
	w.playOnPlex(21)
	w.quiet()
	return w, third
}

func TestAPlayIsRealAfterAnUnclearMarkOnAnotherServer(t *testing.T) {
	t.Parallel()
	w, _ := startUnclearMark(t)
	w.clock.Advance(time.Minute)
	w.jellyfin.Unwatch(jellyfinID(21), "alice")
	w.clock.Advance(time.Minute)
	w.plex.PlayAt(plexID(21), w.clock.Now())
	w.clock.Advance(time.Hour)

	w.b.mustMirror()

	assertUnmarks(t, w.plex)
}

func TestAnUnclearMarkKeepsTheRealDateOfAnotherServer(t *testing.T) {
	t.Parallel()
	w, third := startUnclearMark(t)
	finishedAt := w.plex.PlaysOf(plexID(21)).Last
	w.clock.Advance(time.Hour)
	third.SetDown(false)

	w.b.mustMirror()

	if got := third.PlaysOf(jellyfinID(21), "alice").Last; !got.Equal(finishedAt) {
		t.Errorf("marked as played at %v, want %v", got, finishedAt)
	}
}

// unwatchUnclearly has the first Episode unwatched on Plex, then watched again on Jellyfin, which can't be read until the third server was asked to unwatch it.
func unwatchUnclearly(t *testing.T, isCarriedOut bool) (p *app, b *browser, plex *plexservertest.Server, jellyfin, third *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin = mirroredToJellyfin(t)
	third = b.addMirrored(t, bothWays, playedByAlice(70))
	b.mustMirror()
	p.clock.Advance(time.Hour)
	plex.Unwatch(plexItem(0))
	p.clock.Advance(time.Hour)
	jellyfin.PlayAt(jellyfinItem(0), "alice", p.clock.Now())
	jellyfin.SetDown(true)
	p.clock.Advance(time.Hour)
	third.GoDownOnMark(isCarriedOut)
	b.mustMirror()
	p.clock.Advance(time.Hour)
	return p, b, plex, jellyfin, third
}

func TestAnUnwatchWithALostReplyIsNotTakenForTheUsers(t *testing.T) {
	t.Parallel()
	for name, isCarriedOut := range map[string]bool{"carried out": true, "not carried out": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, plex, jellyfin, third := unwatchUnclearly(t, isCarriedOut)
			jellyfin.SetDown(false)
			b.mustMirror()
			p.clock.Advance(time.Hour)
			third.SetDown(false)

			b.mustMirror()

			assertUnmarks(t, jellyfin)
			assertUnmarks(t, plex)
			for name, count := range map[string]int{"plex": plex.PlaysOf(plexItem(0)).Count, "third": third.PlaysOf(jellyfinItem(0), "alice").Count} {
				if count == 0 {
					t.Errorf("unplayed on %s, want the later play of jellyfin", name)
				}
			}
		})
	}
}
