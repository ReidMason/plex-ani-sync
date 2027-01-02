package server_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/anilisttest"
)

// The AniList data in these tests is built from AniList's public schema, not recorded.

type entryValues struct {
	Status      string   `json:"status"`
	Progress    int      `json:"progress"`
	Score       float64  `json:"score"`
	Private     bool     `json:"private"`
	Notes       string   `json:"notes"`
	CustomLists []string `json:"customLists"`
}

type entryChange struct {
	MediaID       int          `json:"mediaId"`
	Title         string       `json:"title"`
	Current       *entryValues `json:"current"`
	Restored      *entryValues `json:"restored"`
	Changes       []string     `json:"changes"`
	Removes       []string     `json:"removes"`
	NotRestorable []string     `json:"notRestorable"`
	Failure       string       `json:"failure"`
}

func (c entryChange) String() string {
	kind := "change"
	switch {
	case c.Current == nil:
		kind = "add"
	case c.Restored == nil:
		kind = "delete"
	}
	return fmt.Sprintf("%s %d %s removes %s", kind, c.MediaID, strings.Join(c.Changes, ","), strings.Join(c.Removes, ","))
}

type aniListPlan struct {
	MadeAt time.Time `json:"madeAt"`
	Backup struct {
		ID     int64 `json:"id"`
		Origin struct {
			Address string `json:"address"`
		} `json:"origin"`
	} `json:"backup"`
	AniList *struct {
		Username         string        `json:"username"`
		Account          string        `json:"account"`
		IncompleteReason string        `json:"incompleteReason"`
		Entries          []entryChange `json:"entries"`
		Skipped          []struct {
			MediaID int    `json:"mediaId"`
			Reason  string `json:"reason"`
		} `json:"skipped"`
	} `json:"anilist"`
	Error         string         `json:"error"`
	FailedTracker *failedTracker `json:"failedTracker"`
}

type aniListApplied struct {
	Plan          aniListPlan    `json:"plan"`
	Backup        backup         `json:"backup"`
	Written       int            `json:"written"`
	NotNeeded     int            `json:"notNeeded"`
	Failed        int            `json:"failed"`
	Error         string         `json:"error"`
	FailedTracker *failedTracker `json:"failedTracker"`
}

// postSteppingClock passes the time AniList requests are spaced by.
func (b *browser) postSteppingClock(path string, body, out any) int {
	b.t.Helper()
	answered := make(chan struct{})
	defer close(answered)
	go b.app.clock.RunUntil(answered)
	status, raw := b.postJSON(path, body)
	_ = json.Unmarshal(raw, out)
	return status
}

func (b *browser) planAniList(backupID int64) (status int, plan aniListPlan) {
	b.t.Helper()
	status = b.postSteppingClock("/api/restore/plan", map[string]any{"backupId": backupID}, &plan)
	return status, plan
}

func (b *browser) mustPlanAniList(made backup) aniListPlan {
	b.t.Helper()
	status, plan := b.planAniList(made.ID)
	if status != http.StatusOK || plan.AniList == nil || plan.AniList.Entries == nil || plan.AniList.Skipped == nil {
		b.t.Fatalf("planning: status %d %+v", status, plan)
	}
	return plan
}

// restoreAniList approves every change of a plan, or only those to the given anime.
func (b *browser) restoreAniList(plan aniListPlan, mediaIDs ...int) (status int, applied aniListApplied) {
	b.t.Helper()
	if mediaIDs == nil {
		for _, e := range plan.AniList.Entries {
			mediaIDs = append(mediaIDs, e.MediaID)
		}
	}
	status = b.postSteppingClock("/api/restore/plan/apply", map[string]any{"planMadeAt": plan.MadeAt, "entries": mediaIDs}, &applied)
	return status, applied
}

func (b *browser) mustRestoreAniList(plan aniListPlan, mediaIDs ...int) aniListApplied {
	b.t.Helper()
	status, applied := b.restoreAniList(plan, mediaIDs...)
	if status != http.StatusOK || applied.Plan.AniList == nil {
		b.t.Fatalf("restoring: status %d %+v", status, applied)
	}
	return applied
}

