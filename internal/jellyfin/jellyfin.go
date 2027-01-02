// Package jellyfin describes what the app needs from a Jellyfin server.
package jellyfin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

var (
	ErrNotJellyfin          = errors.New("not a jellyfin server")
	ErrSetupUnfinished      = errors.New("jellyfin server setup is unfinished")
	ErrUnsupportedVersion   = errors.New("jellyfin server is older than 12.0")
	ErrWrongCredentials     = errors.New("jellyfin rejected the username or password")
	ErrQuickConnectDisabled = errors.New("quick connect is turned off")
	ErrQuickConnectExpired  = errors.New("quick connect code expired or unknown")
	// ErrSignInRejected is a media.ErrNoAccess that only signing in again can fix.
	ErrSignInRejected = fmt.Errorf("jellyfin rejected the sign-in: %w", media.ErrNoAccess)
)

// SignIn is a Jellyfin user's access to one server, tied to the device ID it was made with.
type SignIn struct {
	Token    string
	UserID   string
	DeviceID string
}

// QuickConnect is a request to sign in that a Jellyfin user approves by its code. Once approved, anyone with the secret can sign in as that user.
type QuickConnect struct {
	Code   string
	Secret string
}

// Client talks to one Jellyfin server at a time, given per call. Any call can return media.ErrInvalidURL, media.ErrUnreachable or ErrNotJellyfin.
type Client interface {
	// CheckServer returns ErrUnsupportedVersion or ErrSetupUnfinished when the server can't be signed in to.
	CheckServer(ctx context.Context, serverURL string) error
	// ServerID is the same at every address of a server.
	ServerID(ctx context.Context, serverURL string) (string, error)
	// SignInWithPassword returns ErrWrongCredentials, or media.ErrNoAccess when the server refuses the user. Reusing a device ID ends its previous sign-in on that server.
	SignInWithPassword(ctx context.Context, serverURL, deviceID, username, password string) (SignIn, error)
	QuickConnectEnabled(ctx context.Context, serverURL string) (bool, error)
	// StartQuickConnect returns ErrQuickConnectDisabled when the server has it turned off. The sign-in it leads to belongs to the device ID.
	StartQuickConnect(ctx context.Context, serverURL, deviceID string) (QuickConnect, error)
	// QuickConnectApproved returns ErrQuickConnectExpired for a secret the server no longer knows, or ErrQuickConnectDisabled.
	QuickConnectApproved(ctx context.Context, serverURL, secret string) (bool, error)
	// SignInWithQuickConnect returns ErrQuickConnectExpired unless the request is approved, or ErrQuickConnectDisabled. Repeating it returns the same sign-in, even once that has been revoked.
	SignInWithQuickConnect(ctx context.Context, serverURL, deviceID, secret string) (SignIn, error)
	// CheckSignIn returns ErrSignInRejected when the sign-in no longer works, or media.ErrNoAccess when the server refuses the user.
	CheckSignIn(ctx context.Context, serverURL string, s SignIn) error
	// SignOut revokes the sign-in's token, and succeeds when the server has already revoked it.
	SignOut(ctx context.Context, serverURL string, s SignIn) error
	// Libraries returns only libraries of TV shows. It returns ErrSignInRejected when the sign-in no longer works, or media.ErrNoAccess when the server refuses the user.
	Libraries(ctx context.Context, serverURL string, s SignIn) ([]media.Library, error)
	// Shows returns every Episode that has a file, with the signed-in user's watched state. It includes specials, and fails like Libraries.
	Shows(ctx context.Context, serverURL string, s SignIn, libraryKey string) ([]media.Show, error)
	// ShowsWithFiles is Shows with the Files and AddedAt of every Copy that the server gives any for. It fails if the versions of an item can't be read.
	ShowsWithFiles(ctx context.Context, serverURL string, s SignIn, libraryKey string) ([]media.Show, error)
	// DetailedShows is Shows with the Details of every Copy. It also has Episodes whose Show the server can't name.
	DetailedShows(ctx context.Context, serverURL string, s SignIn, libraryKey string) ([]media.Show, error)
	// ListShows is Shows without their Seasons. Of a Show split over several folders it has only one copy.
	ListShows(ctx context.Context, serverURL string, s SignIn, libraryKey string) ([]media.Show, error)
	// UnlistedShow finds a copy that ListShows left out. It fails like PlayState.
	UnlistedShow(ctx context.Context, serverURL string, s SignIn, showID string) (media.Show, error)
	// ShowWithFiles reads what ShowsWithFiles has for one Show that ListShows gave, which is one for each copy. It fails if the Show is gone or changes while it is read.
	ShowWithFiles(ctx context.Context, serverURL string, s SignIn, listed media.Show) ([]media.Show, error)
	// PlayState fails like Libraries, or returns media.ErrItemGone.
	PlayState(ctx context.Context, serverURL string, s SignIn, itemID string) (media.PlayState, error)
	// MarkPlayed returns the play date the server then shows, which is its current time without a playedAt, and repeating it can change that date or raise the play count.
	// It fails like Libraries, or returns media.ErrItemGone, or media.ErrUnconfirmed when the item may have been marked.
	MarkPlayed(ctx context.Context, serverURL string, s SignIn, itemID string, playedAt *time.Time) (*time.Time, error)
	// MarkUnplayed also clears the play date, play count and resume position, of every Episode the item holds. It fails like MarkPlayed.
	MarkUnplayed(ctx context.Context, serverURL string, s SignIn, itemID string) error
}
