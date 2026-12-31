package httpadapter_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

type jellyfinRecording struct {
	Request struct {
		Method string            `json:"method"`
		Path   string            `json:"path"`
		Query  map[string]string `json:"query"`
		Body   json.RawMessage   `json:"body"`
	} `json:"request"`
	Status      int             `json:"status"`
	ContentType string          `json:"contentType"`
	Body        json.RawMessage `json:"body"`
}

func jellyfinRecordingOf(t *testing.T, name string) jellyfinRecording {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "jellyfin", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var r jellyfinRecording
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func sameJSON(a, b []byte) bool {
	var x, y any
	_ = json.Unmarshal(a, &x)
	_ = json.Unmarshal(b, &y)
	return reflect.DeepEqual(x, y)
}

// replayJellyfin answers only the recorded request with the recorded response, and returns the Authorization headers it was sent.
func replayJellyfin(t *testing.T, name string) (serverURL string, authorization *[]string) {
	t.Helper()
	rec := jellyfinRecordingOf(t, name)
	authorization = &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != rec.Request.Method || r.URL.RequestURI() != rec.Request.Path || !sameJSON(body, rec.Request.Body) {
			t.Errorf("request %s %s doesn't match recording %s", r.Method, r.URL, name)
		}
		*authorization = append(*authorization, r.Header.Get("Authorization"))
		if rec.ContentType != "" {
			w.Header().Set("Content-Type", rec.ContentType)
		}
		w.WriteHeader(rec.Status)
		var text string
		switch {
		case string(rec.Body) == "null":
		case json.Unmarshal(rec.Body, &text) == nil:
			_, _ = io.WriteString(w, text)
		default:
			_, _ = w.Write(rec.Body)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, authorization
}

func TestJellyfinAcceptsTheRecordedServer(t *testing.T) {
	t.Parallel()
	url, _ := replayJellyfin(t, "public_info")

	if err := httpadapter.NewJellyfinServer("1.2.3").CheckServer(context.Background(), url); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestJellyfinPasswordSignInMatchesTheRecording(t *testing.T) {
	t.Parallel()
	url, authorization := replayJellyfin(t, "sign_in_password")

	got, err := httpadapter.NewJellyfinServer("1.2.3").SignInWithPassword(context.Background(), url, "device-1", "test-user", "fake-password")

	want := jellyfin.SignIn{Token: "fake-access-token-1", UserID: "00000000000000000000000000000002", DeviceID: "device-1"}
	if err != nil || got != want {
		t.Errorf("got %+v, %v", got, err)
	}
	const header = `MediaBrowser Client="Plex Ani Sync", Device="Server", DeviceId="device-1", Version="1.2.3"`
	if len(*authorization) != 1 || (*authorization)[0] != header {
		t.Errorf("authorization = %q", *authorization)
	}
}

func TestJellyfinReportsTheRecordedWrongPassword(t *testing.T) {
	t.Parallel()
	url, _ := replayJellyfin(t, "sign_in_wrong_password")

	_, err := httpadapter.NewJellyfinServer("1.2.3").SignInWithPassword(context.Background(), url, "device-1", "test-user", "fake-wrong-password")

	if !errors.Is(err, jellyfin.ErrWrongCredentials) {
		t.Errorf("err = %v", err)
	}
}

func TestJellyfinSignOutMatchesTheRecording(t *testing.T) {
	t.Parallel()
	url, authorization := replayJellyfin(t, "sign_out")

	err := httpadapter.NewJellyfinServer("1.2.3").SignOut(context.Background(), url, jellyfin.SignIn{Token: "tok", DeviceID: "device-1"})

	const header = `MediaBrowser Client="Plex Ani Sync", Device="Server", DeviceId="device-1", Version="1.2.3", Token="tok"`
	if err != nil || len(*authorization) != 1 || (*authorization)[0] != header {
		t.Errorf("authorization = %q, err = %v", *authorization, err)
	}
}

func jellyfinAnswering(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestJellyfinServerCheckOutcomes(t *testing.T) {
	t.Parallel()
	info := func(version string) string {
		return `{"ProductName":"Jellyfin Server","Version":"` + version + `","StartupWizardCompleted":true}`
	}
	for name, c := range map[string]struct {
		url  string
		want error
	}{
		"12.0.0":                      {jellyfinAnswering(t, 200, info("12.0.0")), nil},
		"later major version":         {jellyfinAnswering(t, 200, info("13.1.0")), nil},
		"11.9.9":                      {jellyfinAnswering(t, 200, info("11.9.9")), jellyfin.ErrUnsupportedVersion},
		"10.10.7":                     {jellyfinAnswering(t, 200, info("10.10.7")), jellyfin.ErrUnsupportedVersion},
		"no version":                  {jellyfinAnswering(t, 200, info("")), jellyfin.ErrNotJellyfin},
		"another product":             {jellyfinAnswering(t, 200, `{"ProductName":"Emby Server","Version":"12.0.0"}`), jellyfin.ErrNotJellyfin},
		"setup unfinished":            {jellyfinAnswering(t, 200, `{"serverName":"x","version":"12.4.0","productName":"Jellyfin Server","startupWizardCompleted":false}`), jellyfin.ErrSetupUnfinished},
		"setup unfinished and old":    {jellyfinAnswering(t, 200, `{"serverName":"x","version":"10.10.7","productName":"Jellyfin Server","startupWizardCompleted":false}`), jellyfin.ErrUnsupportedVersion},
		"other JSON":                  {jellyfinAnswering(t, 200, `{}`), jellyfin.ErrNotJellyfin},
		"HTML":                        {plexservertest.NewNotPlex(t), jellyfin.ErrNotJellyfin},
		"not found":                   {jellyfinAnswering(t, 404, ""), jellyfin.ErrNotJellyfin},
		"redirect":                    {plexservertest.NewRedirecting(t, jellyfinservertest.New(t).URL), jellyfin.ErrNotJellyfin},
		"proxy without its server":    {jellyfinAnswering(t, 502, "Bad Gateway"), media.ErrUnreachable},
		"still starting":              {jellyfinAnswering(t, 503, "starting"), media.ErrUnreachable},
		"nothing listening":           {plexservertest.NewUnreachable(t), media.ErrUnreachable},
		"address that isn't a server": {"ftp://example.com", media.ErrInvalidURL},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			err := httpadapter.NewJellyfinServer("1.2.3").CheckServer(context.Background(), c.url)
			if !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestJellyfinSignInOutcomesBeyondTheRecordings(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		url  string
		want error
	}{
		"user refused": {jellyfinAnswering(t, 403, ""), media.ErrNoAccess},
		"no token":     {jellyfinAnswering(t, 200, `{"User":{"Id":"1"}}`), jellyfin.ErrNotJellyfin},
		"no user":      {jellyfinAnswering(t, 200, `{"AccessToken":"tok"}`), jellyfin.ErrNotJellyfin},
		"HTML":         {plexservertest.NewNotPlex(t), jellyfin.ErrNotJellyfin},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := httpadapter.NewJellyfinServer("1.2.3").SignInWithPassword(context.Background(), c.url, "device-1", "test-user", "pw")
			if !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestJellyfinSignOutTreatsAnAlreadyRevokedTokenAsDone(t *testing.T) {
	t.Parallel()
	revoked := jellyfinRecordingOf(t, "revoked_token")

	err := httpadapter.NewJellyfinServer("1.2.3").SignOut(context.Background(), jellyfinAnswering(t, revoked.Status, ""), jellyfin.SignIn{Token: "tok", DeviceID: "device-1"})

	if err != nil {
		t.Errorf("err = %v", err)
	}
}

func mergeFields(into map[string]any, example any) {
	fields, _ := example.(map[string]any)
	for name, value := range fields {
		merged, isObject := into[name].(map[string]any)
		if !isObject {
			into[name] = value
			continue
		}
		mergeFields(merged, value)
	}
}

// assertKnownFields fails for any field the recorded value lacks, so the fake can't offer something Jellyfin doesn't.
func assertKnownFields(t *testing.T, path string, fake, recorded any) {
	t.Helper()
	if items, isList := fake.([]any); isList {
		examples, _ := recorded.([]any)
		known := map[string]any{}
		for _, example := range examples {
			mergeFields(known, example)
		}
		for i, item := range items {
			assertKnownFields(t, path+"["+strconv.Itoa(i)+"]", item, known)
		}
		return
	}
	fields, isObject := fake.(map[string]any)
	if !isObject {
		if reflect.TypeOf(fake) != reflect.TypeOf(recorded) {
			t.Errorf("%s is %T, recorded %T", path, fake, recorded)
		}
		return
	}
	known, _ := recorded.(map[string]any)
	for name, value := range fields {
		if _, ok := known[name]; !ok {
			t.Errorf("%s.%s isn't in the recording", path, name)
			continue
		}
		assertKnownFields(t, path+"."+name, value, known[name])
	}
}

func itemCount(body any) int {
	fields, _ := body.(map[string]any)
	items, _ := fields["Items"].([]any)
	return len(items)
}

func TestTheFakeJellyfinAnswersLikeTheRecordings(t *testing.T) {
	t.Parallel()
	fake := jellyfinservertest.New(t)
	fake.AddUser("test-user", "fake-password")
	fake.AddLibrary(recordedLibrary, "tvshows", "Library 1")
	fake.AddLibrary("2", "movies", "Library 2")
	playedAt := map[string]time.Time{"test-user": time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	fake.AddEpisode(recordedLibrary, jellyfinservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "a"})
	fake.AddEpisode(recordedLibrary, jellyfinservertest.Episode{Show: "Frieren", Season: 0, Number: 2, Title: "b", Virtual: true})
	fake.AddEpisode(recordedLibrary, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 1, Title: "c", PlayedBy: playedAt})
	fake.AddEpisode(recordedLibrary, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 2, Title: "d"})
	fake.AddEpisode(recordedLibrary, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 5, NumberEnd: 6, Title: "e"})
	fake.SetProviderIDs(recordedLibrary, "Frieren", map[string]string{"Tvdb": "424536", "Tmdb": "209867", "Imdb": "tt22248376"})
	signIn, err := httpadapter.NewJellyfinServer("1.2.3").SignInWithPassword(context.Background(), fake.URL, "device-1", "test-user", "fake-password")
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ recording, token string }{
		{recording: "public_info"},
		{recording: "sign_in_password"},
		{recording: "sign_in_wrong_password"},
		{recording: "libraries", token: signIn.Token},
		{recording: "shows_1", token: signIn.Token},
		{recording: "episodes_1", token: signIn.Token},
		{recording: "revoked_token_libraries", token: "revoked"},
		{recording: "sign_out", token: signIn.Token},
	} {
		rec := jellyfinRecordingOf(t, step.recording)
		query := url.Values{}
		for name, value := range rec.Request.Query {
			query.Set(name, value)
		}
		if query.Has("userId") {
			query.Set("userId", signIn.UserID)
		}
		req, _ := http.NewRequest(rec.Request.Method, fake.URL+rec.Request.Path+"?"+query.Encode(), bytes.NewReader(rec.Request.Body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", `MediaBrowser Client="Test", Device="Test", DeviceId="device-2", Version="1", Token="`+step.token+`"`)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != rec.Status || resp.Header.Get("Content-Type") != rec.ContentType {
			t.Errorf("%s: %d %q, recorded %d %q", step.recording, resp.StatusCode, resp.Header.Get("Content-Type"), rec.Status, rec.ContentType)
		}
		if strings.HasPrefix(rec.ContentType, "application/json") {
			var got, want any
			_ = json.Unmarshal(body, &got)
			_ = json.Unmarshal(rec.Body, &want)
			assertKnownFields(t, step.recording, got, want)
			if a, b := itemCount(got), itemCount(want); a != b {
				t.Errorf("%s: %d items, recorded %d", step.recording, a, b)
			}
		}
	}
}
