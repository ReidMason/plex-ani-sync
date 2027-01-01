package server_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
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

const bobsPassword = "bobs-jellyfin-password"

func jellyfinPath(sourceID int64, action string) string {
	return fmt.Sprintf("/api/media-sources/jellyfin/%d/%s", sourceID, action)
}

func (b *browser) signInAgain(sourceID int64, username, password string) (int, mediaSource, mediaError) {
	b.t.Helper()
	status, raw := b.postJSON(jellyfinPath(sourceID, "sign-in"), map[string]string{"username": username, "password": password})
	var src mediaSource
	var e mediaError
	_ = json.Unmarshal(raw, &src)
	_ = json.Unmarshal(raw, &e)
	return status, src, e
}

func (b *browser) startSigningInAgain(sourceID int64) quickConnect {
	b.t.Helper()
	status, raw := b.postJSON(jellyfinPath(sourceID, "quick-connect"), nil)
	var q quickConnect
	_ = json.Unmarshal(raw, &q)
	if status != http.StatusOK || q.Code == "" || q.Request == "" {
		b.t.Fatalf("start: %d %s", status, raw)
	}
	return q
}

func (b *browser) pollSigningInAgain(sourceID int64, request string) (int, quickConnectPoll) {
	b.t.Helper()
	status, raw := b.postJSON(jellyfinPath(sourceID, "quick-connect/poll"), map[string]string{"request": request})
	var got quickConnectPoll
	_ = json.Unmarshal(raw, &got)
	return status, got
}

func watchedByTwoUsers(t *testing.T, opts ...appOption) (*app, *browser, *jellyfinservertest.Server, mediaSource) {
	t.Helper()
	p, b, srv := jellyfinOnly(t, append(opts, withFourEntries)...)
	srv.AddUser("bob", bobsPassword)
	bob := map[string]time.Time{"bob": testStart.AddDate(0, 0, -1)}
	both := playedByAlice(1)
	both["bob"] = bob["bob"]
	addJellyfinEpisodes(srv, "Current", "1", 1, 2, both)
	addJellyfinEpisodes(srv, "Current", "1", 3, 5, bob)
	src := b.addJellyfinAnime(srv)
	return p, b, srv, src
}

func (b *browser) watchedEpisodes() int {
	b.t.Helper()
	status, list := b.animeList()
	if status != http.StatusOK || len(list.Shows) != 1 || len(list.Unavailable) != 0 {
		b.t.Fatalf("anime %d %+v", status, list)
	}
	watched := 0
	for _, e := range list.Shows[0].Seasons[0].Episodes {
		if e.Watched {
			watched++
		}
	}
	return watched
}

func TestSigningInAgainKeepsTheUsersChoicesAndReadsAsTheNewUser(t *testing.T) {
	t.Parallel()
	for name, signInAsBob := range map[string]func(*browser, *jellyfinservertest.Server, int64) (int, mediaSource){
		"password": func(b *browser, _ *jellyfinservertest.Server, sourceID int64) (int, mediaSource) {
			status, src, _ := b.signInAgain(sourceID, "bob", bobsPassword)
			return status, src
		},
		"Quick Connect": func(b *browser, srv *jellyfinservertest.Server, sourceID int64) (int, mediaSource) {
			q := b.startSigningInAgain(sourceID)
			if status, got := b.pollSigningInAgain(sourceID, q.Request); status != http.StatusOK || got.Status != "pending" {
				b.t.Errorf("before approval: %d %+v", status, got)
			}
			srv.Approve(q.Code, "bob")
			status, got := b.pollSigningInAgain(sourceID, q.Request)
			if got.Status != "approved" {
				b.t.Errorf("after approval: %d %+v", status, got)
			}
			return status, got.MediaSource
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, srv, src := watchedByTwoUsers(t)
			linkedToList(p, b)
			b.setMirrorDirection(src.ID, bothWays)
			asAlice := b.watchedEpisodes()
			srv.RevokeTokens()
			b.syncNow()
			if !b.needsSignIn(src.ID) {
				t.Fatal("the rejected source doesn't need sign-in")
			}

			status, got := signInAsBob(b, srv, src.ID)

			if status != http.StatusOK || got != src {
				t.Fatalf("status %d source %+v, want %+v", status, got, src)
			}
			if list := b.mediaSources(); len(list) != 1 || list[0] != src {
				t.Errorf("list %+v", list)
			}
			if got := b.mirrorDirections(); got[src.ID] != bothWays {
				t.Errorf("mirror directions %v, want the choice kept", got)
			}
			if _, libraries := b.libraries(src.ID); len(libraries) != 1 || !libraries[0].Selected {
				t.Errorf("libraries %+v, want the choice kept", libraries)
			}
			if asBob := b.watchedEpisodes(); asAlice != 2 || asBob != 5 {
				t.Errorf("watched %d then %d, want 2 as alice then 5 as bob", asAlice, asBob)
			}
			_, plan := b.syncNow()
			if change := plan.change(10); change == nil || change.Proposed.Progress != 5 || len(plan.Unavailable) != 0 {
				t.Errorf("plan %+v", plan)
			}
		})
	}
}

