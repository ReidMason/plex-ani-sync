package server_test

import (
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
)

type simServer struct {
	name      string
	url       string
	path      string
	skew      time.Duration
	direction string
	down      bool
	goesDown  bool
	id        func(int) string
	play      func(id string, at time.Time)
	unwatch   func(id string)
	isPlayed  func(id string) bool
	unmarks   func() []string
	marks     func() map[string]int
	setDown   func(bool)
	goDown    func(bool)
	fail      func(...string)
	backup    *backup
}

// sim does random things to three servers, and keeps what a Mirror may do about them apart from the app's own memory.
type sim struct {
	*webhookMirror
	r       *rand.Rand
	servers []*simServer
	lines   []string
	// at are true times.
	unwatchAt, playAt, readAt map[int]time.Time
	hidden                    []simPlay
	noticed                   map[int]time.Time
	seen                      map[string]bool
	seenAt                    map[string]time.Time
	strictMarks               bool
	doubleAddress             bool
}

type simPlay struct {
	s  *simServer
	e  int
	at time.Time
}

var simEpisodes = []int{21, 22, 23, 31, 32}

func (s *sim) say(format string, args ...any) {
	s.lines = append(s.lines, s.clock.Now().Format("02 15:04:05 ")+fmt.Sprintf(format, args...))
}

func (s *sim) failWith(format string, args ...any) {
	s.t.Helper()
	s.t.Fatalf("%s\n%s", fmt.Sprintf(format, args...), strings.Join(s.lines, "\n"))
}

func jellyfinSim(name string, srv *jellyfinservertest.Server) *simServer {
	return &simServer{
		name: name, url: srv.URL, path: "/System/Info/Public", direction: bothWays, id: jellyfinID,
		play: func(id string, at time.Time) { srv.PlayAt(id, "alice", at) }, unwatch: func(id string) { srv.Unwatch(id, "alice") },
		isPlayed: func(id string) bool { return srv.PlaysOf(id, "alice").Count > 0 }, unmarks: srv.Unmarks,
		marks: func() map[string]int {
			out := map[string]int{}
			for id, dates := range srv.Marks() {
				out[id] = len(dates)
			}
			return out
		},
		setDown: srv.SetDown, goDown: srv.GoDownOnMark, fail: srv.FailMarks,
	}
}

func newSim(t *testing.T, seed int64, mode string) *sim {
	s := &sim{webhookMirror: startWebhookMirror(t), r: rand.New(rand.NewSource(seed)), unwatchAt: map[int]time.Time{}, playAt: map[int]time.Time{}, readAt: map[int]time.Time{}, noticed: map[int]time.Time{}, seen: map[string]bool{}, seenAt: map[string]time.Time{}}
	third := s.addThird(seed%2 == 0)
	plex := &simServer{
		name: "plex", url: s.plex.URL, path: "/identity", direction: bothWays, id: plexID, play: s.plex.PlayAt, unwatch: s.plex.Unwatch, unmarks: s.plex.Unmarks, setDown: s.plex.SetDown, goDown: s.plex.GoDownOnMark, fail: s.plex.FailMarks,
		isPlayed: func(id string) bool { return s.plex.PlaysOf(id).Count > 0 },
		marks: func() map[string]int {
			out := map[string]int{}
			for _, id := range s.plex.Marks() {
				out[id]++
			}
			return out
		},
	}
	s.servers = []*simServer{plex, jellyfinSim("jellyfin", s.jellyfin), jellyfinSim("third", third)}
	s.strictMarks = mode == "plain"
	if mode == "clocks" {
		for _, srv := range s.servers {
			srv.skew = []time.Duration{0, -3 * time.Minute, 3 * time.Minute}[s.r.Intn(3)]
			s.say("clock of %s is off by %s", srv.name, srv.skew)
		}
	}
	s.plex.SetClock(func() time.Time { return s.clock.Now().Add(plex.skew) })
	if s.r.Intn(3) == 0 {
		s.doubleAddress = true
		s.b.includeInMirror(s.b.addJellyfinAnimeAs(otherAddress(third.URL), "alice", jellyfinPassword), jellyfinAnime)
		s.say("third has two addresses")
	}
	s.b.mustMirror()
	for _, e := range simEpisodes {
		for _, srv := range s.servers {
			s.seen[srv.name+strconv.Itoa(e)] = srv.isPlayed(srv.id(e))
		}
		if plex.isPlayed(plexID(e)) {
			s.playAt[e] = s.clock.Now().AddDate(0, 0, -10)
		}
	}
	s.clock.Advance(time.Minute)
	return s
}

