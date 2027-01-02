package anilisttest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

const (
	ClientID     = "anilist-client"
	ClientSecret = "anilist-secret"
)

type Title struct {
	Romaji  string `json:"romaji,omitempty"`
	English string `json:"english,omitempty"`
}

type Media struct {
	ID       int   `json:"id"`
	Episodes *int  `json:"episodes"`
	Title    Title `json:"title"`
}

type ListEntry struct {
	MediaID  int
	Status   string
	Progress int
	Episodes *int
	// Details is nil for an Entry with nothing else saved on it.
	Details *EntryDetails
}

type Host struct {
	URL string

	accounts map[string]*account

	mu        sync.Mutex
	media     map[int]Media
	lists     map[string][]ListEntry
	private   map[string]bool
	status    int
	retry     string
	requests  int
	listPulls int
	writes    int
	hold      chan struct{}
	holdOnly  []string
	arrived   chan struct{}

	writeHold    chan struct{}
	writeArrived chan struct{}

	saveFailures    map[int]string
	throttling      bool
	throttleAfter   int
	throttleSeconds int
	writeSizes      []int
	writeTokens     []string
	writeQueries    []string
	changes         entryChanges

	approver     string
	deny         bool
	failExchange bool
	rejectTokens bool
	codes        map[string]string
	tokens       map[string]string
	issued       []string
}

func New(t *testing.T) *Host {
	t.Helper()
	h := &Host{accounts: map[string]*account{}, media: map[int]Media{}, lists: map[string][]ListEntry{}, private: map[string]bool{}, codes: map[string]string{}, tokens: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/authorize", h.authorize)
	mux.HandleFunc("POST /oauth/token", h.token)
	mux.HandleFunc("/", h.serve)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.URL = srv.URL
	return h
}

// OAuthURL is the base URL of the fake's OAuth endpoints.
func (h *Host) OAuthURL() string { return h.URL + "/oauth" }

// ApproveAs makes the AniList account that approves authorisation requests username.
func (h *Host) ApproveAs(username string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.approver = username
	h.deny = false
}

// DenyAuthorisation makes the User deny authorisation requests.
func (h *Host) DenyAuthorisation() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.deny = true
}

// FailTokenExchange makes the token endpoint reject every code.
func (h *Host) FailTokenExchange() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failExchange = true
}

// RejectTokens makes every authorised request fail with 401, as after a revoked or rotated client.
func (h *Host) RejectTokens() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.rejectTokens = true
}

// IssuedTokens lists every access token the fake has handed out.
func (h *Host) IssuedTokens() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.issued...)
}

func (h *Host) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if q.Get("client_id") != ClientID || q.Get("response_type") != "code" || err != nil || redirect.Host == "" {
		http.Error(w, "invalid_request", http.StatusBadRequest)
		return
	}
	h.mu.Lock()
	deny, approver := h.deny, h.approver
	var code string
	if !deny {
		code = fmt.Sprintf("code-%d", len(h.codes)+1)
		h.codes[code] = approver
	}
	h.mu.Unlock()
	out := redirect.Query()
	out.Set("state", q.Get("state"))
	if deny {
		out.Set("error", "access_denied")
	} else {
		out.Set("code", code)
	}
	redirect.RawQuery = out.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (h *Host) token(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GrantType    string `json:"grant_type"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		RedirectURI  string `json:"redirect_uri"`
		Code         string `json:"code"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	h.mu.Lock()
	defer h.mu.Unlock()
	account, known := h.codes[body.Code]
	delete(h.codes, body.Code)
	if h.failExchange || !known || body.GrantType != "authorization_code" || body.ClientID != ClientID || body.ClientSecret != ClientSecret || body.RedirectURI == "" {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
		return
	}
	token := fmt.Sprintf("anilist-access-token-%d", len(h.issued)+1)
	h.tokens[token] = account
	h.issued = append(h.issued, token)
	_ = json.NewEncoder(w).Encode(map[string]any{"token_type": "Bearer", "expires_in": 31536000, "access_token": token})
}

