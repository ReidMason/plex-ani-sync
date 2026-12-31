package server_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type quickConnect struct {
	Code    string `json:"code"`
	Request string `json:"request"`
}

type quickConnectPoll struct {
	Status      string      `json:"status"`
	MediaSource mediaSource `json:"mediaSource"`
	Error       string      `json:"error"`
}

func (b *browser) checkJellyfin(serverURL string) (int, map[string]any) {
	b.t.Helper()
	status, raw := b.postJSON("/api/media-sources/jellyfin/check", map[string]string{"url": serverURL})
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	return status, body
}

func (b *browser) startQuickConnect(serverURL string) (int, quickConnect, mediaError) {
	b.t.Helper()
	status, raw := b.postJSON("/api/media-sources/jellyfin/quick-connect", map[string]string{"url": serverURL})
	var q quickConnect
	var e mediaError
	_ = json.Unmarshal(raw, &q)
	_ = json.Unmarshal(raw, &e)
	return status, q, e
}

func (b *browser) mustStartQuickConnect(srv *jellyfinservertest.Server) quickConnect {
	b.t.Helper()
	status, q, e := b.startQuickConnect(srv.URL)
	if status != http.StatusOK || q.Code == "" || q.Request == "" {
		b.t.Fatalf("start: %d %+v %+v", status, q, e)
	}
	return q
}

func (b *browser) pollQuickConnect(serverURL, request string) (int, quickConnectPoll) {
	b.t.Helper()
	status, raw := b.postJSON("/api/media-sources/jellyfin/quick-connect/poll", map[string]string{"url": serverURL, "request": request})
	var got quickConnectPoll
	_ = json.Unmarshal(raw, &got)
	return status, got
}

func deviceIDsSent(srv *jellyfinservertest.Server, path string) []string {
	var out []string
	for _, r := range srv.Requests() {
		if r.URL == path {
			_, rest, _ := strings.Cut(r.Header.Get("Authorization"), `DeviceId="`)
			id, _, _ := strings.Cut(rest, `"`)
			out = append(out, id)
		}
	}
	return out
}

func TestCheckingAJellyfinServerSaysWhetherQuickConnectIsEnabled(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	on, off := newJellyfin(t), newJellyfin(t)
	off.SetQuickConnectOff()

	if status, got := b.checkJellyfin(on.URL + "/"); status != http.StatusOK || got["quickConnectEnabled"] != true {
		t.Errorf("enabled: %d %v", status, got)
	}
	if status, got := b.checkJellyfin(off.URL); status != http.StatusOK || got["quickConnectEnabled"] != false {
		t.Errorf("disabled: %d %v", status, got)
	}
	if got := b.mediaSources(); len(got) != 0 {
		t.Errorf("media sources = %+v, want none", got)
	}
}

func TestAnAddressWithoutASchemeIsTriedOverHTTPSThenHTTP(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	secure, plain, old := jellyfinservertest.NewTLS(t), newJellyfin(t), jellyfinservertest.NewTLS(t)
	secure.AddUser("alice", jellyfinPassword)
	old.SetVersion("10.10.7")
	bare := func(serverURL string) string {
		_, rest, _ := strings.Cut(serverURL, "://")
		return rest
	}

	for name, srv := range map[string]*jellyfinservertest.Server{"https": secure, "http": plain} {
		status, got := b.checkJellyfin(bare(srv.URL))
		if status != http.StatusOK || got["url"] != srv.URL {
			t.Errorf("%s: check = %d %v, want %s", name, status, got, srv.URL)
		}
		b.mustAddJellyfin(srv)
		if status, got := b.checkJellyfin(bare(srv.URL)); status != http.StatusConflict || got["error"] != "already_added" {
			t.Errorf("%s: check once added = %d %v", name, status, got)
		}
	}
	for name, c := range map[string]struct {
		url    string
		status int
		code   string
	}{
		"too old over https": {bare(old.URL), http.StatusUnprocessableEntity, "jellyfin_too_old"},
		"unreachable":        {bare(plexservertest.NewUnreachable(t)), http.StatusBadGateway, "unreachable"},
		"not Jellyfin":       {bare(plexservertest.NewNotPlex(t)), http.StatusUnprocessableEntity, "not_jellyfin_server"},
		"http asked for":     {"http://" + bare(secure.URL), http.StatusUnprocessableEntity, "not_jellyfin_server"},
	} {
		if status, got := b.checkJellyfin(c.url); status != c.status || got["error"] != c.code {
			t.Errorf("%s: check = %d %v, want %d %q", name, status, got, c.status, c.code)
		}
	}
}

