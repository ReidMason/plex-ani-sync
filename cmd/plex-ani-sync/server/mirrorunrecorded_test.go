package server_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

const notRecordable = "Not tried, because it could not be recorded in the history"

func (p *app) refuseMirrorRecords(t *testing.T) {
	t.Helper()
	p.execSQL(t, `CREATE FUNCTION refuse_record() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'refused'; END $$;
		CREATE TRIGGER refuse_record BEFORE INSERT ON mirror_records FOR EACH ROW EXECUTE FUNCTION refuse_record()`)
}

func TestNothingIsChangedOnAServerUnlessItCanBeRecordedFirst(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := withPlayAndUnwatch(t, func(*app, *browser, *plexservertest.Server, *jellyfinservertest.Server) {})
	p.clock.Advance(time.Hour)
	p.refuseMirrorRecords(t)
	marksBefore := jellyfin.Marks()

	run := b.mustMirror()

	run.assertCounts(t, 0, 0, 2)
	run.assertUnwatched(t, 0, 0, 0)
	for _, failed := range run.Failed {
		if failed.Reason != notRecordable {
			t.Errorf("failed with %q, want %q", failed.Reason, notRecordable)
		}
	}
	assertMarks(t, jellyfin, marksBefore)
	assertNothingUnwatched(t, plex, jellyfin)
	p.execSQL(t, "DROP TRIGGER refuse_record ON mirror_records")
	p.clock.Advance(time.Hour)

	again := b.mustMirror()

	again.assertCounts(t, 1, 0, 0)
	again.assertUnwatched(t, 1, 0, 0)
}
