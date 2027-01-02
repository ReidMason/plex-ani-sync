package plexservertest

import (
	"cmp"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type Server struct {
	URL string

	close   func()
	mu      sync.Mutex
	allowed map[string]bool
	// otherAccounts has the plays of each, by token and rating key.
	otherAccounts map[string]map[string]*episode
	forbidden     map[string]bool
	down          bool
	failing       map[string]bool
	garbled       bool
	hold          chan struct{}
	arrived       chan struct{}
	requests      int
	paths         []string
	libraries     []library
	episodes      map[string][]episode
	guids         map[string]map[string][]string

	machineIdentifier                  func(host string) string
	now                                func() time.Time
	marks, unmarks                     []string
	onMark                             func(ratingKey string)
	failingMarks                       []string
	goesDownOnMark, carriesOutLastMark bool
	marksWholeFiles                    bool
}

type episode struct {
	RatingKey            string `json:"ratingKey"`
	GrandparentRatingKey string `json:"grandparentRatingKey"`
	GrandparentTitle     string `json:"grandparentTitle"`
	ParentIndex          int    `json:"parentIndex"`
	Index                *int   `json:"index,omitempty"`
	Title                string `json:"title"`
	ViewCount            int    `json:"viewCount,omitempty"`
	LastViewedAt         int64  `json:"lastViewedAt,omitempty"`
	ViewOffset           int64  `json:"viewOffset,omitempty"`
	AddedAt              int64  `json:"addedAt,omitempty"`
	PlexGUID             string `json:"guid"`
	Guid                 []guid `json:"Guid,omitempty"`
	Media                []file `json:"Media"`
	missing              bool
}

type guid struct {
	ID string `json:"id"`
}

type file struct {
	Part []part `json:"Part"`
}

type part struct {
	File string `json:"file"`
}

// Episode describes one episode in a show library. A zero ViewCount means unwatched and omits the field, as Plex does.
type Episode struct {
	// ID defaults to one made from the library and how many episodes it has. ShowID defaults to one made from the Show.
	ID, ShowID   string
	Show         string
	Season       int
	Number       int
	Title        string
	ViewCount    int
	LastViewedAt int64
	// ViewOffset is the resume position in milliseconds, which an unwatched episode can have along with a LastViewedAt.
	ViewOffset int64
	// WithoutNumber leaves the number out. No recording shows Plex doing so.
	WithoutNumber bool
	// GUIDs are external IDs, such as "tvdb://123".
	GUIDs []string
	// File defaults to one of its own, which no other server has. Episodes with the same one share it, but stay separate items.
	File        string
	WithoutFile bool
}

func (s *Server) RemoveLibrary(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.libraries = slices.DeleteFunc(s.libraries, func(l library) bool { return l.Key == key })
	delete(s.episodes, key)
}

// SetDown drops every connection without a response until called with false.
func (s *Server) SetDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// FailLibrary answers 500 for one library's episodes while the server's other endpoints keep working.
func (s *Server) FailLibrary(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing[key] = true
}

// Garble answers every request with 200 and JSON that isn't Plex's, as a proxy in front of a broken server can.
func (s *Server) Garble() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.garbled = true
}

// HoldRequests makes requests block once they arrive, until release is called; arrived receives one value per held request.
func (s *Server) HoldRequests() (arrived <-chan struct{}, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hold = make(chan struct{})
	s.arrived = make(chan struct{}, 16)
	hold := s.hold
	return s.arrived, sync.OnceFunc(func() {
		close(hold)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.hold = nil
	})
}

