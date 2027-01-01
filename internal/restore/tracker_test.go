package restore_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
)

var onTwoLists = restore.Account{CustomLists: []string{"A", "B"}, AdvancedScores: []string{"Story", "Visuals"}}

func fullEntry() backup.Entry {
	return backup.Entry{
		EntryID: 1, MediaID: 10, Title: &backup.Title{Romaji: "Frieren"}, Status: "CURRENT", Progress: 5, Score: 80, Rewatches: 1, Priority: 2,
		Private: new(false), HiddenFromStatusLists: new(false), Notes: "Mine", CustomLists: []string{"A"}, AdvancedScores: map[string]float64{"Story": 70},
		StartedAt: &backup.FuzzyDate{Year: new(2024), Month: new(3)}, CompletedAt: &backup.FuzzyDate{Year: new(2024)}, CreatedAt: new(dayOne.AddDate(0, 0, -9)),
	}
}

func bareEntry() backup.Entry {
	return backup.Entry{EntryID: 1, MediaID: 10, Status: "CURRENT", Progress: 5, Private: new(false), HiddenFromStatusLists: new(false), CreatedAt: new(dayOne.AddDate(0, 0, -9))}
}

func edited(e backup.Entry, edit func(*backup.Entry)) backup.Entry {
	edit(&e)
	return e
}

func listOf(madeAt time.Time, entries ...backup.Entry) backup.Document {
	return backup.Document{MadeAt: madeAt, Origin: backup.Origin{Kind: "anilist", Address: "alice", Identity: "anilist:7"}, Tracker: &backup.Tracker{CustomLists: []string{"A", "B"}, Entries: entries}}
}

func compared(saved, now backup.Entry) restore.TrackerChanges {
	return restore.CompareTrackers(listOf(dayOne, saved), listOf(dayOne.AddDate(0, 0, 1), now), onTwoLists)
}

func TestAnEntryIsOnlyAnAdditionWhenNothingIsLost(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		saved, now       backup.Entry
		changes, removes []restore.EntryField
	}{
		"more progress":        {edited(bareEntry(), func(e *backup.Entry) { e.Progress = 9 }), bareEntry(), fields("progress"), nil},
		"less progress":        {edited(bareEntry(), func(e *backup.Entry) { e.Progress = 2 }), bareEntry(), fields("progress"), fields("progress")},
		"from planning":        {bareEntry(), edited(bareEntry(), func(e *backup.Entry) { e.Status, e.Progress = "PLANNING", 0 }), fields("status", "progress"), fields("status")},
		"watching to finished": {edited(bareEntry(), func(e *backup.Entry) { e.Status = "COMPLETED" }), bareEntry(), fields("status"), fields("status")},
		"planning to dropped":  {edited(bareEntry(), func(e *backup.Entry) { e.Status = "DROPPED" }), edited(bareEntry(), func(e *backup.Entry) { e.Status = "PLANNING" }), fields("status"), fields("status")},
		"finished to watching": {bareEntry(), edited(bareEntry(), func(e *backup.Entry) { e.Status = "COMPLETED" }), fields("status"), fields("status")},
		"dropped to watching":  {bareEntry(), edited(bareEntry(), func(e *backup.Entry) { e.Status = "DROPPED" }), fields("status"), fields("status")},
		"every detail back": {fullEntry(), bareEntry(),
			fields("score", "rewatches", "priority", "notes", "customLists", "advancedScores", "startedAt", "completedAt"), nil},
		"every detail cleared": {bareEntry(), fullEntry(),
			fields("score", "rewatches", "priority", "notes", "customLists", "advancedScores", "startedAt", "completedAt"),
			fields("score", "rewatches", "priority", "notes", "customLists", "advancedScores", "startedAt", "completedAt")},
		"a lower score":       {edited(fullEntry(), func(e *backup.Entry) { e.Score = 60 }), fullEntry(), fields("score"), fields("score")},
		"a higher score":      {edited(fullEntry(), func(e *backup.Entry) { e.Score = 90 }), fullEntry(), fields("score"), fields("score")},
		"another note":        {edited(fullEntry(), func(e *backup.Entry) { e.Notes = "Older" }), fullEntry(), fields("notes"), fields("notes")},
		"another date":        {edited(fullEntry(), func(e *backup.Entry) { e.StartedAt = &backup.FuzzyDate{Year: new(2023)} }), fullEntry(), fields("startedAt"), fields("startedAt")},
		"one more list":       {edited(fullEntry(), func(e *backup.Entry) { e.CustomLists = []string{"B", "A"} }), fullEntry(), fields("customLists"), nil},
		"another list":        {edited(fullEntry(), func(e *backup.Entry) { e.CustomLists = []string{"B"} }), fullEntry(), fields("customLists"), fields("customLists")},
		"becomes public":      {fullEntry(), edited(fullEntry(), func(e *backup.Entry) { e.Private = new(true) }), fields("private"), fields("private")},
		"becomes private":     {edited(fullEntry(), func(e *backup.Entry) { e.Private = new(true) }), fullEntry(), fields("private"), fields("private")},
		"hidden from lists":   {edited(fullEntry(), func(e *backup.Entry) { e.HiddenFromStatusLists = new(true) }), fullEntry(), fields("hiddenFromStatusLists"), fields("hiddenFromStatusLists")},
		"another story score": {edited(fullEntry(), func(e *backup.Entry) { e.AdvancedScores = map[string]float64{"Story": 71, "Visuals": 0} }), fullEntry(), fields("advancedScores"), fields("advancedScores")},
		"one gain, one loss":  {edited(bareEntry(), func(e *backup.Entry) { e.Progress, e.Score = 9, 50 }), edited(bareEntry(), func(e *backup.Entry) { e.Score = 40 }), fields("progress", "score"), fields("score")},
	} {
		got := compared(c.saved, c.now)
		if len(got.Entries) != 1 || !slices.Equal(got.Entries[0].Changes, c.changes) || !slices.Equal(got.Entries[0].Removes, c.removes) {
			t.Errorf("%s: %+v, want changes %v and removes %v", name, got, c.changes, c.removes)
		}
	}
}

