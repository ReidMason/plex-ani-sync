// Package mediasource manages Users' Media Sources of every kind, including how each kind gets its credentials.
package mediasource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type Kind string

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

type connector interface {
	open(ctx context.Context, userID int64, src store.MediaSource) (OpenSource, error)
	openToUnwatch(ctx context.Context, userID int64, src store.MediaSource) (UnwatchingSource, error)
	signInsNeeded(ctx context.Context, userID int64, sources []store.MediaSource) (map[int64]bool, error)
	recheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error)
	signOut(ctx context.Context, src store.MediaSource)
	serverID(ctx context.Context, src store.MediaSource) (string, error)
	viewerID(ctx context.Context, userID int64, src store.MediaSource) (string, error)
	ownsServer(ctx context.Context, userID int64, serverID string) (bool, error)
}

type Options struct {
	PlexAccount *plexaccount.Service
	PlexServers PlexServers
	Jellyfin    jellyfin.Client
	Box         *secretbox.Box
	Store       store.Store
	Logger      *slog.Logger
	Now         func() time.Time
}

type Service struct {
	plexAccount *plexaccount.Service
	jellyfin    jellyfinConnector
	connectors  map[Kind]connector
	serverIDs   *answers[string]
	db          store.Store
}

func New(o Options) *Service {
	jellyfinServers := jellyfinConnector{client: o.Jellyfin, box: o.Box, db: o.Store, logger: o.Logger}
	return &Service{
		plexAccount: o.PlexAccount,
		jellyfin:    jellyfinServers,
		connectors: map[Kind]connector{
			KindPlex:     plexConnector{account: o.PlexAccount, servers: o.PlexServers, accountIDs: newAnswers[string](o.Now), accessible: newAnswers[[]plex.Server](o.Now)},
			KindJellyfin: jellyfinServers,
		},
		serverIDs: newAnswers[string](o.Now),
		db:        o.Store,
	}
}

type MediaSource struct {
	ID              int64                 `json:"id"`
	URL             string                `json:"url"`
	Kind            Kind                  `json:"kind"`
	NeedsSignIn     bool                  `json:"needsSignIn"`
	MirrorDirection store.MirrorDirection `json:"mirrorDirection"`
}

func mediaSourceOf(row store.MediaSource) MediaSource {
	return MediaSource{ID: row.ID, URL: row.URL, Kind: Kind(row.Kind), MirrorDirection: row.MirrorDirection}
}

func (s *Service) List(ctx context.Context, userID int64) ([]MediaSource, error) {
	rows, err := s.db.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	needed, err := s.signInsByKind(ctx, userID, rows, connector.signInsNeeded)
	if err != nil {
		return nil, err
	}
	out := make([]MediaSource, 0, len(rows))
	for _, row := range rows {
		src := mediaSourceOf(row)
		src.NeedsSignIn = needed[row.ID]
		out = append(out, src)
	}
	return out, nil
}

// SetMirrorDirection reports false when the Media Source is not the user's. It keeps the mirrored Libraries, but forgets what Mirror last saw on one that is off,
// and the unwatches made on one that can't be copied from, as those aren't meant for the others.
func (s *Service) SetMirrorDirection(ctx context.Context, userID, sourceID int64, direction store.MirrorDirection) (updated bool, err error) {
	err = s.db.InTx(ctx, func(tx store.Store) error {
		updated, err = tx.SetMirrorDirection(ctx, sourceID, userID, direction)
		if err != nil || !updated || direction.CanCopyFrom() {
			return err
		}
		if direction.CanCopyTo() {
			return tx.StopCopyingFrom(ctx, sourceID)
		}
		return tx.ForgetMirrorItemsOf(ctx, sourceID)
	})
	return updated, err
}

// Remove also signs out of a server whose sign-in belongs to the Media Source, but doesn't depend on that working.
func (s *Service) Remove(ctx context.Context, userID, sourceID int64) (deleted bool, err error) {
	// A User who leaves midway must not keep a source that was already signed out.
	ctx = context.WithoutCancel(ctx)
	src, err := s.db.MediaSource(ctx, sourceID, userID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if c, ok := s.connectors[Kind(src.Kind)]; ok {
		c.signOut(ctx, src)
	}
	return s.db.DeleteMediaSource(ctx, sourceID, userID)
}

type Library struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Selected bool   `json:"selected"`
	Mirrored bool   `json:"mirrored"`
	// Missing marks a selected or mirrored Library the server no longer offers, whose Shows aren't read.
	Missing bool `json:"missing"`
}

