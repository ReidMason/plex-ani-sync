package anilist

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	entriesPerChunk = 500
	// maxDetailedEntries is how many IDs AniList can leave out of an answer, so how long a list can be checked for entries not yet read.
	maxDetailedEntries = 10_000

	// POINT_100 is the finest score format, so a score in any other converts to it without loss.
	detailedEntryFields = ` fragment entry on MediaList { id mediaId status score(format: POINT_100) progress repeat priority private hiddenFromStatusLists notes customLists advancedScores startedAt { year month day } completedAt { year month day } createdAt updatedAt media { episodes title { romaji english } } }`
	detailedListFields  = ` MediaListCollection(userName: $name, type: ANIME, chunk: $chunk, perChunk: $perChunk) { hasNextChunk user { id name mediaListOptions { scoreFormat animeList { customLists advancedScoring } } } lists { name isCustomList entries { ...entry } } } }` + detailedEntryFields

	publicDetailedListQuery = `query ($name: String, $chunk: Int, $perChunk: Int) {` + detailedListFields
	ownDetailedListQuery    = `query ($name: String, $chunk: Int, $perChunk: Int) { Viewer { id }` + detailedListFields
	unreadEntriesQuery      = `query ($user: Int, $read: [Int]) { Page(perPage: 50) { mediaList(userId: $user, type: ANIME, mediaId_not_in: $read) { ...entry } } }` + detailedEntryFields
)

var (
	// ErrUnreadable means AniList's answer may not hold the whole list.
	ErrUnreadable = errors.New("anilist: list unreadable")
	// ErrListTooLong means the list has more entries than can be read whole.
	ErrListTooLong = errors.New("anilist: list too long")
	// ErrOtherAccount means the token is for another account than the one asked for.
	ErrOtherAccount = errors.New("anilist: token is for another account")
)

// DetailedList is a whole anime list, with the account it belongs to. Entries are in order of MediaID.
type DetailedList struct {
	UserID      int
	Username    string
	ScoreFormat string
	// CustomLists are the names of the account's custom lists, in its own order.
	CustomLists []string
	// AdvancedScores are the names of the account's advanced scores, in the order they are written in.
	AdvancedScores []string
	Entries        []DetailedEntry
}

// DetailedEntry is everything AniList keeps on one item of a list.
type DetailedEntry struct {
	ID           int
	MediaID      int
	TitleRomaji  string
	TitleEnglish string
	// Episodes is nil while AniList doesn't know the total.
	Episodes *int
	Status   string
	Progress int
	// Score is out of 100 whatever format the account uses; zero is no score.
	Score     float64
	Rewatches int
	Priority  int
	// Private and HiddenFromStatusLists are nil when AniList didn't say, which it must when read with a token.
	Private               *bool
	HiddenFromStatusLists *bool
	Notes                 string
	CustomLists           []string
	AdvancedScores        map[string]float64
	StartedAt             FuzzyDate
	CompletedAt           FuzzyDate
	// CreatedAt and UpdatedAt are Unix times, zero when unknown.
	CreatedAt int64
	UpdatedAt int64
}

// FuzzyDate has nil for each part that isn't known.
type FuzzyDate struct {
	Year  *int `json:"year"`
	Month *int `json:"month"`
	Day   *int `json:"day"`
}