func TestSigningInAgainRevokesTheOldTokenAsABestEffort(t *testing.T) {
	t.Parallel()
	t.Run("revoked", func(t *testing.T) {
		t.Parallel()
		_, b, srv, src := watchedByTwoUsers(t)
		old := srv.Sessions()[0]

		status, _, _ := b.signInAgain(src.ID, "alice", jellyfinPassword)

		if got := srv.Sessions(); status != http.StatusOK || len(got) != 1 || got[0].DeviceID == old.DeviceID {
			t.Errorf("status %d sessions %+v, want only the new one", status, got)
		}
		b.watchedEpisodes()
	})
	t.Run("not revocable", func(t *testing.T) {
		t.Parallel()
		_, b, srv, src := watchedByTwoUsers(t)
		b.watchedEpisodes()
		srv.FailSignOuts()

		status, _, _ := b.signInAgain(src.ID, "bob", bobsPassword)

		if got := b.watchedEpisodes(); status != http.StatusOK || got != 5 {
			t.Errorf("status %d watched %d, want the new sign-in used", status, got)
		}
	})
	t.Run("stored token unreadable", func(t *testing.T) {
		t.Parallel()
		p, b, _, src := watchedByTwoUsers(t)
		b.app = startApp(t, restartOf(p), withEncryptionKey(bytes.Repeat([]byte{7}, 32)))

		status, _, _ := b.signInAgain(src.ID, "bob", bobsPassword)

		if got := b.watchedEpisodes(); status != http.StatusOK || got != 5 || b.needsSignIn(src.ID) {
			t.Errorf("status %d watched %d", status, got)
		}
	})
}

func TestAReadStartedWithTheOldSignInDoesNotAffectTheNewOne(t *testing.T) {
	t.Parallel()
	readWhileSigningInAgain := func(b *browser, srv *jellyfinservertest.Server, src mediaSource, path string, responses int) {
		computed, release := srv.HoldResponses(path)
		defer release()
		done := make(chan struct{})
		go func() {
			defer close(done)
			b.animeList()
		}()
		for range responses {
			<-computed
		}
		if status, _, e := b.signInAgain(src.ID, "bob", bobsPassword); status != http.StatusOK {
			b.t.Errorf("sign in again: %d %+v", status, e)
		}
		release()
		<-done
	}
	t.Run("by leaving its Shows in the cache", func(t *testing.T) {
		t.Parallel()
		_, b, srv, src := watchedByTwoUsers(t)

		readWhileSigningInAgain(b, srv, src, "/Items", 2)

		if got := b.watchedEpisodes(); got != 5 {
			t.Errorf("watched %d, want bob's 5", got)
		}
	})
	t.Run("by reporting that it was rejected", func(t *testing.T) {
		t.Parallel()
		_, b, srv, src := watchedByTwoUsers(t)
		srv.RevokeTokens()

		readWhileSigningInAgain(b, srv, src, "/UserViews", 1)

		if b.needsSignIn(src.ID) {
			t.Error("the new sign-in is reported as rejected")
		}
	})
}

