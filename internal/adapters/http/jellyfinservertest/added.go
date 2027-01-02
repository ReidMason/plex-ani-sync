package jellyfinservertest

import "time"

var defaultAddedAt = time.Date(2025, 1, 1, 0, 0, 0, 123456700, time.UTC)

// SetAddedAt changes when an item was added. A zero time leaves the date out, which no recording shows Jellyfin doing.
func (s *Server) SetAddedAt(itemID string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(itemID)
	e.addedAt, e.withoutAddedAt = at, at.IsZero()
}

// SetMissing leaves an item out of its library until called with false.
func (s *Server) SetMissing(itemID string, missing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episode(itemID).missing = missing
}

// MoveToShow makes an item an episode of another Show, as identifying it again can.
func (s *Server) MoveToShow(itemID, show, showID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.episode(itemID)
	e.Show, e.ShowID = show, showID
}