// run does something that reads the servers, and checks what Mirror marked meanwhile. show is 0 when all are read.
func (s *sim) run(show int, do func() bool) {
	s.t.Helper()
	wasDown := map[*simServer]bool{}
	unmarks, marks := map[*simServer]int{}, map[*simServer]map[string]int{}
	for _, srv := range s.servers {
		wasDown[srv], unmarks[srv], marks[srv] = srv.down, len(srv.unmarks()), srv.marks()
	}
	isRead := func(srv *simServer, e int) bool { return !wasDown[srv] && (show == 0 || showOf(e) == show) }
	s.hidden = slices.DeleteFunc(s.hidden, func(p simPlay) bool {
		if !isRead(p.s, p.e) {
			return false
		}
		if p.s.direction == copyTo {
			return true
		}
		s.readAt[p.e] = s.clock.Now()
		if p.at.After(s.playAt[p.e]) {
			s.playAt[p.e] = p.at
		}
		return true
	})
	happened := do()
	for _, srv := range s.servers {
		srv.probe()
	}
	for _, srv := range s.servers {
		for _, e := range simEpisodes {
			if slices.Contains(srv.unmarks()[unmarks[srv]:], srv.id(e)) {
				s.say("  mirror unwatched %d on %s", e, srv.name)
				if !s.unwatchAt[e].After(s.playAt[e]) {
					s.failWith("WRONG UNWATCH of %d on %s", e, srv.name)
				}
			}
			if srv.marks()[srv.id(e)] > marks[srv][srv.id(e)] {
				s.say("  mirror marked %d on %s", e, srv.name)
				if s.strictMarks && !s.playAt[e].After(s.noticed[e]) && !s.readAt[e].After(s.noticed[e]) {
					s.failWith("WRONG MARK of %d on %s", e, srv.name)
				}
			}
		}
	}
	if !happened {
		return
	}
	for _, srv := range s.servers {
		for _, e := range simEpisodes {
			if isRead(srv, e) {
				s.seen[srv.name+strconv.Itoa(e)], s.seenAt[srv.name+strconv.Itoa(e)] = srv.isPlayed(srv.id(e)), s.clock.Now()
			}
		}
	}
}

func (s *sim) mirror() { s.mirrorAnd(true) }

func (s *sim) mirrorAnd(isRemembered bool) {
	s.t.Helper()
	s.run(0, func() bool {
		status, run := s.b.mirrorNow()
		s.say("mirror: %d marked %d unwatched %d failed %d %s", status, run.Marked, run.Unwatched, len(run.Failed), run.Error)
		return status == 200 && isRemembered
	})
}

func (s *sim) restart() {
	s.t.Helper()
	s.stop()
	s.webhookApp = startWebhookApp(s.t, restartOf(s.app))
	s.plex.SetClock(func() time.Time { return s.clock.Now().Add(s.servers[0].skew) })
	s.b = s.signedIn("sub-alice", "Alice")
}