func TestPollingAnApprovedCodeAtOnceLeavesTheSourceSignedIn(t *testing.T) {
	t.Parallel()
	_, b, srv, src := watchedByTwoUsers(t)
	q := b.startSigningInAgain(src.ID)
	srv.Approve(q.Code, "bob")

	polls := make(chan quickConnectPoll)
	for range 4 {
		go func() {
			_, got := b.pollSigningInAgain(src.ID, q.Request)
			polls <- got
		}()
	}
	for range 4 {
		if got := <-polls; got.Status != "approved" || got.MediaSource != src {
			t.Errorf("poll = %+v", got)
		}
	}

	if got := b.watchedEpisodes(); got != 5 || len(srv.Sessions()) != 1 {
		t.Errorf("watched %d, sessions %+v", got, srv.Sessions())
	}
}

func TestQuickConnectTurnedOffWhileSigningInAgainSaysSo(t *testing.T) {
	t.Parallel()
	_, b, srv, src := watchedByTwoUsers(t)
	q := b.startSigningInAgain(src.ID)
	srv.SetQuickConnectOff()

	if status, got := b.pollSigningInAgain(src.ID, q.Request); status != http.StatusConflict || got.Error != "quick_connect_disabled" {
		t.Errorf("poll = %d %+v", status, got)
	}
	if status, _, e := b.signInAgain(src.ID, "bob", bobsPassword); status != http.StatusOK || b.watchedEpisodes() != 5 {
		t.Errorf("with a password: %d %+v", status, e)
	}
}

func TestSigningInAgainAtOnceLeavesOneWorkingSignIn(t *testing.T) {
	t.Parallel()
	_, b, srv, src := watchedByTwoUsers(t)

	statuses := make(chan int)
	for range 4 {
		go func() {
			status, _, _ := b.signInAgain(src.ID, "bob", bobsPassword)
			statuses <- status
		}()
	}
	for range 4 {
		if status := <-statuses; status != http.StatusOK {
			t.Errorf("status %d", status)
		}
	}

	if got := b.watchedEpisodes(); got != 5 || len(srv.Sessions()) != 1 {
		t.Errorf("watched %d, sessions %+v", got, srv.Sessions())
	}
}

func TestACodeApprovedAfterAnotherSignInDoesNotReplaceIt(t *testing.T) {
	t.Parallel()
	for name, approveFirst := range map[string]bool{"already used": true, "not used yet": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, srv, src := watchedByTwoUsers(t)
			q := b.startSigningInAgain(src.ID)
			if approveFirst {
				srv.Approve(q.Code, "alice")
				b.pollSigningInAgain(src.ID, q.Request)
			}
			b.signInAgain(src.ID, "bob", bobsPassword)
			if !approveFirst {
				srv.Approve(q.Code, "alice")
			}

			status, got := b.pollSigningInAgain(src.ID, q.Request)

			if status != http.StatusNotFound || got.Error != "quick_connect_expired" {
				t.Errorf("poll = %d %+v", status, got)
			}
			if watched := b.watchedEpisodes(); watched != 5 || len(srv.Sessions()) != 1 {
				t.Errorf("watched %d, sessions %+v, want only bob's sign-in", watched, srv.Sessions())
			}
		})
	}
}

func TestSigningInAgainWithACodeWhoseTokenWasRevokedSavesNothing(t *testing.T) {
	t.Parallel()
	for name, usedBefore := range map[string]bool{"before it was used": false, "after it was used": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, srv, src := watchedByTwoUsers(t)
			q := b.startSigningInAgain(src.ID)
			restore := func() {}
			if !usedBefore {
				restore = srv.RevokeTokens()
			}
			srv.Approve(q.Code, "bob")
			if usedBefore {
				b.pollSigningInAgain(src.ID, q.Request)
			}
			srv.RevokeTokens()
			restore()

			status, got := b.pollSigningInAgain(src.ID, q.Request)

			if status != http.StatusNotFound || got.Error != "quick_connect_expired" {
				t.Errorf("poll = %d %+v", status, got)
			}
			if !usedBefore && b.watchedEpisodes() != 2 {
				t.Error("alice's sign-in wasn't kept")
			}
		})
	}
}

