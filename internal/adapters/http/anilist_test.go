package httpadapter_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/anilist"
)

func serveAniList(t *testing.T, h http.HandlerFunc) *httpadapter.AniList {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	return httpadapter.NewAniList(srv.URL, func() time.Time { return now })
}

func TestAniListDoSendsTheQueryWithTheBearerToken(t *testing.T) {
	t.Parallel()
	var auth, body string
	a := serveAniList(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		_, _ = w.Write([]byte(`{"data":{"Viewer":{"name":"demo"}}}`))
	})

	env, err := a.Do(context.Background(), "tok", "query { Viewer { name } }", map[string]any{"x": 1})
	if err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer tok" || !strings.Contains(body, `"variables":{"x":1}`) || !strings.Contains(string(env.Data), "demo") {
		t.Errorf("auth %q body %q data %s", auth, body, env.Data)
	}
}

func TestAniListDoMapsRateLimitAndRejectedToken(t *testing.T) {
	t.Parallel()
	limited := serveAniList(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	_, err := limited.Do(context.Background(), "", "q", nil)
	var rl *anilist.RateLimitedError
	if !errors.As(err, &rl) || rl.RetryAfter != 7*time.Second {
		t.Errorf("err = %v, want RateLimitedError after 7s", err)
	}

	rejected := serveAniList(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	if _, err := rejected.Do(context.Background(), "bad", "q", nil); !errors.Is(err, anilist.ErrUnauthorised) {
		t.Errorf("err = %v, want ErrUnauthorised", err)
	}
}

func TestAniListDoReadsAnHTTPDateRetryAfter(t *testing.T) {
	t.Parallel()
	a := serveAniList(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", time.Date(2026, 1, 1, 0, 2, 0, 0, time.UTC).Format(http.TimeFormat))
		w.WriteHeader(http.StatusTooManyRequests)
	})
	_, err := a.Do(context.Background(), "", "q", nil)
	var rl *anilist.RateLimitedError
	if !errors.As(err, &rl) || rl.RetryAfter != 2*time.Minute {
		t.Errorf("err = %v, want RateLimitedError after 2m", err)
	}
}

func TestAniListOAuthExchangeTradesTheCodeForAToken(t *testing.T) {
	t.Parallel()
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = r.URL.Path + " " + string(b)
		_, _ = w.Write([]byte(`{"access_token":"tok-1"}`))
	}))
	t.Cleanup(srv.Close)

	token, err := httpadapter.NewAniListOAuth(srv.URL, "id", "secret", "http://app/cb").Exchange(context.Background(), "code-1")
	if err != nil || token != "tok-1" {
		t.Fatalf("token %q err %v", token, err)
	}
	for _, want := range []string{"/token", `"code":"code-1"`, `"client_secret":"secret"`, `"grant_type":"authorization_code"`} {
		if !strings.Contains(got, want) {
			t.Errorf("request %q missing %q", got, want)
		}
	}
}

func TestAniListOAuthExchangeFailsWithoutAToken(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	t.Cleanup(srv.Close)
	if _, err := httpadapter.NewAniListOAuth(srv.URL, "id", "secret", "r").Exchange(context.Background(), "bad"); err == nil {
		t.Error("want error")
	}
}
