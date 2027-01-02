package plextest

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
)

const firstAccountID = 5001

type pin struct {
	id    int64
	code  string
	token string
}

type TV struct {
	URL string

	mu        sync.Mutex
	pins      map[int64]*pin
	usernames map[string]string
	// accountIDs are by token. Tokens issued for the same username are of one account.
	accountIDs map[string]int64
	clientIDs  []string
	nextID     int64
	down       bool
	lookups    int
	resources  map[string][]Resource
}

// Connection is one address plex.tv lists for a server.
type Connection struct {
	URI   string
	Local bool
	Relay bool
	// HTTPS connections are only listed when the request asks for includeHttps=1, as plex.tv does.
	HTTPS bool
}

// Resource is a Plex server on an account, owned by it or shared with it.
type Resource struct {
	ID          string
	Name        string
	Owned       bool
	Connections []Connection
}

func New(t *testing.T) *TV {
	t.Helper()
	tv := &TV{pins: map[int64]*pin{}, usernames: map[string]string{}, accountIDs: map[string]int64{}, resources: map[string][]Resource{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v2/pins", tv.createPIN)
	mux.HandleFunc("GET /api/v2/pins/{id}", tv.getPIN)
	mux.HandleFunc("GET /api/v2/user", tv.user)
	mux.HandleFunc("GET /api/v2/resources", tv.listResources)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tv.mu.Lock()
		down := tv.down
		if id := r.Header.Get("X-Plex-Client-Identifier"); id != "" {
			tv.clientIDs = append(tv.clientIDs, id)
		}
		tv.mu.Unlock()
		if down {
			http.Error(w, "plex.tv is down", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	tv.URL = srv.URL
	return tv
}

// Approve simulates the user approving the PIN at plex.tv, issuing token for username.
func (tv *TV) Approve(code, token, username string) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	for _, p := range tv.pins {
		if p.code == code {
			p.token = token
		}
	}
	tv.identify(token, username)
	tv.usernames[token] = username
}

func (tv *TV) identify(token, username string) {
	if tv.accountIDs[token] != 0 {
		return
	}
	for other, name := range tv.usernames {
		if name == username {
			tv.accountIDs[token] = tv.accountIDs[other]
			return
		}
	}
	tv.accountIDs[token] = firstAccountID + int64(len(tv.accountIDs))
}

// SetUsername renames the account holding token.
func (tv *TV) SetUsername(token, username string) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	tv.usernames[token] = username
}

func (tv *TV) RevokeToken(token string) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	delete(tv.usernames, token)
}

// SetServers sets the servers plex.tv lists for the account holding token.
func (tv *TV) SetServers(token string, servers ...Resource) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	tv.resources[token] = servers
}

func (tv *TV) SetDown(down bool) {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	tv.down = down
}

// UserLookups counts how many times the signed-in user's profile was requested.
func (tv *TV) UserLookups() int {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	return tv.lookups
}

func (tv *TV) ClientIdentifiers() []string {
	tv.mu.Lock()
	defer tv.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, id := range tv.clientIDs {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (tv *TV) createPIN(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Plex-Client-Identifier") == "" {
		http.Error(w, "missing client identifier", http.StatusBadRequest)
		return
	}
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	tv.mu.Lock()
	tv.nextID++
	p := &pin{id: tv.nextID, code: hex.EncodeToString(buf)}
	tv.pins[p.id] = p
	tv.mu.Unlock()
	writeJSON(w, map[string]any{"id": p.id, "code": p.code, "authToken": nil})
}

func (tv *TV) getPIN(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	tv.mu.Lock()
	p, ok := tv.pins[id]
	var token string
	if ok {
		token = p.token
	}
	tv.mu.Unlock()
	if !ok || p.code != r.URL.Query().Get("code") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var authToken any
	if token != "" {
		authToken = token
	}
	writeJSON(w, map[string]any{"id": p.id, "code": p.code, "authToken": authToken})
}

func (tv *TV) user(w http.ResponseWriter, r *http.Request) {
	tv.mu.Lock()
	tv.lookups++
	token := r.Header.Get("X-Plex-Token")
	username, ok := tv.usernames[token]
	id := tv.accountIDs[token]
	tv.mu.Unlock()
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	writeJSON(w, map[string]any{"id": id, "username": username})
}

func (tv *TV) listResources(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Plex-Token")
	tv.mu.Lock()
	_, ok := tv.usernames[token]
	servers := tv.resources[token]
	tv.mu.Unlock()
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	out := []map[string]any{}
	for _, s := range servers {
		conns := []map[string]any{}
		for _, c := range s.Connections {
			if c.HTTPS && r.URL.Query().Get("includeHttps") != "1" {
				continue
			}
			conns = append(conns, map[string]any{"uri": c.URI, "local": c.Local, "relay": c.Relay})
		}
		out = append(out, map[string]any{"clientIdentifier": s.ID, "name": s.Name, "provides": "server", "owned": s.Owned, "connections": conns})
	}
	out = append(out, map[string]any{"name": "Living room TV", "provides": "client,player", "owned": true, "connections": []map[string]any{{"uri": "http://192.0.2.9:32500", "local": true}}})
	writeJSON(w, out)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