func TestAQuickConnectRequestOnlyDoesWhatItWasIssuedFor(t *testing.T) {
	t.Parallel()
	p, alice, srv, src := watchedByTwoUsers(t)
	otherServer := newJellyfin(t)
	other := alice.mustAddJellyfin(otherServer)
	carol := p.signedIn("sub-carol", "Carol")
	carols := carol.mustAddJellyfin(srv)
	again := alice.startSigningInAgain(src.ID)
	srv.Approve(again.Code, "bob")
	added := newJellyfin(t)
	toAdd := alice.mustStartQuickConnect(added)
	added.Approve(toAdd.Code, "alice")
	addedSrc := alice.mustAddJellyfin(added)
	before := len(srv.Requests()) + len(added.Requests()) + len(otherServer.Requests())

	for name, poll := range map[string]func() (int, quickConnectPoll){
		"another User's source at the same address": func() (int, quickConnectPoll) { return carol.pollSigningInAgain(carols.ID, again.Request) },
		"another source of the same User":           func() (int, quickConnectPoll) { return alice.pollSigningInAgain(other.ID, again.Request) },
		"adding the server":                         func() (int, quickConnectPoll) { return alice.pollQuickConnect(srv.URL, again.Request) },
		"signing in again with one for adding":      func() (int, quickConnectPoll) { return alice.pollSigningInAgain(addedSrc.ID, toAdd.Request) },
		"an empty request":                          func() (int, quickConnectPoll) { return alice.pollSigningInAgain(src.ID, "") },
	} {
		if status, got := poll(); status != http.StatusNotFound || got.Error != "quick_connect_expired" {
			t.Errorf("%s: %d %+v", name, status, got)
		}
	}

	if after := len(srv.Requests()) + len(added.Requests()) + len(otherServer.Requests()); after != before {
		t.Error("a refused request still reached a server")
	}
	if status, got := alice.pollSigningInAgain(src.ID, again.Request); status != http.StatusOK || got.Status != "approved" {
		t.Errorf("its own source: %d %+v", status, got)
	}
}

func TestOnlyTheOwnerOfAJellyfinSourceCanSignInToItAgain(t *testing.T) {
	t.Parallel()
	p, alice, srv, src := watchedByTwoUsers(t)
	alice.link(p, "tok-a", "alice_plex")
	plexServer := plexservertest.New(t)
	plexServer.Allow("tok-a")
	plexSource := alice.mustAdd(plexServer.URL)
	q := alice.startSigningInAgain(src.ID)
	srv.Approve(q.Code, "bob")
	bob := p.signedIn("sub-bob", "Bob")
	before, plexBefore := len(srv.Requests()), plexServer.Requests()

	for name, c := range map[string]struct {
		browser  *browser
		sourceID int64
		status   int
	}{
		"another User":      {bob, src.ID, http.StatusNotFound},
		"no session":        {p.browser(), src.ID, http.StatusUnauthorized},
		"a Plex source":     {alice, plexSource.ID, http.StatusNotFound},
		"an unknown source": {alice, 9999, http.StatusNotFound},
	} {
		for action, body := range map[string]map[string]string{
			"check":              nil,
			"sign-in":            {"username": "bob", "password": bobsPassword},
			"quick-connect":      nil,
			"quick-connect/poll": {"request": q.Request},
		} {
			if status, raw := c.browser.postJSON(jellyfinPath(c.sourceID, action), body); status != c.status || strings.Contains(string(raw), "expired") {
				t.Errorf("%s: %s = %d %s, want %d", name, action, status, raw, c.status)
			}
		}
	}

	if len(srv.Requests()) != before || plexServer.Requests() != plexBefore {
		t.Error("a refused request still reached a server")
	}
	if got := alice.watchedEpisodes(); got != 2 {
		t.Errorf("watched %d, want alice's sign-in kept", got)
	}
}

func TestAFailedSignInAgainKeepsTheOldSignIn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		breakIt            func(*jellyfinservertest.Server)
		username, password string
		status             int
		code               string
	}{
		"wrong password": {func(*jellyfinservertest.Server) {}, "alice", "wrong", http.StatusForbidden, "wrong_credentials"},
		"blank username": {func(*jellyfinservertest.Server) {}, " ", jellyfinPassword, http.StatusForbidden, "wrong_credentials"},
		"too old":        {func(s *jellyfinservertest.Server) { s.SetVersion("10.10.7") }, "alice", jellyfinPassword, http.StatusUnprocessableEntity, "jellyfin_too_old"},
		"down":           {func(s *jellyfinservertest.Server) { s.SetDown(true) }, "alice", jellyfinPassword, http.StatusBadGateway, "unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, b, srv, src := watchedByTwoUsers(t)
			kept := srv.Sessions()[0]
			c.breakIt(srv)

			status, _, e := b.signInAgain(src.ID, c.username, c.password)
			srv.SetDown(false)

			if status != c.status || e.Error != c.code {
				t.Errorf("status %d %q, want %d %q", status, e.Error, c.status, c.code)
			}
			if got := srv.Sessions(); len(got) != 1 || got[0] != kept || b.watchedEpisodes() != 2 {
				t.Errorf("sessions %+v, want %+v kept", got, kept)
			}
		})
	}
}

