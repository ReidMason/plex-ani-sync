package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plextest"
)

const (
	quietTime = 30 * time.Second

	finishedOnPlex     = "plex"
	finishedOnJellyfin = "finish"
	markedOnJellyfin   = "mark_by_hand"
	unmarkedOnJellyfin = "unmark_by_hand"
)

// The recorded messages are about these IDs. Episodes of the first Show end in 21 to 26, and of the second in 31 to 33.
func plexID(n int) string     { return fmt.Sprintf("10%02d", n) }
func jellyfinID(n int) string { return fmt.Sprintf("%032d", n) }

const (
	frierenShow  = 10
	mushishiShow = 30
)

func (b *browser) webhookMirrorOn() bool {
	b.t.Helper()
	return readJSON[struct{ Enabled bool }](b, "/api/mirror/webhooks").Enabled
}

func (b *browser) putWebhookMirror(body string) int {
	b.t.Helper()
	resp, err := http.DefaultClient.Do(b.request(http.MethodPut, "/api/mirror/webhooks", []byte(body)))
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (b *browser) setWebhookMirror(enabled bool) {
	b.t.Helper()
	if status := b.putWebhookMirror(fmt.Sprintf(`{"enabled": %t}`, enabled)); status != http.StatusNoContent {
		b.t.Fatalf("switching the webhook mirror: status %d", status)
	}
}

// webhookMirror has two Shows on a Plex and a Jellyfin server, with Episodes 2 and 3 of the first and 1 and 2 of the second Watched on both.
type webhookMirror struct {
	*webhookApp
	b                            *browser
	plex                         *plexservertest.Server
	jellyfin                     *jellyfinservertest.Server
	plexAddress, jellyfinAddress string
}

func (w *webhookMirror) watchedAtFirst(n int) bool { return n == 22 || n == 23 || n == 31 || n == 32 }

func withWebhooksReady(t *testing.T, opts ...appOption) *webhookMirror {
	t.Helper()
	w := &webhookMirror{webhookApp: startWebhookApp(t, opts...)}
	w.b, w.plex = animeSetup(t, w.app)
	w.plex.SetClock(w.clock.Now)
	w.plex.SetMachineIdentifier(func(string) string { return examplePlexServer })
	w.tv.SetServers("tok-a", plextest.Resource{ID: examplePlexServer, Name: "test-server", Owned: true})
	w.jellyfin = newRecordedJellyfin(t)
	w.jellyfin.AddLibrary(jellyfinAnime, "tvshows", "Anime")
	for _, show := range []struct {
		title, tvdbID string
		id, first     int
		episodes      int
	}{{"Frieren", "77", frierenShow, 21, 6}, {"Mushishi", "78", mushishiShow, 31, 3}} {
		for n := range show.episodes {
			id := show.first + n
			onPlex := plexservertest.Episode{ID: plexID(id), ShowID: plexID(show.id), Show: show.title, Season: 1, Number: n + 1, Title: "x"}
			onJellyfin := jellyfinservertest.Episode{ID: jellyfinID(id), ShowID: jellyfinID(show.id), Show: show.title, Season: 1, Number: n + 1, Title: "x"}
			if w.watchedAtFirst(id) {
				played(10)(&onPlex)
				onJellyfin.PlayedBy = playedByAlice(10)
			}
			w.plex.AddEpisode("2", onPlex)
			w.jellyfin.AddEpisode(jellyfinAnime, onJellyfin)
		}
		w.plex.SetShowGUIDs("2", show.title, "tvdb://"+show.tvdbID)
		w.jellyfin.SetProviderIDs(jellyfinAnime, show.title, map[string]string{"Tvdb": show.tvdbID})
	}
	selectAnime(w.b, w.plex)
	w.b.addJellyfinAnime(w.jellyfin)
	w.b.includeAllInMirror()
	w.plexAddress = w.b.mustWebhook(http.MethodGet, w.b.sourceAt(w.plex.URL).ID)
	w.jellyfinAddress = w.b.mustWebhook(http.MethodGet, w.b.sourceAt(w.jellyfin.URL).ID)
	return w
}

// startWebhookMirror also turns the Webhook Mirror on and waits for its starting point.
func startWebhookMirror(t *testing.T, opts ...appOption) *webhookMirror {
	t.Helper()
	w := withWebhooksReady(t, opts...)
	w.b.setWebhookMirror(true)
	w.awaitStartingPoints(1)
	w.clock.Advance(time.Hour)
	return w
}

func (w *webhookMirror) awaitStartingPoints(n int) {
	w.t.Helper()
	w.poll("the starting point", func() bool {
		remembered := slices.DeleteFunc(w.linesWith("mirror finished"), func(l logLine) bool { return l["outcome"] != "remembered" })
		return len(remembered) == n && w.b.activeMirrorKind() == ""
	})
}

// send delivers a recorded message, made to be about another Episode.
func (w *webhookMirror) send(name string, episode int) logLine {
	w.t.Helper()
	if name == finishedOnPlex {
		message := examplePlexWebhook(w.t, "finish_by_owner", 0)
		return w.deliver(w.plexAddress, message.ContentType, aboutEpisode(message.Body, plexID(21), plexID(episode), plexID(frierenShow), plexID(showOf(episode))))
	}
	message := recordedJellyfinWebhooks(w.t, name)[0]
	recorded := 23
	if name == finishedOnJellyfin {
		recorded = 21
	}
	suffix := func(n int) string { return fmt.Sprintf("-%012d", n) }
	return w.deliver(w.jellyfinAddress, message.ContentType, aboutEpisode(message.Body, suffix(recorded), suffix(episode), suffix(frierenShow), suffix(showOf(episode))))
}

func showOf(episode int) int {
	if episode >= mushishiShow {
		return mushishiShow
	}
	return frierenShow
}

func aboutEpisode(body []byte, recordedItem, item, recordedShow, show string) []byte {
	body = bytes.ReplaceAll(body, []byte(recordedShow), []byte(show))
	return bytes.ReplaceAll(body, []byte(recordedItem), []byte(item))
}

func (w *webhookMirror) linesWith(msg string) []logLine {
	var out []logLine
	for raw := range strings.Lines(w.logs.String()) {
		var line logLine
		if json.Unmarshal([]byte(raw), &line) == nil && line["msg"] == msg {
			out = append(out, line)
		}
	}
	return out
}

func (w *webhookMirror) groups() []logLine {
	return slices.DeleteFunc(w.linesWith("mirror finished"), func(l logLine) bool { return l["mirror_kind"] != "mirror" })
}

// poll waits without moving the clock.
func (w *webhookMirror) poll(what string, done func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("timed out waiting for %s:\n%s", what, w.logs.String())
		}
	}
}

