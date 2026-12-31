package server_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const jellyfinPassword = "correct-horse-battery"

func (b *browser) postJSON(path string, body any) (int, []byte) {
	b.t.Helper()
	payload, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, b.app.URL+path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (b *browser) addJellyfin(serverURL, username, password string) (int, mediaSource, mediaError) {
	b.t.Helper()
	status, raw := b.postJSON("/api/media-sources/jellyfin", map[string]string{"url": serverURL, "username": username, "password": password})
	var src mediaSource
	var e mediaError
	_ = json.Unmarshal(raw, &src)
	_ = json.Unmarshal(raw, &e)
	return status, src, e
}

func (b *browser) mustAddJellyfin(srv *jellyfinservertest.Server) mediaSource {
	b.t.Helper()
	status, src, e := b.addJellyfin(srv.URL, "alice", jellyfinPassword)
	if status != http.StatusCreated {
		b.t.Fatalf("add %s: %d %+v", srv.URL, status, e)
	}
	return src
}

func newJellyfin(t *testing.T) *jellyfinservertest.Server {
	t.Helper()
	srv := jellyfinservertest.New(t)
	srv.AddUser("alice", jellyfinPassword)
	return srv
}

func TestAddingAJellyfinServerNeedsNoPlexAccount(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)

	status, src, e := b.addJellyfin(srv.URL+"/", "alice", jellyfinPassword)

	if status != http.StatusCreated || src.URL != srv.URL || src.ID == 0 || src.Kind != "jellyfin" {
		t.Fatalf("status %d src %+v error %+v", status, src, e)
	}
	if got := b.mediaSources(); len(got) != 1 || got[0] != src {
		t.Errorf("list = %+v", got)
	}
}

func TestAJellyfinServerIsListedBesidePlexOnes(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	plexServer := plexservertest.New(t)
	plexServer.Allow("tok-a")

	b.mustAdd(plexServer.URL)
	b.mustAddJellyfin(newJellyfin(t))

	if got := b.mediaSources(); len(got) != 2 || got[0].Kind != "plex" || got[1].Kind != "jellyfin" || got[1].NeedsSignIn {
		t.Errorf("list = %+v", got)
	}
}

func TestAJellyfinServerBelowASubPathCanBeAddedAndRemoved(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := jellyfinservertest.NewAt(t, "/media/jellyfin")
	srv.AddUser("alice", jellyfinPassword)

	src := b.mustAddJellyfin(srv)
	status := b.removeMediaSource(src.ID)

	if src.URL != srv.URL || status != http.StatusNoContent || len(srv.Sessions()) != 0 {
		t.Errorf("source %+v, remove status %d, sessions %+v", src, status, srv.Sessions())
	}
}

func TestAnUnusableJellyfinServerGivesItsOwnErrorBeforeAnyCredentialsAreSent(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	old, unfinished, behindRedirect := newJellyfin(t), newJellyfin(t), newJellyfin(t)
	old.SetVersion("10.10.7")
	unfinished.SetSetupUnfinished()

	for name, c := range map[string]struct {
		url    string
		status int
		code   string
	}{
		"empty address":    {"", http.StatusBadRequest, "invalid_url"},
		"bad scheme":       {"ftp://example.com", http.StatusBadRequest, "invalid_url"},
		"unreachable":      {plexservertest.NewUnreachable(t), http.StatusBadGateway, "unreachable"},
		"not Jellyfin":     {plexservertest.NewNotPlex(t), http.StatusUnprocessableEntity, "not_jellyfin_server"},
		"a redirect":       {plexservertest.NewRedirecting(t, behindRedirect.URL), http.StatusUnprocessableEntity, "not_jellyfin_server"},
		"older than 12.0":  {old.URL, http.StatusUnprocessableEntity, "jellyfin_too_old"},
		"setup unfinished": {unfinished.URL, http.StatusUnprocessableEntity, "jellyfin_setup_unfinished"},
	} {
		if status, _, e := b.addJellyfin(c.url, "alice", jellyfinPassword); status != c.status || e.Error != c.code {
			t.Errorf("%s: got %d %q, want %d %q", name, status, e.Error, c.status, c.code)
		}
	}

	if got := b.mediaSources(); len(got) != 0 {
		t.Errorf("media sources = %+v, want none", got)
	}
	for _, srv := range []*jellyfinservertest.Server{old, unfinished} {
		for _, r := range srv.Requests() {
			if r.Body != "" || r.Header.Get("Authorization") != "" {
				t.Errorf("credentials sent to an unusable server: %+v", r)
			}
		}
	}
	if len(behindRedirect.Requests()) != 0 {
		t.Error("redirect was followed")
	}
}