func fields(names ...restore.EntryField) []restore.EntryField { return names }

func TestTheSameEntryIsNoChange(t *testing.T) {
	t.Parallel()
	now := edited(fullEntry(), func(e *backup.Entry) {
		e.EntryID, e.Title, e.CreatedAt, e.AdvancedScores = 2, nil, nil, map[string]float64{"Visuals": 0, "Story": 70}
	})
	if got := compared(fullEntry(), now); len(got.Entries)+len(got.Skipped) != 0 {
		t.Errorf("proposed %+v", got)
	}
}

func TestAnEntryNoLongerOnTheListIsAddedWithEverythingSaved(t *testing.T) {
	t.Parallel()
	got := restore.CompareTrackers(listOf(dayOne, fullEntry()), listOf(dayOne), onTwoLists)

	if len(got.Entries) != 1 || got.Entries[0].Current != nil || len(got.Entries[0].Removes) != 0 || got.Entries[0].Title != "Frieren" {
		t.Fatalf("proposed %+v", got)
	}
	want := restore.EntryValues{
		Status: "CURRENT", Progress: 5, Score: 80, Rewatches: 1, Priority: 2, Private: new(false), HiddenFromStatusLists: new(false), Notes: "Mine",
		CustomLists: []string{"A"}, AdvancedScores: map[string]float64{"Story": 70}, StartedAt: fullEntry().StartedAt, CompletedAt: fullEntry().CompletedAt,
	}
	if restored := got.Entries[0].Restored; !reflect.DeepEqual(*restored, want) {
		t.Errorf("would restore %+v, want %+v", *restored, want)
	}
}

