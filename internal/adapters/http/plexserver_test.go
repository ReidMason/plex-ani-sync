package httpadapter_test

import (
	"context"
	"errors"
	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

func TestServerClientCheckAccessOutcomes(t *testing.T) {
	t.Parallel()
	srv := plexservertest.New(t)
	srv.Allow("good")
	srv.Forbid("banned")
	cases := []struct {
		name  string
		url   string
		token string
		want  error
	}{
		{"ok", srv.URL, "good", nil},
		{"rejected token", srv.URL, "bad", plex.ErrNoAccess},
		{"forbidden token", srv.URL, "banned", plex.ErrNoAccess},
		{"not plex", plexservertest.NewNotPlex(t), "good", plex.ErrNotPlexServer},
		{"redirect not followed", plexservertest.NewRedirecting(t, srv.URL), "good", plex.ErrNotPlexServer},
		{"unreachable", plexservertest.NewUnreachable(t), "good", plex.ErrUnreachable},
	}
	client := httpadapter.NewPlexServer()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			err := client.CheckAccess(context.Background(), "client-1", c.url, c.token)
			if !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}