func TestAWrongJellyfinUsernameOrPasswordSavesNothing(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)

	for name, c := range map[string]struct{ username, password string }{
		"password":       {"alice", "wrong"},
		"username":       {"mallory", jellyfinPassword},
		"blank username": {" ", jellyfinPassword},
	} {
		if status, _, e := b.addJellyfin(srv.URL, c.username, c.password); status != http.StatusForbidden || e.Error != "wrong_credentials" {
			t.Errorf("wrong %s: %d %q", name, status, e.Error)
		}
	}

	if got := b.mediaSources(); len(got) != 0 {
		t.Errorf("media sources = %+v, want none", got)
	}
	b.mustAddJellyfin(srv)
}

func TestSeveralJellyfinServersCanBeAddedButNotTheSameAddressTwice(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	one, two := newJellyfin(t), newJellyfin(t)
	b.mustAddJellyfin(one)
	b.mustAddJellyfin(two)

	status, _, e := b.addJellyfin(one.URL+"/", "alice", jellyfinPassword)

	if status != http.StatusConflict || e.Error != "already_added" {
		t.Errorf("duplicate: %d %q", status, e.Error)
	}
	if got := b.mediaSources(); len(got) != 2 {
		t.Errorf("list = %+v", got)
	}
	if len(one.Sessions()) != 1 {
		t.Errorf("sessions = %+v, want only the first sign-in", one.Sessions())
	}
}

func TestAddingTheSameJellyfinServerAtOnceLeavesOneSignIn(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)

	statuses := make(chan int)
	for range 4 {
		go func() {
			status, _, _ := b.addJellyfin(srv.URL, "alice", jellyfinPassword)
			statuses <- status
		}()
	}
	var got []int
	for range 4 {
		got = append(got, <-statuses)
	}

	slices.Sort(got)
	if !slices.Equal(got, []int{http.StatusCreated, http.StatusConflict, http.StatusConflict, http.StatusConflict}) {
		t.Errorf("statuses = %v", got)
	}
	if len(srv.Sessions()) != 1 {
		t.Errorf("sessions = %+v, want only the saved one", srv.Sessions())
	}
}

func TestEachJellyfinSignInHasItsOwnDeviceID(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice := p.signedIn("sub-alice", "Alice")
	bob := p.signedIn("sub-bob", "Bob")
	srv := newJellyfin(t)

	alice.mustAddJellyfin(srv)
	bob.mustAddJellyfin(srv)

	got := srv.Sessions()
	if len(got) != 2 || got[0].DeviceID == got[1].DeviceID {
		t.Errorf("sessions = %+v, want two with their own device IDs", got)
	}
}

func TestJellyfinCredentialsOnlyTravelInTheAuthorizationHeaderAndSignInBody(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	b.removeMediaSource(b.mustAddJellyfin(srv).ID)

	token := srv.IssuedTokens()[0]
	var authorised int
	for _, r := range srv.Requests() {
		if strings.Contains(r.Header.Get("Authorization"), token) {
			authorised++
		}
		r.Header.Del("Authorization")
		for name, values := range r.Header {
			if strings.Contains(strings.Join(values, " "), token) || strings.Contains(strings.Join(values, " "), jellyfinPassword) {
				t.Errorf("%s %s has a credential in %s", r.Method, r.URL, name)
			}
		}
		if strings.Contains(r.URL, token) || strings.Contains(r.URL, jellyfinPassword) || strings.Contains(r.Body, token) {
			t.Errorf("%s %s exposes a credential", r.Method, r.URL)
		}
	}
	if authorised != 1 {
		t.Errorf("%d requests carried the token, want only the sign-out", authorised)
	}
}

func TestJellyfinTokenAndPasswordAreNeitherStoredNorLoggedInPlaintext(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	p := startApp(t, captured)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	b.addJellyfin(srv.URL, "alice", "a-mistyped-password")
	src := b.mustAddJellyfin(srv)
	token := srv.IssuedTokens()[0]

	assertStored(t, p.dbURL, []byte(srv.URL))
	assertNotStored(t, p.dbURL, []byte(token))
	assertNotStored(t, p.dbURL, []byte(jellyfinPassword))
	assertNotStored(t, p.dbURL, []byte("a-mistyped-password"))
	srv.SetDown(true)
	b.removeMediaSource(src.ID)
	for _, secret := range []string{token, jellyfinPassword, "a-mistyped-password"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("logs hold a secret:\n%s", logs)
		}
	}
}

func TestRemovingAJellyfinSourceRevokesOnlyItsToken(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice := p.signedIn("sub-alice", "Alice")
	bob := p.signedIn("sub-bob", "Bob")
	srv := newJellyfin(t)
	src := alice.mustAddJellyfin(srv)
	kept := bob.mustAddJellyfin(srv)

	status := alice.removeMediaSource(src.ID)

	if status != http.StatusNoContent || len(alice.mediaSources()) != 0 {
		t.Errorf("status %d, alice list = %+v", status, alice.mediaSources())
	}
	if got := bob.mediaSources(); len(got) != 1 || got[0] != kept || len(srv.Sessions()) != 1 {
		t.Errorf("bob list = %+v, sessions = %+v", got, srv.Sessions())
	}
}