func TestAnUnusableServerIsRefusedBeforeQuickConnectStarts(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	added, old, off := newJellyfin(t), newJellyfin(t), newJellyfin(t)
	b.mustAddJellyfin(added)
	old.SetVersion("10.10.7")
	off.SetQuickConnectOff()

	for name, c := range map[string]struct {
		url    string
		status int
		code   string
	}{
		"bad scheme":    {"ftp://example.com", http.StatusBadRequest, "invalid_url"},
		"unreachable":   {plexservertest.NewUnreachable(t), http.StatusBadGateway, "unreachable"},
		"not Jellyfin":  {plexservertest.NewNotPlex(t), http.StatusUnprocessableEntity, "not_jellyfin_server"},
		"too old":       {old.URL, http.StatusUnprocessableEntity, "jellyfin_too_old"},
		"already added": {added.URL, http.StatusConflict, "already_added"},
	} {
		if status, got := b.checkJellyfin(c.url); status != c.status || got["error"] != c.code {
			t.Errorf("%s: check = %d %v, want %d %q", name, status, got, c.status, c.code)
		}
		if status, _, e := b.startQuickConnect(c.url); status != c.status || e.Error != c.code {
			t.Errorf("%s: start = %d %q, want %d %q", name, status, e.Error, c.status, c.code)
		}
	}
	if status, _, e := b.startQuickConnect(off.URL); status != http.StatusConflict || e.Error != "quick_connect_disabled" {
		t.Errorf("disabled: start = %d %q", status, e.Error)
	}
}

func TestApprovingAQuickConnectCodeAddsTheServer(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)

	status, got := b.pollQuickConnect(srv.URL, q.Request)
	if status != http.StatusOK || got.Status != "pending" || len(b.mediaSources()) != 0 {
		t.Fatalf("before approval: %d %+v, list %+v", status, got, b.mediaSources())
	}
	srv.Approve(q.Code, "alice")
	status, got = b.pollQuickConnect(srv.URL+"/", q.Request)

	if status != http.StatusOK || got.Status != "approved" || got.MediaSource.URL != srv.URL || got.MediaSource.Kind != "jellyfin" {
		t.Errorf("after approval: %d %+v", status, got)
	}
	if list := b.mediaSources(); len(list) != 1 || list[0] != got.MediaSource {
		t.Errorf("list = %+v", list)
	}
	started, exchanged := deviceIDsSent(srv, "/QuickConnect/Initiate"), deviceIDsSent(srv, "/Users/AuthenticateWithQuickConnect")
	if len(started) != 1 || len(exchanged) != 1 || started[0] == "" || started[0] != exchanged[0] {
		t.Errorf("device IDs: started %q, exchanged %q", started, exchanged)
	}
	b.removeMediaSource(got.MediaSource.ID)
	if len(srv.Sessions()) != 0 {
		t.Errorf("sessions after removal = %+v", srv.Sessions())
	}
}

func TestPollingAnApprovedCodeAtOnceAddsOneSourceThatStaysSignedIn(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)
	srv.Approve(q.Code, "alice")

	polls := make(chan quickConnectPoll)
	for range 4 {
		go func() {
			_, got := b.pollQuickConnect(srv.URL, q.Request)
			polls <- got
		}()
	}
	for range 4 {
		if got := <-polls; got.Status != "approved" || got.MediaSource.URL != srv.URL {
			t.Errorf("poll = %+v", got)
		}
	}

	if got := b.mediaSources(); len(got) != 1 || len(srv.Sessions()) != 1 {
		t.Errorf("list = %+v, sessions = %+v, want one of each", got, srv.Sessions())
	}
}

