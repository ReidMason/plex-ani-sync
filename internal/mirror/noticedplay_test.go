package mirror_test

import (
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

func TestAPlayIsNoticedByTheAppsClock(t *testing.T) {
	t.Parallel()
	// The server's clock is days behind, so its dates only tell whether the play is another one.
	shownThen, earlier := before, before.Add(-time.Hour)
	later := before.Add(time.Hour)
	seenAgain := lastRead.Add(time.Hour)
	watchedBefore := func(noticedAt *time.Time) mirror.Remembered {
		r := seenWatched()
		r.ShownPlayedAt, r.PlayNoticedAt = &shownThen, noticedAt
		return r
	}
	markedSince := func(r mirror.Remembered, p mirror.MarkedPlay) mirror.Remembered {
		r.MarkedPlays = []mirror.MarkedPlay{p}
		return r
	}
	elsewhere := seenUnplayed()
	elsewhere.Episodes = knownAs(77, 9, media.ExternalIDs{TVDB: "9"})
	const cancels, waits = true, false
	for name, c := range map[string]struct {
		then    mirror.Remembered
		shownAt time.Time
		cancels bool
	}{
		"a later date than before":                    {watchedBefore(nil), later, cancels},
		"the same date":                               {watchedBefore(nil), shownThen, waits},
		"the same date, noticed since":                {watchedBefore(&seenAgain), shownThen, cancels},
		"the same date, noticed with the unwatched":   {watchedBefore(&lastRead), shownThen, waits},
		"an earlier date than before":                 {watchedBefore(nil), earlier, cancels},
		"a date when none was known":                  {seenWatched(), later, waits},
		"unplayed before":                             {seenUnplayed(), earlier, cancels},
		"unplayed before, as another episode":         {elsewhere, earlier, waits},
		"unplayed before, then marked with that date": {markedSince(seenUnplayed(), mirror.MarkedPlay{RealAt: &earlier}), earlier, waits},
		"unplayed before, then marked with another":   {markedSince(seenUnplayed(), mirror.MarkedPlay{RealAt: &later}), earlier, cancels},
		"a later date that a mark gave":               {markedSince(watchedBefore(nil), mirror.MarkedPlay{ShownAt: &later}), later, waits},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			servers := numbered(
				on(items(seenWatched(), "a"), episode("a", "1x1 tvdb=1", unwatched)),
				on(items(c.then, "b"), lastPlayed(c.shownAt, episode("b", "1x1 tvdb=1", watched))),
			)

			want := wantedUnwatches{unwatched: []string{"b"}, outcomes: []string{"a waiting"}}
			if c.cancels {
				want = wantedUnwatches{played: []string{"a"}, outcomes: []string{"a cancelled"}}
			}
			assertUnwatches(t, mirror.NewPlan(servers), want)
		})
	}
}
