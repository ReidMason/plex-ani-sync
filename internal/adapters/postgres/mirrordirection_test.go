package postgres_test

import (
	"context"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func TestReplacingTheIncludedFlagTurnsEveryMediaSourceOffAndKeepsItsMirroredLibraries(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	sources := map[store.MirrorDirection]int64{}
	for _, direction := range []store.MirrorDirection{store.MirrorOff, store.MirrorBothWays, store.MirrorCopyFrom, store.MirrorCopyTo} {
		source, err := s.InsertMediaSource(ctx, uid, "http://"+string(direction), "plex")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetMirrorDirection(ctx, source.ID, uid, direction); err != nil {
			t.Fatal(err)
		}
		if err := s.AddMirrorLibraries(ctx, source.ID, []store.SelectedLibrary{{Key: "2", Title: "Anime"}}); err != nil {
			t.Fatal(err)
		}
		sources[direction] = source.ID
	}
	migrations, db := migrationsOf(t)

	if _, err := migrations.DownTo(ctx, 40); err != nil {
		t.Fatal(err)
	}
	for direction, id := range sources {
		var included bool
		if err := db.QueryRowContext(ctx, "SELECT included_in_mirror FROM media_sources WHERE id = $1", id).Scan(&included); err != nil {
			t.Fatal(err)
		}
		if want := direction == store.MirrorBothWays; included != want {
			t.Errorf("%s is included %v once rolled back, want %v", direction, included, want)
		}
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}

	listed, err := s.ListMediaSources(ctx, uid)
	if err != nil || len(listed) != len(sources) {
		t.Fatalf("media sources %+v, %v", listed, err)
	}
	keys, err := s.MirrorLibraryKeys(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range listed {
		if source.MirrorDirection != store.MirrorOff || len(keys[source.ID]) != 1 {
			t.Errorf("%+v mirrors %v, want it off with its library kept", source, keys[source.ID])
		}
	}
}
