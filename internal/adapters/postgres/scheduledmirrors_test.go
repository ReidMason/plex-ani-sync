package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func TestMirrorRecordsFromBeforeThereWereScheduledMirrorsAreManual(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	for _, writer := range []store.MirrorWriter{store.WrittenByMirror, store.WrittenByRestore} {
		record := store.MirrorRecord{UserID: uid, WrittenBy: writer, Trigger: "scheduled", MarkedAs: store.MarkedAsWatched, AttemptedAt: time.Now(), Result: store.MirrorResult{Outcome: store.MirrorSucceeded}}
		if _, err := s.InsertMirrorRecord(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	migrations, _ := migrationsOf(t)

	if _, err := migrations.DownTo(ctx, 45); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}

	records, err := s.ListMirrorRecords(ctx, uid)
	if err != nil || len(records) != 2 || records[0].Trigger != "manual" || records[1].Trigger != "manual" {
		t.Errorf("records %+v, %v, want both manual", records, err)
	}
}

func TestAStartingPointIsNeededOncePerTimeTheScheduledMirrorIsTurnedOn(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	first := time.Now().UTC().Truncate(time.Microsecond)
	set := func(enabled bool, at time.Time) bool {
		t.Helper()
		needed, err := s.SetScheduledMirror(ctx, uid, enabled, at)
		if err != nil {
			t.Fatal(err)
		}
		return needed
	}
	finish := func(enabledAt time.Time) {
		t.Helper()
		if err := s.FinishStartingPoint(ctx, uid, enabledAt); err != nil {
			t.Fatal(err)
		}
	}

	turnedOn := set(true, first)
	stillWaiting := set(true, first.Add(time.Minute))
	turnedOff := set(false, first.Add(time.Hour))
	again := set(true, first.Add(2*time.Hour))
	finish(first)
	row, err := s.ScheduledMirror(ctx, uid)
	finish(first.Add(2 * time.Hour))
	onAlready := set(true, first.Add(3*time.Hour))

	if !turnedOn || !stillWaiting || turnedOff || !again || onAlready {
		t.Errorf("needed when turned on %t, on again %t, off %t, on later %t, after it was set %t", turnedOn, stillWaiting, turnedOff, again, onAlready)
	}
	if err != nil || !row.NeedsStartingPoint || !row.EnabledAt.Equal(first.Add(2*time.Hour)) {
		t.Errorf("after the first reading %+v, %v, want the second still needed", row, err)
	}
}
