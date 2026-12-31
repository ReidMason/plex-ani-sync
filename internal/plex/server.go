package plex

import (
	"context"
	"errors"
)

var (
	ErrUnreachable   = errors.New("plex server unreachable")
	ErrNotPlexServer = errors.New("not a plex server")
	ErrNoAccess      = errors.New("plex account has no access to server")
)

type ServerClient interface {
	// CheckAccess returns ErrUnreachable, ErrNotPlexServer or ErrNoAccess when the server cannot be used with token.
	CheckAccess(ctx context.Context, clientID, serverURL, token string) error
}
