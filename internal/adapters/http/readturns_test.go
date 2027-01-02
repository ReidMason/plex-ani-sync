package httpadapter_test

import (
	"context"
	"errors"
	"testing"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

func TestAServerIsOnlyAskedForOneWholeLibraryAtATime(t *testing.T) {
	t.Parallel()
	for name, start := range map[string]func(t *testing.T) (read func(context.Context) error, requests func() int, hold func() (<-chan struct{}, func())){
		"Plex": func(t *testing.T) (func(context.Context) error, func() int, func() (<-chan struct{}, func())) {
			srv := plexservertest.New(t)
			srv.Allow("tok")
			srv.AddLibrary("1", "show", "Anime")
			source := httpadapter.NewPlexServer().Source("client-1")
			read := func(ctx context.Context) error {
				_, err := source.Shows(ctx, media.Connection{URL: srv.URL, Token: "tok"}, "1")
				return err
			}
			return read, func() int { return len(srv.Paths()) }, srv.HoldRequests
		},
		"Jellyfin": func(t *testing.T) (func(context.Context) error, func() int, func() (<-chan struct{}, func())) {
			srv := jellyfinservertest.New(t)
			srv.AddUser("alice", "pw")
			srv.AddLibrary("1", "tvshows", "Anime")
			client := httpadapter.NewJellyfinServer("1.2.3")
			signIn, err := client.SignInWithPassword(context.Background(), srv.URL, "device-1", "alice", "pw")
			if err != nil {
				t.Fatal(err)
			}
			read := func(ctx context.Context) error {
				_, err := client.ShowsWithFiles(ctx, srv.URL, signIn, "1")
				return err
			}
			return read, func() int { return len(srv.Requests()) }, func() (<-chan struct{}, func()) { return srv.HoldResponses("/Items") }
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			read, requests, hold := start(t)
			arrived, release := hold()
			defer release()
			first := make(chan error, 1)
			go func() { first <- read(context.Background()) }()
			// Episodes and Shows are listed side by side.
			<-arrived
			<-arrived
			before := requests()

			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			if err := read(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("a second read gave %v, want it to wait until its time was up", err)
			}
			if got := requests(); got != before {
				t.Errorf("%d requests were made for it while the first was being answered", got-before)
			}

			release()
			if err := <-first; err != nil {
				t.Errorf("first read: %v", err)
			}
			if err := read(context.Background()); err != nil {
				t.Errorf("a read after both: %v", err)
			}
		})
	}
}