func (a aniListApplied) assertCounts(t *testing.T, written, notNeeded, failed int) {
	t.Helper()
	if a.Written != written || a.NotNeeded != notNeeded || a.Failed != failed {
		t.Errorf("written %d, not needed %d, failed %d; want %d, %d, %d: %+v", a.Written, a.NotNeeded, a.Failed, written, notNeeded, failed, a.Plan.AniList)
	}
}

func (p aniListPlan) assertEntries(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for _, e := range p.AniList.Entries {
		got = append(got, e.String())
	}
	if !slices.Equal(got, want) {
		t.Errorf("planned %q, want %q", got, want)
	}
}

func (p aniListPlan) assertFailure(t *testing.T, mediaID int, want string) {
	t.Helper()
	for _, e := range p.AniList.Entries {
		if e.MediaID == mediaID {
			if !strings.Contains(e.Failure, want) {
				t.Errorf("entry %d failed with %q, want %q", mediaID, e.Failure, want)
			}
			return
		}
	}
	t.Errorf("entry %d isn't in the plan: %+v", mediaID, p.AniList.Entries)
}

func (p *app) assertChanged(t *testing.T, want ...string) {
	t.Helper()
	if got := p.anilist.ChangesToEntries(); !slices.Equal(got, want) {
		t.Errorf("asked AniList to %q, want %q", got, want)
	}
}

const privateNote = "A Note Nobody Should See"

func detailedEntry(mediaID int) anilisttest.ListEntry {
	return anilisttest.ListEntry{MediaID: mediaID, Status: "COMPLETED", Progress: 28, Episodes: new(28), Details: &anilisttest.EntryDetails{
		Score: 85, Rewatches: 2, Priority: 3, Private: true, HiddenFromStatusLists: true, Notes: privateNote,
		CustomLists: []string{"Favourites", "With Bob"}, AdvancedScores: map[string]float64{"Visuals": 92.5},
		StartedAt: anilisttest.FuzzyDate{Year: new(2024), Month: new(3)}, CompletedAt: anilisttest.FuzzyDate{Year: new(2024), Month: new(4), Day: new(2)},
	}}
}

// backedUpList has one Entry with everything on it, 10, and two plain ones.
func backedUpList(t *testing.T, opts ...appOption) (*app, *browser, backup) {
	t.Helper()
	p := startApp(t, append([]appOption{withAniListCredentials()}, opts...)...)
	b := p.signedIn("sub-alice", "Alice")
	p.anilist.SetClock(p.clock.Now)
	p.anilist.SetCustomLists("alice_anime", "With Bob", "Favourites")
	p.anilist.SetAdvancedScores("alice_anime", "Story", "Visuals")
	authorisedOnList(p, b, detailedEntry(10), anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 5}, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"})
	return p, b, b.mustBackUpAll().Backups[0]
}

func (p *app) listWithoutIDs() map[int]anilisttest.ListEntry {
	out := map[int]anilisttest.ListEntry{}
	for _, e := range p.anilist.List("alice_anime") {
		details := anilisttest.EntryDetails{}
		if e.Details != nil {
			details = *e.Details
		}
		details.ID, details.CreatedAt, e.Episodes = 0, 0, nil
		slices.Sort(details.CustomLists)
		if len(details.CustomLists) == 0 {
			details.CustomLists = nil
		}
		for name, score := range details.AdvancedScores {
			if score == 0 {
				delete(details.AdvancedScores, name)
			}
		}
		if len(details.AdvancedScores) == 0 {
			details.AdvancedScores = nil
		}
		e.Details = &details
		out[e.MediaID] = e
	}
	return out
}

func addedSince(p *app, mediaID int) anilisttest.ListEntry {
	return anilisttest.ListEntry{MediaID: mediaID, Status: "CURRENT", Progress: 1, Details: &anilisttest.EntryDetails{CreatedAt: p.clock.Now().Add(time.Minute).Unix()}}
}

