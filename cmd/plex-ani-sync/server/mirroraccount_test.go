package server_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

var everyFrieren = []string{"Frieren 1x1", "Frieren 1x2", "Frieren 1x3"}

// linkBea links a Plex Account that can use the server and has watched nothing on it.
func (b *browser) linkBea(p *app, plex *plexservertest.Server) {
	b.t.Helper()
	plex.AllowAnotherAccount("tok-b")
	b.link(p, "tok-b", "bea_plex")
}

func (b *browser) linkAliceAgain(p *app) {
	b.t.Helper()
	b.link(p, "tok-a", "alice_plex")
}

// withUnwatchWaiting has the unwatch of Episode 2 on Plex waiting, and a third server with Episodes 1 and 2 unplayed that hasn't been mirrored to yet.
func withUnwatchWaiting(t *testing.T, opts ...appOption) (p *app, b *browser, plex *plexservertest.Server, jellyfin, third *jellyfinservertest.Server) {
	t.Helper()
	p, b, plex, jellyfin = mirroredToJellyfin(t, opts...)
	plex.Unwatch(plexItem(1))
	b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
	third = newJellyfinWithAnime(t)
	addJellyfinEpisodes(third, "Frieren", "77", 1, 2, nil)
	b.includeInMirror(b.addJellyfinAnimeAs(third.URL, "alice", jellyfinPassword), jellyfinAnime)
	return p, b, plex, jellyfin, third
}

func TestAnotherPlexAccountIsANewStartingPoint(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin, third := withUnwatchWaiting(t)
	before := len(jellyfin.Unmarks())

	b.linkBea(p, plex)

	plan := b.mustMakeMirrorPlan()
	plan.assertToUnwatch(t, jellyfin.URL)
	plan.assertProposed(t, plex.URL, everyFrieren...)
	plan.assertProposed(t, third.URL, "Frieren 1x1", "Frieren 1x2")
	plan.assertSkipped(t)
	b.mustMirror().assertCounts(t, 5, 0, 0)
	if got := plex.PlayCountOf("tok-b", plexItem(1)); got != 1 {
		t.Errorf("bea has %d plays, want 1", got)
	}
	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
	assertNothingUnwatched(t, plex, third)
	if got := jellyfin.Unmarks()[before:]; len(got) > 0 {
		t.Errorf("unwatched %q for the account linked before", got)
	}
}

func TestAnUnwatchOfAnotherPlexAccountHoldsNothingBackWhileTheServerIsUnavailable(t *testing.T) {
	t.Parallel()
	p, b, plex, _, third := withUnwatchWaiting(t)
	b.linkBea(p, plex)
	plex.SetDown(true)

	plan := b.mustMakeMirrorPlan()

	plan.assertProposed(t, third.URL, "Frieren 1x1", "Frieren 1x2")
	plan.assertSkipped(t)
}

func TestSigningInToTheSamePlexAccountAgainKeepsItsUnwatches(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := mirroredToJellyfin(t)
	plex.Unwatch(plexItem(0))
	plex.Allow("tok-a2")

	b.link(p, "tok-a2", "alice_plex")

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x1")
}

func TestLinkingAnotherPlexAccountDuringARunNeverMixesTheirWatchedState(t *testing.T) {
	t.Parallel()
	t.Run("before the libraries are read", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin := mirroredToJellyfin(t)
		arrived, release := plex.HoldRequests()
		defer release()
		done := b.mirrorInBackground()
		<-arrived
		b.linkBea(p, plex)
		release()

		if run := <-done; run.Unwatched != 0 || len(run.Failed) != 0 || run.Marked != 3 {
			t.Errorf("run %+v, want 3 marked and nothing to unwatch", run)
		}
		assertNothingUnwatched(t, plex, jellyfin)
		b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
	})
	t.Run("once the libraries are read", func(t *testing.T) {
		t.Parallel()
		logs := &logBuffer{}
		p, b, plex, jellyfin := mirroredToJellyfin(t, withConfigEdit(func(c *server.Config) { c.Logger = slog.New(slog.NewJSONHandler(logs, nil)) }))
		plex.Unwatch(plexItem(0))
		arrived, release := jellyfin.HoldResponses("/Items")
		defer release()
		before := len(logs.String())
		done := b.mirrorInBackground()
		<-arrived
		p.await("plex to be read", func() bool { return strings.Contains(logs.String()[before:], `"msg":"media source read"`) })
		b.linkBea(p, plex)
		release()

		(<-done).assertUnwatched(t, 1, 0, 0)
		plan := b.mustMakeMirrorPlan()
		plan.assertToUnwatch(t, jellyfin.URL)
		plan.assertProposed(t, plex.URL, "Frieren 1x2", "Frieren 1x3")
	})
}