// pass moves the clock on once the messages that arrived are being waited for.
func (w *webhookMirror) pass(d time.Duration) {
	w.t.Helper()
	w.clock.AwaitWaiting(w.t, 1)
	w.clock.Advance(d)
}

// quiet lets 30 seconds pass and waits for the messages to be handled. It gives the last line logged about them.
func (w *webhookMirror) quiet() logLine {
	w.t.Helper()
	before := len(w.groups())
	w.pass(quietTime)
	w.poll("the messages to be handled", func() bool { return len(w.groups()) > before && w.b.activeMirrorKind() == "" })
	return w.groups()[before]
}

func (w *webhookMirror) playOnPlex(episode int) {
	w.t.Helper()
	w.plex.PlayAt(plexID(episode), w.clock.Now())
	w.send(finishedOnPlex, episode)
}

func (w *webhookMirror) playOnJellyfin(episode int) {
	w.t.Helper()
	w.jellyfin.PlayAt(jellyfinID(episode), "alice", w.clock.Now())
	w.send(finishedOnJellyfin, episode)
}

func (w *webhookMirror) unwatchOnJellyfin(episode int) {
	w.t.Helper()
	w.jellyfin.Unwatch(jellyfinID(episode), "alice")
	w.send(unmarkedOnJellyfin, episode)
}