func TestAnAniListPlanHasOneChangePerEntryWithBothValues(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 9}, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"}, addedSince(p, 40))

	plan := b.mustPlanAniList(made)

	plan.assertEntries(t, "add 10  removes ", "change 20 progress removes progress", "delete 40  removes ")
	if got := plan.AniList.Entries[1]; got.Current.Progress != 9 || got.Restored.Progress != 5 {
		t.Errorf("current %+v, restored %+v", got.Current, got.Restored)
	}
	if got := plan.AniList.Entries[0].Restored; got.Notes != privateNote || got.Score != 85 || !got.Private || len(got.CustomLists) != 2 {
		t.Errorf("would add %+v", got)
	}
	if plan.AniList.Account != "same" || plan.AniList.Username != "alice_anime" || p.anilist.Writes() != 0 {
		t.Errorf("planned for %q, account %q, with %d writes", plan.AniList.Username, plan.AniList.Account, p.anilist.Writes())
	}
	if stored := readJSON[aniListPlan](b, "/api/restore/plan"); !reflect.DeepEqual(stored, plan) {
		t.Errorf("kept %+v, want %+v", stored, plan)
	}
}

func TestRestoringAWholeListLeavesItAsItWas(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	before := p.listWithoutIDs()
	p.clock.Advance(time.Hour)
	altered := detailedEntry(10)
	altered.Status, altered.Progress, altered.Details = "CURRENT", 3, &anilisttest.EntryDetails{Notes: "Other", CustomLists: []string{"With Bob"}, AdvancedScores: map[string]float64{"Story": 10}}
	p.anilist.SetUserList("alice_anime", altered, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"}, addedSince(p, 40))
	p.clock.Advance(time.Hour)

	applied := b.mustRestoreAniList(b.mustPlanAniList(made))

	applied.assertCounts(t, 3, 0, 0)
	applied.Plan.assertEntries(t)
	if after := p.listWithoutIDs(); !reflect.DeepEqual(after, before) {
		t.Errorf("the list holds %+v, want it as it was %+v", after, before)
	}
	p.assertChanged(t, "save 900010", "add 20", "delete 900040")
	if newest := b.backups()[0]; newest != applied.Backup || newest.Trigger != "before_restore" || newest.Items != 3 || newest.IncompleteReason != "" {
		t.Errorf("newest backup %+v, want a whole one made before the restore", newest)
	}
}

func TestARestoreOfAniListCanBeUndone(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime")
	p.clock.Advance(time.Hour)

	applied := b.mustRestoreAniList(b.mustPlanAniList(made))
	applied.assertCounts(t, 3, 0, 0)
	undone := b.mustRestoreAniList(b.mustPlanAniList(applied.Backup))

	undone.assertCounts(t, 3, 0, 0)
	if left := p.anilist.List("alice_anime"); applied.Backup.Items != 0 || len(left) != 0 {
		t.Errorf("list holds %+v, want it empty again", left)
	}
}

func TestOnlyApprovedEntriesAreWritten(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"}, addedSince(p, 40))

	applied := b.mustRestoreAniList(b.mustPlanAniList(made), 20, 20)

	applied.assertCounts(t, 1, 0, 0)
	p.assertChanged(t, "add 20")
	applied.Plan.assertEntries(t, "add 10  removes ", "delete 40  removes ")
}

func TestAnIncompleteBackupOnlyRestoresWhatItHolds(t *testing.T) {
	t.Parallel()
	p := startApp(t, withAniListCredentials())
	b := p.signedIn("sub-alice", "Alice")
	shared := func(progress int) []anilisttest.ListEntry {
		return []anilisttest.ListEntry{
			{MediaID: 10, Status: "CURRENT", Progress: progress, Details: &anilisttest.EntryDetails{Notes: "Only mine", Score: 50}},
			{MediaID: 20, Status: "CURRENT", Progress: 1, Details: &anilisttest.EntryDetails{Private: true}},
		}
	}
	linkedToList(p, b, shared(8)...)
	made := b.mustBackUpAll().Backups[0]
	authorisedOnList(p, b, append(shared(3), addedSince(p, 30))...)

	plan := b.mustPlanAniList(made)

	plan.assertEntries(t, "change 10 progress removes ")
	if plan.AniList.IncompleteReason != made.IncompleteReason || made.IncompleteReason == "" {
		t.Errorf("incomplete because %q, want %q", plan.AniList.IncompleteReason, made.IncompleteReason)
	}
	b.mustRestoreAniList(plan).assertCounts(t, 1, 0, 0)
	if got := p.listWithoutIDs(); got[10].Progress != 8 || got[10].Details.Notes != "Only mine" || len(got) != 3 {
		t.Errorf("list holds %+v", got)
	}
}

func TestACustomListThatIsGoneIsReportedAndNotMade(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetCustomLists("alice_anime", "Favourites", "New")
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 5}, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"})

	plan := b.mustPlanAniList(made)
	b.mustRestoreAniList(plan).assertCounts(t, 1, 0, 0)

	if got := plan.AniList.Entries[0]; len(got.NotRestorable) != 1 || !strings.Contains(got.NotRestorable[0], `"With Bob"`) {
		t.Errorf("reported %q", got.NotRestorable)
	}
	if got := p.listWithoutIDs()[10].Details.CustomLists; !slices.Equal(got, []string{"Favourites"}) {
		t.Errorf("entry is on %q", got)
	}
	for _, query := range p.anilist.WriteQueries() {
		if strings.Contains(query, "UpdateUser") || strings.Contains(query, "DeleteCustomList") {
			t.Errorf("changed the account with %s", query)
		}
	}
}

