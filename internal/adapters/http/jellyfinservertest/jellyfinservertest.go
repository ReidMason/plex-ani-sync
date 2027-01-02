// Package jellyfinservertest is an in-process fake Jellyfin server.
package jellyfinservertest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

type Server struct {
	URL string

	id              string
	mu              sync.Mutex
	version         string
	setupUnfinished bool
	down            bool
	users           map[string]user
	sessions        map[string]Session
	issued          []string
	requests        []Request
	garbled         bool
	losing          bool
	hidesVersions   bool
	libraries       []*library
	quickConnectOff bool
	codes           int
	quickConnects   map[string]*quickConnect
	keepsSessions   bool
	held            *heldResponses
	failingMarks    map[string]bool
	refusedMarks    []string
	onMark          func()

	goesDownOnMark, carriesOutLastMark bool
}

type heldResponses struct {
	path     string
	computed chan struct{}
	release  chan struct{}
}

// Jellyfin issues the token on approval, so every exchange returns that one, even once revoked.
type quickConnect struct {
	code, deviceID, userID, userName, token string
}

type user struct{ id, password string }

// Session is a sign-in that still works.
type Session struct {
	DeviceID string
	UserID   string
}

// Request is one the server received.
type Request struct {
	Method string
	URL    string
	Header http.Header
	Body   string
}

// New starts a fake Jellyfin 12.4.0 server without users.
func New(t *testing.T) *Server { return NewAt(t, "") }

// NewTLS starts one that only answers over https.
func NewTLS(t *testing.T) *Server { return start(t, "", httptest.NewTLSServer) }

// NewAt starts one that only answers below a sub-path, such as "/jellyfin".
func NewAt(t *testing.T, subPath string) *Server { return start(t, subPath, httptest.NewServer) }

func start(t *testing.T, subPath string, serve func(http.Handler) *httptest.Server) *Server {
	t.Helper()
	s := &Server{version: "12.4.0", users: map[string]user{}, sessions: map[string]Session{}, quickConnects: map[string]*quickConnect{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /System/Info/Public", s.publicInfo)
	mux.HandleFunc("POST /Users/AuthenticateByName", s.signIn)
	mux.HandleFunc("POST /Sessions/Logout", s.signOut)
	mux.HandleFunc("GET /Users/Me", s.currentUser)
	mux.HandleFunc("GET /UserViews", s.asUser(s.userViews))
	mux.HandleFunc("GET /Items", s.asUser(s.items))
	mux.HandleFunc("POST "+markPath+"{item}", s.asUser(s.markPlayed))
	mux.HandleFunc("DELETE "+markPath+"{item}", s.asUser(s.markUnplayed))
	mux.HandleFunc("GET /QuickConnect/Enabled", s.quickConnectEnabled)
	mux.HandleFunc("POST /QuickConnect/Initiate", s.startQuickConnect)
	mux.HandleFunc("GET /QuickConnect/Connect", s.pollQuickConnect)
	mux.HandleFunc("POST /Users/AuthenticateWithQuickConnect", s.signInWithQuickConnect)
	srv := serve(s.record(http.StripPrefix(subPath, mux)))
	t.Cleanup(srv.Close)
	s.URL = srv.URL + subPath
	s.id = "server-" + srv.Listener.Addr().String()
	return s
}

func (s *Server) AddUser(name, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[name] = user{id: fmt.Sprintf("jellyfin-user-%d", len(s.users)+1), password: password}
}

// AddUserWithID adds one with an ID from a recording.
func (s *Server) AddUserWithID(name, password, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[name] = user{id: id, password: password}
}

// SetID changes the server's own ID, as when another server takes over its address.
func (s *Server) SetID(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.id = id
}

func (s *Server) SetVersion(version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version = version
}

// SetSetupUnfinished makes the server answer as it does before its first-run setup is completed.
func (s *Server) SetSetupUnfinished() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setupUnfinished = true
}

// SetDown drops every connection without a response until called with false.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// SetQuickConnectOff makes the server refuse every Quick Connect request, but keep the codes it gave out.
func (s *Server) SetQuickConnectOff() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quickConnectOff = true
}

