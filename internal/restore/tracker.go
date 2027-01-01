package restore

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
)

const (
	reasonThereBefore  = "It was on the list before the backup was made, but isn't in the backup, so it can't be said to have been added since"
	reasonUnknownSince = "It isn't in the backup, but it isn't known whether it was added since"

	doubtChanged    = "It has changed on AniList since this plan was made. Make a new plan"
	doubtRemoved    = "It was removed from the list since this plan was made. Make a new plan"
	doubtAddedAgain = "It was removed and added again since this plan was made. Make a new plan"
)

// EntryField names one thing saved on an Entry.
type EntryField string

const (
	fieldStatus         EntryField = "status"
	fieldProgress       EntryField = "progress"
	fieldScore          EntryField = "score"
	fieldRewatches      EntryField = "rewatches"
	fieldPriority       EntryField = "priority"
	fieldPrivate        EntryField = "private"
	fieldHidden         EntryField = "hiddenFromStatusLists"
	fieldNotes          EntryField = "notes"
	fieldCustomLists    EntryField = "customLists"
	fieldAdvancedScores EntryField = "advancedScores"
	fieldStartedAt      EntryField = "startedAt"
	fieldCompletedAt    EntryField = "completedAt"
)

var fieldNames = map[EntryField]string{
	fieldStatus: "status", fieldProgress: "progress", fieldScore: "score", fieldRewatches: "rewatches", fieldPriority: "priority", fieldPrivate: "private",
	fieldHidden: "hidden from status lists", fieldNotes: "notes", fieldCustomLists: "custom lists", fieldAdvancedScores: "advanced scores",
	fieldStartedAt: "start date", fieldCompletedAt: "finish date",
}

// NamesOf puts fields into words.
func NamesOf(fields []EntryField) string {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = fieldNames[f]
	}
	return strings.Join(names, ", ")
}

// EntryValues is everything on an Entry that can be written. Empty ones are left out, apart from Private and HiddenFromStatusLists, which are nil when unknown.
type EntryValues struct {
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	// Score is out of 100.
	Score                 float64            `json:"score,omitempty"`
	Rewatches             int                `json:"rewatches,omitempty"`
	Priority              int                `json:"priority,omitempty"`
	Private               *bool              `json:"private,omitempty"`
	HiddenFromStatusLists *bool              `json:"hiddenFromStatusLists,omitempty"`
	Notes                 string             `json:"notes,omitempty"`
	CustomLists           []string           `json:"customLists,omitempty"`
	AdvancedScores        map[string]float64 `json:"advancedScores,omitempty"`
	StartedAt             *backup.FuzzyDate  `json:"startedAt,omitempty"`
	CompletedAt           *backup.FuzzyDate  `json:"completedAt,omitempty"`
}

func valuesOf(e backup.Entry) EntryValues {
	out := EntryValues{
		Status: e.Status, Progress: e.Progress, Score: e.Score, Rewatches: e.Rewatches, Priority: e.Priority, Private: e.Private,
		HiddenFromStatusLists: e.HiddenFromStatusLists, Notes: e.Notes, StartedAt: e.StartedAt, CompletedAt: e.CompletedAt,
	}
	out.CustomLists = slices.Compact(slices.Sorted(slices.Values(e.CustomLists)))
	for name, score := range e.AdvancedScores {
		out.setAdvancedScore(name, score)
	}
	return out
}

// setAdvancedScore leaves zeros out, as they mean no score.
func (v *EntryValues) setAdvancedScore(name string, score float64) {
	if score == 0 {
		return
	}
	if v.AdvancedScores == nil {
		v.AdvancedScores = map[string]float64{}
	}
	v.AdvancedScores[name] = score
}