func TestACustomListRemovedAfterThePlanIsNotSent(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 5}, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"})
	plan := b.mustPlanAniList(made)
	p.anilist.SetCustomLists("alice_anime", "Favourites")

	applied := b.mustRestoreAniList(plan)

	applied.assertCounts(t, 0, 0, 1)
	applied.Plan.assertFailure(t, 10, `"With Bob" has gone`)
	p.assertChanged(t)
}

func TestWhatAniListSavesDifferentlyIsReportedByField(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		alter func(*anilisttest.ListEntry)
		want  string
	}{
		"status":          {func(e *anilisttest.ListEntry) { e.Status = "CURRENT" }, "status"},
		"progress":        {func(e *anilisttest.ListEntry) { e.Progress = 27 }, "progress"},
		"score":           {func(e *anilisttest.ListEntry) { e.Details.Score = 80 }, "score"},
		"rewatches":       {func(e *anilisttest.ListEntry) { e.Details.Rewatches = 0 }, "rewatches"},
		"priority":        {func(e *anilisttest.ListEntry) { e.Details.Priority = 0 }, "priority"},
		"private":         {func(e *anilisttest.ListEntry) { e.Details.Private = false }, "private"},
		"hidden":          {func(e *anilisttest.ListEntry) { e.Details.HiddenFromStatusLists = false }, "hidden from status lists"},
		"notes":           {func(e *anilisttest.ListEntry) { e.Details.Notes = "cut" }, "notes"},
		"custom lists":    {func(e *anilisttest.ListEntry) { e.Details.CustomLists = nil }, "custom lists"},
		"advanced scores": {func(e *anilisttest.ListEntry) { e.Details.AdvancedScores = nil }, "advanced scores"},
		"dates": {func(e *anilisttest.ListEntry) {
			e.Details.StartedAt, e.Details.CompletedAt = anilisttest.FuzzyDate{Year: new(2026)}, anilisttest.FuzzyDate{}
		}, "start date, finish date"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, made := backedUpList(t)
			p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 5}, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"})
			plan := b.mustPlanAniList(made)
			p.anilist.AlterWhatIsSaved(c.alter)

			applied := b.mustRestoreAniList(plan)

			applied.assertCounts(t, 0, 0, 1)
			applied.Plan.assertFailure(t, 10, "AniList didn't save this as asked: "+c.want)
			if left := applied.Plan.AniList.Entries[0]; left.Current == nil || len(left.Changes) == 0 || strings.HasSuffix(left.Failure, ",") {
				t.Errorf("left in the plan as %+v, want what AniList has now", left)
			}
			p.anilist.AlterWhatIsSaved(nil)
			b.mustRestoreAniList(applied.Plan).assertCounts(t, 1, 0, 0)
		})
	}
}