// DetailedList reads a user's whole anime list, or what is public of it without a token. It reads nothing rather than part:
// besides UserList's errors it returns ErrUnauthorised, ErrOtherAccount, ErrListTooLong or ErrUnreadable.
func (c *Client) DetailedList(ctx context.Context, token, username string) (DetailedList, error) {
	out := DetailedList{}
	entries := map[int]*DetailedEntry{}
	for chunk, more := 1, true; more; chunk++ {
		if len(entries) > maxDetailedEntries || chunk > maxDetailedEntries/entriesPerChunk+1 {
			return DetailedList{}, ErrListTooLong
		}
		collection, err := c.detailedChunk(ctx, token, username, chunk)
		if err != nil {
			return DetailedList{}, err
		}
		if err := collection.addTo(entries, token != ""); err != nil {
			return DetailedList{}, err
		}
		if chunk == 1 {
			options := collection.User.MediaListOptions
			out = DetailedList{
				UserID: collection.User.ID, Username: collection.User.Name, ScoreFormat: options.ScoreFormat,
				CustomLists: options.AnimeList.CustomLists, AdvancedScores: options.AnimeList.AdvancedScoring,
			}
		}
		more = *collection.HasNextChunk
	}
	if err := c.addUnreadEntries(ctx, token, out.UserID, entries); err != nil {
		return DetailedList{}, err
	}
	for _, e := range entries {
		slices.Sort(e.CustomLists)
		out.Entries = append(out.Entries, *e)
	}
	slices.SortFunc(out.Entries, func(a, b DetailedEntry) int {
		return cmp.Or(cmp.Compare(a.MediaID, b.MediaID), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

type rawCollection struct {
	HasNextChunk *bool `json:"hasNextChunk"`
	User         *struct {
		ID               int    `json:"id"`
		Name             string `json:"name"`
		MediaListOptions struct {
			ScoreFormat string `json:"scoreFormat"`
			AnimeList   struct {
				CustomLists     []string `json:"customLists"`
				AdvancedScoring []string `json:"advancedScoring"`
			} `json:"animeList"`
		} `json:"mediaListOptions"`
	} `json:"user"`
	Lists []struct {
		Name         string      `json:"name"`
		IsCustomList bool        `json:"isCustomList"`
		Entries      []*rawEntry `json:"entries"`
	} `json:"lists"`
}

func (c *Client) detailedChunk(ctx context.Context, token, username string, chunk int) (*rawCollection, error) {
	q := publicDetailedListQuery
	if token != "" {
		q = ownDetailedListQuery
	}
	var data struct {
		Viewer *struct {
			ID int `json:"id"`
		} `json:"Viewer"`
		Collection *rawCollection `json:"MediaListCollection"`
	}
	if err := c.readDetailed(ctx, token, q, map[string]any{"name": username, "chunk": chunk, "perChunk": entriesPerChunk}, &data); err != nil {
		return nil, err
	}
	if token != "" && data.Viewer == nil {
		return nil, ErrUnauthorised
	}
	got := data.Collection
	if got == nil || got.HasNextChunk == nil || got.Lists == nil || got.User == nil || got.User.ID == 0 || got.User.Name == "" {
		return nil, fmt.Errorf("%w: part of the answer is missing", ErrUnreadable)
	}
	if token != "" && data.Viewer.ID != got.User.ID {
		return nil, ErrOtherAccount
	}
	return got, nil
}

// addTo adds an Entry found in several groups once. Being in a custom list's group counts as being on that list.
func (r *rawCollection) addTo(entries map[int]*DetailedEntry, own bool) error {
	for _, group := range r.Lists {
		if group.Entries == nil {
			return fmt.Errorf("%w: a list has no entries", ErrUnreadable)
		}
		for _, raw := range group.Entries {
			if raw == nil && !own {
				continue
			}
			e, err := raw.parse(own)
			if err != nil {
				return err
			}
			if known, seen := entries[e.ID]; seen {
				e = known
			}
			entries[e.ID] = e
			if group.IsCustomList && !slices.Contains(e.CustomLists, group.Name) {
				e.CustomLists = append(e.CustomLists, group.Name)
			}
		}
	}
	return nil
}

// addUnreadEntries finds what the groups left out, such as an Entry hidden from its status list that is on no custom list.
func (c *Client) addUnreadEntries(ctx context.Context, token string, userID int, entries map[int]*DetailedEntry) error {
	for {
		if len(entries) > maxDetailedEntries {
			return ErrListTooLong
		}
		read := map[int]bool{}
		for _, e := range entries {
			read[e.MediaID] = true
		}
		var data struct {
			Page struct {
				MediaList []*rawEntry `json:"mediaList"`
			} `json:"Page"`
		}
		vars := map[string]any{"user": userID, "read": slices.AppendSeq(make([]int, 0, len(read)), maps.Keys(read))}
		if err := c.readDetailed(ctx, token, unreadEntriesQuery, vars, &data); err != nil {
			return err
		}
		if data.Page.MediaList == nil {
			return fmt.Errorf("%w: the entries left are missing", ErrUnreadable)
		}
		found := false
		for _, raw := range data.Page.MediaList {
			if raw == nil && token == "" {
				continue
			}
			e, err := raw.parse(token != "")
			if err != nil {
				return err
			}
			if read[e.MediaID] {
				return fmt.Errorf("%w: it repeats entries already read", ErrUnreadable)
			}
			entries[e.ID] = e
			found = true
		}
		if !found {
			return nil
		}
	}
}

func (c *Client) readDetailed(ctx context.Context, token, q string, vars map[string]any, into any) error {
	env, err := c.send(ctx, interactive, token, q, vars)
	if err != nil {
		return err
	}
	for _, e := range env.Errors {
		message := strings.ToLower(e.Message)
		switch {
		case e.Status == statusUnauthorized, strings.Contains(message, "invalid token"):
			return ErrUnauthorised
		case e.Status == statusNotFound:
			return ErrUserNotFound
		// AniList also answers 403 while its API is suspended.
		case e.Status == statusForbidden && strings.Contains(message, "private"):
			return ErrPrivateList
		}
	}
	if len(env.Errors) > 0 {
		return fmt.Errorf("%w: %s", ErrUnavailable, env.Errors[0].Message)
	}
	if err := json.Unmarshal(env.Data, into); err != nil {
		return fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	return nil
}

type rawEntry struct {
	ID                    int             `json:"id"`
	MediaID               int             `json:"mediaId"`
	Status                string          `json:"status"`
	Score                 float64         `json:"score"`
	Progress              int             `json:"progress"`
	Repeat                int             `json:"repeat"`
	Priority              int             `json:"priority"`
	Private               *bool           `json:"private"`
	HiddenFromStatusLists *bool           `json:"hiddenFromStatusLists"`
	Notes                 string          `json:"notes"`
	CustomLists           json.RawMessage `json:"customLists"`
	AdvancedScores        json.RawMessage `json:"advancedScores"`
	StartedAt             FuzzyDate       `json:"startedAt"`
	CompletedAt           FuzzyDate       `json:"completedAt"`
	CreatedAt             int64           `json:"createdAt"`
	UpdatedAt             int64           `json:"updatedAt"`
	Media                 struct {
		Episodes *int `json:"episodes"`
		Title    struct {
			Romaji  string `json:"romaji"`
			English string `json:"english"`
		} `json:"title"`
	} `json:"media"`
}

func (r *rawEntry) parse(own bool) (*DetailedEntry, error) {
	if r == nil || r.ID == 0 || r.MediaID == 0 || r.Status == "" || own && (r.Private == nil || r.HiddenFromStatusLists == nil) {
		return nil, fmt.Errorf("%w: part of an entry is missing", ErrUnreadable)
	}
	onLists, err := namedValues[bool](r.CustomLists)
	if err != nil {
		return nil, fmt.Errorf("%w: custom lists: %w", ErrUnreadable, err)
	}
	scores, err := namedValues[float64](r.AdvancedScores)
	if err != nil {
		return nil, fmt.Errorf("%w: advanced scores: %w", ErrUnreadable, err)
	}
	maps.DeleteFunc(onLists, func(_ string, on bool) bool { return !on })
	return &DetailedEntry{
		ID: r.ID, MediaID: r.MediaID, TitleRomaji: r.Media.Title.Romaji, TitleEnglish: r.Media.Title.English, Episodes: r.Media.Episodes,
		Status: r.Status, Progress: r.Progress, Score: r.Score, Rewatches: r.Repeat, Priority: r.Priority,
		Private: r.Private, HiddenFromStatusLists: r.HiddenFromStatusLists, Notes: r.Notes,
		CustomLists: slices.Collect(maps.Keys(onLists)), AdvancedScores: scores,
		StartedAt: r.StartedAt, CompletedAt: r.CompletedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}, nil
}

// namedValues reads a map that may come as null or an empty array when it has nothing in it.
func namedValues[T any](raw json.RawMessage) (map[string]T, error) {
	var empty []struct{}
	if bytes.HasPrefix(raw, []byte("[")) && json.Unmarshal(raw, &empty) == nil && len(empty) == 0 || len(raw) == 0 {
		return nil, nil
	}
	var out map[string]T
	err := json.Unmarshal(raw, &out)
	return out, err
}