func (w *webhookMirror) assertChanged(onPlex, offPlex, onJellyfin, offJellyfin []int) {
	w.t.Helper()
	idsOf := func(id func(int) string, episodes []int) []string {
		var out []string
		for _, n := range episodes {
			out = append(out, id(n))
		}
		return out
	}
	var marked []string
	for id, dates := range w.jellyfin.Marks() {
		for range dates {
			marked = append(marked, id)
		}
	}
	slices.Sort(marked)
	for _, each := range []struct {
		what      string
		got, want []string
	}{
		{"marked on plex", w.plex.Marks(), idsOf(plexID, onPlex)}, {"unwatched on plex", w.plex.Unmarks(), idsOf(plexID, offPlex)},
		{"marked on jellyfin", marked, idsOf(jellyfinID, onJellyfin)}, {"unwatched on jellyfin", w.jellyfin.Unmarks(), idsOf(jellyfinID, offJellyfin)},
	} {
		if got := slices.Sorted(slices.Values(each.got)); !slices.Equal(got, each.want) {
			w.t.Errorf("%s: %q, want %q", each.what, each.got, each.want)
		}
	}
}

func (w *webhookMirror) assertNothingChanged() {
	w.t.Helper()
	w.assertChanged(nil, nil, nil, nil)
}

// readOf has the Shows and Libraries whose Episodes were read.
func (w *webhookMirror) readOf() (plex, jellyfin []string) {
	for _, path := range w.plex.Paths() {
		if strings.HasSuffix(path, "/allLeaves") {
			plex = append(plex, strings.TrimSuffix(strings.TrimPrefix(path, "/library/"), "/allLeaves"))
		}
	}
	for _, r := range w.jellyfin.Requests() {
		if strings.Contains(r.URL, "includeItemTypes=Episode") {
			_, parent, _ := strings.Cut(r.URL, "parentId=")
			parent, _, _ = strings.Cut(parent, "&")
			jellyfin = append(jellyfin, parent)
		}
	}
	return plex, jellyfin
}

func (w *webhookMirror) assertReadSince(plexBefore, jellyfinBefore []string, plex, jellyfin []string) {
	w.t.Helper()
	gotPlex, gotJellyfin := w.readOf()
	gotPlex, gotJellyfin = gotPlex[len(plexBefore):], gotJellyfin[len(jellyfinBefore):]
	slices.Sort(gotPlex)
	slices.Sort(gotJellyfin)
	if !slices.Equal(gotPlex, plex) || !slices.Equal(gotJellyfin, jellyfin) {
		w.t.Errorf("read %q on plex and %q on jellyfin, want %q and %q", gotPlex, gotJellyfin, plex, jellyfin)
	}
}

func TestTheWebhookMirrorIsOffUntilItsUserTurnsItOnAndApartFromTheScheduledMirror(t *testing.T) {
	t.Parallel()
	w := withWebhooksReady(t)
	bob := w.signedIn("sub-bob", "Bob")

	w.playOnPlex(21)
	w.clock.Advance(time.Hour)
	settle()

	w.assertNothingChanged()
	if got := w.linesWith("webhook message not mirrored"); len(got) != 1 || got[0]["reason"] != "webhook mirror is off" {
		t.Errorf("logged %v", got)
	}
	if w.b.webhookMirrorOn() || bob.webhookMirrorOn() {
		t.Error("on before it was turned on")
	}
	invalid, stranger := w.b.putWebhookMirror(`{}`), w.browser().putWebhookMirror(`{"enabled": true}`)
	if seen := w.browser().get(w.URL + "/api/mirror/webhooks"); invalid != http.StatusBadRequest || stranger != http.StatusUnauthorized || seen.StatusCode != http.StatusUnauthorized {
		t.Errorf("invalid: status %d, without a session: %d, seen: %d", invalid, stranger, seen.StatusCode)
	}
	bob.setWebhookMirror(true)
	if w.b.webhookMirrorOn() || !bob.webhookMirrorOn() || bob.scheduledMirror().Enabled {
		t.Error("bob's setting is not only his own, or also turned on the scheduled mirror")
	}
	w.b.setWebhookMirror(true)
	w.b.setScheduledMirror(true)
	w.b.setWebhookMirror(false)
	if w.b.webhookMirrorOn() || !w.b.scheduledMirror().Enabled {
		t.Error("turning one off changed the other")
	}
}

