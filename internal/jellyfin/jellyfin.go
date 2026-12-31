// Package jellyfin describes what the app needs from a Jellyfin server.
package jellyfin

import (
	"context"
	"errors"
)

var (
	ErrNotJellyfin        = errors.New("not a jellyfin server")
	ErrSetupUnfinished    = errors.New("jellyfin server setup is unfinished")
	ErrUnsupportedVersion = errors.New("jellyfin server is older than 12.0")
	ErrWrongCredentials   = errors.New("jellyfin rejected the username or password")
)

// SignIn is a Jellyfin user's access to one server, tied to the device ID it was made with.
type SignIn struct {
	Token    string
	UserID   string
	DeviceID string
}

// Client talks to one Jellyfin server at a time, given per call. Any call can return media.ErrInvalidURL, media.ErrUnreachable or ErrNotJellyfin.
type Client interface {
	// CheckServer returns ErrUnsupportedVersion or ErrSetupUnfinished when the server can't be signed in to.
	CheckServer(ctx context.Context, serverURL string) error
	// SignInWithPassword returns ErrWrongCredentials, or media.ErrNoAccess when the server refuses the user. Reusing a device ID ends its previous sign-in on that server.
	SignInWithPassword(ctx context.Context, serverURL, deviceID, username, password string) (SignIn, error)
	// SignOut revokes the sign-in's token, and succeeds when the server has already revoked it.
	SignOut(ctx context.Context, serverURL string, s SignIn) error
}
