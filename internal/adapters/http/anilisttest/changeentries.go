package anilisttest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The behaviour in this file is built from AniList's public schema and docs. None of it was recorded from a real account. In particular it is a guess that empty
// values clear a field, and that a custom list that doesn't exist is ignored.

// entryChanges is how a test makes changes to whole Entries go wrong, and what was asked for.
type entryChanges struct {
	log           []string
	alter         func(*ListEntry)
	ignoreDeletes bool
	claimDeletes  bool
	loseAnswers   bool
	beforeRead    func()
	added         int
	now           func() time.Time
}

// SetClock says when Entries are created.
func (h *Host) SetClock(now func() time.Time) {
	h.configureChanges(func(c *entryChanges) { c.now = now })
}

// AlterWhatIsSaved makes AniList save something else than it was asked to.
func (h *Host) AlterWhatIsSaved(alter func(*ListEntry)) {
	h.configureChanges(func(c *entryChanges) { c.alter = alter })
}

// IgnoreDeletions makes Entries stay when they are deleted, while AniList claims that they are gone or not.
func (h *Host) IgnoreDeletions(claimGone bool) {
	h.configureChanges(func(c *entryChanges) { c.ignoreDeletes, c.claimDeletes = true, claimGone })
}

// LoseAnswersToChanges makes AniList change Entries without answering.
func (h *Host) LoseAnswersToChanges() {
	h.configureChanges(func(c *entryChanges) { c.loseAnswers = true })
}

// BeforeEntriesAreRead runs do once, just before chosen Entries are next read.
func (h *Host) BeforeEntriesAreRead(do func()) {
	h.configureChanges(func(c *entryChanges) { c.beforeRead = do })
}

// ChangesToEntries lists each change asked for, such as "save 900010", "add 20" or "delete 900010", by the Entry's own ID or the media ID to add.
func (h *Host) ChangesToEntries() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.changes.log)
}

// WriteQueries has the GraphQL of every request that tried to change data.
func (h *Host) WriteQueries() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.writeQueries)
}

// SetAdvancedScores names the advanced scores on username's account.
func (h *Host) SetAdvancedScores(username string, names ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.accountLocked(username).advancedScores = names
}

func (h *Host) configureChanges(edit func(*entryChanges)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	edit(&h.changes)
}

func entryID(e ListEntry) int {
	if e.Details == nil || e.Details.ID == 0 {
		return 900_000 + e.MediaID
	}
	return e.Details.ID
}

func answerError(w http.ResponseWriter, status int, message string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]any{{"message": message, "status": status}}, "data": nil})
}

func (h *Host) serveSomeEntries(w http.ResponseWriter, r *http.Request, raw []byte) {
	var body struct {
		Variables struct {
			User int   `json:"user"`
			IDs  []int `json:"ids"`
		} `json:"variables"`
	}
	_ = json.Unmarshal(raw, &body)
	h.mu.Lock()
	h.requests++
	before := h.changes.beforeRead
	h.changes.beforeRead = nil
	h.mu.Unlock()
	if before != nil {
		before()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	viewer, known := h.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	switch {
	case h.status != 0:
		if h.retry != "" {
			w.Header().Set("Retry-After", h.retry)
		}
		http.Error(w, "failing", h.status)
		return
	case !known || h.rejectTokens:
		answerError(w, http.StatusUnauthorized, "Invalid token")
		return
	}
	entries := []map[string]any{}
	for name, a := range h.accounts {
		for _, e := range h.lists[name] {
			if a.id == body.Variables.User && slices.Contains(body.Variables.IDs, e.MediaID) {
				entries = append(entries, h.detailedEntryLocked(name, e, viewer == name))
			}
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"Viewer": map[string]any{"id": h.accountLocked(viewer).id}, "Page": map[string]any{"mediaList": entries}}})
}

var changeInQuery = regexp.MustCompile(`change(\d+): (Save|Delete)MediaListEntry`)

