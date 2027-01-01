package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
)

// The AniList data in these tests is built from AniList's public schema, not recorded.

func authorisedForBackups(t *testing.T, list ...anilisttest.ListEntry) (*app, *browser) {
	t.Helper()
	p := startApp(t, withAniListCredentials())
	b := p.signedIn("sub-alice", "Alice")
	authorisedOnList(p, b, list...)
	return p, b
}

func TestABackupOfAniListHoldsEverythingOnEachEntry(t *testing.T) {
	t.Parallel()
	p, b := authorisedForBackups(t,
		anilisttest.ListEntry{MediaID: 20, Status: "PLANNING"},
		anilisttest.ListEntry{MediaID: 10, Status: "COMPLETED", Progress: 28, Episodes: new(28), Details: &anilisttest.EntryDetails{
			ID: 77, Score: 85, Rewatches: 2, Priority: 3, Private: true, HiddenFromStatusLists: true, Notes: "Cried at the end",
			CustomLists: []string{"Favourites", "With Bob"}, AdvancedScores: map[string]float64{"Story": 92.5},
			StartedAt: anilisttest.FuzzyDate{Year: new(2024), Month: new(3)}, CompletedAt: anilisttest.FuzzyDate{Year: new(2024), Month: new(4), Day: new(0)},
			CreatedAt: 1767323051, UpdatedAt: 1767323047,
		}},
	)
	p.anilist.Set(anilisttest.Media{ID: 10, Title: anilisttest.Title{Romaji: "Sousou no Frieren", English: "Frieren"}})
	p.anilist.SetCustomLists("alice_anime", "With Bob", "Favourites", "Unused")

	made := b.mustBackUpAll()

	if len(made.Backups) != 1 || made.Backups[0].Items != 2 || made.Backups[0].Origin.Kind != "anilist" || made.Backups[0].Origin.Address != "alice_anime" || made.Backups[0].IncompleteReason != "" {
		t.Errorf("made %+v, want a whole one of 2 entries", made)
	}
	assertDocument(t, p.onlyBackupContents(t), fmt.Sprintf(`{
		"format": "plex-ani-sync-backup", "version": 1, "madeAt": %q,
		"origin": {"kind": "anilist", "address": "alice_anime", "identity": "anilist:%d"},
		"tracker": {"scoreFormat": "POINT_10", "customLists": ["With Bob", "Favourites", "Unused"], "entries": [
			{"entryId": 77, "mediaId": 10, "title": {"romaji": "Sousou no Frieren", "english": "Frieren"}, "episodes": 28,
				"status": "COMPLETED", "progress": 28, "score": 85, "rewatches": 2, "priority": 3, "private": true, "hiddenFromStatusLists": true,
				"notes": "Cried at the end", "customLists": ["Favourites", "With Bob"], "advancedScores": {"Story": 92.5},
				"startedAt": {"year": 2024, "month": 3}, "completedAt": {"year": 2024, "month": 4},
				"createdAt": "2026-01-02T03:04:11Z", "updatedAt": "2026-01-02T03:04:07Z"},
			{"entryId": 900020, "mediaId": 20, "title": {"romaji": "Anime 20"}, "status": "PLANNING", "progress": 0, "rewatches": 0, "private": false, "hiddenFromStatusLists": false}
		]}
	}`, made.Backups[0].MadeAt.Format("2006-01-02T15:04:05Z07:00"), p.anilist.UserID("alice_anime")))
}

type savedEntry struct {
	MediaID     int
	Notes       string
	CustomLists []string
}

