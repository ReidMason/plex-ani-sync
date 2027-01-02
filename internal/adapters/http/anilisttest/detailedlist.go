package anilisttest

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const entriesPerPage = 50

// The behaviour in this file is built from AniList's public schema and docs. None of it was recorded from a real account.

// EntryDetails is everything on an Entry besides its status and progress. Score is out of 100.
type EntryDetails struct {
	ID                     int
	Score                  float64
	Rewatches              int
	Priority               int
	Private                bool
	HiddenFromStatusLists  bool
	Notes                  string
	CustomLists            []string
	AdvancedScores         map[string]float64
	StartedAt, CompletedAt FuzzyDate
	CreatedAt, UpdatedAt   int64
}

// FuzzyDate has nil for each part that isn't known.
type FuzzyDate struct {
	Year  *int `json:"year"`
	Month *int `json:"month"`
	Day   *int `json:"day"`
}

type account struct {
	id             int
	scoreFormat    string
	customLists    []string
	advancedScores []string
}

func (h *Host) accountLocked(username string) *account {
	a, ok := h.accounts[username]
	if !ok {
		a = &account{id: 5000 + len(h.accounts), scoreFormat: "POINT_10"}
		h.accounts[username] = a
	}
	return a
}

// SetCustomLists names the custom lists on username's account.
func (h *Host) SetCustomLists(username string, names ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.accountLocked(username).customLists = names
}

// UserID is the ID AniList knows username by.
func (h *Host) UserID(username string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.accountLocked(username).id
}

// RenameTokensTo makes the tokens already issued belong to username.
func (h *Host) RenameTokensTo(username string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for token := range h.tokens {
		h.tokens[token] = username
	}
}

func (h *Host) serveDetailedList(w http.ResponseWriter, r *http.Request, raw []byte) {
	var body struct {
		Variables struct {
			Name     string `json:"name"`
			Chunk    int    `json:"chunk"`
			PerChunk int    `json:"perChunk"`
			User     int    `json:"user"`
			Read     []int  `json:"read"`
		} `json:"variables"`
	}
	_ = json.Unmarshal(raw, &body)
	v := body.Variables
	h.mu.Lock()
	h.requests++
	h.listPulls++
	hold, arrived, holdOnly := h.hold, h.arrived, h.holdOnly
	h.mu.Unlock()
	if hold != nil && v.Name != "" && (len(holdOnly) == 0 || slices.Contains(holdOnly, v.Name)) {
		arrived <- struct{}{}
		<-hold
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.status != 0 {
		if h.retry != "" {
			w.Header().Set("Retry-After", h.retry)
		}
		http.Error(w, "failing", h.status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]any{{"message": message, "status": status}}, "data": nil})
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	viewer, known := h.tokens[token]
	if token != "" && (!known || h.rejectTokens) {
		fail(http.StatusUnauthorized, "Invalid token")
		return
	}
	if v.Name == "" {
		for name, a := range h.accounts {
			if a.id == v.User {
				v.Name = name
			}
		}
	}
	list, exists := h.lists[v.Name]
	switch {
	case !exists && !h.private[v.Name]:
		fail(http.StatusNotFound, "User not found")
		return
	case h.private[v.Name] && viewer != v.Name:
		fail(http.StatusForbidden, "Private User")
		return
	}
	var visible []ListEntry
	for _, e := range list {
		if e.Details == nil || !e.Details.Private || viewer == v.Name {
			visible = append(visible, e)
		}
	}
	if v.User != 0 {
		rest := []map[string]any{}
		for _, e := range visible {
			if !slices.Contains(v.Read, e.MediaID) && len(rest) < entriesPerPage {
				rest = append(rest, h.detailedEntryLocked(v.Name, e, viewer == v.Name))
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"Page": map[string]any{"mediaList": rest}}})
		return
	}
	a := h.accountLocked(v.Name)
	from := min((v.Chunk-1)*v.PerChunk, len(visible))
	to := min(from+v.PerChunk, len(visible))
	data := map[string]any{"MediaListCollection": map[string]any{
		"hasNextChunk": to < len(visible),
		"user":         map[string]any{"id": a.id, "name": v.Name, "mediaListOptions": map[string]any{"scoreFormat": a.scoreFormat, "animeList": map[string]any{"customLists": a.customLists, "advancedScoring": a.advancedScores}}},
		"lists":        h.groupsLocked(v.Name, visible[from:to], viewer == v.Name),
	}}
	if strings.Contains(string(raw), "Viewer") {
		data["Viewer"] = map[string]any{"id": h.accountLocked(viewer).id}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

func (h *Host) groupsLocked(username string, entries []ListEntry, owner bool) []map[string]any {
	groups := []map[string]any{}
	add := func(name string, custom bool, in func(ListEntry) bool) {
		var members []map[string]any
		for _, e := range entries {
			if in(e) {
				members = append(members, h.detailedEntryLocked(username, e, owner))
			}
		}
		if members != nil {
			groups = append(groups, map[string]any{"name": name, "isCustomList": custom, "entries": members})
		}
	}
	for _, status := range []string{"CURRENT", "PLANNING", "COMPLETED", "DROPPED", "PAUSED", "REPEATING"} {
		add(status, false, func(e ListEntry) bool {
			return e.Status == status && (e.Details == nil || !e.Details.HiddenFromStatusLists)
		})
	}
	for _, name := range h.accountLocked(username).customLists {
		add(name, true, func(e ListEntry) bool { return e.Details != nil && slices.Contains(e.Details.CustomLists, name) })
	}
	return groups
}

func (h *Host) detailedEntryLocked(username string, e ListEntry, owner bool) map[string]any {
	d := EntryDetails{}
	if e.Details != nil {
		d = *e.Details
	}
	if d.ID == 0 {
		d.ID = 900_000 + e.MediaID
	}
	var notes any
	if owner && d.Notes != "" {
		notes = d.Notes
	}
	customLists := map[string]bool{}
	for _, name := range h.accountLocked(username).customLists {
		customLists[name] = slices.Contains(d.CustomLists, name)
	}
	title := Title{Romaji: "Anime " + strconv.Itoa(e.MediaID)}
	if m, ok := h.media[e.MediaID]; ok {
		title = m.Title
	}
	return map[string]any{
		"id": d.ID, "mediaId": e.MediaID, "status": e.Status, "score": d.Score, "progress": e.Progress, "repeat": d.Rewatches, "priority": d.Priority,
		"private": d.Private, "hiddenFromStatusLists": d.HiddenFromStatusLists, "notes": notes, "customLists": customLists, "advancedScores": d.AdvancedScores,
		"startedAt": d.StartedAt, "completedAt": d.CompletedAt, "createdAt": d.CreatedAt, "updatedAt": d.UpdatedAt,
		"media": map[string]any{"episodes": e.Episodes, "title": title},
	}
}

// RemoveUser makes username unknown.
func (h *Host) RemoveUser(username string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.lists, username)
	delete(h.private, username)
}
