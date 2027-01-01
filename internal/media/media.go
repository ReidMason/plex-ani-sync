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
	// Files are only given by servers that list a file holding several Episodes as an item for each.
	Files       []string
	ExternalIDs ExternalIDs
	Watched     bool
	// LastWatchedAt is only set when Watched.
	LastWatchedAt *time.Time
	// Mirrored means its play came from a Mirror, and LastWatchedAt was corrected.
	Mirrored bool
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
	Title       string
	ExternalIDs ExternalIDs
	Seasons     []Season
}

// Source reads libraries and watch history from one kind of media server.
type Source interface {
	// Libraries returns only libraries that hold shows.
	Libraries(ctx context.Context, c Connection) ([]Library, error)
	// Shows includes specials.
	Shows(ctx context.Context, c Connection, libraryKey string) ([]Show, error)
}

// Later returns the later of two dates, either of which can be unknown.
func Later(a, b *time.Time) *time.Time {
	if a == nil || b != nil && b.After(*a) {
		return b
	}
	return a
}