func TestAFinishedPlayIsMirroredFromEitherServerAfterThirtyQuietSeconds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		play               func(w *webhookMirror)
		onPlex, onJellyfin []int
	}{
		"from plex":     {play: func(w *webhookMirror) { w.playOnPlex(21) }, onJellyfin: []int{21}},
		"from jellyfin": {play: func(w *webhookMirror) { w.playOnJellyfin(21) }, onPlex: []int{21}},
		"marked by hand on jellyfin": {play: func(w *webhookMirror) {
			w.jellyfin.PlayAt(jellyfinID(24), "alice", w.clock.Now())
			w.send(markedOnJellyfin, 24)
		}, onPlex: []int{24}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := startWebhookMirror(t)
			plan := w.b.mustMakeMirrorPlan()
			plexBefore, jellyfinBefore := w.readOf()
			asked := w.anilist.Requests()

			c.play(w)
			w.pass(quietTime - time.Second)
			settle()
			w.assertNothingChanged()
			w.quiet()

			w.assertChanged(c.onPlex, nil, c.onJellyfin, nil)
			w.assertReadSince(plexBefore, jellyfinBefore, []string{"metadata/" + plexID(frierenShow)}, []string{jellyfinID(frierenShow)})
			records := w.b.mirrorRecords()
			if len(records) != 1 || records[0].Trigger != "webhook" || records[0].Outcome != "succeeded" || records[0].WrittenBy != "mirror" {
				t.Errorf("records %+v", records)
			}
			_, stored := w.b.storedMirrorPlan()
			if last := w.b.lastMirrorRun(); last != nil || !reflect.DeepEqual(stored, plan) || w.anilist.Requests() != asked {
				t.Errorf("last run %+v, plan %+v, %d requests to AniList, want all as they were", last, stored, w.anilist.Requests()-asked)
			}
			if got := w.b.madeBeforeAMirror(); len(got) > 0 {
				t.Errorf("backed up %q for a play", got)
			}
		})
	}
}

func TestMessagesAreHandledTogetherOnceNoneHasArrivedForThirtySeconds(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.playOnPlex(21)
	w.pass(20 * time.Second)
	w.playOnPlex(24)
	w.pass(20 * time.Second)
	w.playOnPlex(33)
	w.pass(20 * time.Second)
	settle()
	w.assertNothingChanged()

	done := w.quiet()

	w.assertChanged(nil, nil, []int{21, 24, 33}, nil)
	if done["marked"] != 3.0 || len(w.groups()) != 1 {
		t.Errorf("finished with %v in %d groups, want all in one", done, len(w.groups()))
	}
	started := w.linesWith("mirror started")
	if last := started[len(started)-1]; last["messages"] != 3.0 || last["shows"] != 2.0 || last["trigger"] != "webhook" {
		t.Errorf("started with %v", last)
	}
}

func TestMessagesThatNeverStopAreHandledAfterFiveMinutes(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.playOnPlex(21)
	for range 14 {
		w.pass(20 * time.Second)
		w.send(finishedOnPlex, 24)
	}
	settle()
	w.assertNothingChanged()

	w.pass(20 * time.Second)
	w.poll("the messages to be handled", func() bool { return len(w.groups()) == 1 })

	w.assertChanged(nil, nil, []int{21}, nil)
}