func TestADeletionIsOnlyDoneOnceTheEntryIsGone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail func(*anilisttest.Host)
		want string
	}{
		"claimed but not done": {func(h *anilisttest.Host) { h.IgnoreDeletions(true) }, "it is still on the list"},
		"not done":             {func(h *anilisttest.Host) { h.IgnoreDeletions(false) }, "AniList didn't delete it"},
		"refused":              {func(h *anilisttest.Host) { h.FailSaving(40, "No") }, "AniList refused it: No"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, made := backedUpList(t)
			p.anilist.SetUserList("alice_anime", append(p.anilist.List("alice_anime"), addedSince(p, 40))...)
			plan := b.mustPlanAniList(made)
			c.fail(p.anilist)

			applied := b.mustRestoreAniList(plan)

			applied.assertCounts(t, 0, 0, 1)
			applied.Plan.assertFailure(t, 40, c.want)
			if got := b.restoreRecords(t); len(got) != 1 || got[0].Outcome != "failed" {
				t.Errorf("recorded %+v", got)
			}
		})
	}
}

func TestAnEntryThatIsNoLongerAsPlannedIsNotTouched(t *testing.T) {
	t.Parallel()
	watched := anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 3}
	for name, c := range map[string]struct {
		later func(p *app) []anilisttest.ListEntry
		want  map[int]string
	}{
		"progress made since": {func(p *app) []anilisttest.ListEntry {
			return []anilisttest.ListEntry{{MediaID: 20, Status: "CURRENT", Progress: 9}, {MediaID: 40, Status: "CURRENT", Progress: 2, Details: &anilisttest.EntryDetails{CreatedAt: p.clock.Now().Unix()}}}
		}, map[int]string{20: "It has changed", 40: "It has changed"}},
		"deleted and added again": {func(p *app) []anilisttest.ListEntry {
			again := addedSince(p, 40)
			again.Details.ID = 777
			return []anilisttest.ListEntry{{MediaID: 20, Status: "CURRENT", Progress: 3, Details: &anilisttest.EntryDetails{ID: 778}}, again}
		}, map[int]string{20: "removed and added again", 40: "removed and added again"}},
		"now on the list": {func(p *app) []anilisttest.ListEntry {
			return []anilisttest.ListEntry{watched, addedSince(p, 40), {MediaID: 10, Status: "PLANNING"}}
		}, map[int]string{10: "It has changed"}},
		"no longer on the list": {func(*app) []anilisttest.ListEntry { return []anilisttest.ListEntry{{MediaID: 50, Status: "PLANNING"}} }, map[int]string{20: "It was removed"}},
	} {
		for when, change := range map[string]func(*app, func()){
			"before the restore":      func(_ *app, do func()) { do() },
			"just before it is saved": func(p *app, do func()) { p.anilist.BeforeEntriesAreRead(do) },
		} {
			t.Run(name+" "+when, func(t *testing.T) {
				t.Parallel()
				p, b, made := backedUpList(t)
				p.anilist.SetUserList("alice_anime", watched, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"}, addedSince(p, 40))
				plan := b.mustPlanAniList(made)
				plan.assertEntries(t, "add 10  removes ", "change 20 progress removes ", "delete 40  removes ")
				later := c.later(p)
				change(p, func() { p.anilist.SetUserList("alice_anime", later...) })
				var approved []int
				for mediaID := range c.want {
					approved = append(approved, mediaID)
				}

				applied := b.mustRestoreAniList(plan, approved...)

				applied.assertCounts(t, 0, 0, len(c.want))
				for mediaID, want := range c.want {
					applied.Plan.assertFailure(t, mediaID, want)
				}
				p.assertChanged(t)
			})
		}
	}
}

func TestAnEntryAlreadyAsInTheBackupIsNotWritten(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	whole := p.anilist.List("alice_anime")
	p.anilist.SetUserList("alice_anime", whole[2], addedSince(p, 40))
	plan := b.mustPlanAniList(made)
	p.anilist.BeforeEntriesAreRead(func() { p.anilist.SetUserList("alice_anime", whole...) })

	applied := b.mustRestoreAniList(plan)

	applied.assertCounts(t, 0, 3, 0)
	applied.Plan.assertEntries(t)
	p.assertChanged(t)
	if records := b.restoreRecords(t); len(records) != 0 {
		t.Errorf("recorded %+v", records)
	}
}