func (s *sim) restore(srv *simServer) {
	s.t.Helper()
	plan := s.b.mustMakeRestorePlan(srv.backup.ID)
	if len(plan.MediaSource.Additions)+len(plan.MediaSource.Removals) == 0 {
		return
	}
	body := additionsOf(plan)
	isRemoving := len(plan.MediaSource.Removals) > 0 && (len(plan.MediaSource.Additions) == 0 || s.r.Intn(2) == 0)
	if isRemoving {
		for k, v := range removalsOf(plan) {
			if k != "additions" {
				body[k] = v
			}
		}
	}
	before := map[int]bool{}
	for _, e := range simEpisodes {
		before[e] = srv.isPlayed(srv.id(e))
	}
	s.b.mustApplyRestorePlan(body)
	for _, e := range simEpisodes {
		switch now := srv.isPlayed(srv.id(e)); {
		case now && !before[e]:
			s.say("restore played %d on %s", e, srv.name)
			s.playAt[e] = s.clock.Now()
		case before[e] && !now:
			s.say("restore unwatched %d on %s", e, srv.name)
			s.unwatchAt[e] = s.clock.Now()
			if s.seen[srv.name+strconv.Itoa(e)] {
				s.noticed[e] = s.clock.Now()
			}
		}
	}
	srv.probe()
}

// probe finds out whether the server went down on a mark.
func (s *simServer) probe() {
	resp, err := http.Get(s.url + s.path)
	if err == nil {
		resp.Body.Close()
	}
	if isDown := err != nil || resp.StatusCode != http.StatusOK; isDown != s.down {
		s.down, s.goesDown = isDown, false
	}
}

func (s *sim) step(mode string) {
	s.t.Helper()
	s.clock.Advance(time.Duration(5+s.r.Intn([]int{30, 300, 3000}[s.r.Intn(3)])) * time.Second)
	e, srv := simEpisodes[s.r.Intn(len(simEpisodes))], s.servers[s.r.Intn(3)]
	id := srv.id(e)
	now := s.clock.Now()
	canCopyFrom := srv.direction != copyTo
	canSend := !srv.down && canCopyFrom && srv.name != "third" && s.r.Intn(2) == 0
	message := ""
	switch k := s.r.Intn(24); {
	case k < 5:
		if !srv.isPlayed(id) {
			return
		}
		s.say("user unwatches %d on %s", e, srv.name)
		srv.unwatch(id)
		if canCopyFrom {
			s.unwatchAt[e] = now
			key := srv.name + strconv.Itoa(e)
			isPlayedSince := s.playAt[e].After(s.seenAt[key]) || slices.ContainsFunc(s.hidden, func(p simPlay) bool { return p.e == e && p.at.After(s.seenAt[key]) })
			if s.seen[key] && !isPlayedSince {
				s.noticed[e] = now
			}
		}
		if srv.name == "jellyfin" {
			message = unmarkedOnJellyfin
		}
	case k < 10:
		at := now.Add(srv.skew)
		if mode == "clocks" && s.r.Intn(4) == 0 {
			at = now.AddDate(0, 0, -30-s.r.Intn(10)).Truncate(time.Second)
		}
		if srv.isPlayed(id) && at.Before(now.AddDate(0, 0, -1)) {
			return
		}
		s.say("user plays %d on %s, dated %s", e, srv.name, at.Format("2006-01-02 15:04:05"))
		srv.play(id, at)
		if canCopyFrom {
			s.hidden = append(s.hidden, simPlay{srv, e, now})
		}
		message = map[string]string{"plex": finishedOnPlex, "jellyfin": finishedOnJellyfin}[srv.name]
	case k < 12:
		srv.down = !srv.down
		srv.setDown(srv.down)
		s.say("%s is down: %v", srv.name, srv.down)
		return
	case k == 12:
		carriedOut := s.r.Intn(2) == 0
		if !srv.down {
			s.say("%s goes down on its next mark, carried out: %v", srv.name, carriedOut)
			srv.goesDown = true
			srv.goDown(carriedOut)
		}
		return
	case k == 13:
		var ids []string
		if s.r.Intn(2) == 0 {
			ids = append(ids, id)
		}
		s.say("marks fail on %s: %q", srv.name, ids)
		srv.fail(ids...)
		return
	case k == 14:
		s.say("restart")
		s.restart()
		return
	case k == 15:
		if srv.down || srv.goesDown {
			return
		}
		if srv.backup == nil || s.r.Intn(2) == 0 {
			made := s.b.mustBackUp(s.b.sourceAt(srv.url))
			srv.backup = &made
			s.say("backup of %s", srv.name)
			return
		}
		s.say("restore to %s", srv.name)
		s.restore(srv)
		return
	case k == 16 && mode == "directions":
		srv.direction = []string{bothWays, copyFrom, copyTo}[s.r.Intn(3)]
		if srv.name == "third" && s.doubleAddress {
			srv.direction = bothWays
		}
		s.say("%s is %s", srv.name, srv.direction)
		s.b.setDirectionOf(srv.url, srv.direction)
		return
	case k == 17:
		s.say("the app stops before remembering the next run")
		s.execSQL(s.t, "DROP TABLE IF EXISTS saved_items; CREATE TABLE saved_items AS TABLE mirror_items")
		s.mirrorAnd(false)
		s.execSQL(s.t, "DELETE FROM mirror_items; INSERT INTO mirror_items SELECT * FROM saved_items")
		s.restart()
		return
	default:
		s.mirror()
		return
	}
	if canSend && message != "" {
		s.send(message, e)
		s.say("webhook run about %d", e)
		for deadline := time.Now().Add(10 * time.Second); s.clock.Waiting() != 1; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				all := strings.Split(strings.TrimSpace(s.logs.String()), "\n")
				s.failWith("NO GROUP waiting %d:\n%s", s.clock.Waiting(), strings.Join(all[max(0, len(all)-8):], "\n"))
			}
		}
		s.run(showOf(e), func() bool {
			started := len(s.linesWith("mirror started"))
			s.pass(quietTime)
			s.poll("the messages", func() bool {
				return (len(s.linesWith("mirror started")) > started || len(s.linesWith("webhook messages not mirrored")) > 0) && s.b.activeMirrorKind() == ""
			})
			return true
		})
	}
}