// entryFields says for each field whether two values differ, and whether going from one to another loses something.
var entryFields = []struct {
	field   EntryField
	differs func(wanted, got EntryValues) bool
	loses   func(from, to EntryValues) bool
}{
	{fieldStatus, func(a, b EntryValues) bool { return a.Status != b.Status }, func(from, to EntryValues) bool { return !isFurther(from.Status, to.Status) }},
	{fieldProgress, func(a, b EntryValues) bool { return a.Progress != b.Progress }, func(from, to EntryValues) bool { return to.Progress < from.Progress }},
	{fieldScore, func(a, b EntryValues) bool { return a.Score != b.Score }, func(from, _ EntryValues) bool { return from.Score != 0 }},
	{fieldRewatches, func(a, b EntryValues) bool { return a.Rewatches != b.Rewatches }, func(from, to EntryValues) bool { return to.Rewatches < from.Rewatches }},
	{fieldPriority, func(a, b EntryValues) bool { return a.Priority != b.Priority }, func(from, _ EntryValues) bool { return from.Priority != 0 }},
	{fieldPrivate, func(a, b EntryValues) bool { return isOtherFlag(a.Private, b.Private) }, always},
	{fieldHidden, func(a, b EntryValues) bool { return isOtherFlag(a.HiddenFromStatusLists, b.HiddenFromStatusLists) }, always},
	{fieldNotes, func(a, b EntryValues) bool { return a.Notes != b.Notes }, func(from, _ EntryValues) bool { return from.Notes != "" }},
	{fieldCustomLists, func(a, b EntryValues) bool { return !slices.Equal(a.CustomLists, b.CustomLists) }, func(from, to EntryValues) bool {
		return slices.ContainsFunc(from.CustomLists, func(name string) bool { return !slices.Contains(to.CustomLists, name) })
	}},
	{fieldAdvancedScores, func(a, b EntryValues) bool { return !maps.Equal(a.AdvancedScores, b.AdvancedScores) }, func(from, to EntryValues) bool {
		for name, score := range from.AdvancedScores {
			if to.AdvancedScores[name] != score {
				return true
			}
		}
		return false
	}},
	{fieldStartedAt, func(a, b EntryValues) bool { return !reflect.DeepEqual(a.StartedAt, b.StartedAt) }, func(from, _ EntryValues) bool { return from.StartedAt != nil }},
	{fieldCompletedAt, func(a, b EntryValues) bool { return !reflect.DeepEqual(a.CompletedAt, b.CompletedAt) }, func(from, _ EntryValues) bool { return from.CompletedAt != nil }},
}

func always(_, _ EntryValues) bool { return true }

// isFurther is only true where the earlier status says nothing a User would miss. Paused and dropped are choices.
func isFurther(from, to string) bool {
	return from == "PLANNING" || from == "CURRENT" && (to == "COMPLETED" || to == "REPEATING")
}

// isOtherFlag takes nil to mean that any value will do.
func isOtherFlag(wanted, got *bool) bool { return wanted != nil && (got == nil || *wanted != *got) }

func differences(wanted, got EntryValues) []EntryField {
	out := []EntryField{}
	for _, f := range entryFields {
		if f.differs(wanted, got) {
			out = append(out, f.field)
		}
	}
	return out
}

// EntryChange is the one change to an Entry in a plan.
type EntryChange struct {
	MediaID int `json:"mediaId"`
	// EntryID is the Entry's own ID on the list now, or zero when it isn't on it.
	EntryID int    `json:"entryId,omitempty"`
	Title   string `json:"title"`
	// Current is nil for an Entry to add, and Restored for one to delete.
	Current  *EntryValues `json:"current"`
	Restored *EntryValues `json:"restored"`
	// Changes has each field that differs, and Removes those of them where something would be lowered, cleared or overwritten.
	Changes []EntryField `json:"changes"`
	Removes []EntryField `json:"removes"`
	// NotRestorable says what of the Backup can't be written.
	NotRestorable []string `json:"notRestorable,omitempty"`
	// Failure is why it was approved but not restored.
	Failure string `json:"failure,omitempty"`
}

// SkippedEntry is one that differs from the Backup, but for which nothing is proposed.
type SkippedEntry struct {
	MediaID int    `json:"mediaId"`
	Title   string `json:"title"`
	Reason  string `json:"reason"`
}

// TrackerChanges has at most one change for each Entry.
type TrackerChanges struct {
	Entries []EntryChange  `json:"entries"`
	Skipped []SkippedEntry `json:"skipped"`
}

// Account has the names an Entry's custom lists and advanced scores can have now.
type Account struct {
	CustomLists    []string
	AdvancedScores []string
}