func TestAFloodOfMadeUpShowsIsBoundedAndChangesNothing(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	message := recordedJellyfinWebhooks(t, markedOnJellyfin)[0]
	plexBefore, jellyfinBefore := w.readOf()
	const sent = 210
	already := len(w.outcomes())
	for n := range sent {
		body := aboutEpisode(message.Body, "-000000000023", fmt.Sprintf("-%012d", 5000+n), "-000000000010", fmt.Sprintf("-%012d", 9000+n))
		w.post(w.jellyfinAddress, message.ContentType, body)
	}
	w.awaitOutcomes(already + sent)

	w.quiet()

	w.assertNothingChanged()
	w.assertReadSince(plexBefore, jellyfinBefore, nil, nil)
	if got := w.linesWith("webhook message not mirrored"); len(got) != sent-200 || got[0]["reason"] != "too many shows are waiting" {
		t.Errorf("%d messages were refused, want %d: %v", len(got), sent-200, got)
	}
}

func TestAnUnwatchIsMirroredAfterOneBackupOfEachServerChanged(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.plex.OnMark(func(string) {
		if len(w.b.madeBeforeAMirror()) != 1 {
			t.Error("unwatched before the server was backed up")
		}
	})
	w.unwatchOnJellyfin(23)
	w.unwatchOnJellyfin(31)

	done := w.quiet()

	w.assertChanged(nil, []int{23, 31}, nil, nil)
	if got := w.b.madeBeforeAMirror(); !slices.Equal(got, []string{w.plex.URL}) {
		t.Errorf("backed up %q, want only the server with unwatches, once", got)
	}
	if done["unwatched"] != 2.0 {
		t.Errorf("finished with %v", done)
	}
	for _, r := range w.b.mirrorRecords() {
		if r.Trigger != "webhook" || r.MarkedAs != "unwatched" {
			t.Errorf("record %+v", r)
		}
	}
}

func TestTheStartingPointRemembersWithoutChangingAnyServerAndIsMadeUpAfterARestart(t *testing.T) {
	t.Parallel()
	first := withWebhooksReady(t)
	arrived, release := first.jellyfin.HoldResponses("/Items")
	first.b.setWebhookMirror(true)
	<-arrived
	go release()
	first.stop()
	first.assertNothingChanged()

	w := *first
	w.webhookApp = startWebhookApp(t, restartOf(first.app))
	w.b = w.signedIn("sub-alice", "Alice")
	w.awaitStartingPoints(1)
	w.assertNothingChanged()

	w.unwatchOnJellyfin(23)
	w.quiet()

	w.assertChanged(nil, []int{23}, nil, nil)
}

func TestMirrorReactsOnlyToAMirroredLibraryOfAServerThatCanBeCopiedFrom(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(w *webhookMirror)
		reason string
	}{
		"only copied to":      {func(w *webhookMirror) { w.b.setDirectionOf(w.jellyfin.URL, copyTo) }, "mirror does not copy from this media source"},
		"left out of mirror":  {func(w *webhookMirror) { w.b.setDirectionOf(w.jellyfin.URL, mirrorOff) }, "mirror does not copy from this media source"},
		"no mirrored library": {func(w *webhookMirror) { w.b.selectMirrorLibraries(w.b.sourceAt(w.jellyfin.URL).ID, nil) }, "mirror does not copy from this media source"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := startWebhookMirror(t)
			c.change(w)
			w.jellyfin.PlayAt(jellyfinID(21), "alice", w.clock.Now())
			plexBefore, jellyfinBefore := w.readOf()

			w.send(finishedOnJellyfin, 21)
			w.clock.Advance(time.Hour)
			settle()

			w.assertNothingChanged()
			w.assertReadSince(plexBefore, jellyfinBefore, nil, nil)
			if got := w.linesWith("webhook message not mirrored"); len(got) != 1 || got[0]["reason"] != c.reason {
				t.Errorf("logged %v", got)
			}
		})
	}
}