func (s *Server) SetQuickConnectOn() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quickConnectOff = false
}

// Approve signs in the device that is showing the code as the named user, as entering it in Jellyfin does.
func (s *Server) Approve(code, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[name]
	if !ok {
		panic("no jellyfin user " + name)
	}
	for _, q := range s.quickConnects {
		if q.code == code {
			q.userID, q.userName, q.token = u.id, name, s.issueToken(q.deviceID, u.id)
			return
		}
	}
	panic("no quick connect code " + code)
}

// ExpireCodes forgets every Quick Connect code and secret, as the server does 10 minutes after giving them out.
func (s *Server) ExpireCodes() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.quickConnects)
}

// QuickConnectSecrets returns the secrets that haven't expired.
func (s *Server) QuickConnectSecrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Keys(s.quickConnects))
}

// Sessions returns the sign-ins that still work.
func (s *Server) Sessions() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, 0, len(s.sessions))
	for _, session := range s.sessions {
		out = append(out, session)
	}
	return out
}

// IssuedTokens returns every token given out, including revoked ones.
func (s *Server) IssuedTokens() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.issued...)
}

// FailSignOuts answers 500 to every sign-out, which leaves the session working.
func (s *Server) FailSignOuts() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keepsSessions = true
}

// HoldResponses works out the response to each request for a path but keeps it back until release is called; computed receives one value per held response.
func (s *Server) HoldResponses(path string) (computed <-chan struct{}, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	held := &heldResponses{path: path, computed: make(chan struct{}, 16), release: make(chan struct{})}
	s.held = held
	return held.computed, sync.OnceFunc(func() {
		s.mu.Lock()
		s.held = nil
		s.mu.Unlock()
		close(held.release)
	})
}

// StopHolding answers new requests at once, and leaves the held ones waiting for their release.
func (s *Server) StopHolding() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = nil
}

func (h *heldResponses) serve(next http.Handler, w http.ResponseWriter, r *http.Request) {
	response := httptest.NewRecorder()
	next.ServeHTTP(response, r)
	h.computed <- struct{}{}
	<-h.release
	maps.Copy(w.Header(), response.Header())
	w.WriteHeader(response.Code)
	_, _ = w.Write(response.Body.Bytes())
}

func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request{}, s.requests...)
}

