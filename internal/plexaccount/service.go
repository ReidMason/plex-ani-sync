// Package plexaccount links a User's Plex Account and discovers the Plex servers it can access.
package plexaccount

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ReidMason/plex-ani-sync/internal/logging"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	clientIdentifierSetting = "plex_client_identifier"
	probeTimeout            = 2 * time.Second
)

var (
	ErrNotLinked      = errors.New("plex account not linked")
	ErrUnusableSignIn = errors.New("stored plex sign-in unusable")
)

// UpstreamError marks a failure of a plex.tv request.
type UpstreamError struct{ error }

func (e UpstreamError) Unwrap() error { return e.error }

type Options struct {
	Version     string
	Client      plex.Client
	Server      plex.ServerClient
	ClientID    string
	Box         *secretbox.Box
	Store       store.Store
	Logger      *slog.Logger
	Now         func() time.Time
	UsernameTTL time.Duration
}

type Service struct {
	version   string
	usernames *usernameCache
	client    plex.Client
	server    plex.ServerClient
	clientID  string
	box       *secretbox.Box
	db        store.Store
	logger    *slog.Logger
}

func New(o Options) *Service {
	return &Service{
		version:   o.Version,
		usernames: newUsernameCache(o.Now, cmp.Or(o.UsernameTTL, DefaultUsernameTTL)),
		client:    o.Client,
		server:    o.Server,
		clientID:  o.ClientID,
		box:       o.Box,
		db:        o.Store,
		logger:    o.Logger,
	}
}

// LoadClientIdentifier returns the install-wide Plex client identifier, generating it on first use.
func LoadClientIdentifier(ctx context.Context, q store.Store) (string, error) {
	if err := q.InsertSettingIfMissing(ctx, clientIdentifierSetting, uuid.NewString()); err != nil {
		return "", err
	}
	return q.Setting(ctx, clientIdentifierSetting)
}

type PIN struct {
	AuthURL string `json:"authUrl"`
	Code    string `json:"code"`
	ID      int64  `json:"id"`
}

func (s *Service) CreatePIN(ctx context.Context) (PIN, error) {
	pin, err := s.client.CreatePIN(ctx, s.clientID)
	if err != nil {
		return PIN{}, UpstreamError{err}
	}
	return PIN{ID: pin.ID, Code: pin.Code, AuthURL: plex.AuthURL(s.clientID, pin)}, nil
}

type PollResult struct {
	Status   string  `json:"status"`
	Username *string `json:"username,omitempty"`
}

func (s *Service) PollPIN(ctx context.Context, userID, pinID int64, code string) (PollResult, error) {
	token, err := s.client.CheckPIN(ctx, s.clientID, plex.PIN{ID: pinID, Code: code})
	if err != nil {
		return PollResult{}, UpstreamError{err}
	}
	if token == "" {
		return PollResult{Status: "pending"}, nil
	}
	username, err := s.client.Username(ctx, s.clientID, token)
	if err != nil {
		return PollResult{}, UpstreamError{err}
	}
	sealed, err := s.box.Seal([]byte(token))
	if err != nil {
		return PollResult{}, err
	}
	if err := s.db.UpsertPlexAccount(ctx, userID, sealed); err != nil {
		return PollResult{}, err
	}
	s.usernames.evict(userID)
	s.logger.Info("plex account linked", "user_id", userID)
	return PollResult{Status: "linked", Username: &username}, nil
}

type PlexStatus struct {
	NeedsReSignIn bool   `json:"needsReSignIn"`
	Username      string `json:"username,omitempty"`
}

type Profile struct {
	DisplayName string      `json:"displayName"`
	Plex        *PlexStatus `json:"plex,omitempty"`
	Version     string      `json:"version"`
}

func (s *Service) Profile(ctx context.Context, user store.SessionUser) (Profile, error) {
	out := Profile{DisplayName: user.DisplayName, Version: s.version}
	tokenEncrypted, err := s.db.PlexAccountToken(ctx, user.UserID)
	switch {
	case err == nil:
		username, needsReSignIn := s.refreshUsername(ctx, user.UserID, tokenEncrypted)
		out.Plex = &PlexStatus{NeedsReSignIn: needsReSignIn, Username: username}
	case !errors.Is(err, store.ErrNotFound):
		return Profile{}, err
	}
	return out, nil
}

func (s *Service) refreshUsername(ctx context.Context, userID int64, tokenEncrypted []byte) (string, bool) {
	if name, ok := s.usernames.fresh(userID); ok {
		return name, false
	}
	return s.lookUpUsername(ctx, userID, tokenEncrypted)
}

func (s *Service) lookUpUsername(ctx context.Context, userID int64, tokenEncrypted []byte) (string, bool) {
	token, err := s.box.Open(tokenEncrypted)
	if err != nil {
		logging.From(ctx, s.logger).Warn("open plex token failed", "error", err)
		s.usernames.evict(userID)
		return "", true
	}
	username, err := s.client.Username(ctx, s.clientID, string(token))
	if errors.Is(err, plex.ErrUnauthorized) {
		s.usernames.evict(userID)
		return "", true
	}
	if err != nil {
		logging.From(ctx, s.logger).Warn("plex username refresh failed", "error", err)
		name, _ := s.usernames.stale(userID)
		return name, false
	}
	s.usernames.store(userID, username)
	return username, false
}