// CompareTrackers needs current to be the whole list. An Entry that isn't in saved is only proposed for deletion when it was certainly added since to the
// same account.
func CompareTrackers(saved, current backup.Document, account Account) TrackerChanges {
	out := TrackerChanges{Entries: []EntryChange{}, Skipped: []SkippedEntry{}}
	skip := func(e backup.Entry, reason string) {
		out.Skipped = append(out.Skipped, SkippedEntry{MediaID: e.MediaID, Title: titleOf(e), Reason: reason})
	}
	now := map[int]backup.Entry{}
	for _, e := range current.Tracker.Entries {
		now[e.MediaID] = e
	}
	reader := savedReader{incomplete: saved.Incomplete != "", account: account, knownLists: knownLists(*saved.Tracker)}
	for _, before := range saved.Tracker.Entries {
		change := EntryChange{MediaID: before.MediaID, Title: titleOf(before)}
		if e, listed := now[before.MediaID]; listed {
			change.EntryID, change.Current = e.EntryID, new(valuesOf(e))
			delete(now, before.MediaID)
		}
		var restored EntryValues
		restored, change.NotRestorable = reader.read(before, change.Current)
		change.Restored = &restored
		change.compare()
		switch {
		case change.Current == nil, len(change.Changes) > 0:
			out.Entries = append(out.Entries, change)
		case len(change.NotRestorable) > 0:
			skip(before, strings.Join(change.NotRestorable, ". "))
		}
	}
	if saved.Incomplete == "" && saved.Origin.Identity == current.Origin.Identity {
		for _, e := range now {
			switch {
			case e.CreatedAt == nil:
				skip(e, reasonUnknownSince)
			case e.CreatedAt.Before(saved.MadeAt):
				skip(e, reasonThereBefore)
			default:
				out.Entries = append(out.Entries, EntryChange{MediaID: e.MediaID, EntryID: e.EntryID, Title: titleOf(e), Current: new(valuesOf(e)), Changes: []EntryField{}, Removes: []EntryField{}})
			}
		}
	}
	slices.SortFunc(out.Entries, func(a, b EntryChange) int { return byTitle(a.Title, b.Title, a.MediaID, b.MediaID) })
	slices.SortFunc(out.Skipped, func(a, b SkippedEntry) int { return byTitle(a.Title, b.Title, a.MediaID, b.MediaID) })
	return out
}

func byTitle(a, b string, aID, bID int) int {
	return cmp.Or(cmp.Compare(strings.ToLower(a), strings.ToLower(b)), cmp.Compare(aID, bID))
}

func titleOf(e backup.Entry) string {
	if e.Title != nil {
		if title := cmp.Or(e.Title.English, e.Title.Romaji); title != "" {
			return title
		}
	}
	return "AniList #" + strconv.Itoa(e.MediaID)
}

func knownLists(t backup.Tracker) map[string]bool {
	out := map[string]bool{}
	for _, name := range t.CustomLists {
		out[name] = true
	}
	for _, e := range t.Entries {
		for _, name := range e.CustomLists {
			out[name] = true
		}
	}
	return out
}

// savedReader turns Entries of a Backup into what can be written to an account.
type savedReader struct {
	incomplete bool
	account    Account
	// knownLists are the custom lists there were when the Backup was made.
	knownLists map[string]bool
}

func (r savedReader) read(saved backup.Entry, now *EntryValues) (restored EntryValues, notRestorable []string) {
	restored = valuesOf(saved)
	if whole := math.Round(restored.Score); whole != restored.Score {
		notRestorable = append(notRestorable, fmt.Sprintf("Its score of %v can only be restored as %v", restored.Score, whole))
		restored.Score = whole
	}
	restored.CustomLists = nil
	for _, name := range valuesOf(saved).CustomLists {
		if slices.Contains(r.account.CustomLists, name) {
			restored.CustomLists = append(restored.CustomLists, name)
		} else {
			notRestorable = append(notRestorable, fmt.Sprintf("The custom list %q isn't on the AniList account", name))
		}
	}
	restored.AdvancedScores = nil
	for _, name := range slices.Sorted(maps.Keys(valuesOf(saved).AdvancedScores)) {
		if slices.Contains(r.account.AdvancedScores, name) {
			restored.setAdvancedScore(name, saved.AdvancedScores[name])
		} else {
			notRestorable = append(notRestorable, fmt.Sprintf("The advanced score %q isn't on the AniList account", name))
		}
	}
	if now != nil {
		r.keepUnknown(&restored, *now)
	}
	return restored, notRestorable
}