func (s *Server) record(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		s.mu.Lock()
		s.requests = append(s.requests, Request{Method: r.Method, URL: r.URL.String(), Header: r.Header.Clone(), Body: string(body)})
		down, garbled, held, onMark := s.down, s.garbled, s.held, s.onMark
		s.mu.Unlock()
		if onMark != nil && strings.HasPrefix(r.URL.Path, markPath) {
			onMark()
		}
		if down {
			panic(http.ErrAbortHandler)
		}
		if garbled {
			writeJSON(w, map[string]any{})
			return
		}
		if held != nil && strings.HasSuffix(r.URL.Path, held.path) {
			held.serve(next, w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) publicInfo(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	version, setupUnfinished, id := s.version, s.setupUnfinished, s.id
	s.mu.Unlock()
	if setupUnfinished {
		writeJSON(w, map[string]any{"serverName": "Test Server", "version": version, "productName": "Jellyfin Server", "id": id, "startupWizardCompleted": false})
		return
	}
	writeJSON(w, map[string]any{"ServerName": "Test Server", "Version": version, "ProductName": "Jellyfin Server", "Id": id, "StartupWizardCompleted": true})
}

var authorizationField = regexp.MustCompile(`(\w+)="([^"]*)"`)

func authorizationOf(r *http.Request) map[string]string {
	fields := map[string]string{}
	header, ok := strings.CutPrefix(r.Header.Get("Authorization"), "MediaBrowser ")
	if !ok {
		return fields
	}
	for _, m := range authorizationField.FindAllStringSubmatch(header, -1) {
		fields[m[1]] = m[2]
	}
	return fields
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Pw string }
	auth := authorizationOf(r)
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || auth["Client"] == "" || auth["Device"] == "" || auth["DeviceId"] == "" || auth["Version"] == "" {
		http.Error(w, "Error processing request.", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.users[in.Username]
	if !ok || u.password != in.Pw {
		refuse(w, http.StatusUnauthorized)
		return
	}
	s.writeSignIn(w, s.issueToken(auth["DeviceId"], u.id), u.id, in.Username)
}

// The caller holds the lock.
func (s *Server) issueToken(deviceID, userID string) string {
	for token, session := range s.sessions {
		if session.DeviceID == deviceID && session.UserID == userID {
			delete(s.sessions, token)
		}
	}
	token := fmt.Sprintf("jellyfin-token-%d-of-%s", len(s.issued)+1, userID)
	s.issued = append(s.issued, token)
	s.sessions[token] = Session{DeviceID: deviceID, UserID: userID}
	return token
}

func (s *Server) writeSignIn(w http.ResponseWriter, token, userID, userName string) {
	writeJSON(w, map[string]any{"AccessToken": token, "ServerId": s.id, "User": map[string]any{"Id": userID, "Name": userName}})
}

func (s *Server) currentUser(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.sessions[authorizationOf(r)["Token"]]
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	for name, u := range s.users {
		if u.id == session.UserID {
			writeJSON(w, map[string]any{"Id": u.id, "Name": name})
		}
	}
}

func refuse(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, "Error processing request.")
}

func refuseInJSON(w http.ResponseWriter, status int, reason string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(reason)
}

func (s *Server) quickConnectEnabled(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, !s.quickConnectOff)
}

func (s *Server) startQuickConnect(w http.ResponseWriter, r *http.Request) {
	deviceID := authorizationOf(r)["DeviceId"]
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quickConnectOff {
		refuseInJSON(w, http.StatusUnauthorized, "Quick connect is disabled")
		return
	}
	s.codes++
	secret := fmt.Sprintf("quick-connect-secret-%d", s.codes)
	q := &quickConnect{code: fmt.Sprintf("%06d", 482000+s.codes), deviceID: deviceID}
	s.quickConnects[secret] = q
	writeQuickConnect(w, secret, q)
}

func (s *Server) pollQuickConnect(w http.ResponseWriter, r *http.Request) {
	secret := r.URL.Query().Get("secret")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quickConnectOff {
		refuseInJSON(w, http.StatusUnauthorized, "Quick connect is disabled")
		return
	}
	q, ok := s.quickConnects[secret]
	if !ok {
		refuseInJSON(w, http.StatusNotFound, "Unknown secret")
		return
	}
	writeQuickConnect(w, secret, q)
}

func writeQuickConnect(w http.ResponseWriter, secret string, q *quickConnect) {
	writeJSON(w, map[string]any{"Authenticated": q.token != "", "Secret": secret, "Code": q.code, "DeviceId": q.deviceID})
}

func (s *Server) signInWithQuickConnect(w http.ResponseWriter, r *http.Request) {
	var in struct{ Secret string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.quickConnectOff {
		refuse(w, http.StatusUnauthorized)
		return
	}
	q, ok := s.quickConnects[in.Secret]
	if !ok || q.token == "" {
		refuse(w, http.StatusNotFound)
		return
	}
	s.writeSignIn(w, q.token, q.userID, q.userName)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	token := authorizationOf(r)["Token"]
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keepsSessions {
		refuse(w, http.StatusInternalServerError)
		return
	}
	if _, ok := s.sessions[token]; !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	delete(s.sessions, token)
	w.WriteHeader(http.StatusNoContent)
}
