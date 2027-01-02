package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func TestMirrorTablesWithRowsCanBeRolledBackAndMigratedAgain(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	id := mirroredLibraries(t, s, uid, "http://plex", "1")
	at := time.Now().UTC().Truncate(time.Microsecond)
	waiting, known := []byte(`[{"season": 1}]`), []byte(`[{"number": 1}]`)
	saveItems(t, s, []int64{id},
		store.MirrorItemState{LibraryKey: "1", ItemID: "watched", Watched: true, CopiedFrom: true, AddedAt: &at, ReadAt: at, Episodes: known, ShownPlayedAt: &at, PlayNoticedAt: &at, ShowTVDBID: 77},
		store.MirrorItemState{LibraryKey: "1", ItemID: "waiting", CopiedFrom: true, AddedAt: &at, ReadAt: at, UnwatchedSince: &at, WaitingEpisodes: waiting, Episodes: known},
		store.MirrorItemState{LibraryKey: "1", ItemID: "outstanding", Watched: true, AddedAt: &at, ReadAt: at, OutstandingSince: &at, WaitingEpisodes: waiting, Episodes: known},
	)
	if err := s.InsertWebhookAddressIfMissing(ctx, id, uid, []byte("hash"), []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetWebhookMirror(ctx, uid, true, at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetScheduledMirror(ctx, uid, true, at); err != nil {
		t.Fatal(err)
	}
	for _, as := range []store.MarkedAs{store.MarkedAsWatched, store.MarkedAsUnwatched} {
		record := store.MirrorRecord{UserID: uid, Trigger: "webhook", WrittenBy: store.WrittenByMirror, MarkedAs: as, AttemptedAt: at, Result: store.MirrorResult{Outcome: store.MirrorSucceeded}, ItemID: "watched"}
		if _, err := s.InsertMirrorRecord(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	migrations, _ := migrationsOf(t)
	again := func(version int64) {
		t.Helper()
		if _, err := migrations.DownTo(ctx, version); err != nil {
			t.Fatal(err)
		}
		if _, err := migrations.Up(ctx); err != nil {
			t.Fatal(err)
		}
	}

	again(48)
	items, err := s.ListMirrorItems(ctx, uid)
	if err != nil || len(items) != 3 {
		t.Fatalf("items %+v, %v, want all three", items, err)
	}
	for _, i := range items {
		if i.Episodes != nil || i.ShownPlayedAt != nil || i.PlayNoticedAt != nil || !i.ReadAt.Equal(at) {
			t.Errorf("%s is %+v, want what was added since to be unknown", i.ItemID, i)
		}
		if isWaiting := i.UnwatchedSince != nil && i.WaitingEpisodes != nil; isWaiting != (i.ItemID == "waiting") {
			t.Errorf("%s waits: %t", i.ItemID, isWaiting)
		}
	}

	again(39)
	if source, err := s.MediaSource(ctx, id, uid); err != nil || source.MirrorDirection != store.MirrorOff {
		t.Errorf("media source %+v, %v, want it kept and off", source, err)
	}
	if records, err := s.ListMirrorRecords(ctx, uid); err != nil || len(records) != 2 {
		t.Errorf("records %+v, %v, want both", records, err)
	}
}