func TestAnEpisodeOutsideTheMirroredLibrariesIsIgnoredEvenWhenTheShowIsInOne(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.AddLibrary("other", "tvshows", "Other")
	w.jellyfin.AddEpisode("other", jellyfinservertest.Episode{ID: jellyfinID(91), ShowID: jellyfinID(90), Show: "Frieren", Season: 1, Number: 4, Title: "x", PlayedBy: playedByAlice(0)})
	w.jellyfin.SetProviderIDs("other", "Frieren", map[string]string{"Tvdb": "77"})
	w.plex.PlayAt(plexID(21), w.clock.Now())
	message := recordedJellyfinWebhooks(t, finishedOnJellyfin)[0]

	w.deliver(w.jellyfinAddress, message.ContentType, aboutEpisode(message.Body, "-000000000021", "-000000000091", "-000000000010", "-000000000090"))
	w.quiet()

	w.assertNothingChanged()
	if got := w.linesWith("webhook show not mirrored"); len(got) != 1 || got[0]["reason"] != "not in a mirrored library" {
		t.Errorf("logged %v", got)
	}
}

func TestACopyOfAShowThatJellyfinDoesNotListIsMirrored(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{ID: jellyfinID(91), ShowID: jellyfinID(90), Show: "Frieren", Season: 2, Number: 1, Title: "x", PlayedBy: playedByAlice(0)})
	w.plex.AddEpisode("2", plexservertest.Episode{ID: plexID(91), ShowID: plexID(frierenShow), Show: "Frieren", Season: 2, Number: 1, Title: "x"})
	message := recordedJellyfinWebhooks(t, finishedOnJellyfin)[0]

	w.deliver(w.jellyfinAddress, message.ContentType, aboutEpisode(message.Body, "-000000000021", "-000000000091", "-000000000010", "-000000000090"))
	w.quiet()

	w.assertChanged([]int{91}, nil, nil, nil)
}

func TestAMessageIsOnlyAClaimAndAFalseOrRepeatedOneChangesNothing(t *testing.T) {
	t.Parallel()
	for name, claim := range map[string]func(w *webhookMirror){
		"finished, but still unplayed":       func(w *webhookMirror) { w.send(finishedOnPlex, 21); w.send(finishedOnJellyfin, 24) },
		"marked by hand, but still unplayed": func(w *webhookMirror) { w.send(markedOnJellyfin, 24) },
		"unmarked, but still played":         func(w *webhookMirror) { w.send(unmarkedOnJellyfin, 23); w.send(unmarkedOnJellyfin, 31) },
		"finished again": func(w *webhookMirror) {
			w.send(finishedOnPlex, 22)
			w.send(finishedOnPlex, 22)
			w.send(finishedOnJellyfin, 22)
		},
		"an item there is not": func(w *webhookMirror) { w.send(unmarkedOnJellyfin, 29); w.send(finishedOnPlex, 29) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := startWebhookMirror(t)

			claim(w)
			w.quiet()

			w.assertNothingChanged()
			if got := w.b.madeBeforeAMirror(); len(got) > 0 || len(w.b.mirrorRecords()) > 0 {
				t.Errorf("backed up %q, records %+v", got, w.b.mirrorRecords())
			}
		})
	}
}

func TestAPlayedStateThatMirrorAlreadyKnowsIsIgnoredWithoutReadingTheShow(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	plexBefore, jellyfinBefore := w.readOf()
	w.send(markedOnJellyfin, 22)
	w.send(unmarkedOnJellyfin, 24)

	done := w.quiet()

	w.assertNothingChanged()
	w.assertReadSince(plexBefore, jellyfinBefore, nil, nil)
	if done["outcome"] != "nothing_read" || done["reason"] != "mirror already knows this" {
		t.Errorf("finished with %v", done)
	}
	w.send(finishedOnJellyfin, 22)
	w.quiet()
	w.assertReadSince(plexBefore, jellyfinBefore, []string{"metadata/" + plexID(frierenShow)}, []string{jellyfinID(frierenShow)})
}