func TestNothingIsRestoredToAniListUnlessItIsBackedUpFirst(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		fail   func(*app, *browser)
		status int
		code   string
		reason string
	}{
		"down":          {func(p *app, _ *browser) { p.anilist.FailWith(http.StatusBadGateway) }, http.StatusBadGateway, "restore_tracker_unavailable", "AniList could not be reached"},
		"limited":       {func(p *app, _ *browser) { p.anilist.FailWithRetryAfter(http.StatusTooManyRequests, 90) }, http.StatusBadGateway, "restore_tracker_unavailable", "AniList is limiting requests. Try again in a few minutes"},
		"token refused": {func(p *app, _ *browser) { p.anilist.RejectTokens() }, http.StatusConflict, "anilist_not_authorised", ""},
		"unlinked":      {func(_ *app, b *browser) { b.trackerRequest(http.MethodDelete, "") }, http.StatusConflict, "anilist_not_linked", ""},
		"impossible score": {func(p *app, _ *browser) {
			p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 30, Status: "PLANNING", Details: &anilisttest.EntryDetails{Score: 101}})
		}, http.StatusBadGateway, "restore_tracker_unavailable", "AniList's answer could not be read"},
		"another account": {func(p *app, b *browser) {
			p.anilist.SetUserList("bob_anime", p.anilist.List("alice_anime")...)
			p.anilist.ApproveAs("bob_anime")
			b.authorise()
		}, http.StatusConflict, "restore_account_changed", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			captured, logs := withCapturedLogs()
			p, b, made := backedUpList(t, captured)
			p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"}, addedSince(p, 40))
			plan := b.mustPlanAniList(made)
			c.fail(p, b)

			status, applied := b.restoreAniList(plan)

			if status != c.status || applied.Error != c.code || (applied.FailedTracker == nil) != (c.reason == "") || c.reason != "" && applied.FailedTracker.Reason != c.reason {
				t.Errorf("status %d %+v %+v, want %d %s %q", status, applied.Error, applied.FailedTracker, c.status, c.code, c.reason)
			}
			if p.anilist.Writes() != 0 || len(b.backups()) != 1 {
				t.Errorf("%d writes, backups %+v", p.anilist.Writes(), b.backups())
			}
			if stored := readJSON[aniListPlan](b, "/api/restore/plan"); !reflect.DeepEqual(stored, plan) {
				t.Errorf("the plan became %+v", stored)
			}
			if c.reason != "" {
				logs.assertOneFailedBackup(t)
				if failed := b.backupStatus().Trackers; len(failed) != 1 || failed[0].Reason != c.reason {
					t.Errorf("backups page shows %+v", failed)
				}
			}
		})
	}
}

func TestAnAniListPlanNeedsAuthorisation(t *testing.T) {
	t.Parallel()
	p := startApp(t, withAniListCredentials())
	b := p.signedIn("sub-alice", "Alice")
	linkedToList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	made := b.mustBackUpAll().Backups[0]
	neverAuthorised, never := b.planAniList(made.ID)
	authorisedOnList(p, b, anilisttest.ListEntry{MediaID: 10, Status: "CURRENT"})
	p.anilist.RejectTokens()
	refused, lapsed := b.planAniList(made.ID)

	if neverAuthorised != http.StatusConflict || never.Error != "anilist_not_authorised" || refused != http.StatusConflict || lapsed.Error != "anilist_not_authorised" {
		t.Errorf("never authorised: %d %s, refused: %d %s", neverAuthorised, never.Error, refused, lapsed.Error)
	}
}

