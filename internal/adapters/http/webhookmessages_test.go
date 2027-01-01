package httpadapter_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/webhooks"
)

func readRecording(t *testing.T, path string, into any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

func jellyfinReports(t *testing.T, name string) []webhooks.Report {
	t.Helper()
	var recorded struct {
		Messages []struct {
			Request struct{ Body json.RawMessage }
		}
	}
	readRecording(t, filepath.Join("testdata", "jellyfin_webhooks", name+".json"), &recorded)
	var out []webhooks.Report
	for _, m := range recorded.Messages {
		report, err := httpadapter.WebhookReaders()[mediasource.KindJellyfin](m.Request.Body)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out = append(out, report)
	}
	return out
}

func TestEveryRecordedJellyfinMessageIsReadWithItsServerPersonAndEvents(t *testing.T) {
	t.Parallel()
	const finished, played, unplayed = "finished", "played", "unplayed"
	six := func(event string) []string { return slices.Repeat([]string{event}, 6) }
	want := map[string][]string{
		"finish": {finished}, "finish_again": {finished}, "finish_all_properties": {finished},
		"finish_past_the_end_mark": {finished}, "finish_past_the_end_mark_all_properties": {finished},
		"rewatch_partway": {finished}, "stop_partway": nil, "stop_partway_all_properties": nil,
		"mark_by_hand": {played}, "mark_by_hand_again": {played}, "mark_by_hand_all_properties": {played},
		"mirror_mark": {played}, "mirror_mark_all_properties": {played}, "mirror_unmark": {unplayed},
		"unmark_by_hand": {unplayed}, "unmark_by_hand_again": {unplayed}, "unmark_by_hand_all_properties": {unplayed},
		"mark_season": six(played), "mark_season_all_properties": six(played), "unmark_season": six(unplayed),
		"other_user_finish": {finished}, "other_user_finish_all_properties": {finished}, "other_user_mark": {played},
	}
	files, err := filepath.Glob("testdata/jellyfin_webhooks/*.json")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d recordings, %v, want %d", len(files), err, len(want))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		person := "00000000000000000000000000000002"
		if strings.HasPrefix(name, "other_user") {
			person = "00000000000000000000000000000003"
		}
		var got []string
		for _, r := range jellyfinReports(t, name) {
			if r.ServerID != "00000000000000000000000000000001" || r.Person != (webhooks.Person{ID: person}) || r.Problem != "" {
				t.Errorf("%s: %+v", name, r)
			}
			if r.Event == "" {
				continue
			}
			if len(r.ItemID) != 32 || r.ShowID != "00000000000000000000000000000010" {
				t.Errorf("%s: item %q of show %q, want IDs as Jellyfin's API gives them", name, r.ItemID, r.ShowID)
			}
			event := finished
			if r.Event == webhooks.PlayedStateChanged {
				event = map[bool]string{true: played, false: unplayed}[r.SaysPlayed]
			}
			got = append(got, event)
		}
		if !slices.Equal(got, want[name]) {
			t.Errorf("%s: events %v, want %v", name, got, want[name])
		}
	}
}

// The examples are made up, as testdata/plex_webhooks_unconfirmed/README.md says.
func TestUnconfirmedPlexExamplesAreReadAsTheResearchDescribes(t *testing.T) {
	t.Parallel()
	const server = "0000000000000000000000000000000000000001"
	finished := webhooks.Report{ServerID: server, Event: webhooks.FinishedPlay, SaysPlayed: true, ItemID: "1021", ShowID: "1010"}
	by := func(r webhooks.Report, p webhooks.Person) webhooks.Report { r.Person = p; return r }
	owner := webhooks.Person{IsServerOwner: true}
	notNeeded := webhooks.Report{ServerID: server, Person: owner}
	elsewhere := by(finished, owner)
	elsewhere.ServerID = "tv.plex.provider.vod"
	want := map[string]webhooks.Report{
		"finish_by_owner":             by(finished, owner),
		"finish_by_shared_user":       by(finished, webhooks.Person{ID: "5002"}),
		"finish_without_account":      finished,
		"finish_movie":                notNeeded,
		"play":                        notNeeded,
		"stop":                        notNeeded,
		"finish_on_streaming_service": elsewhere,
		"unexpected_fields":           by(finished, owner),
	}
	files, err := filepath.Glob("testdata/plex_webhooks_unconfirmed/*.json")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d examples, %v, want %d", len(files), err, len(want))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		var example struct{ Payload json.RawMessage }
		readRecording(t, file, &example)

		got, err := httpadapter.WebhookReaders()[mediasource.KindPlex](example.Payload)

		got.EventName, got.Fields, got.ServerField, got.PersonField = "", nil, "", ""
		if w := want[name]; err != nil || got.ServerID != w.ServerID || got.Event != w.Event || got.SaysPlayed != w.SaysPlayed ||
			got.ItemID != w.ItemID || got.ShowID != w.ShowID || got.Person != w.Person || got.Problem != "" {
			t.Errorf("%s: %+v, %v, want %+v", name, got, err, w)
		}
	}
}

func TestHostileMessagesAreRefusedWithoutQuotingThem(t *testing.T) {
	t.Parallel()
	const secret = "s3cret"
	long := strings.Repeat("a", 200)
	for name, body := range map[string]string{
		"nothing":            "",
		"text":               secret,
		"null":               "null",
		"an array":           `["` + secret + `"]`,
		"cut short":          `{"ServerId":"` + secret,
		"two messages":       `{"ServerId":"1"}{"ServerId":"` + secret + `"}`,
		"no server":          `{"UserId":"` + secret + `","event":"` + secret + `"}`,
		"deeply nested":      strings.Repeat(`{"Server":`, 20000),
		"server of any type": `{"ServerId":{"` + secret + `":1},"Server":["` + secret + `"]}`,
		"a huge server ID":   `{"ServerId":"` + long + `","Server":{"uuid":"` + long + `"}}`,
	} {
		for kind, read := range httpadapter.WebhookReaders() {
			if _, err := read([]byte(body)); err == nil || strings.Contains(err.Error(), secret) {
				t.Errorf("%s from %s: error %v", name, kind, err)
			}
		}
	}
}

func TestNeededJellyfinMessagesWithoutAnItemOrPlayedStateAreMalformed(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"no item":         `{"ServerId":"1","NotificationType":"UserDataSaved","ItemType":"Episode","SaveReason":"TogglePlayed","Played":true}`,
		"no played state": `{"ServerId":"1","NotificationType":"UserDataSaved","ItemType":"Episode","SaveReason":"TogglePlayed","ItemId":"2"}`,
		"played as text":  `{"ServerId":"1","NotificationType":"UserDataSaved","ItemType":"Episode","SaveReason":"PlaybackFinished","ItemId":"2","Played":"True"}`,
	} {
		got, err := httpadapter.WebhookReaders()[mediasource.KindJellyfin]([]byte(body))
		if err != nil || got.Problem == "" {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

func TestTheTemplateShownToUsersIsTheOneTheRecordingsWereMadeWith(t *testing.T) {
	t.Parallel()
	readme, err := os.ReadFile("testdata/jellyfin_webhooks/README.md")
	if err != nil {
		t.Fatal(err)
	}
	shown, err := os.ReadFile("../../../web/src/components/jellyfinWebhookTemplate.ts")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(readme), "```handlebars\n")
	template, _, _ := strings.Cut(rest, "\n```")
	if template == "" || !strings.Contains(string(shown), "`"+template+"`") {
		t.Errorf("the web app's template isn't %s", template)
	}
}
