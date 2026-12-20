// Package trackers links a user's AniList account, by username or by OAuth authorisation.
package trackers

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/auth"
	"github.com/ReidMason/plex-ani-sync/internal/ids"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const kindAniList = "anilist"

var (
	ErrNotAuthorised   = errors.New("tracker not authorised")
	ErrInvalidUsername = errors.New("invalid username")
)

// LookupError marks a failure of the AniList request that checks a username.
type LookupError struct{ error }

func (e LookupError) Unwrap() error { return e.error }

type Options struct {
	// OAuth is nil when AniList authorisation is not configured.
	OAuth    *anilist.OAuth
	StateKey []byte
	Client   *anilist.Client
	Box      *secretbox.Box
	Store    store.Store
	Logger   *slog.Logger
	Now      func() time.Time
}

type Service struct {
	oauth    *anilist.OAuth
	stateKey []byte
	client   *anilist.Client
	box      *secretbox.Box
	db       store.Store
	logger   *slog.Logger
	now      func() time.Time
}

func New(o Options) *Service {
	return &Service{oauth: o.OAuth, stateKey: o.StateKey, client: o.Client, box: o.Box, db: o.Store, logger: o.Logger, now: o.Now}
}

func (s *Service) AuthorisationAvailable() bool { return s.oauth != nil }

type Status struct {
	Username               *string `json:"username"`
	Authorised             bool    `json:"authorised"`
	AuthorisationAvailable bool    `json:"authorisationAvailable"`
	PreviousUsername       *string `json:"previousUsername"`
}

func (s *Service) status(username *string, authorised bool) Status {
	return Status{Username: username, Authorised: authorised, AuthorisationAvailable: s.oauth != nil}
}

// Username returns nil when no AniList account is linked.
func (s *Service) Username(ctx context.Context, userID int64) (*string, error) {
	name, err := s.db.TrackerUsername(ctx, userID, kindAniList)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &name, nil
}

// Status reports linked=false, with an empty status, when no AniList account is linked.
func (s *Service) Status(ctx context.Context, userID int64) (status Status, linked bool, err error) {
	row, err := s.db.TrackerStatus(ctx, userID, kindAniList)
	if errors.Is(err, store.ErrNotFound) {
		return s.status(nil, false), false, nil
	}
	if err != nil {
		return Status{}, false, err
	}
	return s.status(&row.Username, row.Authorised), true, nil
}

// Link returns ErrInvalidUsername for a blank username and a LookupError when AniList rejects the lookup.
func (s *Service) Link(ctx context.Context, userID int64, username string) (Status, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return Status{}, ErrInvalidUsername
	}
	if _, err := s.client.UserList(ctx, username); err != nil {
		return Status{}, LookupError{err}
	}
	if err := s.db.UpsertTracker(ctx, userID, kindAniList, username); err != nil {
		return Status{}, err
	}
	row, err := s.db.TrackerStatus(ctx, userID, kindAniList)
	if err != nil {
		return Status{}, err
	}
	s.logger.Info("anilist tracker linked", "user_id", userID, "authorised", row.Authorised)
	return s.status(&username, row.Authorised), nil
}

func (s *Service) Unlink(ctx context.Context, userID int64) error {
	if err := s.db.DeleteTracker(ctx, userID, kindAniList); err != nil {
		return err
	}
	s.logger.Info("anilist tracker unlinked", "user_id", userID)
	return nil
}

// Token returns ErrNotAuthorised when the user has not authorised AniList.
func (s *Service) Token(ctx context.Context, userID int64) (string, error) {
	sealed, err := s.db.TrackerToken(ctx, userID, kindAniList)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNotAuthorised
	}
	if err != nil {
		return "", err
	}
	token, err := s.box.Open(sealed)
	return string(token), err
}

// NewState binds a random nonce and issue time to the Session, so a state issued to one Session is useless to another.
func (s *Service) NewState(sessionID string) string {
	payload := ids.Random() + "." + strconv.FormatInt(s.now().Unix(), 10)
	return payload + "." + s.stateMAC(sessionID, payload)
}

// DeriveStateKey derives the key that signs AniList OAuth state from the app's encryption key.
func DeriveStateKey(encryptionKey []byte) []byte {
	mac := hmac.New(sha256.New, encryptionKey)
	mac.Write([]byte("plex-ani-sync/anilist-oauth-state"))
	return mac.Sum(nil)
}

func (s *Service) stateMAC(sessionID, payload string) string {
	mac := hmac.New(sha256.New, s.stateKey)
	mac.Write([]byte("anilist-state\x00"))
	mac.Write(ids.Hash(sessionID))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Service) ValidState(sessionID, state string) bool {
	parts := strings.Split(state, ".")
	if len(parts) != 3 || parts[0] == "" {
		return false
	}
	issued, err := strconv.ParseInt(parts[1], 10, 64)
	age := s.now().Sub(time.Unix(issued, 0))
	if err != nil || age < 0 || age > auth.LoginStateTTL {
		return false
	}
	return hmac.Equal([]byte(parts[2]), []byte(s.stateMAC(sessionID, parts[0]+"."+parts[1])))
}

// AuthoriseURL is the AniList page where the user grants access; it needs AuthorisationAvailable.
func (s *Service) AuthoriseURL(state string) string { return s.oauth.AuthoriseURL(state) }

// CompleteAuthorisation stores the token and the account's username, and returns the username it replaced, if different.
func (s *Service) CompleteAuthorisation(ctx context.Context, userID int64, code string) (string, error) {
	token, err := s.oauth.Exchange(ctx, code)
	if err != nil {
		return "", err
	}
	username, err := s.client.Viewer(ctx, token)
	if err != nil {
		return "", err
	}
	sealed, err := s.box.Seal([]byte(token))
	if err != nil {
		return "", err
	}
	previous, err := s.db.TrackerUsername(ctx, userID, kindAniList)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if err := s.db.UpsertAuthorisedTracker(ctx, userID, kindAniList, username, sealed); err != nil {
		return "", err
	}
	if previous == username {
		return "", nil
	}
	return previous, nil
}
