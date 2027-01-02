package postgres_test

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func TestKeepingTheLastMirrorRunLeavesEarlierPlansAndRecordsAlone(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	uid := newUser(t, s)
	at := time.Now().UTC().Truncate(time.Microsecond)
	if err := s.SaveMirrorPlan(ctx, uid, store.MirrorPlan{Plan: []byte(`{"shows": []}`), MadeAt: at}); err != nil {
		t.Fatal(err)
	}
	record := store.MirrorRecord{
		UserID: uid, Trigger: "manual", WrittenBy: store.WrittenByMirror, MarkedAs: store.MarkedAsWatched, AttemptedAt: at, Result: store.MirrorResult{Outcome: store.MirrorSucceeded}, MediaSourceURL: "http://plex", MediaSourceKind: "plex",
		MediaSourceIdentity: "plex:1", ItemID: "7", ShowTitle: "Frieren", Episode: store.MirroredEpisode{ShowTVDBID: 77, Season: 1, Number: ptr(1)},
	}
	if _, err := s.InsertMirrorRecord(ctx, record); err != nil {
		t.Fatal(err)
	}
	migrations, _ := migrationsOf(t)

	if _, err := migrations.DownTo(ctx, 39); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx); err != nil {
		t.Fatal(err)
	}

	if plan, err := s.MirrorPlan(ctx, uid); err != nil || !plan.MadeAt.Equal(at) {
		t.Errorf("plan %+v, %v", plan, err)
	}
	if records, err := s.ListMirrorRecords(ctx, uid); err != nil || len(records) != 1 || records[0].ShowTitle != "Frieren" {
		t.Errorf("records %+v, %v", records, err)
	}
	if plays, err := s.ListFalsePlays(ctx, uid); err != nil || len(plays) != 1 {
		t.Errorf("false plays %+v, %v", plays, err)
	}
}

// migrationsOf is for the database newStore made last.
func migrationsOf(t *testing.T) (*goose.Provider, *sql.DB) {
	t.Helper()
	u, err := url.Parse(adminURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + lastStore
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	return provider, db
}