// NeedsSignIn reports whether the user has to sign in to Plex again, trusting a recent answer from plex.tv.
func (s *Service) NeedsSignIn(ctx context.Context, userID int64) (bool, error) {
	return s.needsSignIn(ctx, userID, s.refreshUsername)
}

// RecheckSignIn asks plex.tv whether the user has to sign in to Plex again. An unanswered check reports false.
func (s *Service) RecheckSignIn(ctx context.Context, userID int64) (needsSignIn bool, err error) {
	return s.needsSignIn(ctx, userID, s.lookUpUsername)
}

func (s *Service) needsSignIn(ctx context.Context, userID int64, lookUp func(context.Context, int64, []byte) (string, bool)) (bool, error) {
	tokenEncrypted, err := s.db.PlexAccountToken(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	_, needsSignIn := lookUp(ctx, userID, tokenEncrypted)
	return needsSignIn, nil
}

// AccountToken returns ErrNotLinked without a Plex Account and ErrUnusableSignIn when its stored credential can't be opened.
func (s *Service) AccountToken(ctx context.Context, userID int64) (string, error) {
	sealed, err := s.db.PlexAccountToken(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNotLinked
	}
	if err != nil {
		return "", err
	}
	token, err := s.box.Open(sealed)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnusableSignIn, err)
	}
	return string(token), nil
}

// AccountID asks plex.tv which Plex Account a token is for.
func (s *Service) AccountID(ctx context.Context, token string) (string, error) {
	id, err := s.client.AccountID(ctx, s.clientID, token)
	if err != nil {
		return "", UpstreamError{err}
	}
	return id, nil
}

// Servers asks plex.tv which servers the Plex Account a token is for can access.
func (s *Service) Servers(ctx context.Context, token string) ([]plex.Server, error) {
	servers, err := s.client.Servers(ctx, s.clientID, token)
	if err != nil {
		return nil, UpstreamError{err}
	}
	return servers, nil
}

// CheckServerAccess returns the AccountToken errors, or the plex access errors when the user's Plex Account can't use the server.
func (s *Service) CheckServerAccess(ctx context.Context, userID int64, serverURL string) error {
	token, err := s.AccountToken(ctx, userID)
	if err != nil {
		return err
	}
	return s.server.CheckAccess(ctx, s.clientID, serverURL, token)
}

type Connection struct {
	URL       string `json:"url"`
	Local     bool   `json:"local"`
	Reachable bool   `json:"reachable"`
}

type DiscoveredServer struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	Owned          bool         `json:"owned"`
	MediaSourceID  *int64       `json:"mediaSourceId"`
	MediaSourceURL *string      `json:"mediaSourceUrl"`
	Connections    []Connection `json:"connections"`
	DefaultURL     *string      `json:"defaultUrl"`
}

func (s *Service) DiscoverServers(ctx context.Context, userID int64) ([]DiscoveredServer, error) {
	token, err := s.AccountToken(ctx, userID)
	if err != nil {
		return nil, err
	}
	servers, err := s.Servers(ctx, token)
	if err != nil {
		return nil, err
	}
	sources, err := s.db.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	sourceIDs := make(map[string]int64, len(sources))
	for _, src := range sources {
		sourceIDs[src.URL] = src.ID
	}

	out := make([]DiscoveredServer, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		out[i] = DiscoveredServer{ID: srv.ID, Name: srv.Name, Owned: srv.Owned, MediaSourceURL: srv.SavedURL(sourceIDs)}
		if out[i].MediaSourceURL != nil {
			id := sourceIDs[*out[i].MediaSourceURL]
			out[i].MediaSourceID = &id
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].Connections = s.probeConnections(ctx, token, srv)
			out[i].DefaultURL = defaultConnectionURL(out[i].Connections)
		}()
	}
	wg.Wait()
	return out, nil
}

// probeConnections checks every connection in parallel, listing local ones before remote ones.
func (s *Service) probeConnections(ctx context.Context, token string, srv plex.Server) []Connection {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	conns := make([]Connection, 0, len(srv.LocalConnections)+len(srv.RemoteConnections))
	for _, uri := range srv.LocalConnections {
		conns = append(conns, Connection{URL: uri, Local: true})
	}
	for _, uri := range srv.RemoteConnections {
		conns = append(conns, Connection{URL: uri})
	}
	var wg sync.WaitGroup
	for i := range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conns[i].Reachable = s.server.CheckAccess(ctx, s.clientID, conns[i].URL, token) == nil
		}()
	}
	wg.Wait()
	return conns
}

// defaultConnectionURL prefers short URLs to avoid long plex.direct addresses.
func defaultConnectionURL(conns []Connection) *string {
	var best *string
	for _, c := range conns {
		if c.Reachable && (best == nil || len(c.URL) < len(*best)) {
			best = &c.URL
		}
	}
	return best
}
