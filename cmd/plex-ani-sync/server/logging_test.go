package server_test

import (
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/ReidMason/plex-ani-sync/cmd/plex-ani-sync/server"
)

type logBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func withCapturedLogs() (appOption, *logBuffer) { return withLogsAt(slog.LevelInfo) }

func withLogsAt(level slog.Level) (appOption, *logBuffer) {
	logs := &logBuffer{}
	return withConfigEdit(func(c *server.Config) {
		c.Logger = slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: level}))
	}), logs
}

func (l *logBuffer) assertOneFailedBackup(t *testing.T) {
	t.Helper()
	out := l.String()
	if got := strings.Count(out, "could not be backed up") + strings.Count(out, "could not be read to restore to"); got != 1 {
		t.Errorf("the failure was logged %d times, want once:\n%s", got, out)
	}
}

func applyItems(n int) []applyItem {
	items := make([]applyItem, n)
	for i := range items {
		items[i] = applyItem{AniListID: int64(i + 1), Status: "CURRENT", Progress: 1}
	}
	return items
}

func TestApplyLogsWhatWasRequestedAndWhatCameBack(t *testing.T) {
	t.Parallel()
	opt, logs := withCapturedLogs()
	p, b := authorisedSetup(t, opt)
	authorisedOnList(p, b)

	b.applySyncSteppingClock(applyItems(30)...)

	out := logs.String()
	for _, want := range []string{
		"manual apply started", "items=30",
		"anilist save chunk done", "chunk=1 chunks=2 size=25", "chunk=2 chunks=2 size=5",
		"anilist write finished", "requested=30", "returned=30", "synced=30", "failed=0", "not_attempted=0",
		"msg=request", "route=\"POST /api/sync/apply\"", "status=200",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
	for _, token := range p.anilist.IssuedTokens() {
		if strings.Contains(out, token) {
			t.Errorf("log leaks an AniList token:\n%s", out)
		}
	}
}

func TestApplyLogsThrottlingWithTheUnattemptedCount(t *testing.T) {
	t.Parallel()
	opt, logs := withCapturedLogs()
	p, b := authorisedSetup(t, opt)
	authorisedOnList(p, b)
	p.anilist.ThrottleWritesAfter(1, 90)

	b.applySyncSteppingClock(applyItems(60)...)

	out := logs.String()
	for _, want := range []string{"anilist save throttled", "not_attempted=35", "synced=25", "throttled_until="} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
}