func TestUnwatchesAreLeftAloneWhileThePlexAccountCannotBeConfirmed(t *testing.T) {
	t.Parallel()
	logs := &logBuffer{}
	p, b, plex, jellyfin, third := withUnwatchWaiting(t, withConfigEdit(func(c *server.Config) { c.Logger = slog.New(slog.NewJSONHandler(logs, nil)) }))
	plexID := float64(b.sourceAt(plex.URL).ID)
	plex.Unwatch(plexItem(0))
	p.tv.SetDown(true)

	var plan mirrorPlan
	lines := linesOf(t, logs, func() { plan = b.mustMakeMirrorPlan() })
	b.mustMirror().assertCounts(t, 2, 0, 0)

	plan.assertToUnwatch(t, jellyfin.URL)
	plan.assertProposed(t, plex.URL, "Frieren 1x1")
	plan.assertProposed(t, third.URL, "Frieren 1x1")
	plan.assertSkipped(t, "Frieren 1x2 on "+plex.URL+": "+reasonUnwatchUnread, "Frieren 1x2 on "+third.URL+": "+reasonUnwatchUnread)
	assertLogged(t, lines, logLine{"level": "WARN", "msg": "unwatches not compared, as whose watched state was read could not be confirmed", "media_source_id": plexID})
	assertPrivate(t, logs, []string{"tok-a", "5001", plex.URL})

	plex.Unwatch(plexItem(2))
	p.tv.SetDown(false)
	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x2", "Frieren 1x3")
}

func TestWhatAnUnconfirmedPlexAccountWatchedIsNotRememberedAsTheKnownOnes(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	b.mustMirror()
	b.linkBea(p, plex)
	b.mustMirror().assertCounts(t, 3, 0, 0)
	p.clock.Advance(time.Hour)

	b.linkAliceAgain(p)
	p.tv.SetDown(true)
	b.mustMirror().assertCounts(t, 0, 0, 0)
	p.tv.SetDown(false)
	b.link(p, "tok-b", "bea_plex")

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
}

func TestAPlayCancelsAnUnwatchWhileThePlexAccountCannotBeConfirmed(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin, _ := withUnwatchWaiting(t)
	p.tv.SetDown(true)
	p.clock.Advance(time.Hour)
	jellyfin.PlayAt(jellyfinItem(1), "alice", p.clock.Now())

	b.mustMirror().assertCounts(t, 3, 0, 0)
	p.tv.SetDown(false)

	b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
}

func TestGoingBackToTheFirstPlexAccount(t *testing.T) {
	t.Parallel()
	t.Run("after a run with another starts again", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin, third := withUnwatchWaiting(t)
		b.linkBea(p, plex)
		b.mustMirror()
		plex.Unwatch(plexItem(0))

		b.linkAliceAgain(p)

		plan := b.mustMakeMirrorPlan()
		plan.assertToUnwatch(t, jellyfin.URL)
		plan.assertToUnwatch(t, third.URL)
		plan.assertProposed(t, plex.URL, "Frieren 1x1", "Frieren 1x2")
		b.mustMirror().assertCounts(t, 2, 0, 0)
		b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)
	})
	t.Run("before any run with another keeps what is its own", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin, _ := withUnwatchWaiting(t)
		b.linkBea(p, plex)
		b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL)

		b.linkAliceAgain(p)

		b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL, "Frieren 1x2")
	})
}

