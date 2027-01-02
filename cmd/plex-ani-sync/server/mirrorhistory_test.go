package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/jellyfinservertest"
)

type mirrorRecord struct {
	ID          int64         `json:"id"`
	AttemptedAt time.Time     `json:"attemptedAt"`
	WrittenBy   string        `json:"writtenBy"`
	Trigger     string        `json:"trigger"`
	MarkedAs    string        `json:"markedAs"`
	ShowTitle   string        `json:"showTitle"`
	Episode     mirrorEpisode `json:"episode"`
	MediaSource struct {
		URL  string `json:"url"`
		Kind string `json:"kind"`
	} `json:"mediaSource"`
	Outcome string `json:"outcome"`
	Failure string `json:"failure"`
}

func (b *browser) mirrorRecords() []mirrorRecord {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/mirror/records")
	defer resp.Body.Close()
	var out []mirrorRecord
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK || out == nil {
		b.t.Fatalf("listing mirror records: status %d, records %v, error %v", resp.StatusCode, out, err)
	}
	return out
}

// summaries reads like "Frieren 1x2 failed: reason".
func summaries(records []mirrorRecord) []string {
	out := make([]string, len(records))
	for i, r := range records {
		out[i] = r.ShowTitle + " " + r.Episode.String() + " " + r.Outcome
		if r.Failure != "" {
			out[i] += ": " + r.Failure
		}
	}
	return out
}

func assertRecords(t *testing.T, records []mirrorRecord, want ...string) {
	t.Helper()
	if got := summaries(records); !slices.Equal(got, want) {
		t.Errorf("records %q, want %q", got, want)
	}
}

func TestEveryMirrorWriteIsListedNewestFirst(t *testing.T) {
	t.Parallel()
	p, b, plex, jellyfin := plexToJellyfin(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 4, 4, nil)
	jellyfin.RefuseMarks(jellyfinItem(3))
	b.mustMirror()
	addEpisodes(plex, "Frieren", 1, 4, 4, played(1))

	p.clock.Advance(time.Hour)
	b.mustMirror()
	jellyfin.RefuseMarks()
	p.clock.Advance(time.Hour)
	b.mustMirror()

	all := b.mirrorRecords()
	if len(all) != 5 {
		t.Fatalf("records %q, want those of every run", summaries(all))
	}
	records := all[:3]
	assertRecords(t, records[:2], "Frieren 1x4 succeeded", "Frieren 1x4 failed: The server refused to mark it")
	for i, r := range records {
		if want := testStart.Add(time.Duration(2-i) * time.Hour); !r.AttemptedAt.Equal(want) {
			t.Errorf("record %d attempted at %s, want %s", i, r.AttemptedAt, want)
		}
		if r.MediaSource.URL != jellyfin.URL || r.MediaSource.Kind != "jellyfin" || r.WrittenBy != "mirror" || r.MarkedAs != "watched" || r.Episode.Title != "x" {
			t.Errorf("record %d: %+v", i, r)
		}
	}
}

func TestAnUnansweredWriteIsListedAsUnconfirmed(t *testing.T) {
	t.Parallel()
	_, b, _, second := jellyfinPair(t, playedByAlice(1))
	second.GoDownOnMark(true)

	b.mustMirror()

	assertRecords(t, b.mirrorRecords(), "Frieren 1x1 unconfirmed: The server gave no clear answer, so it may or may not have been marked")
}

func TestEachCopyAndAFileHoldingSeveralEpisodesHaveTheirOwnRecord(t *testing.T) {
	t.Parallel()
	_, b, _, jellyfin := plexToJellyfin(t)
	addJellyfinEpisodes(jellyfin, "Frieren", "77", 1, 1, nil)
	jellyfin.AddEpisode(jellyfinAnime, jellyfinservertest.Episode{Show: "Frieren", Season: 1, Number: 2, NumberEnd: 3, Title: "x"})

	b.mustMirror()

	got := summaries(b.mirrorRecords())
	slices.Sort(got)
	want := []string{"Frieren 1x1 succeeded", "Frieren 1x1 succeeded", "Frieren 1x2 succeeded", "Frieren 1x2-3 succeeded", "Frieren 1x3 succeeded"}
	if !slices.Equal(got, want) {
		t.Errorf("records %q, want %q", got, want)
	}
}

func TestMirrorRecordsAreUnchangedOnceTheMediaSourceIsRemoved(t *testing.T) {
	t.Parallel()
	p, b, _, jellyfin := plexToJellyfin(t)
	jellyfin.FailMarks(jellyfinItem(1))
	b.mustMirror()
	before := b.mirrorRecords()

	for _, src := range b.mediaSources() {
		b.removeMediaSource(src.ID)
	}
	p.clock.Advance(time.Hour)

	after := b.mirrorRecords()
	if len(after) != 3 || !slices.Equal(summaries(after), summaries(before)) {
		t.Errorf("records %q, want still %q", summaries(after), summaries(before))
	}
	for _, r := range after {
		if r.MediaSource.URL != jellyfin.URL || !r.AttemptedAt.Equal(testStart) {
			t.Errorf("record %+v, want the removed server and the original time", r)
		}
	}
}

func TestMirrorWritesAndAniListChangesAreListedApart(t *testing.T) {
	t.Parallel()
	p, b := authorisedSetup(t)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Progress: 1})
	b.applySync(applyItem{AniListID: 10, Status: "PAUSED", Progress: 3})
	if got := b.mirrorRecords(); len(got) != 0 {
		t.Errorf("an AniList change is in the mirror records: %+v", got)
	}

	_, mirrored, _, _ := plexToJellyfin(t)
	mirrored.mustMirror()
	if _, got := mirrored.auditRecords(); len(got) != 0 {
		t.Errorf("a mirror write is in the audit records: %+v", got)
	}
}

func TestMirrorRecordsBelongToTheUserWhoMirrored(t *testing.T) {
	t.Parallel()
	p, alice, _, _ := plexToJellyfin(t)
	alice.mustMirror()

	if got := p.signedIn("sub-bob", "Bob").mirrorRecords(); len(got) != 0 {
		t.Errorf("bob sees %+v", got)
	}
	signedOut := p.browser().get(p.URL + "/api/mirror/records")
	if signedOut.StatusCode != http.StatusUnauthorized {
		t.Errorf("signed out: status %d", signedOut.StatusCode)
	}
}
