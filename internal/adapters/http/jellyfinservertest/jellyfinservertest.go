// Package jellyfinservertest is an in-process fake Jellyfin server.
package jellyfinservertest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

type Server struct {
	URL string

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
	libraries       []*library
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

// NewAt starts one that only answers below a sub-path, such as "/jellyfin".
func NewAt(t *testing.T, subPath string) *Server {
	t.Helper()
	s := &Server{version: "12.4.0", users: map[string]user{}, sessions: map[string]Session{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /System/Info/Public", s.publicInfo)
	mux.HandleFunc("POST /Users/AuthenticateByName", s.signIn)
	mux.HandleFunc("POST /Sessions/Logout", s.signOut)
	mux.HandleFunc("GET /UserViews", s.asUser(s.userViews))
	mux.HandleFunc("GET /Items", s.asUser(s.items))
	srv := httptest.NewServer(s.record(http.StripPrefix(subPath, mux)))
	t.Cleanup(srv.Close)
	s.URL = srv.URL + subPath
	return s
}

func (s *Server) AddUser(name, password string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[name] = user{id: fmt.Sprintf("jellyfin-user-%d", len(s.users)+1), password: password}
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
		down, garbled := s.down, s.garbled
		s.mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		if garbled {
			writeJSON(w, map[string]any{})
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
	version, setupUnfinished := s.version, s.setupUnfinished
	s.mu.Unlock()
	if setupUnfinished {
		writeJSON(w, map[string]any{"serverName": "Test Server", "version": version, "productName": "Jellyfin Server", "id": "server-1", "startupWizardCompleted": false})
		return
	}
	writeJSON(w, map[string]any{"ServerName": "Test Server", "Version": version, "ProductName": "Jellyfin Server", "Id": "server-1", "StartupWizardCompleted": true})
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
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "Error processing request.")
		return
	}
	for token, session := range s.sessions {
		if session.DeviceID == auth["DeviceId"] && session.UserID == u.id {
			delete(s.sessions, token)
		}
	}
	token := fmt.Sprintf("jellyfin-token-%d-of-%s", len(s.issued)+1, u.id)
	s.issued = append(s.issued, token)
	s.sessions[token] = Session{DeviceID: auth["DeviceId"], UserID: u.id}
	writeJSON(w, map[string]any{"AccessToken": token, "ServerId": "server-1", "User": map[string]any{"Id": u.id, "Name": in.Username}})
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	token := authorizationOf(r)["Token"]
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[token]; !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	delete(s.sessions, token)
	w.WriteHeader(http.StatusNoContent)
}