func savedEntries(t *testing.T, document string) []savedEntry {
	t.Helper()
	var doc struct {
		Tracker struct{ Entries []savedEntry }
	}
	if err := json.Unmarshal([]byte(document), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Tracker.Entries
}

func savedMediaIDs(t *testing.T, document string) []int {
	t.Helper()
	var ids []int
	for _, e := range savedEntries(t, document) {
		ids = append(ids, e.MediaID)
	}
	return ids
}

func privateAndPublic() []anilisttest.ListEntry {
	return []anilisttest.ListEntry{
		{MediaID: 10, Status: "CURRENT", Progress: 3, Details: &anilisttest.EntryDetails{Notes: "Only mine"}},
		{MediaID: 20, Status: "CURRENT", Progress: 1, Details: &anilisttest.EntryDetails{Private: true}},
	}
}

func TestABackupOfAnUnauthorisedAniListHoldsWhatIsPublicAndIsMarkedIncomplete(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		start  func(*testing.T) (*app, *browser)
		code   string
		reason string
	}{
		"never authorised": {func(t *testing.T) (*app, *browser) {
			p := startApp(t)
			b := p.signedIn("sub-alice", "Alice")
			linkedToList(p, b, privateAndPublic()...)
			return p, b
		}, "not_authorised", "AniList wasn't authorised, so only what is public was saved. Private entries and notes may be missing"},
		"authorisation refused": {func(t *testing.T) (*app, *browser) {
			p, b := authorisedForBackups(t, privateAndPublic()...)
			p.anilist.RejectTokens()
			return p, b
		}, "authorisation_refused", "AniList no longer accepts its authorisation, so only what is public was saved. Private entries and notes may be missing"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b := c.start(t)

			made := b.mustBackUpAll()

			if len(made.Backups) != 1 || made.Backups[0].IncompleteReason != c.reason || made.Backups[0].Items != 1 {
				t.Fatalf("made %+v, want 1 entry, incomplete because %q", made, c.reason)
			}
			if listed := b.backups(); !reflect.DeepEqual(listed, made.Backups) {
				t.Errorf("listed %+v, want %+v", listed, made.Backups)
			}
			document := p.onlyBackupContents(t)
			if got := savedMediaIDs(t, document); !slices.Equal(got, []int{10}) || !strings.Contains(document, `"incomplete":"`+c.code+`"`) {
				t.Errorf("document %s, want only the public entry, marked %s", document, c.code)
			}
		})
	}
}

func TestAnEntryOnSeveralListsIsBackedUpOnce(t *testing.T) {
	t.Parallel()
	p, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Details: &anilisttest.EntryDetails{CustomLists: []string{"B", "A"}}})
	p.anilist.SetCustomLists("alice_anime", "A", "B", "C")

	made := b.mustBackUpAll()

	got := savedEntries(t, p.onlyBackupContents(t))
	if made.Backups[0].Items != 1 || len(got) != 1 || !slices.Equal(got[0].CustomLists, []string{"A", "B"}) {
		t.Errorf("made %+v holding %+v, want one entry on both lists", made, got)
	}
}

func TestEntriesHiddenFromEveryListAreBackedUp(t *testing.T) {
	t.Parallel()
	list := []anilisttest.ListEntry{{MediaID: 1, Status: "CURRENT"}}
	for id := 2; id <= 60; id++ {
		list = append(list, anilisttest.ListEntry{MediaID: id, Status: "CURRENT", Details: &anilisttest.EntryDetails{HiddenFromStatusLists: true}})
	}
	_, b := authorisedForBackups(t, list...)

	if made := b.mustBackUpAll(); len(made.Backups) != 1 || made.Backups[0].Items != 60 {
		t.Errorf("made %+v, want all 60 entries", made)
	}
}

func TestAnAniListThatCannotBeReadIsReportedAndSavesNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail   func(*anilisttest.Host)
		reason string
	}{
		"private list": {func(h *anilisttest.Host) { h.SetPrivateUser("alice_anime") }, "Its list is private"},
		"missing user": {func(h *anilisttest.Host) { h.RemoveUser("alice_anime") }, "AniList has no user with this name"},
		"rate limited": {func(h *anilisttest.Host) { h.FailWithRetryAfter(http.StatusTooManyRequests, 90) }, "AniList is limiting requests. Try again in a few minutes"},
		"down":         {func(h *anilisttest.Host) { h.FailWith(http.StatusBadGateway) }, "AniList could not be reached"},
		"an impossible score": {func(h *anilisttest.Host) {
			h.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Details: &anilisttest.EntryDetails{Score: 101}})
		}, "AniList's answer could not be read"},
		"empty list": {func(h *anilisttest.Host) { h.SetUserList("alice_anime") }, "It has no entries to back up"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := startApp(t)
			b, srv := animeSetup(t, p)
			addEpisodes(srv, "Frieren", 1, 1, 1, nil)
			b.mustAdd(srv.URL)
			linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
			c.fail(p.anilist)

			made := b.mustBackUpAll()

			if len(made.Backups) != 1 || made.Backups[0].Origin.Kind != "plex" || len(p.backupContents(t)) != 1 {
				t.Errorf("made %+v, want only the server's", made.Backups)
			}
			want := []failedTracker{{"anilist", "alice_anime", c.reason}}
			if got := b.backupStatus().Trackers; !reflect.DeepEqual(made.Trackers, want) || !reflect.DeepEqual(got, want) {
				t.Errorf("failed %+v, and after a reload %+v, want %+v", made.Trackers, got, want)
			}
		})
	}
}

func TestATokenForAnotherAccountThanTheLinkedNameIsReported(t *testing.T) {
	t.Parallel()
	p, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	p.anilist.RenameTokensTo("alice_renamed")

	made := b.mustBackUpAll()

	if len(made.Backups) != 0 || len(made.Trackers) != 1 || made.Trackers[0].Reason != "AniList was authorised as a different account. Authorise it again" {
		t.Errorf("made %+v, want only a failure", made)
	}
}

