package jellyfinservertest

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
)

const markPath = "/UserPlayedItems/"

// Plays is a user's play state of one item.
type Plays struct {
	Count int
	// Last is zero while the item has no play date.
	Last time.Time
}

// PlaysOf returns the user's play state of an item, by the ID the server gives it.
func (s *Server) PlaysOf(itemID, username string) Plays {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(itemID)
	return Plays{Count: e.playCount(username), Last: e.PlayedBy[username]}
}

// Marks returns the date sent with each request to mark an item as played, by item ID. It is empty for one without a date.
func (s *Server) Marks() map[string][]string {
	marks := map[string][]string{}
	for _, r := range s.Requests() {
		path, query, _ := strings.Cut(r.URL, "?")
		_, itemID, isMark := strings.Cut(path, markPath)
		if !isMark || r.Method != http.MethodPost {
			continue
		}
		_, date, _ := strings.Cut(query, "datePlayed=")
		date, _, _ = strings.Cut(date, "&")
		marks[itemID] = append(marks[itemID], strings.ReplaceAll(date, "%3A", ":"))
	}
	return marks
}

// Unmarks returns the ID of each item there was a request to mark as unplayed, in the order they came.
func (s *Server) Unmarks() []string {
	var unmarks []string
	for _, r := range s.Requests() {
		path, _, _ := strings.Cut(r.URL, "?")
		if _, itemID, isMark := strings.Cut(path, markPath); isMark && r.Method == http.MethodDelete {
			unmarks = append(unmarks, itemID)
		}
	}
	return unmarks
}

// FailMarks answers 500 to marking these items as played or unplayed, which changes nothing. Without any it stops failing.
func (s *Server) FailMarks(itemIDs ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failingMarks = map[string]bool{}
	for _, id := range itemIDs {
		s.failingMarks[id] = true
	}
}

// RefuseMarks answers 403 to marking these items as played or unplayed, which changes nothing. Without any it stops refusing.
func (s *Server) RefuseMarks(itemIDs ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refusedMarks = itemIDs
}

// GoDownOnMark takes the server down as it receives the next mark, which it carries out first if asked to.
func (s *Server) GoDownOnMark(carryOut bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goesDownOnMark, s.carriesOutLastMark = true, carryOut
}

// OnMark runs fn as each request to mark as played or unplayed arrives, before its sign-in is checked.
func (s *Server) OnMark(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onMark = fn
}

func (s *Server) episode(itemID string) *Episode {
	for _, l := range s.libraries {
		for i := range l.episodes {
			if l.itemID(i) == itemID {
				return &l.episodes[i]
			}
		}
	}
	return nil
}

func (e *Episode) playCount(username string) int {
	count, isCounted := e.PlayCounts[username]
	_, played := e.PlayedBy[username]
	_, started := e.StartedBy[username]
	if (played || started) && !isCounted {
		return 1
	}
	return count
}

func (s *Server) markPlayed(w http.ResponseWriter, r *http.Request, username string) {
	s.receiveMark(w, r, username, func(e *Episode) { e.play(username, r.URL.Query().Get("datePlayed")) })
}

func (s *Server) markUnplayed(w http.ResponseWriter, r *http.Request, username string) {
	s.receiveMark(w, r, username, func(e *Episode) { e.unplay(username) })
}

func (s *Server) receiveMark(w http.ResponseWriter, r *http.Request, username string, carryOut func(*Episode)) {
	itemID := r.PathValue("item")
	e := s.episode(itemID)
	switch {
	case e == nil:
		w.WriteHeader(http.StatusNotFound)
		return
	case slices.Contains(s.refusedMarks, itemID):
		w.WriteHeader(http.StatusForbidden)
		return
	case s.failingMarks[itemID]:
		http.Error(w, "Error processing request.", http.StatusInternalServerError)
		return
	case s.goesDownOnMark:
		if s.carriesOutLastMark {
			carryOut(e)
		}
		s.goesDownOnMark, s.down = false, true
		panic(http.ErrAbortHandler)
	}
	carryOut(e)
	writeJSON(w, e.userData(username))
}

func (e *Episode) play(username, date string) {
	count := e.playCount(username)
	at := e.PlayedBy[username]
	if at.IsZero() {
		at = e.StartedBy[username]
	}
	switch sent, err := time.Parse(time.RFC3339Nano, date); {
	case err == nil:
		at, count = sent, count+1
	case at.IsZero():
		at = time.Now()
	}
	// Episodes can be added with the same map.
	e.PlayedBy, e.PlayCounts = maps.Clone(e.PlayedBy), maps.Clone(e.PlayCounts)
	if e.PlayedBy == nil {
		e.PlayedBy = map[string]time.Time{}
	}
	if e.PlayCounts == nil {
		e.PlayCounts = map[string]int{}
	}
	e.ResumePositions = maps.Clone(e.ResumePositions)
	delete(e.ResumePositions, username)
	e.PlayedBy[username], e.PlayCounts[username] = at.UTC().Truncate(100*time.Nanosecond), max(count, 1)
}

// Unwatch has the user mark an item as unplayed on the server itself, which clears everything about its plays.
func (s *Server) Unwatch(itemID, username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episode(itemID).unplay(username)
}

func (e *Episode) unplay(username string) {
	// Episodes can be added with the same map.
	e.PlayedBy, e.StartedBy, e.PlayCounts, e.ResumePositions = maps.Clone(e.PlayedBy), maps.Clone(e.StartedBy), maps.Clone(e.PlayCounts), maps.Clone(e.ResumePositions)
	delete(e.PlayedBy, username)
	delete(e.StartedBy, username)
	delete(e.PlayCounts, username)
	delete(e.ResumePositions, username)
}

// PlayAt has the user play an item on the server itself.
func (s *Server) PlayAt(itemID, username string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episode(itemID).play(username, at.Format(time.RFC3339Nano))
}
