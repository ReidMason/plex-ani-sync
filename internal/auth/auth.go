// Package auth signs users in through the identity provider and owns their sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/identity"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	SessionTTL     = 30 * 24 * time.Hour
	LoginStateTTL  = 10 * time.Minute
	randomIDLength = 32
)

type Service struct {
	identity identity.Provider
	db       store.Store
	now      func() time.Time
	logger   *slog.Logger
}

func New(provider identity.Provider, db store.Store, now func() time.Time, logger *slog.Logger) *Service {
	return &Service{identity: provider, db: db, now: now, logger: logger}
}

// Session is a freshly created session; ID is the secret handed to the browser.
type Session struct {
	ID      string
	Expires time.Time
}

func (s *Service) AuthCodeURL(state, nonce, verifier string) string {
	return s.identity.AuthCodeURL(state, nonce, verifier)
}

// Exchange returns identity.ErrExchangeFailed or identity.ErrRejected (wrapped) on failure.
func (s *Service) Exchange(ctx context.Context, code, nonce, verifier string) (identity.User, error) {
	return s.identity.Exchange(ctx, code, nonce, verifier)
}

func (s *Service) StartSession(ctx context.Context, user identity.User) (Session, error) {
	userID, err := s.db.UpsertUser(ctx, user.Issuer, user.Subject)
	if err != nil {
		return Session{}, err
	}
	id := RandomID()
	expires := s.now().Add(SessionTTL)
	if err := s.db.CreateSession(ctx, store.NewSession{
		IDHash:      HashID(id),
		UserID:      userID,
		DisplayName: firstNonEmpty(user.Name, user.PreferredUsername, user.Subject),
		ExpiresAt:   expires,
	}); err != nil {
		return Session{}, err
	}
	s.logger.Info("user signed in", "user_id", userID)
	return Session{ID: id, Expires: expires}, nil
}

func (s *Service) EndSession(ctx context.Context, sessionID string) error {
	if sessionID != "" {
		if err := s.db.RevokeSession(ctx, HashID(sessionID)); err != nil {
			return err
		}
	}
	s.logger.Info("user signed out")
	return nil
}

// Authenticate fails when the session is unknown or expired.
func (s *Service) Authenticate(ctx context.Context, sessionID string) (store.SessionUser, error) {
	return s.db.SessionUser(ctx, HashID(sessionID), s.now())
}

func RandomID() string {
	b := make([]byte, randomIDLength)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func HashID(id string) []byte {
	sum := sha256.Sum256([]byte(id))
	return sum[:]
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
