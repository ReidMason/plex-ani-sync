// Package plexaccount links a user's Plex Account and manages their Media Sources, Libraries and server discovery.
package plexaccount

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	clientIdentifierSetting = "plex_client_identifier"
	probeTimeout            = 2 * time.Second
)

type Kind string

const KindPlex Kind = "plex"

var (
	ErrNotLinked      = errors.New("plex account not linked")
	ErrAlreadyAdded   = errors.New("media source already added")
	ErrUnknownLibrary = errors.New("unknown library")
	ErrUnusableSignIn = errors.New("stored plex sign-in unusable")
)

// UpstreamError marks a failure of a plex.tv request.
type UpstreamError struct{ error }

func (e UpstreamError) Unwrap() error { return e.error }

type Options struct {
	Version     string
	Client      plex.Client
	Server      plex.ServerClient
	Sources     map[Kind]media.Source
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
	sources   map[Kind]media.Source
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
		sources:   o.Sources,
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
		s.logger.Warn("open plex token failed", "error", err)
		s.usernames.evict(userID)
		return "", true
	}
	username, err := s.client.Username(ctx, s.clientID, string(token))
	if errors.Is(err, plex.ErrUnauthorized) {
		s.usernames.evict(userID)
		return "", true
	}
	if err != nil {
		s.logger.Warn("plex username refresh failed", "error", err)
		name, _ := s.usernames.stale(userID)
		return name, false
	}
	s.usernames.store(userID, username)
	return username, false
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

type MediaSource struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Kind        Kind   `json:"kind"`
	NeedsSignIn bool   `json:"needsSignIn"`
}

func (s *Service) RemoveMediaSource(ctx context.Context, id, userID int64) (deleted bool, err error) {
	return s.db.DeleteMediaSource(ctx, id, userID)
}

func (s *Service) ListMediaSources(ctx context.Context, userID int64) ([]MediaSource, error) {
	rows, err := s.db.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]MediaSource, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	plexNeedsSignIn, err := s.needsSignIn(ctx, userID, s.refreshUsername)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		kind := Kind(row.Kind)
		out = append(out, MediaSource{ID: row.ID, URL: row.URL, Kind: kind, NeedsSignIn: kind == KindPlex && plexNeedsSignIn})
	}
	return out, nil
}

// AddMediaSource returns media.ErrInvalidURL, ErrNotLinked, ErrAlreadyAdded or the plex access errors when the source cannot be added.
func (s *Service) AddMediaSource(ctx context.Context, userID int64, rawURL string) (MediaSource, error) {
	serverURL, err := media.NormalizeServerURL(rawURL)
	if err != nil {
		return MediaSource{}, err
	}
	token, err := s.AccountToken(ctx, userID)
	if err != nil {
		return MediaSource{}, err
	}
	if err := s.server.CheckAccess(ctx, s.clientID, serverURL, token); err != nil {
		return MediaSource{}, err
	}
	row, err := s.db.InsertMediaSource(ctx, userID, serverURL, string(KindPlex))
	if errors.Is(err, store.ErrNotFound) {
		return MediaSource{}, ErrAlreadyAdded
	}
	if err != nil {
		return MediaSource{}, err
	}
	return MediaSource{ID: row.ID, URL: row.URL, Kind: Kind(row.Kind)}, nil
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

type Library struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Selected bool   `json:"selected"`
}

// ListLibraries returns store.ErrNotFound when the Media Source is not the user's.
func (s *Service) ListLibraries(ctx context.Context, userID, sourceID int64) ([]Library, error) {
	src, libs, err := s.loadLibraries(ctx, userID, sourceID)
	if err != nil {
		return nil, err
	}
	keys, err := s.db.ListAnimeLibraryKeys(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Library, 0, len(libs))
	for _, l := range libs {
		out = append(out, Library{Key: l.Key, Title: l.Title, Selected: slices.Contains(keys, l.Key)})
	}
	return out, nil
}

// SelectAnimeLibraries returns store.ErrNotFound when the Media Source is not the user's and ErrUnknownLibrary for a key the server lacks.
func (s *Service) SelectAnimeLibraries(ctx context.Context, userID, sourceID int64, keys []string) error {
	src, libs, err := s.loadLibraries(ctx, userID, sourceID)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if !slices.ContainsFunc(libs, func(l media.Library) bool { return l.Key == k }) {
			return ErrUnknownLibrary
		}
	}
	return s.db.InTx(ctx, func(tx store.Store) error {
		if err := tx.ClearAnimeLibraries(ctx, src.ID); err != nil {
			return err
		}
		return tx.AddAnimeLibraries(ctx, src.ID, slices.Compact(slices.Sorted(slices.Values(keys))))
	})
}

func (s *Service) loadLibraries(ctx context.Context, userID, sourceID int64) (store.MediaSource, []media.Library, error) {
	src, err := s.db.MediaSource(ctx, sourceID, userID)
	if err != nil {
		return src, nil, err
	}
	token, err := s.AccountToken(ctx, userID)
	if err != nil {
		return src, nil, err
	}
	libs, err := s.LibrariesOf(ctx, src.Kind, media.Connection{URL: src.URL, Token: token})
	if err != nil {
		return src, nil, err
	}
	return src, libs, nil
}

func (s *Service) LibrariesOf(ctx context.Context, kind string, c media.Connection) ([]media.Library, error) {
	source, ok := s.sources[Kind(kind)]
	if !ok {
		return nil, fmt.Errorf("no media source for kind %q", kind)
	}
	return source.Libraries(ctx, c)
}

func (s *Service) Shows(ctx context.Context, kind string, c media.Connection, libraryKey string) ([]media.Show, error) {
	return s.sources[Kind(kind)].Shows(ctx, c, libraryKey)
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
	servers, err := s.client.Servers(ctx, s.clientID, token)
	if err != nil {
		return nil, UpstreamError{err}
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