func TestABackupOfAnotherAccountNamesBothAndDeletesNothing(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("bob_anime", anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 1}, addedSince(p, 40))
	p.anilist.ApproveAs("bob_anime")
	b.authorise()

	plan := b.mustPlanAniList(made)

	if plan.Backup.Origin.Address != "alice_anime" || plan.AniList.Username != "bob_anime" || plan.AniList.Account != "different" {
		t.Errorf("plan from %q to %q, account %q", plan.Backup.Origin.Address, plan.AniList.Username, plan.AniList.Account)
	}
	plan.assertEntries(t, "add 10  removes ", "change 20 progress removes ", "add 30  removes ")
	b.mustRestoreAniList(plan, 20).assertCounts(t, 1, 0, 0)
	if got := p.anilist.List("bob_anime"); got[0].Progress != 5 || len(got) != 2 {
		t.Errorf("bob's list holds %+v", got)
	}
}

func TestEntriesLeftWhenAniListLimitsRequestsStayInThePlan(t *testing.T) {
	t.Parallel()
	p := startApp(t, withAniListCredentials())
	b := p.signedIn("sub-alice", "Alice")
	var list []anilisttest.ListEntry
	for id := 1; id <= 25; id++ {
		list = append(list, anilisttest.ListEntry{MediaID: id, Status: "CURRENT", Progress: 1})
	}
	authorisedOnList(p, b, list...)
	made := b.mustBackUpAll().Backups[0]
	p.anilist.SetUserList("alice_anime")
	plan := b.mustPlanAniList(made)
	p.anilist.ThrottleWritesAfter(1, 90)

	applied := b.mustRestoreAniList(plan)

	applied.assertCounts(t, 10, 0, 15)
	if p.anilist.Writes() != 2 || len(applied.Plan.AniList.Entries) != 15 || len(p.anilist.List("alice_anime")) != 10 {
		t.Errorf("%d writes, %d left", p.anilist.Writes(), len(applied.Plan.AniList.Entries))
	}
	for _, e := range applied.Plan.AniList.Entries {
		if e.Failure != "AniList is limiting requests. Try again in a few minutes" {
			t.Errorf("entry %d failed with %q", e.MediaID, e.Failure)
		}
	}
}

func TestOneEntryAniListRefusesDoesNotStopTheRest(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime")
	plan := b.mustPlanAniList(made)
	p.anilist.FailSaving(20, "validation")

	applied := b.mustRestoreAniList(plan)

	applied.assertCounts(t, 2, 0, 1)
	applied.Plan.assertFailure(t, 20, "AniList refused it: validation")
	if stored := readJSON[aniListPlan](b, "/api/restore/plan"); !reflect.DeepEqual(stored, applied.Plan) {
		t.Errorf("kept %+v, want %+v", stored, applied.Plan)
	}
}

func TestChangesWithoutAnAnswerAreLookedUp(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"}, addedSince(p, 40))
	plan := b.mustPlanAniList(made)
	p.anilist.LoseAnswersToChanges()

	b.mustRestoreAniList(plan).assertCounts(t, 3, 0, 0)
}

func TestChangesToThePlanCannotBeMadeUp(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"})
	plan := b.mustPlanAniList(made)
	older := plan
	older.MadeAt = plan.MadeAt.Add(-time.Second)
	for name, c := range map[string]struct {
		plan     aniListPlan
		mediaIDs []int
	}{"not in the plan": {plan, []int{10, 30}}, "another plan": {older, []int{10}}} {
		if status, applied := b.restoreAniList(c.plan, c.mediaIDs...); status != http.StatusConflict || applied.Error != "changes_not_in_plan" || p.anilist.Writes() != 0 {
			t.Errorf("%s: status %d %s, %d writes", name, status, applied.Error, p.anilist.Writes())
		}
	}
	both := map[string]any{"planMadeAt": plan.MadeAt, "entries": []int{10}, "additions": []string{"1"}}
	var applied aniListApplied
	if status := b.postSteppingClock("/api/restore/plan/apply", both, &applied); status != http.StatusBadRequest {
		t.Errorf("entries and episodes together: status %d", status)
	}
}

type restoreRecord struct {
	auditRecord
	After   *auditState `json:"after"`
	Title   string      `json:"title"`
	Details *struct {
		Before  *entryValues `json:"before"`
		After   *entryValues `json:"after"`
		Failure string       `json:"failure"`
	} `json:"details"`
}

