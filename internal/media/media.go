package media

import (
	"context"
	"errors"
	"time"
)

var (
	ErrUnreachable = errors.New("media source unreachable")
	ErrNoAccess    = errors.New("media source rejected credentials")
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
