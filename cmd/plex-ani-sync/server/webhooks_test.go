package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plextest"
	"github.com/ReidMason/plex-ani-sync/internal/webhooks"
)

const (
	webhookTestdata = "../../../internal/adapters/http/testdata/"

	recordedJellyfinServer = "00000000000000000000000000000001"
	recordedJellyfinUser   = "00000000000000000000000000000002"
	recordedOtherUser      = "00000000000000000000000000000003"
	examplePlexServer      = "0000000000000000000000000000000000000001"
)

type webhookAddress struct {
	URL           *string    `json:"url"`
	LastMessageAt *time.Time `json:"lastMessageAt"`
}

// webhookApp is an app that keeps what its webhooks passed on.
type webhookApp struct {
	*app
	logs *logBuffer

	mu     sync.Mutex
	passed []webhooks.Message
}

func startWebhookApp(t *testing.T, opts ...appOption) *webhookApp {
	t.Helper()
	w := &webhookApp{logs: &logBuffer{}}
	w.app = startApp(t, append(opts, withConfigEdit(func(c *server.Config) {
		c.Logger = slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		c.OnWebhookMessage = func(_ context.Context, m webhooks.Message) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.passed = append(w.passed, m)
		}
	}))...)
	return w
}

func (w *webhookApp) passedOn() []webhooks.Message {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.passed)
}

func (w *webhookApp) outcomes() []logLine {
	var out []logLine
	for raw := range strings.Lines(w.logs.String()) {
		var line logLine
		if json.Unmarshal([]byte(raw), &line) == nil && line["msg"] == "webhook message" {
			out = append(out, line)
		}
	}
	return out
}

func (w *webhookApp) post(address, contentType string, body []byte) *http.Response {
	w.t.Helper()
	resp, err := http.Post(w.URL+strings.TrimPrefix(address, "https://plex-ani-sync.example.com"), contentType, bytes.NewReader(body))
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp
}

// deliver posts a message to an address in use, and gives what was logged once it was handled.
func (w *webhookApp) deliver(address, contentType string, body []byte) logLine {
	w.t.Helper()
	before := len(w.outcomes())
	if resp := w.post(address, contentType, body); resp.StatusCode != http.StatusNoContent {
		w.t.Fatalf("status %d", resp.StatusCode)
	}
	return w.awaitOutcomes(before + 1)[before]
}

func (w *webhookApp) awaitOutcomes(n int) []logLine {
	w.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if got := w.outcomes(); len(got) >= n {
			return got
		}
	}
	w.t.Fatalf("%d messages were handled, want %d:\n%s", len(w.outcomes()), n, w.logs.String())
	return nil
}