func (s *Server) misbehave(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		down, garbled, hold, arrived := s.down, s.garbled, s.hold, s.arrived
		s.paths = append(s.paths, r.URL.Path)
		s.mu.Unlock()
		if hold != nil {
			arrived <- struct{}{}
			<-hold
		}
		if down {
			panic(http.ErrAbortHandler)
		}
		if garbled {
			_, _ = w.Write([]byte("{}"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Shutdown stops the server so later requests fail to connect.
func (s *Server) Shutdown() { s.close() }

// DefaultFile is the path of an episode added without one, by its rating key.
func (s *Server) DefaultFile(ratingKey string) string {
	return "/media/" + strings.TrimPrefix(s.URL, "http://") + "/" + ratingKey + ".mkv"
}

func (s *Server) AddEpisode(libraryKey string, e Episode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := cmp.Or(e.ID, libraryKey+"-episode-"+strconv.Itoa(len(s.episodes[libraryKey])))
	out := episode{
		RatingKey: key, GrandparentRatingKey: cmp.Or(e.ShowID, "show-"+e.Show), GrandparentTitle: e.Show, ParentIndex: e.Season,
		Title: e.Title, ViewCount: e.ViewCount, LastViewedAt: e.LastViewedAt, ViewOffset: e.ViewOffset, PlexGUID: "plex://episode/" + key,
		AddedAt: defaultAddedAt, Media: []file{{Part: []part{{File: cmp.Or(e.File, s.DefaultFile(key))}}}},
	}
	if e.WithoutFile {
		out.Media = nil
	}
	if !e.WithoutNumber {
		out.Index = &e.Number
	}
	for _, id := range e.GUIDs {
		out.Guid = append(out.Guid, guid{ID: id})
	}
	s.episodes[libraryKey] = append(s.episodes[libraryKey], out)
}

func (s *Server) SetShowGUIDs(libraryKey, show string, guids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.guids[libraryKey] == nil {
		s.guids[libraryKey] = map[string][]string{}
	}
	s.guids[libraryKey][show] = guids
}

func (s *Server) shows(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Plex-Token")
	s.mu.Lock()
	allowed := s.allowed[token]
	key := r.PathValue("key")
	var out []map[string]any
	seen := map[string]bool{}
	for _, e := range s.episodes[key] {
		if seen[e.GrandparentRatingKey] || e.missing {
			continue
		}
		seen[e.GrandparentRatingKey] = true
		var guids []map[string]string
		for _, g := range s.guids[key][e.GrandparentTitle] {
			guids = append(guids, map[string]string{"id": g})
		}
		out = append(out, map[string]any{"ratingKey": e.GrandparentRatingKey, "title": e.GrandparentTitle, "guid": "plex://show/" + e.GrandparentRatingKey, "Guid": guids})
	}
	s.mu.Unlock()
	if !allowed {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{"size": len(out), "totalSize": len(out), "Metadata": out}})
}

func (s *Server) allLeaves(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Plex-Token")
	s.mu.Lock()
	allowed, forbidden := s.allowed[token], s.forbidden[token]
	key, show := r.PathValue("key"), r.PathValue("show")
	for library, episodes := range s.episodes {
		if slices.ContainsFunc(episodes, func(e episode) bool { return show != "" && e.GrandparentRatingKey == show && !e.missing }) {
			key = library
		}
	}
	known := slices.ContainsFunc(s.libraries, func(l library) bool { return l.Key == key })
	failing := s.failing[key]
	all := slices.DeleteFunc(slices.Clone(s.episodes[key]), func(e episode) bool { return e.missing || show != "" && e.GrandparentRatingKey != show })
	for i := range all {
		all[i] = *s.seenBy(token, &all[i])
	}
	s.mu.Unlock()
	if r.URL.Query().Get("includeGuids") != "1" {
		for i := range all {
			all[i].Guid = nil
		}
	}
	switch {
	case forbidden:
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	case !allowed:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	case !known:
		http.Error(w, "not found", http.StatusNotFound)
		return
	case failing:
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	start, _ := strconv.Atoi(r.Header.Get("X-Plex-Container-Start"))
	size, err := strconv.Atoi(r.Header.Get("X-Plex-Container-Size"))
	if err != nil || size <= 0 {
		size = len(all)
	}
	start = min(start, len(all))
	page := all[start:min(start+size, len(all))]
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{
		"size": len(page), "totalSize": len(all), "offset": start, "Metadata": page,
	}})
}

type library struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// AddLibrary adds a library section of the given Plex type, such as "show" or "movie".
func (s *Server) AddLibrary(key, kind, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.libraries = append(s.libraries, library{Key: key, Type: kind, Title: title})
}

// New starts a fake Plex server. Tokens are rejected with 401 until allowed.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{otherAccounts: map[string]map[string]*episode{}, now: time.Now, failing: map[string]bool{}, allowed: map[string]bool{}, forbidden: map[string]bool{}, episodes: map[string][]episode{}, guids: map[string]map[string][]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /identity", s.identity)
	mux.HandleFunc("GET /library/sections", s.sections)
	mux.HandleFunc("GET /library/sections/{key}/allLeaves", s.allLeaves)
	mux.HandleFunc("GET /library/sections/{key}/all", s.shows)
	mux.HandleFunc("GET /library/metadata/{show}/allLeaves", s.allLeaves)
	mux.HandleFunc("GET /library/metadata/{key}", s.metadata)
	mux.HandleFunc("GET /:/scrobble", s.scrobble)
	mux.HandleFunc("GET /:/unscrobble", s.unscrobble)
	srv := httptest.NewServer(s.misbehave(mux))
	t.Cleanup(srv.Close)
	s.close = srv.Close
	s.URL = srv.URL
	s.machineIdentifier = func(string) string { return "machine-" + srv.Listener.Addr().String() }
	return s
}

// SetMachineIdentifier changes the server's ID for each address it is reached at, which is otherwise the same for all. An empty one is left out.
func (s *Server) SetMachineIdentifier(of func(host string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.machineIdentifier = of
}

// Plex answers this without a token.
func (s *Server) identity(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	id := s.machineIdentifier(r.Host)
	s.mu.Unlock()
	container := map[string]any{"size": 0, "claimed": true, "version": "1.43.5"}
	if id != "" {
		container["machineIdentifier"] = id
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": container})
}

func NewNotPlex(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><body>hello</body></html>"))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func NewRedirecting(t *testing.T, target string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func NewUnreachable(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	return url
}

func (s *Server) Allow(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.allowed[token] = true
	delete(s.forbidden, token)
}

// Reject answers 401 for a token that was allowed.
func (s *Server) Reject(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.allowed, token)
}

func (s *Server) Forbid(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forbidden[token] = true
}

func (s *Server) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// Paths returns the path of every request so far, in the order they came.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.paths)
}

func (s *Server) sections(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Plex-Token")
	s.mu.Lock()
	s.requests++
	allowed, forbidden := s.allowed[token], s.forbidden[token]
	libs := append([]library{}, s.libraries...)
	s.mu.Unlock()
	switch {
	case forbidden:
		http.Error(w, "forbidden", http.StatusForbidden)
	case !allowed:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{"size": len(libs), "Directory": libs}})
	}
}