func TestAJellyfinSourceCanBeRemovedWhenItsTokenCannotBeRevoked(t *testing.T) {
	t.Parallel()
	for name, breakIt := range map[string]func(*testing.T, *app, *jellyfinservertest.Server) *app{
		"server down": func(_ *testing.T, p *app, srv *jellyfinservertest.Server) *app {
			srv.SetDown(true)
			return p
		},
		"stored token unreadable": func(t *testing.T, p *app, _ *jellyfinservertest.Server) *app {
			return startApp(t, restartOf(p), withEncryptionKey(bytes.Repeat([]byte{7}, 32)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startApp(t)
			b := p.signedIn("sub-alice", "Alice")
			srv := newJellyfin(t)
			src := b.mustAddJellyfin(srv)
			b.app = breakIt(t, p, srv)

			if status := b.removeMediaSource(src.ID); status != http.StatusNoContent {
				t.Errorf("status %d", status)
			}
			if got := b.mediaSources(); len(got) != 0 {
				t.Errorf("list = %+v", got)
			}
		})
	}
}

func TestAJellyfinSourceNeedsSignInWhenItsStoredTokenCannotBeRead(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.mustAddJellyfin(newJellyfin(t))
	b.app = startApp(t, restartOf(p), withEncryptionKey(bytes.Repeat([]byte{7}, 32)))
	b.mustAddJellyfin(newJellyfin(t))

	if got := b.mediaSources(); len(got) != 2 || !got[0].NeedsSignIn || got[1].NeedsSignIn {
		t.Errorf("list = %+v, want only the first needing sign-in", got)
	}
}

func TestReadingASourceWhoseStoredTokenCannotBeReadIsRefusedLikeARejectedSignIn(t *testing.T) {
	t.Parallel()
	p, b, srv := jellyfinOnly(t, withFourEntries)
	src := b.addJellyfinAnime(srv)
	linkedToList(p, b)
	b.app = startApp(t, restartOf(p), withEncryptionKey(bytes.Repeat([]byte{7}, 32)))

	libraries, _ := b.libraries(src.ID)
	choosing := b.selectAnimeLibraries(src.ID, []string{jellyfinAnime})
	sync, plan := b.syncNow()

	if libraries != http.StatusForbidden || choosing != http.StatusForbidden {
		t.Errorf("libraries %d, choosing %d, want 403", libraries, choosing)
	}
	if sync != http.StatusForbidden || plan.Error != "no_access" {
		t.Errorf("sync %d %q, want 403 no_access", sync, plan.Error)
	}
}

func TestAnotherUserCannotSeeOrRemoveAJellyfinSource(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice := p.signedIn("sub-alice", "Alice")
	bob := p.signedIn("sub-bob", "Bob")
	srv := newJellyfin(t)
	src := alice.mustAddJellyfin(srv)

	if got := bob.mediaSources(); len(got) != 0 {
		t.Errorf("bob sees %+v", got)
	}
	if status := bob.removeMediaSource(src.ID); status != http.StatusNotFound {
		t.Errorf("remove status %d, want 404", status)
	}
	if got := alice.mediaSources(); len(got) != 1 || len(srv.Sessions()) != 1 {
		t.Errorf("alice list = %+v, sessions = %+v", got, srv.Sessions())
	}
}

func TestAddingAJellyfinServerRequiresSession(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	srv := newJellyfin(t)

	status, _, _ := p.browser().addJellyfin(srv.URL, "alice", jellyfinPassword)

	if status != http.StatusUnauthorized || len(srv.Requests()) != 0 {
		t.Errorf("status %d, requests %+v", status, srv.Requests())
	}
}

func TestReadsSucceedWithAJellyfinSource(t *testing.T) {
	t.Parallel()
	t.Run("on its own", func(t *testing.T) {
		t.Parallel()
		p := startApp(t)
		b := p.signedIn("sub-alice", "Alice")
		linkedToList(p, b)
		src := b.mustAddJellyfin(newJellyfin(t))

		librariesStatus, libraries := b.libraries(src.ID)
		listStatus, list := b.animeList()
		syncStatus, plan := b.syncNow()

		if librariesStatus != http.StatusOK || libraries == nil || len(libraries) != 0 {
			t.Errorf("libraries %d %+v, want an empty list", librariesStatus, libraries)
		}
		if listStatus != http.StatusOK || len(list.Shows) != 0 || len(list.Unavailable) != 0 {
			t.Errorf("anime %d %+v", listStatus, list)
		}
		if syncStatus != http.StatusOK || len(plan.Changes) != 0 || len(plan.Unavailable) != 0 {
			t.Errorf("sync %d %+v", syncStatus, plan)
		}
	})
	t.Run("beside Plex", func(t *testing.T) {
		t.Parallel()
		p, b, _, _ := readableAndFailing(t)
		linkedToList(p, b)
		b.mustAddJellyfin(newJellyfin(t))

		status, plan := b.syncNow()

		if status != http.StatusOK || plan.change(10) == nil || len(plan.Unavailable) != 0 {
			t.Errorf("sync %d %+v", status, plan)
		}
	})
}