// keepUnknown takes from the Entry as it is now what the Backup can't say anything about.
func (r savedReader) keepUnknown(restored *EntryValues, now EntryValues) {
	for _, name := range now.CustomLists {
		if (r.incomplete || !r.knownLists[name]) && !slices.Contains(restored.CustomLists, name) {
			restored.CustomLists = append(restored.CustomLists, name)
		}
	}
	slices.Sort(restored.CustomLists)
	restored.Private = cmp.Or(restored.Private, now.Private)
	restored.HiddenFromStatusLists = cmp.Or(restored.HiddenFromStatusLists, now.HiddenFromStatusLists)
	if !r.incomplete {
		return
	}
	// Anything empty may only have been left out of what is public.
	restored.Progress = cmp.Or(restored.Progress, now.Progress)
	restored.Score = cmp.Or(restored.Score, now.Score)
	restored.Rewatches = cmp.Or(restored.Rewatches, now.Rewatches)
	restored.Priority = cmp.Or(restored.Priority, now.Priority)
	restored.Notes = cmp.Or(restored.Notes, now.Notes)
	restored.StartedAt = cmp.Or(restored.StartedAt, now.StartedAt)
	restored.CompletedAt = cmp.Or(restored.CompletedAt, now.CompletedAt)
	for name, score := range now.AdvancedScores {
		if restored.AdvancedScores[name] == 0 {
			restored.setAdvancedScore(name, score)
		}
	}
	for _, flag := range []struct{ restored, now **bool }{{&restored.Private, &now.Private}, {&restored.HiddenFromStatusLists, &now.HiddenFromStatusLists}} {
		if *flag.now != nil && **flag.now {
			*flag.restored = *flag.now
		}
	}
}

func (c *EntryChange) compare() {
	c.Changes, c.Removes = []EntryField{}, []EntryField{}
	if c.Current == nil || c.Restored == nil {
		return
	}
	c.Changes = differences(*c.Restored, *c.Current)
	for _, f := range entryFields {
		if slices.Contains(c.Changes, f.field) && f.loses(*c.Current, *c.Restored) {
			c.Removes = append(c.Removes, f.field)
		}
	}
}

// Recheck compares the Entry as it is now, or nil when it isn't on the list, with what the User approved a change to. The doubt says why the change must not be made.
func (c EntryChange) Recheck(now *backup.Entry) (notNeeded bool, doubt string) {
	switch {
	case now == nil && c.Restored == nil:
		return true, ""
	case now == nil && c.Current != nil:
		return false, doubtRemoved
	case now == nil:
		return false, ""
	case c.Restored != nil && len(c.Missing(*now)) == 0:
		return true, ""
	case c.Current == nil:
		return false, doubtChanged
	case now.EntryID != c.EntryID:
		return false, doubtAddedAgain
	case len(differences(valuesOf(*now), *c.Current)) > 0:
		return false, doubtChanged
	}
	return false, ""
}

// Missing has the fields of a saved Entry that aren't what was to be restored.
func (c EntryChange) Missing(saved backup.Entry) []EntryField {
	return differences(*c.Restored, valuesOf(saved))
}

// ChangesAdvancedScores is also true for an Entry to add that has some.
func (c EntryChange) ChangesAdvancedScores() bool {
	return slices.Contains(c.Changes, fieldAdvancedScores) || c.Current == nil && len(c.Restored.AdvancedScores) > 0
}

// StartFrom makes it a change from the Entry as it is now.
func (c *EntryChange) StartFrom(now backup.Entry) {
	c.EntryID, c.Current = now.EntryID, new(valuesOf(now))
	c.compare()
}

// CanStillBeWrittenTo says which custom list or advanced score has gone from the account since the plan was made. It is empty when none has.
func (c EntryChange) CanStillBeWrittenTo(account Account) (doubt string) {
	if c.Restored == nil {
		return ""
	}
	for _, name := range c.Restored.CustomLists {
		if !slices.Contains(account.CustomLists, name) {
			return fmt.Sprintf("The custom list %q has gone from the AniList account since this plan was made. Make a new plan", name)
		}
	}
	for name := range c.Restored.AdvancedScores {
		if !slices.Contains(account.AdvancedScores, name) {
			return fmt.Sprintf("The advanced score %q has gone from the AniList account since this plan was made. Make a new plan", name)
		}
	}
	return ""
}