func (b *browser) restoreRecords(t *testing.T) []restoreRecord {
	t.Helper()
	var out []restoreRecord
	for _, r := range readJSON[[]restoreRecord](b, "/api/audit-records") {
		if r.Trigger == "restore" {
			out = append(out, r)
		}
	}
	return out
}

func TestEveryEntryARestoreWritesIsKeptOnTheAuditLog(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 20, Status: "CURRENT", Progress: 9}, anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"}, addedSince(p, 40))
	plan := b.mustPlanAniList(made)
	p.anilist.FailSaving(20, "No")

	b.mustRestoreAniList(plan)

	records := b.restoreRecords(t)
	if len(records) != 3 {
		t.Fatalf("recorded %+v", records)
	}
	deleted, failed, added := records[0], records[1], records[2]
	if deleted.AniListID != 40 || deleted.Outcome != "succeeded" || deleted.Before == nil || deleted.After != nil || deleted.Details.After != nil || deleted.Details.Before.Progress != 1 {
		t.Errorf("deletion recorded as %+v", deleted)
	}
	if failed.AniListID != 20 || failed.Outcome != "failed" || failed.Before.Progress != 9 || failed.Details.Failure != "AniList refused it: No" {
		t.Errorf("failure recorded as %+v", failed)
	}
	if added.AniListID != 10 || added.Title != "Anime 10" || added.Before != nil || added.After == nil || added.After.Progress != 28 || added.Details.After.Notes != privateNote {
		t.Errorf("addition recorded as %+v", added)
	}
}

func TestNotesARestoreHandlesAreNeitherStoredInTheClearNorLogged(t *testing.T) {
	t.Parallel()
	opt, logs := withCapturedLogs()
	p, b, made := backedUpList(t, opt)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"})
	plan := b.mustPlanAniList(made)
	p.anilist.FailSaving(10, "refused "+privateNote)
	b.mustRestoreAniList(plan, 10).assertCounts(t, 0, 0, 1)
	p.anilist.FailSaving(10, "")
	assertNotStored(t, p.dbURL, []byte(privateNote))

	if strings.Contains(logs.String(), privateNote) {
		t.Errorf("logged the note: %s", logs)
	}
}

func TestASyncSendsOnlyStatusAndProgressAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	p, b, _ := backedUpList(t)
	scheduleBefore := readJSON[map[string]any](b, "/api/schedule")

	if status, out := b.applySync(applyItem{AniListID: 10, Status: "COMPLETED", Progress: 28}); status != http.StatusOK {
		t.Fatalf("sync: status %d %+v", status, out)
	}

	want := "mutation ($id0: Int, $status0: MediaListStatus, $progress0: Int) { m0: SaveMediaListEntry(mediaId: $id0, status: $status0, progress: $progress0) { id } }"
	if got := p.anilist.WriteQueries(); !slices.Equal(got, []string{want}) {
		t.Errorf("sent %q", got)
	}
	if got := p.listWithoutIDs()[10].Details; got.Notes != privateNote || got.Score != 85 {
		t.Errorf("entry has %+v", got)
	}
	if after := readJSON[map[string]any](b, "/api/schedule"); !reflect.DeepEqual(after, scheduleBefore) {
		t.Errorf("schedule became %+v", after)
	}
}

func TestARunningRestoreOfAniListSaysSoAndKeepsASyncOut(t *testing.T) {
	t.Parallel()
	p, b, made := backedUpList(t)
	p.anilist.SetUserList("alice_anime", anilisttest.ListEntry{MediaID: 30, Status: "PLANNING"})
	plan := b.mustPlanAniList(made)
	arrived, release := p.anilist.HoldWrites()
	done := make(chan struct{})
	go func() { defer close(done); b.restoreAniList(plan) }()
	<-arrived

	kind := b.restoreRunKind()
	status, out := b.applySyncWithoutAdvancing(applyItem{AniListID: 10, Status: "CURRENT", Progress: 2})
	release()
	<-done

	if kind != "apply" || status != http.StatusConflict || out.Error != "sync_in_progress" {
		t.Errorf("run %q, sync status %d %s", kind, status, out.Error)
	}
}
