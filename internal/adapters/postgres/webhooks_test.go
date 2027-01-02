package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func TestMediaSourcesFromBeforeWebhooksSurviveTheMigrationAndCanGetAnAddress(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	source, err := s.InsertMediaSource(ctx, uid, "http://attic", "plex")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddAnimeLibraries(ctx, source.ID, []store.SelectedLibrary{{Key: "2", Title: "Anime"}}); err != nil {
		t.Fatal(err)
	}
	migrations, _ := migrationsOf(t)
	if _, err := migrations.DownTo(ctx, 42); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := s.WebhookAddress(ctx, source.ID, uid); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("address before one was made: %v", err)
	}
	if err := s.InsertWebhookAddressIfMissing(ctx, source.ID, uid, []byte("hash"), []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertWebhookAddressIfMissing(ctx, source.ID, uid, []byte("later"), []byte("later")); err != nil {
		t.Fatal(err)
	}

	found, err := s.MediaSourceByWebhookAddress(ctx, []byte("hash"))
	if err != nil || found.MediaSource != source || found.UserID != uid {
		t.Errorf("found %+v, %v, want %+v", found, err, source)
	}
	if libraries, err := s.ListSelectedLibraries(ctx, source.ID); err != nil || len(libraries) != 1 {
		t.Errorf("libraries %v, %v", libraries, err)
	}
}
