package server_test

import (
	"net/http"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
)

func (b *browser) needsSignIn(sourceID int64) bool {
	b.t.Helper()
	for _, src := range b.mediaSources() {
		if src.ID == sourceID {
			return src.NeedsSignIn
		}
	}
	b.t.Fatalf("media source %d is not listed", sourceID)
	return false
}

func TestARejectedTokenMarksOnlyThatSourceUntilItCanBeReadAgain(t *testing.T) {
	t.Parallel()
	for name, read := range map[string]func(b *browser, sourceID int64){
		"listing Libraries": func(b *browser, sourceID int64) { b.libraries(sourceID) },
		"listing Shows":     func(b *browser, _ int64) { b.animeList() },
		"a sync":            func(b *browser, _ int64) { b.syncNow() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, revoked := jellyfinOnly(t, withFourEntries)
			src := b.addJellyfinAnime(revoked)
			other := b.addJellyfinAnime(newJellyfinWithAnime(t))
			linkedToList(p, b)
			restore := revoked.RevokeTokens()

			read(b, src.ID)
			rejected, otherRejected := b.needsSignIn(src.ID), b.needsSignIn(other.ID)
			b.app = startApp(t, restartOf(p))
			afterRestart := b.needsSignIn(src.ID)
			restore()
			read(b, src.ID)

			if !rejected || otherRejected || !afterRestart {
				t.Errorf("needs sign-in %v, other source %v, after a restart %v", rejected, otherRejected, afterRestart)
			}
			if b.needsSignIn(src.ID) {
				t.Error("still needs sign-in after a successful read")
			}
		})
	}
}

func TestAServerThatIsDownDoesNotNeedSignInAndIsNotContactedForItsStatus(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]func(*jellyfinservertest.Server){
		"down":                          func(s *jellyfinservertest.Server) { s.SetDown(true) },
		"answering with something else": (*jellyfinservertest.Server).Garble,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, srv := jellyfinOnly(t)
			src := b.addJellyfinAnime(srv)
			fail(srv)
			librariesStatus, _ := b.libraries(src.ID)
			b.animeList()
			before := len(srv.Requests())

			needsSignIn := b.needsSignIn(src.ID)

			if librariesStatus == http.StatusOK || needsSignIn {
				t.Errorf("libraries status %d, needs sign-in %v", librariesStatus, needsSignIn)
			}
			if len(srv.Requests()) != before {
				t.Error("listing the Media Sources contacted the server")
			}
		})
	}
}
