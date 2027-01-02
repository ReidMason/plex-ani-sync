package server_test

import (
	"encoding/json"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
)

type logLine map[string]any

// linesOf gives what was logged while fn ran, apart from the line for each request.
func linesOf(t *testing.T, logs *logBuffer, fn func()) []logLine {
	t.Helper()
	before := len(logs.String())
	fn()
	var out []logLine
	for raw := range strings.Lines(logs.String()[before:]) {
		var line logLine
		if err := json.Unmarshal([]byte(raw), &line); err != nil {
			t.Fatalf("log line %q: %v", raw, err)
		}
		if line["msg"] != "request" {
			out = append(out, line)
		}
	}
	return out
}

func (l logLine) has(want logLine) bool {
	for key, value := range want {
		if l[key] != value {
			return false
		}
	}
	return true
}

func assertLogged(t *testing.T, lines []logLine, wanted ...logLine) {
	t.Helper()
	for _, want := range wanted {
		found := false
		for _, line := range lines {
			found = found || line.has(want)
		}
		if !found {
			t.Errorf("not logged: %v\nin %v", want, lines)
		}
	}
}

// loggedMirror has three Episodes to mirror to Plex, two in one file, of which one is refused. One Special is skipped, and two other servers can't be read.
func loggedMirror(t *testing.T, level slog.Level) (b *browser, logs *logBuffer, private []string) {
	t.Helper()
	logs = &logBuffer{}
	p := startApp(t, withConfigEdit(func(c *server.Config) {
		c.Logger = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: level}))
	}))
	b, plex := animeSetup(t, p)
	jellyfin := newJellyfinWithAnime(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 3, playedByAlice(60))
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 0, Number: 1, Title: "x", PlayedBy: playedByAlice(1)})
	b.addJellyfinAnime(jellyfin)
	addEpisodes(plex, "Frieren", 1, 1, 2, inFile("/media/anime/both.mkv"))
	addEpisodes(plex, "Frieren", 1, 3, 3, inFile("/media/anime/third.mkv"))
	addEpisodes(plex, "Frieren", 0, 1, 1, nil)
	plex.FailMarks(plexItem(2))
	selectFrierenOn(b, plex)
	gone, signedOut := plexservertest.New(t), newJellyfinWithAnime(t)
	gone.Allow("tok-a")
	b.setMirrorDirection(b.mustAdd(gone.URL).ID, bothWays)
	gone.Shutdown()
	b.addJellyfinAnime(signedOut)
	b.includeReadable(plex.URL, jellyfin.URL, signedOut.URL)
	signedOut.RevokeTokens()

	private = []string{"tok-a", "/media/", "both.mkv"}
	for _, address := range []string{plex.URL, jellyfin.URL, gone.URL, signedOut.URL} {
		parsed, _ := url.Parse(address)
		private = append(private, parsed.Host)
	}
	private = append(private, jellyfin.IssuedTokens()...)
	return b, logs, append(private, signedOut.IssuedTokens()...)
}

func (b *browser) includeReadable(urls ...string) {
	b.t.Helper()
	for _, src := range b.mediaSources() {
		for _, address := range urls {
			if src.URL != address {
				continue
			}
			_, libraries := b.libraries(src.ID)
			b.includeInMirror(src, libraries[0].Key)
		}
	}
}

func assertOneRunID(t *testing.T, lines []logLine) string {
	t.Helper()
	id, _ := lines[0]["run_id"].(string)
	if id == "" {
		t.Fatalf("no ID on %v", lines[0])
	}
	for _, line := range lines {
		if line["run_id"] != id {
			t.Errorf("ID %v, want %q on %v", line["run_id"], id, line)
		}
	}
	return id
}

var loggedTimes = regexp.MustCompile(`"time":"[^"]*"`)

func assertPrivate(t *testing.T, logs *logBuffer, private []string) {
	t.Helper()
	// The digits of a time can be those of a secret.
	for raw := range strings.Lines(loggedTimes.ReplaceAllString(logs.String(), "")) {
		for _, secret := range private {
			if strings.Contains(raw, secret) {
				t.Errorf("%q is in the log: %s", secret, raw)
			}
		}
	}
}

func TestEachDryRunAndRunLogsWhatHappenedUnderItsOwnID(t *testing.T) {
	t.Parallel()
	b, logs, private := loggedMirror(t, slog.LevelDebug)
	plexID := b.mediaSources()[1].ID
	const special = "No ID in common with another server. Specials are only matched by ID"

	planned := linesOf(t, logs, func() { b.mustMakeMirrorPlan() })
	mirrored := linesOf(t, logs, func() { b.mustMirror() })

	if assertOneRunID(t, planned) == assertOneRunID(t, mirrored) {
		t.Error("a dry run and a run have the same ID")
	}
	assertPrivate(t, logs, private)
	for _, lines := range [][]logLine{planned, mirrored} {
		assertLogged(t, lines,
			logLine{"msg": "mirror started", "trigger": "manual"},
			logLine{"msg": "media source read", "media_source_id": float64(plexID), "shows": 1.0, "episodes": 4.0},
			logLine{"msg": "media source unavailable"},
			logLine{"msg": "episodes skipped", "reason": special, "episodes": 1.0},
			logLine{"level": "DEBUG", "msg": "episode skipped", "show": "Frieren", "season": 0.0, "number": "1", "media_source_id": float64(plexID), "reason": special},
		)
		for _, line := range lines {
			if _, timed := line["duration"]; line["msg"] == "media source read" && !timed {
				t.Errorf("no duration on %v", line)
			}
		}
	}
	change := func(episode, outcome, reason string) logLine {
		return logLine{"level": "DEBUG", "msg": "mirror change", "show": "Frieren", "episode": episode, "media_source_id": float64(plexID), "outcome": outcome, "reason": reason}
	}
	const watched, unconfirmed = "Watched on another server", "The server gave no clear answer, so it may or may not have been marked"
	assertLogged(t, planned, change("1x1", "planned", watched), change("1x3", "planned", watched),
		logLine{"msg": "mirror finished", "outcome": "planned", "changes": 3.0, "skipped": 1.0, "unavailable_media_sources": 2.0})
	assertLogged(t, mirrored, change("1x1", "marked", watched), change("1x3", "failed", unconfirmed),
		logLine{"msg": "mirror changes failed", "reason": unconfirmed, "episodes": 1.0},
		logLine{"msg": "mirror finished", "outcome": "succeeded", "marked": 2.0, "failed": 1.0, "skipped": 1.0})
}

func TestSingleEpisodesAreOnlyLoggedAtDebugLevel(t *testing.T) {
	t.Parallel()
	b, logs, private := loggedMirror(t, slog.LevelInfo)

	b.mustMakeMirrorPlan()
	b.mustMirror()

	assertPrivate(t, logs, private)
	if out := logs.String(); strings.Contains(out, "Frieren") || !strings.Contains(out, "mirror finished") {
		t.Errorf("log:\n%s", out)
	}
}

func TestARefusedRunLogsWhyUnderItsID(t *testing.T) {
	t.Parallel()
	opt, logs := withCapturedLogs()
	_, b, _, second := frierenToMirror(t, opt)
	second.SetDown(true)

	b.mirrorNow()

	if out := logs.String(); !strings.Contains(out, "outcome=failed reason=too_few_reachable") {
		t.Errorf("log:\n%s", out)
	}
}
