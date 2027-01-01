package anilist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// MaxEntryChanges is how many Entries one request reads or changes. AniList limits how complex a request can be, and each of these has many fields.
const MaxEntryChanges = 10

const someEntriesQuery = `query ($user: Int, $ids: [Int]) { Viewer { id } Page(perPage: 50) { mediaList(userId: $user, type: ANIME, mediaId_in: $ids) { ...entry } } }` + detailedEntryFields

// EntrySave is everything that can be written to an Entry.
type EntrySave struct {
	Status   string
	Progress int
	// Score is out of 100.
	Score     int
	Rewatches int
	Priority  int
	// Private and HiddenFromStatusLists are left to AniList when nil.
	Private               *bool
	HiddenFromStatusLists *bool
	Notes                 string
	// CustomLists are all the lists it is on, each of which must exist.
	CustomLists []string
	// AdvancedScores are in the account's order, and aren't sent when nil.
	AdvancedScores []float64
	StartedAt      FuzzyDate
	CompletedAt    FuzzyDate
}

// EntryChange saves an Entry, or deletes it when Save is nil. ID is the Entry's own; an Entry to add has only a MediaID.
type EntryChange struct {
	ID      int
	MediaID int
	Save    *EntrySave
}

// EntryAnswer is what AniList said about one EntryChange. When it is empty the change may or may not have been made.
type EntryAnswer struct {
	Saved   *DetailedEntry
	Deleted bool
	// Refusal is AniList's own words, which could quote what was sent.
	Refusal string
}

type variable struct {
	name, kind string
	value      any
}

func (e EntryChange) variables() []variable {
	identity := variable{"id", "Int", e.ID}
	if e.ID == 0 {
		identity = variable{"mediaId", "Int", e.MediaID}
	}
	if e.Save == nil {
		return []variable{identity}
	}
	s := e.Save
	out := []variable{
		identity, {"status", "MediaListStatus", s.Status}, {"progress", "Int", s.Progress}, {"scoreRaw", "Int", s.Score}, {"repeat", "Int", s.Rewatches},
		{"priority", "Int", s.Priority}, {"notes", "String", s.Notes}, {"customLists", "[String]", append([]string{}, s.CustomLists...)},
		{"startedAt", "FuzzyDateInput", s.StartedAt}, {"completedAt", "FuzzyDateInput", s.CompletedAt},
	}
	if s.Private != nil {
		out = append(out, variable{"private", "Boolean", *s.Private})
	}
	if s.HiddenFromStatusLists != nil {
		out = append(out, variable{"hiddenFromStatusLists", "Boolean", *s.HiddenFromStatusLists})
	}
	if s.AdvancedScores != nil {
		out = append(out, variable{"advancedScores", "[Float]", s.AdvancedScores})
	}
	return out
}

func changeEntriesMutation(changes []EntryChange) (query string, vars map[string]any) {
	var declared, fields []string
	vars = map[string]any{}
	saves := false
	for i, change := range changes {
		var args []string
		for _, v := range change.variables() {
			name := fmt.Sprintf("%s%d", v.name, i)
			declared = append(declared, "$"+name+": "+v.kind)
			args = append(args, v.name+": $"+name)
			vars[name] = v.value
		}
		mutation, selection := "SaveMediaListEntry", "{ ...entry }"
		if change.Save == nil {
			mutation, selection = "DeleteMediaListEntry", "{ deleted }"
		}
		saves = saves || change.Save != nil
		fields = append(fields, fmt.Sprintf("change%d: %s(%s) %s", i, mutation, strings.Join(args, ", "), selection))
	}
	query = "mutation (" + strings.Join(declared, ", ") + ") { " + strings.Join(fields, " ") + " }"
	if saves {
		query += detailedEntryFields
	}
	return query, vars
}