func TestReplayingAnApprovedCodeAfterTheSourceWasRemovedAddsNothing(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)
	srv.Approve(q.Code, "alice")
	_, added := b.pollQuickConnect(srv.URL, q.Request)
	b.removeMediaSource(added.MediaSource.ID)

	status, got := b.pollQuickConnect(srv.URL, q.Request)

	if status != http.StatusNotFound || got.Error != "quick_connect_expired" || len(b.mediaSources()) != 0 {
		t.Errorf("poll = %d %+v, list %+v", status, got, b.mediaSources())
	}
}

func TestAPollOvertakenByRemovingTheSourceAddsNothing(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)
	srv.Approve(q.Code, "alice")
	computed, release := srv.HoldResponses("/Users/AuthenticateWithQuickConnect")
	defer release()
	type answer struct {
		status int
		poll   quickConnectPoll
	}
	late := make(chan answer)
	go func() {
		status, got := b.pollQuickConnect(srv.URL, q.Request)
		late <- answer{status, got}
	}()
	<-computed
	srv.StopHolding()
	_, added := b.pollQuickConnect(srv.URL, q.Request)
	b.removeMediaSource(added.MediaSource.ID)
	release()

	if got := <-late; got.status != http.StatusNotFound || got.poll.Error != "quick_connect_expired" || len(b.mediaSources()) != 0 {
		t.Errorf("late poll = %+v, list %+v", got, b.mediaSources())
	}
}

func TestAnApprovedCodeStillWorksAfterTheServerFailsToConfirmIt(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)
	srv.Approve(q.Code, "alice")
	computed, release := srv.HoldResponses("/Users/AuthenticateWithQuickConnect")
	defer release()
	first := make(chan int)
	go func() {
		status, _ := b.pollQuickConnect(srv.URL, q.Request)
		first <- status
	}()
	<-computed
	srv.SetDown(true)
	release()
	if status := <-first; status != http.StatusBadGateway || len(b.mediaSources()) != 0 {
		t.Errorf("while down: %d, list %+v", status, b.mediaSources())
	}
	srv.SetDown(false)

	if status, got := b.pollQuickConnect(srv.URL, q.Request); status != http.StatusOK || len(b.mediaSources()) != 1 || len(srv.Sessions()) != 1 {
		t.Errorf("once back: %d %+v, sessions %+v", status, got, srv.Sessions())
	}
}

func TestApprovingACodeForAServerAddedMeanwhileLeavesOnlyTheFirstSignIn(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)
	b.mustAddJellyfin(srv)
	kept := srv.Sessions()[0]
	srv.Approve(q.Code, "alice")

	status, got := b.pollQuickConnect(srv.URL, q.Request)

	if status != http.StatusConflict || got.Error != "already_added" {
		t.Errorf("poll = %d %+v", status, got)
	}
	if sessions := srv.Sessions(); len(sessions) != 1 || sessions[0] != kept || len(b.mediaSources()) != 1 {
		t.Errorf("sessions = %+v, list = %+v", sessions, b.mediaSources())
	}
}

func TestAnExpiredCodeSaysSoAndANewOneWorks(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	expired := b.mustStartQuickConnect(srv)
	srv.ExpireCodes()

	if status, got := b.pollQuickConnect(srv.URL, expired.Request); status != http.StatusNotFound || got.Error != "quick_connect_expired" {
		t.Errorf("poll = %d %+v", status, got)
	}

	fresh := b.mustStartQuickConnect(srv)
	srv.Approve(fresh.Code, "alice")
	if status, got := b.pollQuickConnect(srv.URL, fresh.Request); status != http.StatusOK || got.Status != "approved" {
		t.Errorf("poll with a new code = %d %+v", status, got)
	}
}

func TestQuickConnectTurnedOffWhileACodeIsPendingSaysSo(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)
	srv.SetQuickConnectOff()

	if status, got := b.pollQuickConnect(srv.URL, q.Request); status != http.StatusConflict || got.Error != "quick_connect_disabled" {
		t.Errorf("poll = %d %+v", status, got)
	}
	b.mustAddJellyfin(srv)
}

func TestAServerThatIsBrieflyDownDoesNotCostTheUserTheirCode(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	q := b.mustStartQuickConnect(srv)

	srv.SetDown(true)
	if status, got := b.pollQuickConnect(srv.URL, q.Request); status != http.StatusBadGateway || got.Error != "unreachable" {
		t.Errorf("while down: %d %+v", status, got)
	}
	srv.SetDown(false)
	srv.Approve(q.Code, "alice")

	if status, got := b.pollQuickConnect(srv.URL, q.Request); status != http.StatusOK || got.Status != "approved" {
		t.Errorf("once back: %d %+v", status, got)
	}
}

