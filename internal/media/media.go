package media

import (
	"context"
	"errors"
	"time"
)

var (
	ErrUnreachable = errors.New("media source unreachable")
	ErrNoAccess    = errors.New("media source rejected credentials")
	ErrItemGone    = errors.New("media source no longer has the item")
	// ErrUnconfirmed means a write may or may not have taken effect.
	ErrUnconfirmed = errors.New("media source did not confirm the write")
)

type Connection struct {
	URL   string
	Token string
}

type Library struct {
	Key   string
	Title string
}

// Copy is one item on the server holding an Episode. One item can hold several Episodes.
type Copy struct {
	ItemID string
	// Files has the path of every version the item has. Shows only gives them when they cost nothing extra to read.
	Files       []string
	ExternalIDs ExternalIDs
	Watched     bool
	// LastWatchedAt is only set when Watched.
	LastWatchedAt *time.Time
	// AddedAt is when the server says it was added, or nil when it doesn't. ShowsWithFiles always asks for it.
	AddedAt *time.Time
	// Mirrored means its play came from a Mirror or a Restore, and LastWatchedAt was corrected from FalseWatchedAt.
	Mirrored       bool
	FalseWatchedAt *time.Time
	// Details are only given by DetailedShows.
	Details *CopyDetails
}

// ShownWatchedAt is the date the server gave, even of a False Play.
func (c Copy) ShownWatchedAt() *time.Time {
	if c.Mirrored {
		return c.FalseWatchedAt
	}
	return c.LastWatchedAt
}

// CopyDetails is what else a server keeps about an item, as it gave it.
type CopyDetails struct {
	// Files is empty when the server gave none.
	Files []string
	// LastPlayedAt is also given for an item that was started but isn't played.
	LastPlayedAt *time.Time
	// PlayCount can be above 0 for an item that isn't played.
	PlayCount int
	// ResumePosition is 0 when there is none, and can be given for a played item.
	ResumePosition time.Duration
}

// PlayState is whether an item is played on its server now.
type PlayState struct {
	Played bool
	// LastPlayedAt is only set when Played, and is nil when the server gives no date.
	LastPlayedAt *time.Time
}

type Episode struct {
	Copies []Copy
	Number int
	// Unnumbered means the server gave no Number, which is then 0.
	Unnumbered    bool
	Title         string
	Watched       bool
	LastWatchedAt *time.Time
}

type Season struct {
	Number   int
	Episodes []Episode
}

type ExternalIDs struct {
	TVDB string
	TMDB string
	IMDB string
}

type Show struct {
	// ID is the server's own, and is only set by ListShows and ShowWithFiles.
	ID          string
	Title       string
	ExternalIDs ExternalIDs
	Seasons     []Season
	// LibraryKey is only set for a Mirror.
	LibraryKey string
}

// Source reads libraries and watch history from one kind of media server.
type Source interface {
	// Libraries returns only libraries that hold shows.
	Libraries(ctx context.Context, c Connection) ([]Library, error)
	// Shows includes specials.
	Shows(ctx context.Context, c Connection, libraryKey string) ([]Show, error)
	// ShowsWithFiles is Shows with the Files and AddedAt of every Copy.
	ShowsWithFiles(ctx context.Context, c Connection, libraryKey string) ([]Show, error)
	// DetailedShows is Shows with the Details of every Copy, and fails if the Library keeps changing while it is read.
	DetailedShows(ctx context.Context, c Connection, libraryKey string) ([]Show, error)
	// ListShows is Shows without their Seasons.
	ListShows(ctx context.Context, c Connection, libraryKey string) ([]Show, error)
	// ShowWithFiles reads what ShowsWithFiles has for one Show that ListShows gave, and fails if the Show is gone or changes while it is read.
	ShowWithFiles(ctx context.Context, c Connection, listed Show) ([]Show, error)
}

// Later returns the later of two dates, either of which can be unknown.
func Later(a, b *time.Time) *time.Time {
	if a == nil || b != nil && b.After(*a) {
		return b
	}
	return a
}
