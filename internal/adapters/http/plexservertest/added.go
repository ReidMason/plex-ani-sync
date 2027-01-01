package plexservertest

import "time"

// Plex gives every episode an added date.
var defaultAddedAt = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

// SetAddedAt changes when an episode was added. A zero time leaves the date out, which no recording shows Plex doing.
func (s *Server) SetAddedAt(ratingKey string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(ratingKey)
	e.AddedAt = 0
	if !at.IsZero() {
		e.AddedAt = at.Unix()
	}
}

// SetMissing leaves an episode out of its library until called with false.
func (s *Server) SetMissing(ratingKey string, missing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episode(ratingKey).missing = missing
}