// ListLibraries includes selected and mirrored Libraries the server no longer offers. It returns store.ErrNotFound when the Media Source is not the user's.
func (s *Service) ListLibraries(ctx context.Context, userID, sourceID int64) ([]Library, error) {
	src, libs, err := s.loadLibraries(ctx, userID, sourceID)
	if err != nil {
		return nil, err
	}
	selected, err := s.db.ListSelectedLibraries(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	mirrored, err := s.db.ListMirrorLibraries(ctx, src.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Library, 0, len(libs))
	for _, l := range libs {
		out = append(out, Library{Key: l.Key, Title: l.Title})
	}
	at := func(chosen store.SelectedLibrary) *Library {
		i := slices.IndexFunc(out, func(l Library) bool { return l.Key == chosen.Key })
		if i < 0 {
			i = len(out)
			out = append(out, Library{Key: chosen.Key, Title: chosen.Title, Missing: true})
		}
		return &out[i]
	}
	for _, l := range selected {
		at(l).Selected = true
	}
	for _, l := range mirrored {
		at(l).Mirrored = true
	}
	return out, nil
}

// SelectAnimeLibraries returns store.ErrNotFound when the Media Source is not the user's and ErrUnknownLibrary for a key the server lacks, unless it was already selected.
func (s *Service) SelectAnimeLibraries(ctx context.Context, userID, sourceID int64, keys []string) error {
	return s.replaceLibraries(ctx, userID, sourceID, keys, store.Store.ListSelectedLibraries, store.Store.ClearAnimeLibrariesExcept, store.Store.AddAnimeLibraries)
}

// SelectMirrorLibraries fails like SelectAnimeLibraries.
func (s *Service) SelectMirrorLibraries(ctx context.Context, userID, sourceID int64, keys []string) error {
	return s.replaceLibraries(ctx, userID, sourceID, keys, store.Store.ListMirrorLibraries, store.Store.ClearMirrorLibrariesExcept, store.Store.AddMirrorLibraries)
}

func (s *Service) replaceLibraries(
	ctx context.Context, userID, sourceID int64, keys []string,
	list func(store.Store, context.Context, int64) ([]store.SelectedLibrary, error),
	clearExcept func(store.Store, context.Context, int64, []string) error,
	add func(store.Store, context.Context, int64, []store.SelectedLibrary) error,
) error {
	src, libs, err := s.loadLibraries(ctx, userID, sourceID)
	if err != nil {
		return err
	}
	return s.db.InTx(ctx, func(tx store.Store) error {
		previous, err := list(tx, ctx, src.ID)
		if err != nil {
			return err
		}
		titles := map[string]string{}
		for _, l := range previous {
			titles[l.Key] = l.Title
		}
		for _, l := range libs {
			titles[l.Key] = l.Title
		}
		var chosen []store.SelectedLibrary
		for _, key := range slices.Compact(slices.Sorted(slices.Values(keys))) {
			title, known := titles[key]
			if !known {
				return ErrUnknownLibrary
			}
			chosen = append(chosen, store.SelectedLibrary{Key: key, Title: title})
		}
		if err := clearExcept(tx, ctx, src.ID, keys); err != nil {
			return err
		}
		return add(tx, ctx, src.ID, chosen)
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

// OpenSource reads and marks items on one Media Source with the credentials it was opened with. Any call returns a SignInError when the server's answer already shows that only signing in again will help.
type OpenSource interface {
	// SignInID changes when the User signs in to this Media Source again, possibly as someone else. It is empty for kinds that don't sign in per source.
	SignInID() string
	// Identity names the server and the account signed in to it, whichever address it is reached at. Two Media Sources with the same one share their watched state.
	Identity(ctx context.Context) (string, error)
	// AccountID says whose watched state the server gives, for kinds whose Identity is only the server. It is empty for any other.
	AccountID(ctx context.Context) (string, error)
	// Libraries returns only libraries that hold shows.
	Libraries(ctx context.Context) ([]media.Library, error)
	// Shows includes specials.
	Shows(ctx context.Context, libraryKey string) ([]media.Show, error)
	// ShowsWithFiles is Shows with the Files and AddedAt of every Copy, for a Mirror. It can take longer.
	ShowsWithFiles(ctx context.Context, libraryKey string) ([]media.Show, error)
	// DetailedShows is Shows with the Details of every Copy, for a Backup.
	DetailedShows(ctx context.Context, libraryKey string) ([]media.Show, error)
	// ListShows is Shows without their Seasons, and with the ID of each.
	ListShows(ctx context.Context, libraryKey string) ([]media.Show, error)
	// UnlistedShow finds a Show by its ID that ListShows left out as another copy of one it has. It can also return media.ErrItemGone.
	UnlistedShow(ctx context.Context, showID string) (media.Show, error)
	// ShowWithFiles reads what ShowsWithFiles has for one Show that ListShows gave, including the copies it left out.
	ShowWithFiles(ctx context.Context, listed media.Show) ([]media.Show, error)
	// PlayState can also return media.ErrItemGone.
	PlayState(ctx context.Context, itemID string) (media.PlayState, error)
	// MarkPlayed returns the play date the server then shows, which can differ from playedAt, and repeating it can raise the play count.
	// It can also return media.ErrItemGone, or media.ErrUnconfirmed when the item may have been marked.
	MarkPlayed(ctx context.Context, itemID string, playedAt *time.Time) (*time.Time, error)
}

// UnwatchingSource can also destroy watch history. It is apart from OpenSource so that nothing does by accident: only a Restore and the unwatches of a Mirror
// open one, and both back the server up through it first.
type UnwatchingSource interface {
	OpenSource
	// MarkUnplayed also clears the item's play date, play count and resume position, even when it is already unplayed.
	// It can also return media.ErrItemGone, or media.ErrUnconfirmed when the item may have been marked.
	MarkUnplayed(ctx context.Context, itemID string) error
}

func identityOf(kind Kind, parts ...string) string {
	return strings.Join(append([]string{string(kind)}, parts...), ":")
}

// IdentityNamesUser says whether the Identity of this kind of server differs between its users.
func (k Kind) IdentityNamesUser() bool { return k != KindPlex }

// ListsFilesWhole says whether a file holding several Episodes is one item there, rather than one for each.
func (k Kind) ListsFilesWhole() bool { return k == KindJellyfin }

// IsSameServer compares two Identities of a kind, whichever users they name.
func (k Kind) IsSameServer(a, b string) bool { return k.serverOf(a) == k.serverOf(b) }

func (k Kind) serverOf(identity string) string {
	if !k.IdentityNamesUser() {
		return identity
	}
	// A kind and a server come before the user.
	parts := strings.SplitN(identity, ":", 3)
	return strings.Join(parts[:min(len(parts), 2)], ":")
}

// Open returns an UnknownKindError for a kind it can't read and a SignInError when the User has no usable sign-in for the Media Source. It doesn't contact the server.
func (s *Service) Open(ctx context.Context, userID int64, src store.MediaSource) (OpenSource, error) {
	c, ok := s.connectors[Kind(src.Kind)]
	if !ok {
		return nil, UnknownKindError{Kind(src.Kind)}
	}
	return c.open(ctx, userID, src)
}

// OpenToUnwatch fails like Open.
func (s *Service) OpenToUnwatch(ctx context.Context, userID int64, src store.MediaSource) (UnwatchingSource, error) {
	c, ok := s.connectors[Kind(src.Kind)]
	if !ok {
		return nil, UnknownKindError{Kind(src.Kind)}
	}
	return c.openToUnwatch(ctx, userID, src)
}

// RecheckSignIns reports, by Media Source ID, which of the sources that rejected their credentials need the User to sign in again.
func (s *Service) RecheckSignIns(ctx context.Context, userID int64, rejected []store.MediaSource) (map[int64]bool, error) {
	return s.signInsByKind(ctx, userID, rejected, connector.recheckSignIns)
}

type signInCheck func(connector, context.Context, int64, []store.MediaSource) (map[int64]bool, error)

func (s *Service) signInsByKind(ctx context.Context, userID int64, sources []store.MediaSource, check signInCheck) (map[int64]bool, error) {
	byKind := map[Kind][]store.MediaSource{}
	for _, src := range sources {
		byKind[Kind(src.Kind)] = append(byKind[Kind(src.Kind)], src)
	}
	needed := map[int64]bool{}
	for kind, group := range byKind {
		c, ok := s.connectors[kind]
		if !ok {
			continue
		}
		ofKind, err := check(c, ctx, userID, group)
		if err != nil {
			return nil, err
		}
		maps.Copy(needed, ofKind)
	}
	return needed, nil
}