func TestAQuickConnectRequestOnlyWorksForItsUserAndServer(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	alice := p.signedIn("sub-alice", "Alice")
	bob := p.signedIn("sub-bob", "Bob")
	srv, other := newJellyfin(t), newJellyfin(t)
	q := alice.mustStartQuickConnect(srv)
	srv.Approve(q.Code, "alice")
	sealed, err := base64.StdEncoding.DecodeString(q.Request)
	if err != nil {
		t.Fatal(err)
	}
	sealed[len(sealed)-1] ^= 1
	before := len(srv.Requests())

	for name, c := range map[string]struct {
		browser      *browser
		url, request string
	}{
		"another User":      {bob, srv.URL, q.Request},
		"another address":   {alice, other.URL, q.Request},
		"a changed request": {alice, srv.URL, base64.StdEncoding.EncodeToString(sealed)},
		"an empty request":  {alice, srv.URL, ""},
	} {
		if status, got := c.browser.pollQuickConnect(c.url, c.request); status != http.StatusNotFound || got.Error != "quick_connect_expired" {
			t.Errorf("%s: %d %+v", name, status, got)
		}
	}

	if len(srv.Requests()) != before || len(other.Requests()) != 0 {
		t.Error("a refused request still reached a server")
	}
	if len(alice.mediaSources()) != 0 || len(bob.mediaSources()) != 0 {
		t.Errorf("alice %+v, bob %+v", alice.mediaSources(), bob.mediaSources())
	}
	if status, got := alice.pollQuickConnect(srv.URL, q.Request); status != http.StatusOK || got.Status != "approved" {
		t.Errorf("its own User and server: %d %+v", status, got)
	}
}

func TestQuickConnectSecretsStayInTheApp(t *testing.T) {
	t.Parallel()
	captured, logs := withCapturedLogs()
	p := startApp(t, captured)
	b := p.signedIn("sub-alice", "Alice")
	srv := newJellyfin(t)
	path := "/api/media-sources/jellyfin/quick-connect"
	var responses bytes.Buffer
	send := func(path string, body map[string]string) []byte {
		_, raw := b.postJSON(path, body)
		responses.Write(raw)
		return raw
	}

	var q quickConnect
	_ = json.Unmarshal(send(path, map[string]string{"url": srv.URL}), &q)
	secret := srv.QuickConnectSecrets()[0]
	poll := map[string]string{"url": srv.URL, "request": q.Request}
	send(path+"/poll", poll)
	srv.SetDown(true)
	send(path+"/poll", poll)
	srv.SetDown(false)
	srv.Approve(q.Code, "alice")
	send(path+"/poll", poll)
	srv.ExpireCodes()
	send(path+"/poll", poll)

	if got := b.mediaSources(); len(got) != 1 {
		t.Fatalf("list = %+v", got)
	}
	opened, _ := base64.StdEncoding.DecodeString(q.Request)
	responses.Write(opened)
	assertStored(t, p.dbURL, []byte(srv.URL))
	for name, value := range map[string]string{"secret": secret, "token": srv.IssuedTokens()[0]} {
		assertNotStored(t, p.dbURL, []byte(value))
		if strings.Contains(logs.String(), value) {
			t.Errorf("logs hold the %s:\n%s", name, logs)
		}
		if strings.Contains(responses.String(), value) {
			t.Errorf("the browser received the %s:\n%s", name, responses.String())
		}
	}
}

func TestQuickConnectRequiresSession(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	srv := newJellyfin(t)
	b := p.browser()

	check, _ := b.checkJellyfin(srv.URL)
	start, _, _ := b.startQuickConnect(srv.URL)
	poll, _ := b.pollQuickConnect(srv.URL, "")

	if check != http.StatusUnauthorized || start != http.StatusUnauthorized || poll != http.StatusUnauthorized || len(srv.Requests()) != 0 {
		t.Errorf("check %d, start %d, poll %d, requests %+v", check, start, poll, srv.Requests())
	}
}