func (b *browser) webhook(method string, id int64) (int, webhookAddress) {
	b.t.Helper()
	req, _ := http.NewRequest(method, fmt.Sprintf("%s/api/media-sources/%d/webhook", b.app.URL, id), nil)
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out webhookAddress
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (b *browser) mustWebhook(method string, id int64) string {
	b.t.Helper()
	status, got := b.webhook(method, id)
	if status != http.StatusOK || got.URL == nil {
		b.t.Fatalf("%s webhook of %d: %d %+v", method, id, status, got)
	}
	return *got.URL
}

func (b *browser) lastMessageAt(id int64) *time.Time {
	b.t.Helper()
	_, got := b.webhook(http.MethodGet, id)
	return got.LastMessageAt
}

func secretOf(address string) string { return address[strings.LastIndex(address, "/")+1:] }

func newRecordedJellyfin(t *testing.T) *jellyfinservertest.Server {
	t.Helper()
	srv := jellyfinservertest.New(t)
	srv.SetID(recordedJellyfinServer)
	srv.AddUserWithID("alice", jellyfinPassword, recordedJellyfinUser)
	srv.AddUserWithID("other-user", jellyfinPassword, recordedOtherUser)
	return srv
}

func jellyfinWebhookSetup(t *testing.T) (w *webhookApp, b *browser, srv *jellyfinservertest.Server, src mediaSource, address string) {
	t.Helper()
	w = startWebhookApp(t)
	b = w.signedIn("sub-alice", "Alice")
	srv = newRecordedJellyfin(t)
	src = b.mustAddJellyfin(srv)
	return w, b, srv, src, b.mustWebhook(http.MethodGet, src.ID)
}

type recordedWebhook struct {
	ContentType string
	Body        []byte
}

func recordedJellyfinWebhooks(t *testing.T, name string) []recordedWebhook {
	t.Helper()
	var recorded struct {
		Messages []struct {
			Request struct {
				Headers map[string]string
				Body    json.RawMessage
			}
		}
	}
	readTestdata(t, "jellyfin_webhooks/"+name, &recorded)
	var out []recordedWebhook
	for _, m := range recorded.Messages {
		out = append(out, recordedWebhook{m.Request.Headers["Content-Type"], m.Request.Body})
	}
	return out
}

func readTestdata(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.FromSlash(webhookTestdata + name + ".json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

// examplePlexWebhook sends a made-up example as its research says Plex does, with an image of the given size unless that is 0.
func examplePlexWebhook(t *testing.T, name string, imageBytes int) recordedWebhook {
	t.Helper()
	var example struct{ Payload json.RawMessage }
	readTestdata(t, "plex_webhooks_unconfirmed/"+name, &example)
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	// Tests replace IDs in the whole body, and a random boundary can hold the same digits.
	_ = form.SetBoundary("example-boundary")
	_ = form.WriteField("payload", string(example.Payload))
	if imageBytes > 0 {
		image, _ := form.CreateFormFile("thumb", "thumb.jpg")
		_, _ = image.Write(bytes.Repeat([]byte{0xff}, imageBytes))
	}
	_ = form.Close()
	return recordedWebhook{form.FormDataContentType(), body.Bytes()}
}

func plexWebhookSetup(t *testing.T, owned bool) (w *webhookApp, b *browser, src mediaSource, address string) {
	t.Helper()
	w = startWebhookApp(t)
	b = w.signedIn("sub-alice", "Alice")
	b.link(w.app, "tok-a", "alice_plex")
	srv := plexservertest.New(t)
	srv.Allow("tok-a")
	srv.SetMachineIdentifier(func(string) string { return examplePlexServer })
	w.tv.SetServers("tok-a", plextest.Resource{ID: examplePlexServer, Name: "test-server", Owned: owned})
	src = b.mustAdd(srv.URL)
	return w, b, src, b.mustWebhook(http.MethodGet, src.ID)
}

func assertIgnored(t *testing.T, line logLine, reason string) {
	t.Helper()
	if line["passed_on"] != false || line["reason"] != reason {
		t.Errorf("logged %v, want it ignored: %s", line, reason)
	}
}

func TestEachMediaSourceHasItsOwnLongWebhookAddressThatIsOnlyStoredEncrypted(t *testing.T) {
	t.Parallel()
	w, b, _, first, address := jellyfinWebhookSetup(t)
	w.storeMediaSourceOfANewerKind(t, "sub-alice")
	existing := b.mediaSources()[1]

	other := b.mustWebhook(http.MethodGet, existing.ID)

	valid := regexp.MustCompile(`^https://plex-ani-sync\.example\.com/api/webhooks/[A-Za-z0-9_-]{43}$`)
	if !valid.MatchString(address) || !valid.MatchString(other) || address == other {
		t.Errorf("addresses %q and %q", address, other)
	}
	if again := b.mustWebhook(http.MethodGet, first.ID); again != address {
		t.Errorf("address changed from %q to %q", address, again)
	}
	assertNotStored(t, w.dbURL, []byte(secretOf(address)))
	assertPrivate(t, w.logs, []string{secretOf(address), secretOf(other)})
}

func TestAnotherUserCanNeitherSeeNorReplaceAWebhookAddress(t *testing.T) {
	t.Parallel()
	w, b, _, src, address := jellyfinWebhookSetup(t)
	bob := w.signedIn("sub-bob", "Bob")

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if status, got := bob.webhook(method, src.ID); status != http.StatusNotFound || got.URL != nil {
			t.Errorf("%s by another user: %d %+v", method, status, got)
		}
		if status, got := w.browser().webhook(method, src.ID); status != http.StatusUnauthorized || got.URL != nil {
			t.Errorf("%s without signing in: %d %+v", method, status, got)
		}
	}

	if got := b.mustWebhook(http.MethodGet, src.ID); got != address {
		t.Errorf("address %q, want %q", got, address)
	}
}

func TestReplacingAnAddressOrRemovingItsMediaSourceStopsItAtOnce(t *testing.T) {
	t.Parallel()
	w, b, _, src, old := jellyfinWebhookSetup(t)
	finish := recordedJellyfinWebhooks(t, "finish")[0]
	w.deliver(old, finish.ContentType, finish.Body)

	replacement := b.mustWebhook(http.MethodPost, src.ID)

	if status := w.post(old, finish.ContentType, finish.Body).StatusCode; replacement == old || status != http.StatusNotFound {
		t.Errorf("the old address answered %d, and the new one is %q", status, replacement)
	}
	if at := b.lastMessageAt(src.ID); at != nil {
		t.Errorf("the new address already had a message at %v", at)
	}
	if line := w.deliver(replacement, finish.ContentType, finish.Body); line["passed_on"] != true {
		t.Errorf("logged %v", line)
	}
	if status := b.removeMediaSource(src.ID); status != http.StatusNoContent {
		t.Fatalf("remove: %d", status)
	}
	if status := w.post(replacement, finish.ContentType, finish.Body).StatusCode; status != http.StatusNotFound {
		t.Errorf("the removed Media Source's address answered %d", status)
	}
	assertPrivate(t, w.logs, []string{secretOf(old), secretOf(replacement)})
}

func TestEveryUnknownAddressGetsTheSameAnswer(t *testing.T) {
	t.Parallel()
	w, b, _, src, replaced := jellyfinWebhookSetup(t)
	b.mustWebhook(http.MethodPost, src.ID)
	answers := map[string]bool{}
	for _, address := range []string{replaced, "/api/webhooks/" + strings.Repeat("a", 43), "/api/webhooks/1", "/api/webhooks/%00%ff", "/api/webhooks/" + strings.Repeat("a", 5000)} {
		for _, body := range []string{"{}", "", strings.Repeat("a", 100_000)} {
			resp, err := http.Post(w.URL+strings.TrimPrefix(address, "https://plex-ani-sync.example.com"), "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			got, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			resp.Header.Del("Date")
			answers[fmt.Sprint(resp.StatusCode, resp.Header, string(got))] = true
		}
	}
	if len(answers) != 1 || len(w.outcomes()) != 0 {
		t.Errorf("answers %v, want one", answers)
	}
}

func TestRecordedJellyfinMessagesPassOnFinishedPlaysAndChangesToThePlayedState(t *testing.T) {
	t.Parallel()
	w, b, _, src, address := jellyfinWebhookSetup(t)
	event := func(event webhooks.Event, item string, saysPlayed bool) webhooks.Message {
		return webhooks.Message{MediaSourceID: src.ID, Event: event, ItemID: strings.Repeat("0", 30) + item, ShowID: strings.Repeat("0", 30) + "10", SaysPlayed: saysPlayed}
	}
	for _, c := range []struct {
		recording string
		want      []webhooks.Message
	}{
		{"finish", []webhooks.Message{event(webhooks.FinishedPlay, "21", true)}},
		{"finish_all_properties", []webhooks.Message{event(webhooks.FinishedPlay, "21", true)}},
		{"stop_partway", nil},
		{"unmark_by_hand", []webhooks.Message{event(webhooks.PlayedStateChanged, "23", false)}},
	} {
		w.clock.Advance(time.Minute)
		before := len(w.passedOn())
		for _, m := range recordedJellyfinWebhooks(t, c.recording) {
			if line := w.deliver(address, m.ContentType, m.Body); line["passed_on"] != true {
				assertIgnored(t, line, "kind of event not needed")
			}
		}
		got := w.passedOn()[before:]
		for i := range got {
			if got[i].UserID == 0 || !got[i].ArrivedAt.Equal(w.clock.Now()) {
				t.Errorf("%s: %+v", c.recording, got[i])
			}
			got[i].UserID, got[i].ArrivedAt = 0, time.Time{}
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s passed on %+v, want %+v", c.recording, got, c.want)
		}
		if at := b.lastMessageAt(src.ID); at == nil || !at.Equal(w.clock.Now()) {
			t.Errorf("%s: last message at %v, want %v", c.recording, at, w.clock.Now())
		}
	}
}

func TestEveryEpisodeOfAMarkedSeasonIsPassedOnInOrder(t *testing.T) {
	t.Parallel()
	w, _, _, _, address := jellyfinWebhookSetup(t)
	messages := recordedJellyfinWebhooks(t, "mark_season")
	for _, m := range messages {
		w.post(address, m.ContentType, m.Body)
	}
	w.awaitOutcomes(len(messages))

	var got, want []string
	for _, m := range w.passedOn() {
		got = append(got, m.ItemID)
	}
	for _, m := range messages {
		var body struct{ ItemId string }
		_ = json.Unmarshal(m.Body, &body)
		want = append(want, strings.ReplaceAll(body.ItemId, "-", ""))
	}
	if !slices.Equal(got, want) {
		t.Errorf("passed on %v, want %v", got, want)
	}
}

func TestAnotherPersonsJellyfinMessageIsIgnoredButShowsThatMessagesArrive(t *testing.T) {
	t.Parallel()
	w, b, _, src, address := jellyfinWebhookSetup(t)
	m := recordedJellyfinWebhooks(t, "other_user_finish")
	last := m[len(m)-1]

	assertIgnored(t, w.deliver(address, last.ContentType, last.Body), "another person")

	if len(w.passedOn()) != 0 || b.lastMessageAt(src.ID) == nil {
		t.Errorf("passed on %v, last message at %v", w.passedOn(), b.lastMessageAt(src.ID))
	}
}

func TestMessagesAreAboutWhoeverIsSignedInToJellyfinNow(t *testing.T) {
	t.Parallel()
	w, b, _, src, address := jellyfinWebhookSetup(t)
	mine, theirs := recordedJellyfinWebhooks(t, "mark_by_hand")[0], recordedJellyfinWebhooks(t, "other_user_mark")[0]
	w.deliver(address, mine.ContentType, mine.Body)

	status, raw := b.postJSON(fmt.Sprintf("/api/media-sources/jellyfin/%d/sign-in", src.ID), map[string]string{"username": "other-user", "password": jellyfinPassword})
	if status != http.StatusOK {
		t.Fatalf("sign in again: %d %s", status, raw)
	}

	assertIgnored(t, w.deliver(address, mine.ContentType, mine.Body), "another person")
	if line := w.deliver(address, theirs.ContentType, theirs.Body); line["passed_on"] != true {
		t.Errorf("logged %v", line)
	}
}

func TestAMessageFromAnotherServerIsIgnoredAndDoesNotCountAsTheLast(t *testing.T) {
	t.Parallel()
	w, b, srv, src, address := jellyfinWebhookSetup(t)
	finish := recordedJellyfinWebhooks(t, "finish")[0]
	w.deliver(address, finish.ContentType, finish.Body)
	srv.SetID("00000000000000000000000000000009")
	w.clock.Advance(time.Minute)
	before := b.lastMessageAt(src.ID)

	line := w.deliver(address, finish.ContentType, finish.Body)
	w.clock.Advance(time.Hour)
	later := w.deliver(address, finish.ContentType, finish.Body)

	if line["passed_on"] != true {
		t.Errorf("a server's ID was asked for again at once: %v", line)
	}
	assertIgnored(t, later, "wrong server")
	if after := b.lastMessageAt(src.ID); after == nil || after.Equal(*before) || !after.Before(w.clock.Now()) {
		t.Errorf("last message at %v", after)
	}
}

func TestAServerThatTookOverAnAddressIsRecognisedAMinuteLater(t *testing.T) {
	t.Parallel()
	w, _, srv, _, address := jellyfinWebhookSetup(t)
	srv.SetID("00000000000000000000000000000009")
	finish := recordedJellyfinWebhooks(t, "finish")[0]
	assertIgnored(t, w.deliver(address, finish.ContentType, finish.Body), "wrong server")

	srv.SetID(recordedJellyfinServer)
	w.clock.Advance(time.Minute)

	if line := w.deliver(address, finish.ContentType, finish.Body); line["passed_on"] != true {
		t.Errorf("logged %v", line)
	}
}

func TestAServerThatCannotBeCheckedHasItsMessagesIgnored(t *testing.T) {
	t.Parallel()
	w, b, srv, src, address := jellyfinWebhookSetup(t)
	srv.SetDown(true)
	finish := recordedJellyfinWebhooks(t, "finish")[0]

	assertIgnored(t, w.deliver(address, finish.ContentType, finish.Body), "server could not be checked")

	if at := b.lastMessageAt(src.ID); at != nil {
		t.Errorf("last message at %v", at)
	}
}

func TestAMessageIsAnsweredBeforeItsServerIsAskedAnythingAndDroppedIfItsAddressIsReplacedMeanwhile(t *testing.T) {
	t.Parallel()
	w, b, srv, src, address := jellyfinWebhookSetup(t)
	computed, release := srv.HoldResponses("/System/Info/Public")
	t.Cleanup(release)
	finish := recordedJellyfinWebhooks(t, "finish")[0]

	status := w.post(address, finish.ContentType, finish.Body).StatusCode
	<-computed
	b.mustWebhook(http.MethodPost, src.ID)
	release()

	if status != http.StatusNoContent {
		t.Errorf("status %d", status)
	}
	assertIgnored(t, w.awaitOutcomes(1)[0], "address replaced or removed")
	if at := b.lastMessageAt(src.ID); at != nil || len(w.passedOn()) != 0 {
		t.Errorf("last message at %v, passed on %v", at, w.passedOn())
	}
}

// The Plex messages are made up, as testdata/plex_webhooks_unconfirmed/README.md says.
func TestUnconfirmedPlexMessagesPassOnOnlyTheOwnersFinishedEpisodes(t *testing.T) {
	t.Parallel()
	w, b, src, address := plexWebhookSetup(t, true)
	for _, c := range []struct {
		example string
		ignored string
		image   int
	}{
		{"finish_on_streaming_service", "wrong server", 0},
		{"finish_by_owner", "", 0},
		{"finish_by_owner", "", 300_000},
		{"unexpected_fields", "", 0},
		{"finish_by_shared_user", "another person", 0},
		{"finish_without_account", "person not clear", 0},
		{"finish_movie", "kind of event not needed", 0},
		{"play", "kind of event not needed", 300_000},
		{"stop", "kind of event not needed", 0},
	} {
		m, before := examplePlexWebhook(t, c.example, c.image), len(w.passedOn())
		line := w.deliver(address, m.ContentType, m.Body)
		if c.ignored != "" {
			assertIgnored(t, line, c.ignored)
		}
		passed := w.passedOn()[before:]
		if (len(passed) == 1) != (c.ignored == "") {
			t.Errorf("%s passed on %+v", c.example, passed)
		}
		for _, p := range passed {
			if p.MediaSourceID != src.ID || p.Event != webhooks.FinishedPlay || p.ItemID != "1021" || p.ShowID != "1010" {
				t.Errorf("%s passed on %+v", c.example, p)
			}
		}
		if arrived := b.lastMessageAt(src.ID) != nil; arrived != (c.ignored != "wrong server") {
			t.Errorf("%s: a last message is shown: %v", c.example, arrived)
		}
	}
}

func TestOnAPlexServerSharedWithTheUserOnlyTheirPlexAccountIsTheirs(t *testing.T) {
	t.Parallel()
	w, b, _, address := plexWebhookSetup(t, false)
	owner, shared := examplePlexWebhook(t, "finish_by_owner", 0), examplePlexWebhook(t, "finish_by_shared_user", 0)
	assertIgnored(t, w.deliver(address, owner.ContentType, owner.Body), "another person")
	assertIgnored(t, w.deliver(address, shared.ContentType, shared.Body), "another person")

	// The fake gives the second account the ID in the example.
	b.link(w.app, "tok-b", "second_plex")
	w.tv.SetServers("tok-b", plextest.Resource{ID: examplePlexServer, Name: "test-server"})

	assertIgnored(t, w.deliver(address, owner.ContentType, owner.Body), "another person")
	if line := w.deliver(address, shared.ContentType, shared.Body); line["passed_on"] != true {
		t.Errorf("logged %v", line)
	}
}

func TestAPlexMessageIsIgnoredWhenItCannotBeToldWhoItIsAbout(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*webhookApp){
		"plex.tv is down":               func(w *webhookApp) { w.tv.SetDown(true) },
		"plex.tv doesn't list a server": func(w *webhookApp) { w.tv.SetServers("tok-a") },
		"Plex isn't linked":             func(w *webhookApp) { unlinkPlex(t, w.app) },
	} {
		w, b, src, address := plexWebhookSetup(t, true)
		prepare(w)
		m := examplePlexWebhook(t, "finish_by_owner", 0)

		assertIgnored(t, w.deliver(address, m.ContentType, m.Body), "person not clear")

		if len(w.passedOn()) != 0 || b.lastMessageAt(src.ID) == nil {
			t.Errorf("%s: passed on %v, last message at %v", name, w.passedOn(), b.lastMessageAt(src.ID))
		}
	}
}

func TestMalformedAndOversizedMessagesDoNoHarm(t *testing.T) {
	t.Parallel()
	w, b, _, src, address := jellyfinWebhookSetup(t)
	form := "multipart/form-data; boundary=x"
	manyParts := strings.Repeat("--x\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nb\r\n", 50)
	for name, m := range map[string]recordedWebhook{
		"empty":              {"application/json", nil},
		"not JSON":           {"application/json", []byte("<html>")},
		"oversized":          {"application/json", []byte(`{"ServerId":"` + strings.Repeat("a", 1<<20) + `"}`)},
		"a broken type":      {"multipart/form-data; boundary", []byte("{}")},
		"a form cut short":   {form, []byte("--x\r\nContent-Disposition: form-data; name=\"payload\"\r\n\r\n{")},
		"a form without one": {form, []byte("--x--\r\n")},
		"too many parts":     {form, []byte(manyParts + "--x--\r\n")},
	} {
		if line := w.deliver(address, m.ContentType, m.Body); line["passed_on"] != false || line["reason"] != "malformed" {
			t.Errorf("%s: logged %v", name, line)
		}
	}
	if at := b.lastMessageAt(src.ID); at != nil || len(w.passedOn()) != 0 {
		t.Errorf("last message at %v, passed on %v", at, w.passedOn())
	}

	finish := recordedJellyfinWebhooks(t, "finish")[0]
	if line := w.deliver(address, finish.ContentType, finish.Body); line["passed_on"] != true {
		t.Errorf("a good message afterwards: %v", line)
	}
}

func TestAPlexImageTooLargeToAcceptDoesNotLoseItsMessage(t *testing.T) {
	t.Parallel()
	w, _, _, address := plexWebhookSetup(t, true)
	m := examplePlexWebhook(t, "finish_by_owner", 2<<20)

	if line := w.deliver(address, m.ContentType, m.Body); line["passed_on"] != true {
		t.Errorf("logged %v", line)
	}
}

func TestTheLogSaysWhatArrivedButNeverTheAddressOrWhoItWasAbout(t *testing.T) {
	t.Parallel()
	w, b, _, src, address := jellyfinWebhookSetup(t)
	secret := secretOf(address)
	all := recordedJellyfinWebhooks(t, "finish_all_properties")
	for _, m := range append(all, recordedJellyfinWebhooks(t, "other_user_finish_all_properties")...) {
		w.deliver(address, m.ContentType, m.Body)
	}
	w.deliver(address, "application/json", []byte(fmt.Sprintf(`{"%s":{"%s":1},"ServerId":"%s","NotificationType":"%s","UserId":"%s"}`, secret, secret, recordedJellyfinServer, secret, secret)))
	w.deliver(address, "application/json", []byte(secret))
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodOptions} {
		for _, path := range []string{secret, secret + "/", "/" + secret, secret + "/more", "..//" + secret} {
			req, _ := http.NewRequest(method, w.URL+"/api/webhooks/"+path, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
		}
	}
	b.mustWebhook(http.MethodPost, src.ID)
	w.post(address, "application/json", nil)

	assertPrivate(t, w.logs, []string{secret, recordedJellyfinServer, recordedJellyfinUser, recordedOtherUser, "test-user", "other-user", "Example Show", "127.0.0.1", "jellyfin.example"})
	var lines []logLine
	for raw := range strings.Lines(w.logs.String()) {
		var line logLine
		_ = json.Unmarshal([]byte(raw), &line)
		lines = append(lines, line)
	}
	id := float64(src.ID)
	assertLogged(t, lines,
		logLine{"level": "INFO", "msg": "webhook message", "media_source_id": id, "kind": "jellyfin", "event": "UserDataSaved.PlaybackFinished", "passed_on": true},
		logLine{"level": "INFO", "msg": "webhook message", "media_source_id": id, "kind": "jellyfin", "event": "UserDataSaved.PlaybackFinished", "passed_on": false, "reason": "another person"},
		logLine{"level": "INFO", "msg": "webhook message", "media_source_id": id, "event": "unknown", "reason": "malformed", "problem": "no readable JSON object"},
		logLine{"level": "DEBUG", "msg": "webhook message fields", "media_source_id": id, "server_field": "ServerId", "person_field": "UserId"},
		logLine{"msg": "request", "route": "POST /api/webhooks/{secret}"},
	)
	if !strings.Contains(w.logs.String(), `"NotificationUsername"`) {
		t.Error("the names of the fields received weren't logged")
	}
}

func TestPlexLogsNameNeitherTheViewerNorTheirAddress(t *testing.T) {
	t.Parallel()
	w, _, _, address := plexWebhookSetup(t, true)
	for _, example := range []string{"finish_by_owner", "finish_by_shared_user"} {
		m := examplePlexWebhook(t, example, 10)
		w.deliver(address, m.ContentType, m.Body)
	}

	assertPrivate(t, w.logs, []string{secretOf(address), examplePlexServer, "test-user", "other-user", "192.0.2.10", "5002", "tok-a", "Example"})
	for _, want := range []string{`"Account.id"`, `"person_field":"Account.id as the server's owner"`, `"person_field":"Account.id as a plex.tv ID"`, `"event":"media.scrobble"`} {
		if !strings.Contains(w.logs.String(), want) {
			t.Errorf("log lacks %s", want)
		}
	}
}

func TestAWebhookAddressThatCannotBeDecryptedCanBeReplaced(t *testing.T) {
	t.Parallel()
	w, b, _, src, _ := jellyfinWebhookSetup(t)
	restarted := startWebhookApp(t, restartOf(w.app), withEncryptionKey(bytes.Repeat([]byte{7}, 32)))
	b = restarted.signedIn("sub-alice", "Alice")

	status, got := b.webhook(http.MethodGet, src.ID)

	if status != http.StatusOK || got.URL != nil {
		t.Errorf("status %d, %+v", status, got)
	}
	if replacement := b.mustWebhook(http.MethodPost, src.ID); b.mustWebhook(http.MethodGet, src.ID) != replacement {
		t.Error("the replacement isn't shown")
	}
}
