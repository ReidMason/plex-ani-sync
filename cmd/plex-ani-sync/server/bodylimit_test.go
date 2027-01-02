package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
)

func TestOversizedJSONBodiesAreRejectedOnEveryJSONEndpoint(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	oversized := `{"pad":"` + strings.Repeat("a", server.MaxMirrorApplyBodyBytes+1) + `"}`

	for _, e := range []struct{ method, path string }{
		{http.MethodPost, "/api/sync/apply"},
		{http.MethodPut, "/api/schedule"},
		{http.MethodPut, "/api/trackers/anilist"},
		{http.MethodPost, "/api/media-sources"},
		{http.MethodPost, "/api/media-sources/jellyfin"},
		{http.MethodPost, "/api/media-sources/jellyfin/check"},
		{http.MethodPost, "/api/media-sources/jellyfin/quick-connect"},
		{http.MethodPost, "/api/media-sources/jellyfin/quick-connect/poll"},
		{http.MethodPost, "/api/media-sources/jellyfin/1/sign-in"},
		{http.MethodPost, "/api/media-sources/jellyfin/1/quick-connect/poll"},
		{http.MethodPut, "/api/media-sources/1/anime-libraries"},
		{http.MethodPut, "/api/media-sources/1/mirror-libraries"},
		{http.MethodPut, "/api/media-sources/1/mirror"},
		{http.MethodPost, "/api/mirror/plan/apply"},
		{http.MethodPost, "/api/backups"},
		{http.MethodPost, "/api/restore/plan/apply"},
	} {
		req, _ := http.NewRequest(e.method, p.URL+e.path, strings.NewReader(oversized))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range b.cookies {
			req.AddCookie(c)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("%s %s = %d, want 413", e.method, e.path, resp.StatusCode)
		}
	}
}