func TestAnotherJellyfinUserIsANewStartingPoint(t *testing.T) {
	t.Parallel()
	signInAsBob := func(b *browser, jellyfin *jellyfinservertest.Server) {
		b.t.Helper()
		if status, _, failure := b.signInAgain(b.sourceAt(jellyfin.URL).ID, "bob", bobsPassword); status != 200 {
			b.t.Fatalf("signing in as bob: status %d %+v", status, failure)
		}
	}
	t.Run("between runs", func(t *testing.T) {
		t.Parallel()
		_, b, plex, jellyfin := mirroredToJellyfin(t)
		jellyfin.AddUser("bob", bobsPassword)
		signInAsBob(b, jellyfin)

		plan := b.mustMakeMirrorPlan()

		plan.assertToUnwatch(t, plex.URL)
		plan.assertProposed(t, jellyfin.URL, everyFrieren...)
	})
	t.Run("while it is Unavailable", func(t *testing.T) {
		t.Parallel()
		_, b, plex, jellyfin, third := withUnwatchWaiting(t)
		jellyfin.AddUser("bob", bobsPassword)
		third.Unwatch(jellyfinItem(0), "alice")
		jellyfin.Unwatch(jellyfinItem(0), "alice")
		b.mirrorLeavingWaiting(plex, plexItem(0))
		signInAsBob(b, jellyfin)
		jellyfin.SetDown(true)

		b.mustMakeMirrorPlan().assertProposed(t, third.URL, "Frieren 1x1")
	})
	t.Run("during a run", func(t *testing.T) {
		t.Parallel()
		_, b, plex, jellyfin := mirroredToJellyfin(t)
		jellyfin.AddUser("bob", bobsPassword)
		arrived, release := plex.HoldRequests()
		defer release()
		done := b.mirrorInBackground()
		<-arrived
		b.awaitRead(jellyfin)
		signInAsBob(b, jellyfin)
		release()

		(<-done).assertUnwatched(t, 0, 0, 0)
		assertNothingUnwatched(t, plex, jellyfin)
		b.mustMakeMirrorPlan().assertToUnwatch(t, plex.URL)
	})
}

func TestAnUnwatchIsOnlySettledForAnUnconfirmedAccountWhenALaterRunCouldNotSeeWhy(t *testing.T) {
	t.Parallel()
	t.Run("a play with a date can be seen again", func(t *testing.T) {
		t.Parallel()
		logs := &logBuffer{}
		p, b, plex, jellyfin := mirroredToJellyfin(t, withConfigEdit(func(c *server.Config) { c.Logger = slog.New(slog.NewJSONHandler(logs, nil)) }))
		plex.Unwatch(plexItem(1))
		b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
		p.tv.SetDown(true)
		p.clock.Advance(time.Hour)
		jellyfin.PlayAt(jellyfinItem(1), "alice", p.clock.Now())
		b.mustMirror().assertCounts(t, 1, 0, 0)
		p.tv.SetDown(false)
		plex.Unwatch(plexItem(1))

		lines := linesOf(t, logs, func() { b.mustMakeMirrorPlan().assertToUnwatch(t, jellyfin.URL) })

		assertLogged(t, lines, logLine{"msg": "unwatches compared", "found": 0.0, "waiting": 0.0, "cancelled": 1.0})
	})
	t.Run("a play without a date can't", func(t *testing.T) {
		t.Parallel()
		p, b, plex, jellyfin, third := withUnwatchWaiting(t)
		b.mirrorLeavingWaiting(jellyfin, jellyfinItem(1))
		p.tv.SetDown(true)
		third.PlayAt(jellyfinItem(1), "alice", time.Time{})
		plex.FailMarks(plexItem(1))
		b.mustMirror().assertCounts(t, 0, 0, 1)
		p.tv.SetDown(false)

		plan := b.mustMakeMirrorPlan()

		plan.assertToUnwatch(t, jellyfin.URL)
		plan.assertToUnwatch(t, third.URL)
	})
}