func (h *Host) serveViewer(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	h.mu.Lock()
	h.requests++
	name, ok := h.tokens[token]
	rejected := h.rejectTokens
	h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if !ok || rejected {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]any{{"message": "Invalid token", "status": 401}}, "data": map[string]any{"Viewer": nil}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"Viewer": map[string]any{"name": name}}})
}

func (h *Host) Set(m Media) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.media[m.ID] = m
}

// SetUserList makes username a public user with the given list.
func (h *Host) SetUserList(username string, entries ...ListEntry) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lists[username] = entries
	delete(h.private, username)
}

// SetPrivateUser makes username a user whose list can't be read.
func (h *Host) SetPrivateUser(username string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.private[username] = true
}

func (h *Host) FailWith(status int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status = status
	h.retry = ""
}

// FailWithRetryAfter makes every request fail with status and a Retry-After header of seconds.
func (h *Host) FailWithRetryAfter(status, seconds int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.status = status
	h.retry = strconv.Itoa(seconds)
}

// HoldUserLists makes user list requests, only for usernames when given, block once they arrive until release is called; arrived receives one value per held request.
func (h *Host) HoldUserLists(usernames ...string) (arrived <-chan struct{}, release func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holdOnly = usernames
	h.hold = make(chan struct{})
	h.arrived = make(chan struct{}, 16)
	var once sync.Once
	hold := h.hold
	return h.arrived, func() { once.Do(func() { close(hold) }) }
}

// HoldWrites makes write requests block once they arrive, until release is called; arrived receives one value per held request.
func (h *Host) HoldWrites() (arrived <-chan struct{}, release func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writeHold = make(chan struct{})
	h.writeArrived = make(chan struct{}, 16)
	var once sync.Once
	hold := h.writeHold
	return h.writeArrived, func() { once.Do(func() { close(hold) }) }
}

// Writes counts requests that tried to change data on AniList.
func (h *Host) Writes() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.writes
}

// ListPulls counts requests for a user's list, as opposed to media lookups.
func (h *Host) ListPulls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listPulls
}

func (h *Host) Requests() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.requests
}

// List returns the entries on username's list as AniList currently holds them.
func (h *Host) List(username string) []ListEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]ListEntry(nil), h.lists[username]...)
}

// FailSaving makes saving the entry for mediaID fail with message while the rest of its request succeeds.
func (h *Host) FailSaving(mediaID int, message string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.saveFailures == nil {
		h.saveFailures = map[int]string{}
	}
	h.saveFailures[mediaID] = message
}

// ThrottleWritesAfter lets n write requests through, then answers every later one with 429 and a Retry-After of seconds.
func (h *Host) ThrottleWritesAfter(n, seconds int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.throttleAfter = n
	h.throttleSeconds = seconds
	h.throttling = true
}

// WriteSizes lists how many entries each write request tried to save, in arrival order.
func (h *Host) WriteSizes() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]int(nil), h.writeSizes...)
}

// WriteTokens lists the bearer token of each write request, in arrival order.
func (h *Host) WriteTokens() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.writeTokens...)
}

func (h *Host) serveWrite(w http.ResponseWriter, r *http.Request, vars map[string]json.RawMessage) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	h.mu.Lock()
	h.requests++
	h.writes++
	account, ok := h.tokens[token]
	rejected := h.rejectTokens
	throttled := h.throttling && h.writes > h.throttleAfter
	seconds := h.throttleSeconds
	failStatus := h.status
	hold, arrived := h.writeHold, h.writeArrived
	h.mu.Unlock()
	if hold != nil {
		arrived <- struct{}{}
		<-hold
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case !ok || rejected:
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]any{{"message": "Invalid token", "status": 401}}})
		return
	case throttled:
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	case failStatus != 0:
		http.Error(w, "failing", failStatus)
		return
	}
	data := map[string]any{}
	var errs []map[string]any
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writeTokens = append(h.writeTokens, token)
	size := 0
	for i := 0; ; i++ {
		rawID, found := vars[fmt.Sprintf("id%d", i)]
		if !found {
			break
		}
		size++
		alias := fmt.Sprintf("m%d", i)
		var entry ListEntry
		_ = json.Unmarshal(rawID, &entry.MediaID)
		_ = json.Unmarshal(vars[fmt.Sprintf("status%d", i)], &entry.Status)
		_ = json.Unmarshal(vars[fmt.Sprintf("progress%d", i)], &entry.Progress)
		if message, fails := h.saveFailures[entry.MediaID]; fails {
			data[alias] = nil
			errs = append(errs, map[string]any{"message": message, "status": 400, "path": []string{alias}})
			continue
		}
		h.save(account, entry)
		data[alias] = map[string]any{"id": entry.MediaID}
	}
	h.writeSizes = append(h.writeSizes, size)
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "errors": errs})
}