// settleAll has every server back, after which the runs must come to an end with the servers agreeing.
func (s *sim) settleAll() {
	s.t.Helper()
	for _, srv := range s.servers {
		srv.fail()
		srv.direction = bothWays
		s.b.setDirectionOf(srv.url, bothWays)
	}
	s.say("everything is back")
	for range 7 {
		for _, srv := range s.servers {
			srv.down = false
			srv.setDown(false)
		}
		s.clock.Advance(time.Hour)
		s.mirror()
	}
	s.clock.Advance(time.Hour)
	backups := len(s.b.backups())
	status, run := s.b.mirrorNow()
	if status != 200 || run.Marked+run.Unwatched+run.NotNeeded+run.AlreadyUnwatched+run.PlayedSince+len(run.Failed) > 0 || len(s.b.backups()) != backups {
		s.failWith("NEVER ENDING: status %d %+v", status, run)
	}
	for _, e := range simEpisodes {
		for _, srv := range s.servers[1:] {
			if srv.isPlayed(srv.id(e)) != (s.plex.PlaysOf(plexID(e)).Count > 0) {
				s.failWith("DISAGREE on %d at %s", e, srv.name)
			}
		}
	}
}

// TestMirrorNeverUnwatchesWhatIsWatchedInSimulatedHistories runs a few histories, or as many as SIMULATED_SEEDS says, from seed SIMULATED_FROM.
// Seeds 25 and 26 fail when a play first read after an unwatch no longer cancels it.
func TestMirrorNeverUnwatchesWhatIsWatchedInSimulatedHistories(t *testing.T) {
	t.Parallel()
	from, count := numberFrom(t, "SIMULATED_FROM", 22), numberFrom(t, "SIMULATED_SEEDS", 5)
	for seed := from; seed < from+count; seed++ {
		for _, mode := range []string{"plain", "clocks", "directions"} {
			t.Run(fmt.Sprintf("%s-%d", mode, seed), func(t *testing.T) {
				t.Parallel()
				s := newSim(t, int64(seed), mode)
				for range 35 {
					s.step(mode)
				}
				s.settleAll()
			})
		}
	}
}

func numberFrom(t *testing.T, name string, fallback int) int {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	number, err := strconv.Atoi(value)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return number
}