func TestASourceRemovedWhileSigningInAgainLeavesNoSignInBehind(t *testing.T) {
	t.Parallel()
	_, b, srv, src := watchedByTwoUsers(t)
	computed, release := srv.HoldResponses("/Users/AuthenticateByName")
	defer release()
	done := make(chan int)
	go func() {
		status, _, _ := b.signInAgain(src.ID, "bob", bobsPassword)
		done <- status
	}()
	<-computed

	b.removeMediaSource(src.ID)
	release()

	if status := <-done; status != http.StatusNotFound || len(srv.Sessions()) != 0 || len(b.mediaSources()) != 0 {
		t.Errorf("status %d, sessions %+v, list %+v", status, srv.Sessions(), b.mediaSources())
	}
}

func TestCheckingASourceSaysHowItCanBeSignedInToAgain(t *testing.T) {
	t.Parallel()
	_, b, srv, src := watchedByTwoUsers(t)
	check := func() (int, string) {
		status, raw := b.postJSON(jellyfinPath(src.ID, "check"), nil)
		return status, strings.TrimSpace(string(raw))
	}

	onStatus, on := check()
	srv.SetQuickConnectOff()
	offStatus, off := check()
	startStatus, _ := b.postJSON(jellyfinPath(src.ID, "quick-connect"), nil)

	answer := func(enabled bool) string { return fmt.Sprintf(`{"url":%q,"quickConnectEnabled":%t}`, srv.URL, enabled) }
	if onStatus != http.StatusOK || on != answer(true) || offStatus != http.StatusOK || off != answer(false) {
		t.Errorf("on %d %s, off %d %s", onStatus, on, offStatus, off)
	}
	if startStatus != http.StatusConflict {
		t.Errorf("start while off = %d", startStatus)
	}
}

func TestSigningInAgainKeepsItsSecretsInTheApp(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	p, b, srv, src := watchedByTwoUsers(t, captured)
	srv.FailSignOuts()
	var responses bytes.Buffer
	send := func(action string, body map[string]string) []byte {
		_, raw := b.postJSON(jellyfinPath(src.ID, action), body)
		responses.Write(raw)
		return raw
	}

	send("check", nil)
	send("sign-in", map[string]string{"username": "bob", "password": "a-mistyped-password"})
	send("sign-in", map[string]string{"username": "bob", "password": bobsPassword})
	var q quickConnect
	_ = json.Unmarshal(send("quick-connect", nil), &q)
	secret := srv.QuickConnectSecrets()[0]
	send("quick-connect/poll", map[string]string{"request": q.Request})
	srv.Approve(q.Code, "alice")
	send("quick-connect/poll", map[string]string{"request": q.Request})
	b.watchedEpisodes()
	srv.SetDown(true)
	send("sign-in", map[string]string{"username": "bob", "password": bobsPassword})

	tokens := srv.IssuedTokens()
	if len(tokens) != 3 {
		t.Fatalf("%d tokens issued, want 3", len(tokens))
	}
	opened, _ := base64.StdEncoding.DecodeString(q.Request)
	responses.Write(opened)
	assertStored(t, p.dbURL, []byte(srv.URL))
	for _, value := range append(tokens, secret, bobsPassword, "a-mistyped-password") {
		assertNotStored(t, p.dbURL, []byte(value))
		if strings.Contains(logs.String(), value) {
			t.Errorf("logs hold %q:\n%s", value, logs)
		}
		if strings.Contains(responses.String(), value) {
			t.Errorf("the browser received %q:\n%s", value, responses.String())
		}
	}
}