func (h *Host) save(account string, entry ListEntry) {
	list := h.lists[account]
	for i := range list {
		if list[i].MediaID == entry.MediaID {
			entry.Episodes, entry.Details = list[i].Episodes, list[i].Details
			list[i] = entry
			return
		}
	}
	h.lists[account] = append(list, entry)
}

func (h *Host) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		Query     string `json:"query"`
		Variables struct {
			IDs  []int   `json:"ids"`
			Name *string `json:"name"`
		} `json:"variables"`
	}
	_ = json.Unmarshal(raw, &body)
	if strings.Contains(body.Query, "mediaListOptions") || strings.Contains(body.Query, "mediaId_not_in") {
		h.serveDetailedList(w, r, raw)
		return
	}
	if strings.Contains(body.Query, "mediaId_in") {
		h.serveSomeEntries(w, r, raw)
		return
	}
	if strings.Contains(body.Query, "Viewer") {
		h.serveViewer(w, r)
		return
	}
	if strings.Contains(strings.ToLower(body.Query), "mutation") {
		var all struct {
			Variables map[string]json.RawMessage `json:"variables"`
		}
		_ = json.Unmarshal(raw, &all)
		if strings.Contains(body.Query, "change0:") {
			h.serveEntryChanges(w, r, body.Query, all.Variables)
			return
		}
		h.mu.Lock()
		h.writeQueries = append(h.writeQueries, body.Query)
		h.mu.Unlock()
		h.serveWrite(w, r, all.Variables)
		return
	}
	h.mu.Lock()
	h.requests++
	if body.Variables.Name != nil {
		h.listPulls++
	}
	hold, arrived, holdOnly := h.hold, h.arrived, h.holdOnly
	status, retry := h.status, h.retry
	found := []Media{}
	for _, id := range body.Variables.IDs {
		if m, ok := h.media[id]; ok {
			found = append(found, m)
		}
	}
	name := body.Variables.Name
	var list []ListEntry
	var known, private bool
	if name != nil {
		list, known = h.lists[*name]
		private = h.private[*name]
	}
	h.mu.Unlock()
	if hold != nil && name != nil && (len(holdOnly) == 0 || slices.Contains(holdOnly, *name)) {
		arrived <- struct{}{}
		<-hold
	}
	if status != 0 {
		if retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		http.Error(w, "failing", status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if name != nil {
		h.serveUserList(w, list, known, private)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"Page": map[string]any{"media": found}}})
}

func (h *Host) serveUserList(w http.ResponseWriter, list []ListEntry, known, private bool) {
	failure := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]any{{"message": message, "status": status}}, "data": map[string]any{"MediaListCollection": nil}})
	}
	switch {
	case private:
		failure(http.StatusForbidden, "Private User")
		return
	case !known:
		failure(http.StatusNotFound, "User not found")
		return
	}
	entries := make([]map[string]any, 0, len(list))
	for _, e := range list {
		entries = append(entries, map[string]any{"status": e.Status, "progress": e.Progress, "media": map[string]any{"id": e.MediaID, "episodes": e.Episodes}})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"MediaListCollection": map[string]any{"lists": []map[string]any{{"entries": entries}}}}})
}
