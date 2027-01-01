package backup

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
)

// KindAniList is the Origin kind of a Backup of an AniList anime list.
const KindAniList = "anilist"

// Incompleteness says why a Backup lacks some of what its origin holds. It is empty for a whole one.
type Incompleteness string

const (
	NotAuthorised        Incompleteness = "not_authorised"
	AuthorisationRefused Incompleteness = "authorisation_refused"
)

// Tracker is a whole anime list. ScoreFormat is what the account showed scores in, not what they are saved in.
type Tracker struct {
	ScoreFormat string `json:"scoreFormat,omitempty"`
	// CustomLists has every custom list on the account, in the account's order.
	CustomLists []string `json:"customLists,omitempty"`
	Entries     []Entry  `json:"entries"`
}

type Entry struct {
	EntryID  int    `json:"entryId"`
	MediaID  int    `json:"mediaId"`
	Title    *Title `json:"title,omitempty"`
	Episodes *int   `json:"episodes,omitempty"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	// Score is out of 100, and absent when there is none.
	Score     float64 `json:"score,omitempty"`
	Rewatches int     `json:"rewatches"`
	Priority  int     `json:"priority,omitempty"`
	// Private and HiddenFromStatusLists are nil when AniList didn't say.
	Private               *bool              `json:"private,omitempty"`
	HiddenFromStatusLists *bool              `json:"hiddenFromStatusLists,omitempty"`
	Notes                 string             `json:"notes,omitempty"`
	CustomLists           []string           `json:"customLists,omitempty"`
	AdvancedScores        map[string]float64 `json:"advancedScores,omitempty"`
	StartedAt             *FuzzyDate         `json:"startedAt,omitempty"`
	CompletedAt           *FuzzyDate         `json:"completedAt,omitempty"`
	CreatedAt             *time.Time         `json:"createdAt,omitempty"`
	UpdatedAt             *time.Time         `json:"updatedAt,omitempty"`
}

type Title struct {
	Romaji  string `json:"romaji,omitempty"`
	English string `json:"english,omitempty"`
}

// FuzzyDate lacks each part the User didn't give.
type FuzzyDate struct {
	Year  *int `json:"year,omitempty"`
	Month *int `json:"month,omitempty"`
	Day   *int `json:"day,omitempty"`
}

// OfAniList makes the document of a list, which is incomplete unless it was read with the User's authorisation.
func OfAniList(madeAt time.Time, list anilist.DetailedList, incomplete Incompleteness) Document {
	contents := &Tracker{ScoreFormat: list.ScoreFormat, CustomLists: list.CustomLists, Entries: make([]Entry, len(list.Entries))}
	for i, e := range list.Entries {
		contents.Entries[i] = EntryOf(e, madeAt)
	}
	origin := Origin{Kind: KindAniList, Address: list.Username, Identity: KindAniList + ":" + strconv.Itoa(list.UserID)}
	return Document{Format: format, Version: version, MadeAt: madeAt.UTC(), Origin: origin, Incomplete: incomplete, Tracker: contents}
}

// EntryOf gives an Entry read from AniList at a moment in the form of a Backup.
func EntryOf(e anilist.DetailedEntry, readAt time.Time) Entry {
	return Entry{
		EntryID: e.ID, MediaID: e.MediaID, Title: titleOf(e), Episodes: e.Episodes, Status: e.Status, Progress: e.Progress, Score: e.Score,
		Rewatches: e.Rewatches, Priority: e.Priority, Private: e.Private, HiddenFromStatusLists: e.HiddenFromStatusLists, Notes: e.Notes,
		CustomLists: e.CustomLists, AdvancedScores: e.AdvancedScores, StartedAt: fuzzyDateOf(e.StartedAt), CompletedAt: fuzzyDateOf(e.CompletedAt),
		CreatedAt: unixTime(e.CreatedAt, readAt), UpdatedAt: unixTime(e.UpdatedAt, readAt),
	}
}

func titleOf(e anilist.DetailedEntry) *Title {
	if e.TitleRomaji == "" && e.TitleEnglish == "" {
		return nil
	}
	return &Title{Romaji: e.TitleRomaji, English: e.TitleEnglish}
}

// fuzzyDateOf takes a zero to mean that part isn't known.
func fuzzyDateOf(d anilist.FuzzyDate) *FuzzyDate {
	out := FuzzyDate(d)
	for _, part := range []**int{&out.Year, &out.Month, &out.Day} {
		if *part != nil && **part == 0 {
			*part = nil
		}
	}
	if out == (FuzzyDate{}) {
		return nil
	}
	return &out
}

// unixTime gives nil for a time that can't be true, as with zero, which AniList may give when it doesn't know.
func unixTime(seconds int64, madeAt time.Time) *time.Time {
	at := time.Unix(seconds, 0).UTC()
	if seconds <= 0 || !canBePlayDate(at, madeAt) {
		return nil
	}
	return &at
}

var entryStatuses = []string{"CURRENT", "PLANNING", "COMPLETED", "DROPPED", "PAUSED", "REPEATING"}

func (t *Tracker) validate(origin Origin, madeAt time.Time) error {
	account, ok := strings.CutPrefix(origin.Identity, origin.Kind+":")
	if id, err := strconv.Atoi(account); !ok || err != nil || !isID(id) {
		return invalid("account identity")
	}
	entryIDs, mediaIDs := map[int]bool{}, map[int]bool{}
	for i, e := range t.Entries {
		if entryIDs[e.EntryID] || mediaIDs[e.MediaID] {
			return invalid("entry %d: repeated ID", i)
		}
		entryIDs[e.EntryID], mediaIDs[e.MediaID] = true, true
		if problem := e.problem(madeAt); problem != "" {
			return invalid("entry %d: %s", i, problem)
		}
	}
	// An empty list is one a Restore can start from, and so is backed up before it.
	if t.Entries == nil {
		return invalid("no entries")
	}
	return nil
}

func (e Entry) problem(madeAt time.Time) string {
	switch {
	case !isID(e.EntryID):
		return "entry ID"
	case !isID(e.MediaID):
		return "media ID"
	case !slices.Contains(entryStatuses, e.Status):
		return "status"
	case !isCount(e.Progress):
		return "progress"
	case e.Episodes != nil && !isCount(*e.Episodes):
		return "episodes"
	case !isCount(e.Rewatches):
		return "rewatches"
	case !isCount(e.Priority):
		return "priority"
	case !isScore(e.Score):
		return "score"
	case !e.StartedAt.isPossible():
		return "start date"
	case !e.CompletedAt.isPossible():
		return "finish date"
	case e.CreatedAt != nil && !canBePlayDate(*e.CreatedAt, madeAt), e.UpdatedAt != nil && !canBePlayDate(*e.UpdatedAt, madeAt):
		return "created or updated date"
	}
	for _, score := range e.AdvancedScores {
		if !isScore(score) {
			return "advanced score"
		}
	}
	return ""
}

func (d *FuzzyDate) isPossible() bool {
	within := func(part *int, most int) bool { return part == nil || *part >= 1 && *part <= most }
	return d == nil || within(d.Year, 9999) && within(d.Month, 12) && within(d.Day, 31)
}

func isID(n int) bool { return n > 0 && isCount(n) }

func isScore(score float64) bool { return score >= 0 && score <= 100 }