// ChangeEntries makes at most MaxEntryChanges changes in one request, and answers each in turn. It only returns an error, ErrUnauthorised, a *ThrottledError
// or a cancelled ctx's, when nothing was changed.
func (c *Client) ChangeEntries(ctx context.Context, token string, changes []EntryChange) ([]EntryAnswer, error) {
	if len(changes) > MaxEntryChanges {
		return nil, fmt.Errorf("anilist: %d changes exceeds %d", len(changes), MaxEntryChanges)
	}
	for _, change := range changes {
		if change.ID == 0 && (change.Save == nil || change.MediaID == 0) {
			return nil, errors.New("anilist: a change doesn't say which entry it is to")
		}
	}
	q, vars := changeEntriesMutation(changes)
	env, err := c.send(ctx, interactive, token, q, vars)
	answers := make([]EntryAnswer, len(changes))
	var limited *RateLimitedError
	switch {
	case errors.As(err, &limited):
		return nil, &ThrottledError{Until: c.now().Add(limited.RetryAfter)}
	case errors.Is(err, ErrUnauthorised), errors.Is(err, errNotSent), IsThrottled(err):
		return nil, err
	case err != nil:
		return answers, nil
	}
	refusals := map[string]string{}
	for _, e := range env.Errors {
		if e.Status == statusUnauthorized || strings.Contains(strings.ToLower(e.Message), "invalid token") {
			return nil, ErrUnauthorised
		}
		if len(e.Path) > 0 {
			refusals[fmt.Sprint(e.Path[0])] = describeRefusal(e.Message, e.Validation)
		}
	}
	var data map[string]json.RawMessage
	_ = json.Unmarshal(env.Data, &data)
	for i, change := range changes {
		alias := fmt.Sprintf("change%d", i)
		answers[i].Refusal = refusals[alias]
		if answers[i].Refusal == "" {
			answers[i].read(change, data[alias])
		}
	}
	return answers, nil
}

func (a *EntryAnswer) read(change EntryChange, raw json.RawMessage) {
	if change.Save == nil {
		var answer struct{ Deleted bool }
		a.Deleted = json.Unmarshal(raw, &answer) == nil && answer.Deleted
		return
	}
	var entry *rawEntry
	if json.Unmarshal(raw, &entry) != nil {
		return
	}
	if saved, err := entry.parse(true); err == nil {
		a.Saved = saved
	}
}

// describeRefusal adds which fields were refused, when AniList says so in the way it documents.
func describeRefusal(message string, validation json.RawMessage) string {
	var byField map[string][]string
	if json.Unmarshal(validation, &byField) != nil || len(byField) == 0 {
		return message
	}
	var parts []string
	for _, field := range slices.Sorted(maps.Keys(byField)) {
		parts = append(parts, field+": "+strings.Join(byField[field], " "))
	}
	return strings.Join(parts, "; ")
}

// EntriesOf reads the Entries of at most MaxEntryChanges anime from the list of the account the token is for, which must be userID. Anime that aren't on it are
// left out.
func (c *Client) EntriesOf(ctx context.Context, token string, userID int, mediaIDs []int) (map[int]DetailedEntry, error) {
	if len(mediaIDs) > MaxEntryChanges {
		return nil, fmt.Errorf("anilist: %d entries exceeds %d", len(mediaIDs), MaxEntryChanges)
	}
	var data struct {
		Viewer *struct {
			ID int `json:"id"`
		} `json:"Viewer"`
		Page struct {
			MediaList []*rawEntry `json:"mediaList"`
		} `json:"Page"`
	}
	if err := c.readDetailed(ctx, token, someEntriesQuery, map[string]any{"user": userID, "ids": mediaIDs}, &data); err != nil {
		return nil, err
	}
	switch {
	case data.Viewer == nil:
		return nil, ErrUnauthorised
	case data.Viewer.ID != userID:
		return nil, ErrOtherAccount
	case data.Page.MediaList == nil:
		return nil, fmt.Errorf("%w: the entries are missing", ErrUnreadable)
	}
	out := map[int]DetailedEntry{}
	for _, raw := range data.Page.MediaList {
		e, err := raw.parse(true)
		if err != nil {
			return nil, err
		}
		if _, repeated := out[e.MediaID]; repeated || !slices.Contains(mediaIDs, e.MediaID) {
			return nil, fmt.Errorf("%w: it has entries that weren't asked for", ErrUnreadable)
		}
		slices.Sort(e.CustomLists)
		out[e.MediaID] = *e
	}
	return out, nil
}
