// Package mediasource manages Users' Media Sources of every kind, including how each kind gets its credentials.
package mediasource

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type Kind string

const KindPlex Kind = "plex"

var (
	ErrAlreadyAdded   = errors.New("media source already added")
	ErrUnknownLibrary = errors.New("unknown library")
)

// SignInError marks a Media Source that can't be read until the User signs in to it again.
type SignInError struct{ error }

func (e SignInError) Unwrap() error { return e.error }

// UnknownKindError marks a Media Source of a kind this version can't read, such as one saved before a rollback.
type UnknownKindError struct{ Kind Kind }

func (e UnknownKindError) Error() string { return fmt.Sprintf("unknown media source kind %q", e.Kind) }

type Options struct {
	PlexAccount *plexaccount.Service
	Readers     map[Kind]media.Source
	Store       store.Store
}

type Service struct {
	plexAccount *plexaccount.Service
	readers     map[Kind]media.Source
	db          store.Store
}

func New(o Options) *Service {
	return &Service{plexAccount: o.PlexAccount, readers: o.Readers, db: o.Store}
}

type MediaSource struct {
	ID          int64  `json:"id"`
	URL         string `json:"url"`
	Kind        Kind   `json:"kind"`
	NeedsSignIn bool   `json:"needsSignIn"`
}

func (s *Service) List(ctx context.Context, userID int64) ([]MediaSource, error) {
	rows, err := s.db.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	needed, err := signInNeededBySource(ctx, userID, rows, s.plexAccount.NeedsSignIn)
	if err != nil {
		return nil, err
	}
	out := make([]MediaSource, 0, len(rows))
	for _, row := range rows {
		out = append(out, MediaSource{ID: row.ID, URL: row.URL, Kind: Kind(row.Kind), NeedsSignIn: needed[row.ID]})
	}
	return out, nil
}

// AddPlex returns media.ErrInvalidURL, plexaccount.ErrNotLinked, ErrAlreadyAdded or the plex access errors when the server cannot be added.
func (s *Service) AddPlex(ctx context.Context, userID int64, rawURL string) (MediaSource, error) {
	serverURL, err := media.NormalizeServerURL(rawURL)
	if err != nil {
		return MediaSource{}, err
	}
	if err := s.plexAccount.CheckServerAccess(ctx, userID, serverURL); err != nil {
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

func (s *Service) Remove(ctx context.Context, userID, sourceID int64) (deleted bool, err error) {
	return s.db.DeleteMediaSource(ctx, sourceID, userID)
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
	opened, err := s.Open(ctx, userID, src)
	if err != nil {
		return src, nil, err
	}
	libs, err := opened.Libraries(ctx)
	return src, libs, err
}

// OpenSource reads one Media Source with the credentials it was opened with.
type OpenSource struct {
	reader media.Source
	conn   media.Connection
}

// Open returns an UnknownKindError for a kind it can't read and a SignInError when the User has no usable sign-in for the Media Source. It doesn't contact the server.
func (s *Service) Open(ctx context.Context, userID int64, src store.MediaSource) (OpenSource, error) {
	kind := Kind(src.Kind)
	reader, ok := s.readers[kind]
	if !ok {
		return OpenSource{}, UnknownKindError{kind}
	}
	token, err := s.token(ctx, userID, kind)
	if err != nil {
		return OpenSource{}, err
	}
	return OpenSource{reader: reader, conn: media.Connection{URL: src.URL, Token: token}}, nil
}

func (s *Service) token(ctx context.Context, userID int64, kind Kind) (string, error) {
	switch kind {
	case KindPlex:
		token, err := s.plexAccount.AccountToken(ctx, userID)
		if errors.Is(err, plexaccount.ErrNotLinked) || errors.Is(err, plexaccount.ErrUnusableSignIn) {
			return "", SignInError{err}
		}
		return token, err
	default:
		return "", UnknownKindError{kind}
	}
}

func (o OpenSource) Libraries(ctx context.Context) ([]media.Library, error) {
	return o.reader.Libraries(ctx, o.conn)
}

func (o OpenSource) Shows(ctx context.Context, libraryKey string) ([]media.Show, error) {
	return o.reader.Shows(ctx, o.conn, libraryKey)
}

// RecheckSignIns reports, by Media Source ID, which of the sources that rejected their credentials need the User to sign in again.
func (s *Service) RecheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error) {
	return signInNeededBySource(ctx, userID, rejected, s.plexAccount.RecheckSignIn)
}

func signInNeededBySource(ctx context.Context, userID int64, sources []store.MediaSource, checkPlex func(context.Context, int64) (bool, error)) (map[int64]bool, error) {
	needed := map[int64]bool{}
	usesPlexAccount := func(src store.MediaSource) bool { return Kind(src.Kind) == KindPlex }
	if !slices.ContainsFunc(sources, usesPlexAccount) {
		return needed, nil
	}
	plexNeedsSignIn, err := checkPlex(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, src := range sources {
		needed[src.ID] = usesPlexAccount(src) && plexNeedsSignIn
	}
	return needed, nil
}