func TestAniListIsReportedUntilItIsBackedUpOrUnlinked(t *testing.T) {
	t.Parallel()
	p, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	p.anilist.SetUserList("alice_anime")
	b.mustBackUpAll()
	reported := len(b.backupStatus().Trackers)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	b.mustBackUpAll()
	afterBackup := len(b.backupStatus().Trackers)
	p.anilist.SetUserList("alice_anime")
	b.mustBackUpAll()
	b.trackerRequest(http.MethodDelete, "")

	if afterUnlink := len(b.backupStatus().Trackers); reported != 1 || afterBackup != 0 || afterUnlink != 0 {
		t.Errorf("reported %d, %d once backed up and %d once unlinked", reported, afterBackup, afterUnlink)
	}
}

func TestAniListOrAMediaSourceCanBeBackedUpAlone(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b, srv := animeSetup(t, p)
	addEpisodes(srv, "Frieren", 1, 1, 1, nil)
	source := b.mustAdd(srv.URL)
	unlinked, _ := b.backUp(map[string]any{"tracker": "anilist"})
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})

	_, list := b.backUp(map[string]any{"tracker": "anilist"})
	_, server := b.backUp(map[string]any{"mediaSourceId": source.ID})
	everything := b.mustBackUpAll()
	unknown, _ := b.backUp(map[string]any{"tracker": "myanimelist"})
	both, _ := b.backUp(map[string]any{"tracker": "anilist", "mediaSourceId": source.ID})

	kinds := func(made madeBackups) (out []string) {
		for _, m := range made.Backups {
			out = append(out, m.Origin.Kind)
		}
		return out
	}
	if !slices.Equal(kinds(list), []string{"anilist"}) || !slices.Equal(kinds(server), []string{"plex"}) || !slices.Equal(kinds(everything), []string{"plex", "anilist"}) {
		t.Errorf("made %v, %v and %v", kinds(list), kinds(server), kinds(everything))
	}
	if unlinked != http.StatusNotFound || unknown != http.StatusNotFound || both != http.StatusBadRequest {
		t.Errorf("unlinked: status %d, unknown: %d, both: %d", unlinked, unknown, both)
	}
}

func TestARunningBackupOfAniListSaysSo(t *testing.T) {
	t.Parallel()
	p, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	arrived, release := p.anilist.HoldUserLists()
	done := make(chan struct{})
	go func() { defer close(done); b.backUp(map[string]any{"tracker": "anilist"}) }()
	<-arrived

	run := b.backupStatus().Run
	release()
	<-done

	if run == nil || run.Tracker == nil || *run.Tracker != "anilist" || run.MediaSourceID != nil {
		t.Errorf("reported %+v, want a backup of anilist", run)
	}
}

func TestBackupsOfAniListRemainAfterItIsUnlinkedAndOnlyTheirUserSeesThem(t *testing.T) {
	t.Parallel()
	p, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	made := b.mustBackUpAll()

	b.trackerRequest(http.MethodDelete, "")

	if listed := b.backups(); len(listed) != 1 || !reflect.DeepEqual(listed, made.Backups) || len(p.backupContents(t)) != 1 {
		t.Errorf("listed %+v, want %+v kept", listed, made.Backups)
	}
	if seen := p.signedIn("sub-bob", "Bob").backups(); len(seen) != 0 {
		t.Errorf("bob sees %+v", seen)
	}
}

func TestABackupOfAniListCannotBeRestoredToAMediaSource(t *testing.T) {
	t.Parallel()
	_, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})

	status, _ := b.makeRestorePlan(b.mustBackUpAll().Backups[0].ID)

	if status != http.StatusUnprocessableEntity {
		t.Errorf("status %d, want 422", status)
	}
}

func TestPrivateNotesAreEncryptedAndTheTokenIsNotInTheBackup(t *testing.T) {
	t.Parallel()
	const note = "A Note Nobody Should See"
	p, b := authorisedForBackups(t, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT", Details: &anilisttest.EntryDetails{Notes: note, Private: true}})
	b.mustBackUpAll()

	document := p.onlyBackupContents(t)
	if got := savedEntries(t, document); len(got) != 1 || got[0].Notes != note {
		t.Fatalf("saved %+v, want the note", got)
	}
	assertNotStored(t, p.dbURL, []byte(note))
	for _, token := range p.anilist.IssuedTokens() {
		if strings.Contains(document, token) {
			t.Error("the document holds the token")
		}
	}
}