func TestOnlyAnEntryAddedSinceAWholeBackupOfTheAccountIsOfferedForDeletion(t *testing.T) {
	t.Parallel()
	addedAt := func(at *time.Time) backup.Entry {
		return edited(fullEntry(), func(e *backup.Entry) { e.EntryID, e.MediaID, e.CreatedAt = 2, 20, at })
	}
	later, earlier := new(dayOne.Add(time.Hour)), new(dayOne.Add(-time.Hour))
	for name, c := range map[string]struct {
		saved   func(*backup.Document)
		created *time.Time
		deletes bool
		skipped string
	}{
		"added since":               {func(*backup.Document) {}, later, true, ""},
		"already there":             {func(*backup.Document) {}, earlier, false, "before the backup was made"},
		"not known when":            {func(*backup.Document) {}, nil, false, "isn't known"},
		"incomplete backup":         {func(d *backup.Document) { d.Incomplete = backup.NotAuthorised }, later, false, ""},
		"backup of another account": {func(d *backup.Document) { d.Origin.Identity = "anilist:8" }, later, false, ""},
	} {
		saved := listOf(dayOne, fullEntry())
		c.saved(&saved)
		got := restore.CompareTrackers(saved, listOf(dayOne, fullEntry(), addedAt(c.created)), onTwoLists)
		deletes := len(got.Entries) == 1 && got.Entries[0].Restored == nil && got.Entries[0].EntryID == 2
		skipped := len(got.Skipped) == 1 && c.skipped != "" && strings.Contains(got.Skipped[0].Reason, c.skipped)
		if deletes != c.deletes || !c.deletes && len(got.Entries) != 0 || skipped != (c.skipped != "") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestAnIncompleteBackupNeverClearsWhatItCouldNotRead(t *testing.T) {
	t.Parallel()
	saved := listOf(dayOne, backup.Entry{EntryID: 1, MediaID: 10, Status: "CURRENT", Progress: 9, Private: new(false)})
	saved.Incomplete = backup.NotAuthorised
	now := edited(fullEntry(), func(e *backup.Entry) { e.Private, e.HiddenFromStatusLists = new(true), new(true) })

	got := restore.CompareTrackers(saved, listOf(dayOne, now), onTwoLists)

	if len(got.Entries) != 1 || !slices.Equal(got.Entries[0].Changes, fields("progress")) || len(got.Entries[0].Removes) != 0 {
		t.Errorf("proposed %+v, want only more progress", got)
	}
}

func TestWhatCannotBeRestoredIsReported(t *testing.T) {
	t.Parallel()
	saved := edited(fullEntry(), func(e *backup.Entry) {
		e.Progress, e.Score, e.CustomLists, e.AdvancedScores = 9, 72.5, []string{"A", "Gone"}, map[string]float64{"Story": 70, "Music": 50}
	})

	got := compared(saved, fullEntry())

	if len(got.Entries) != 1 || len(got.Entries[0].NotRestorable) != 3 || !slices.Equal(got.Entries[0].Restored.CustomLists, []string{"A"}) || got.Entries[0].Restored.Score != 73 {
		t.Fatalf("proposed %+v", got)
	}
	for i, want := range []string{"72.5", `"Gone"`, `"Music"`} {
		if !strings.Contains(got.Entries[0].NotRestorable[i], want) {
			t.Errorf("reported %q, want %s", got.Entries[0].NotRestorable[i], want)
		}
	}
	onlyGone := compared(edited(fullEntry(), func(e *backup.Entry) { e.CustomLists = []string{"A", "Gone"} }), fullEntry())
	if len(onlyGone.Entries) != 0 || len(onlyGone.Skipped) != 1 || !strings.Contains(onlyGone.Skipped[0].Reason, `"Gone"`) {
		t.Errorf("proposed %+v, want it only reported", onlyGone)
	}
}

func TestAListMadeSinceTheBackupIsLeftAlone(t *testing.T) {
	t.Parallel()
	account := restore.Account{CustomLists: []string{"A", "New"}, AdvancedScores: onTwoLists.AdvancedScores}
	now := edited(fullEntry(), func(e *backup.Entry) { e.Progress, e.CustomLists = 1, []string{"New"} })

	got := restore.CompareTrackers(listOf(dayOne, fullEntry()), listOf(dayOne, now), account)

	if len(got.Entries) != 1 || !slices.Equal(got.Entries[0].Restored.CustomLists, []string{"A", "New"}) || len(got.Entries[0].Removes) != 0 {
		t.Errorf("proposed %+v, want it kept on the new list", got)
	}
}

func TestAPlannedChangeIsOnlyStillRightForTheStateItWasPlannedFrom(t *testing.T) {
	t.Parallel()
	saved := edited(fullEntry(), func(e *backup.Entry) { e.Progress = 9 })
	update := compared(saved, fullEntry()).Entries[0]
	add := restore.CompareTrackers(listOf(dayOne, saved), listOf(dayOne), onTwoLists).Entries[0]
	added := edited(fullEntry(), func(e *backup.Entry) { e.CreatedAt = new(dayOne.Add(time.Hour)) })
	remove := restore.CompareTrackers(listOf(dayOne), listOf(dayOne, added), onTwoLists).Entries[0]
	renewed := edited(fullEntry(), func(e *backup.Entry) { e.EntryID = 99 })
	moved := edited(fullEntry(), func(e *backup.Entry) { e.Progress = 6 })
	for name, c := range map[string]struct {
		change    restore.EntryChange
		now       *backup.Entry
		notNeeded bool
		doubt     bool
	}{
		"update, as planned":       {update, new(fullEntry()), false, false},
		"update, already restored": {update, &saved, true, false},
		"update, changed since":    {update, &moved, false, true},
		"update, gone":             {update, nil, false, true},
		"update, added again":      {update, &renewed, false, true},
		"add, as planned":          {add, nil, false, false},
		"add, already restored":    {add, &saved, true, false},
		"add, there otherwise":     {add, &moved, false, true},
		"delete, as planned":       {remove, new(fullEntry()), false, false},
		"delete, gone":             {remove, nil, true, false},
		"delete, changed since":    {remove, &moved, false, true},
		"delete, added again":      {remove, &renewed, false, true},
	} {
		notNeeded, doubt := c.change.Recheck(c.now)
		if notNeeded != c.notNeeded || (doubt != "") != c.doubt {
			t.Errorf("%s: not needed %v, doubt %q", name, notNeeded, doubt)
		}
	}
}
