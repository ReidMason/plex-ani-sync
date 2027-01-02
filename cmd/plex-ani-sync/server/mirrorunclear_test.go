package server_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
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