func TestAPlayedStateIsNotKnownFromAnotherAccount(t *testing.T) {
	t.Parallel()
	w := startWebhookMirror(t)
	w.jellyfin.PlayAt(jellyfinID(22), "other-user", w.clock.Now())
	if status, _, failure := w.b.signInAgain(w.b.sourceAt(w.jellyfin.URL).ID, "other-user", jellyfinPassword); status != http.StatusOK {
		t.Fatalf("signing in again: status %d, %+v", status, failure)
	}
	plexBefore, jellyfinBefore := w.readOf()
	message := recordedJellyfinWebhooks(t, "other_user_mark")[0]

	w.deliver(w.jellyfinAddress, message.ContentType, bytes.ReplaceAll(message.Body, []byte("-000000000023"), []byte("-000000000022")))
	w.quiet()

	w.assertReadSince(plexBefore, jellyfinBefore, []string{"metadata/" + plexID(frierenShow)}, []string{jellyfinID(frierenShow)})
	if got := w.plex.Unmarks(); len(got) > 0 {
		t.Errorf("unwatched %q for another person", got)
	}
}

func TestMirrorsOwnChangesDoNotComeBack(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change          func(w *webhookMirror)
		onPlex, offPlex []int
		onJellyfin      []int
		comesBack       func(w *webhookMirror)
		isRead          bool
	}{
		"a play on plex, marked on jellyfin": {
			change: func(w *webhookMirror) { w.playOnPlex(21) }, onJellyfin: []int{21},
			comesBack: func(w *webhookMirror) { w.send(markedOnJellyfin, 21) },
		},
		"a play on plex, and a message that is read": {
			change: func(w *webhookMirror) { w.playOnPlex(21) }, onJellyfin: []int{21},
			comesBack: func(w *webhookMirror) { w.send(finishedOnJellyfin, 21) }, isRead: true,
		},
		"a play on jellyfin, marked on plex": {
			change: func(w *webhookMirror) { w.playOnJellyfin(21) }, onPlex: []int{21},
			comesBack: func(w *webhookMirror) { w.send(finishedOnPlex, 21) }, isRead: true,
		},
		"an unwatch on jellyfin, unmarked on plex": {
			change: func(w *webhookMirror) { w.unwatchOnJellyfin(23) }, offPlex: []int{23},
			comesBack: func(w *webhookMirror) { w.send(finishedOnPlex, 23); w.send(unmarkedOnJellyfin, 23) }, isRead: true,
		},
	} {
		for when, during := range map[string]bool{"after the run": false, "while it is still running": true} {
			t.Run(name+", "+when, func(t *testing.T) {
				t.Parallel()
				w := startWebhookMirror(t)
				if during {
					sent := false
					echo := func() {
						if !sent {
							sent = true
							c.comesBack(w)
						}
					}
					w.jellyfin.OnMark(echo)
					w.plex.OnMark(func(string) { echo() })
				}
				c.change(w)
				w.quiet()
				w.assertChanged(c.onPlex, c.offPlex, c.onJellyfin, nil)
				plexBefore, jellyfinBefore := w.readOf()
				if !during {
					c.comesBack(w)
				}

				w.quiet()
				w.clock.Advance(10 * time.Minute)
				settle()

				w.assertChanged(c.onPlex, c.offPlex, c.onJellyfin, nil)
				plex, jellyfin := w.readOf()
				if isRead := len(plex) > len(plexBefore) || len(jellyfin) > len(jellyfinBefore); isRead != c.isRead || len(w.groups()) != 2 {
					t.Errorf("read: %t, want %t, in %d groups", isRead, c.isRead, len(w.groups()))
				}
			})
		}
	}
}
