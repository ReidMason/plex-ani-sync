package plex

import (
	"context"
	"errors"
	"net/url"
	"slices"

	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const ProductName = "Plex Ani Sync"

var ErrUnauthorized = errors.New("plex token rejected")

type PIN struct {
	ID   int64
	Code string
}

// Client is the subset of plex.tv this app uses: the PIN sign-in flow and the username lookup.
type Client interface {
	CreatePIN(ctx context.Context, clientID string) (PIN, error)
	// CheckPIN returns the account token once the PIN is approved, or "" while it is pending.
	CheckPIN(ctx context.Context, clientID string, pin PIN) (string, error)
	Username(ctx context.Context, clientID, token string) (string, error)
	// AccountID stays the same when the account is renamed or signs in again.
	AccountID(ctx context.Context, clientID, token string) (string, error)
	// Servers lists the Plex servers the account can access, each with its non-relay Connections.
	Servers(ctx context.Context, clientID, token string) ([]Server, error)
}

type Server struct {
	ID                string
	Name              string
	Owned             bool
	LocalConnections  []string
	RemoteConnections []string
}

// AuthURL is the plex.tv page where the user approves the PIN.
func AuthURL(clientID string, pin PIN) string {
	q := url.Values{}
	q.Set("clientID", clientID)
	q.Set("code", pin.Code)
	q.Set("context[device][product]", ProductName)
	return "https://app.plex.tv/auth#?" + q.Encode()
}

// SavedURL returns the normalised address of the Media Source that matches one of the server's Connections.
func (s Server) SavedURL(saved map[string]int64) *string {
	for _, uri := range slices.Concat(s.LocalConnections, s.RemoteConnections) {
		if normalized, err := media.NormalizeServerURL(uri); err == nil {
			if _, ok := saved[normalized]; ok {
				return &normalized
			}
		}
	}
	return nil
}