func (h *Host) serveEntryChanges(w http.ResponseWriter, r *http.Request, query string, vars map[string]json.RawMessage) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	h.mu.Lock()
	hold, arrived := h.writeHold, h.writeArrived
	h.mu.Unlock()
	if hold != nil {
		arrived <- struct{}{}
		<-hold
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests++
	h.writes++
	h.writeQueries = append(h.writeQueries, query)
	h.writeTokens = append(h.writeTokens, token)
	username, known := h.tokens[token]
	switch {
	case !known || h.rejectTokens:
		answerError(w, http.StatusUnauthorized, "Invalid token")
		return
	case h.throttling && h.writes > h.throttleAfter:
		w.Header().Set("Retry-After", strconv.Itoa(h.throttleSeconds))
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	case h.status != 0:
		http.Error(w, "failing", h.status)
		return
	}
	data := map[string]any{}
	errs := []map[string]any{}
	for _, match := range changeInQuery.FindAllStringSubmatch(query, -1) {
		alias := "change" + match[1]
		answer, problem := h.changeEntryLocked(username, match[2] == "Delete", func(name string, into any) bool {
			value, sent := vars[name+match[1]]
			if sent {
				_ = json.Unmarshal(value, into)
			}
			return sent
		})
		data[alias] = answer
		if problem != "" {
			data[alias] = nil
			errs = append(errs, map[string]any{"message": problem, "status": http.StatusBadRequest, "path": []string{alias}})
		}
	}
	if h.changes.loseAnswers {
		http.Error(w, "lost", http.StatusBadGateway)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "errors": errs})
}

func (h *Host) changeEntryLocked(username string, remove bool, arg func(name string, into any) bool) (answer any, problem string) {
	var id, mediaID int
	arg("id", &id)
	arg("mediaId", &mediaID)
	list := h.lists[username]
	at := slices.IndexFunc(list, func(e ListEntry) bool { return id != 0 && entryID(e) == id || mediaID != 0 && e.MediaID == mediaID })
	switch {
	case remove:
		h.changes.log = append(h.changes.log, fmt.Sprintf("delete %d", id))
	case id != 0:
		h.changes.log = append(h.changes.log, fmt.Sprintf("save %d", id))
	default:
		h.changes.log = append(h.changes.log, fmt.Sprintf("add %d", mediaID))
	}
	if at < 0 && id != 0 {
		return nil, "Not Found."
	}
	if at >= 0 {
		mediaID = list[at].MediaID
	}
	if message, fails := h.saveFailures[mediaID]; fails && message != "" {
		return nil, message
	}
	if remove {
		if h.changes.ignoreDeletes {
			return map[string]any{"deleted": h.changes.claimDeletes}, ""
		}
		h.lists[username] = slices.Delete(slices.Clone(list), at, at+1)
		return map[string]any{"deleted": true}, ""
	}
	if at < 0 {
		h.changes.added++
		details := &EntryDetails{ID: 800_000 + h.changes.added}
		if h.changes.now != nil {
			details.CreatedAt = h.changes.now().Unix()
		}
		list = append(slices.Clone(list), ListEntry{MediaID: mediaID, Status: "CURRENT", Details: details})
		at = len(list) - 1
	}
	entry := list[at]
	details := EntryDetails{ID: entryID(entry)}
	if entry.Details != nil {
		details = *entry.Details
		details.ID = entryID(entry)
	}
	arg("status", &entry.Status)
	arg("progress", &entry.Progress)
	arg("scoreRaw", &details.Score)
	arg("repeat", &details.Rewatches)
	arg("priority", &details.Priority)
	arg("private", &details.Private)
	arg("hiddenFromStatusLists", &details.HiddenFromStatusLists)
	arg("notes", &details.Notes)
	arg("startedAt", &details.StartedAt)
	arg("completedAt", &details.CompletedAt)
	account := h.accountLocked(username)
	var lists []string
	if arg("customLists", &lists) {
		details.CustomLists = slices.DeleteFunc(lists, func(name string) bool { return !slices.Contains(account.customLists, name) })
	}
	var scores []float64
	if arg("advancedScores", &scores) {
		details.AdvancedScores = map[string]float64{}
		for i, name := range account.advancedScores[:min(len(scores), len(account.advancedScores))] {
			details.AdvancedScores[name] = scores[i]
		}
	}
	entry.Details = &details
	if h.changes.alter != nil {
		h.changes.alter(&entry)
	}
	updated := slices.Clone(list)
	updated[at] = entry
	h.lists[username] = updated
	return h.detailedEntryLocked(username, entry, true), ""
}
