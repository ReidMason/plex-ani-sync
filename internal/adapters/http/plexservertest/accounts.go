package plexservertest

// AllowAnotherAccount lets in a token whose account has watched nothing. Tokens given to Allow share one account, whose plays the other methods change.
func (s *Server) AllowAnotherAccount(token string) {
	s.Allow(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.otherAccounts[token] = map[string]*episode{}
}

// PlayCountOf is for a token given to AllowAnotherAccount.
func (s *Server) PlayCountOf(token, ratingKey string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seenBy(token, s.episode(ratingKey)).ViewCount
}

// seenBy is the episode itself unless the token is of another account.
func (s *Server) seenBy(token string, e *episode) *episode {
	own, isAnother := s.otherAccounts[token]
	if !isAnother {
		return e
	}
	if own[e.RatingKey] == nil {
		seen := *e
		seen.unplay()
		own[e.RatingKey] = &seen
	}
	return own[e.RatingKey]
}
