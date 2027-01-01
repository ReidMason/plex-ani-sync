package plexservertest

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

const scrobbleIdentifier = "com.plexapp.plugins.library"

// Plays is the play state of one episode.
type Plays struct {
	Count int
	// Last is zero while the episode has no play date.
	Last time.Time
}

// Details are everything an episode keeps about its plays, as Plex names them.
type Details struct {
	ViewCount    int   `json:"viewCount"`
	LastViewedAt int64 `json:"lastViewedAt"`
	ViewOffset   int64 `json:"viewOffset"`
}

// DetailsOf returns the details of an episode, by its rating key.
func (s *Server) DetailsOf(ratingKey string) Details {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(ratingKey)
	return Details{ViewCount: e.ViewCount, LastViewedAt: e.LastViewedAt, ViewOffset: e.ViewOffset}
}

// SetClock changes where the server gets the current time, which is otherwise the real one.
func (s *Server) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = now
}

// PlaysOf returns the play state of an episode, by its rating key.
func (s *Server) PlaysOf(ratingKey string) Plays {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(ratingKey)
	out := Plays{Count: e.ViewCount}
	if e.LastViewedAt > 0 {
		out.Last = time.Unix(e.LastViewedAt, 0).UTC()
	}
	return out
}

// PlayAt has the user play an episode on the server itself.
func (s *Server) PlayAt(ratingKey string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episode(ratingKey).play(at)
}

// StartAt has the user play an episode on the server itself up to a resume position in milliseconds.
func (s *Server) StartAt(ratingKey string, at time.Time, position int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(ratingKey)
	e.LastViewedAt, e.ViewOffset = at.Unix(), position
}

// Unwatch has the user mark an episode as unplayed on the server itself.
func (s *Server) Unwatch(ratingKey string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episode(ratingKey).unplay()
}

func (e *episode) unplay() { e.ViewCount, e.LastViewedAt, e.ViewOffset = 0, 0, 0 }

// Reidentify gives an episode other external IDs, as fixing a wrong match can.
func (s *Server) Reidentify(ratingKey string, guids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(ratingKey)
	e.Guid = nil
	for _, id := range guids {
		e.Guid = append(e.Guid, guid{ID: id})
	}
}

// Marks returns the rating key of each request to mark an episode as played, in the order they came.
func (s *Server) Marks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.marks)
}

// Unmarks returns the rating key of each request to mark an episode as unplayed, in the order they came.
func (s *Server) Unmarks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.unmarks)
}

// FailMarks answers 500 to marking these episodes as played or unplayed, which changes nothing. Without any it stops failing.
func (s *Server) FailMarks(ratingKeys ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failingMarks = ratingKeys
}

// GoDownOnMark takes the server down as it receives the next mark, which it carries out first if asked to.
func (s *Server) GoDownOnMark(carryOut bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goesDownOnMark, s.carriesOutLastMark = true, carryOut
}

// OnMark runs fn as each request to mark as played or unplayed arrives, before it is carried out.
func (s *Server) OnMark(fn func(ratingKey string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onMark = fn
}

// MarkWholeFiles makes marking an episode also mark every other one in its file. No recording shows whether Plex does so.
func (s *Server) MarkWholeFiles() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.marksWholeFiles = true
}

func (s *Server) episode(ratingKey string) *episode {
	for _, episodes := range s.episodes {
		for i := range episodes {
			if episodes[i].RatingKey == ratingKey {
				return &episodes[i]
			}
		}
	}
	return nil
}

func (e *episode) play(at time.Time) {
	e.ViewCount, e.LastViewedAt, e.ViewOffset = e.ViewCount+1, at.Unix(), 0
}

func (s *Server) mark(e *episode) {
	at := s.now()
	if !s.marksWholeFiles {
		e.play(at)
		return
	}
	file := e.Media[0].Part[0].File
	for _, episodes := range s.episodes {
		for i := range episodes {
			if episodes[i].Media[0].Part[0].File == file {
				episodes[i].play(at)
			}
		}
	}
}

func (s *Server) scrobble(w http.ResponseWriter, r *http.Request) {
	s.receiveMark(w, r, &s.marks, s.mark)
}

// Each episode in a shared file is marked as unplayed on its own.
func (s *Server) unscrobble(w http.ResponseWriter, r *http.Request) {
	s.receiveMark(w, r, &s.unmarks, (*episode).unplay)
}

func (s *Server) receiveMark(w http.ResponseWriter, r *http.Request, received *[]string, carryOut func(*episode)) {
	key := r.URL.Query().Get("key")
	s.mu.Lock()
	*received = append(*received, key)
	onMark := s.onMark
	s.mu.Unlock()
	if onMark != nil {
		onMark(key)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "text/html")
	e := s.episode(key)
	switch {
	case !s.allowed[r.Header.Get("X-Plex-Token")]:
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("<html><head><title>Unauthorized</title></head><body><h1>401 Unauthorized</h1></body></html>"))
	case r.URL.Query().Get("identifier") != scrobbleIdentifier:
		w.WriteHeader(http.StatusBadRequest)
	case e == nil:
		w.WriteHeader(http.StatusNotFound)
	case slices.Contains(s.failingMarks, key):
		w.WriteHeader(http.StatusInternalServerError)
	case s.goesDownOnMark:
		if s.carriesOutLastMark {
			carryOut(s.seenBy(r.Header.Get("X-Plex-Token"), e))
		}
		s.goesDownOnMark, s.down = false, true
		panic(http.ErrAbortHandler)
	default:
		carryOut(s.seenBy(r.Header.Get("X-Plex-Token"), e))
	}
}

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(r.PathValue("key"))
	switch {
	case !s.allowed[r.Header.Get("X-Plex-Token")]:
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	case e == nil:
		http.Error(w, "not found", http.StatusNotFound)
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{"size": 1, "Metadata": []episode{*s.seenBy(r.Header.Get("X-Plex-Token"), e)}}})
	}
}
