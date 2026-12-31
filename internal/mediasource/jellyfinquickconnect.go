package mediasource

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

// JellyfinServerInfo is what a User needs to know to sign in to a Jellyfin server.
type JellyfinServerInfo struct {
	QuickConnectEnabled bool `json:"quickConnectEnabled"`
}

// QuickConnect is a code for the User to approve in Jellyfin, with the encrypted request that checks on it.
type QuickConnect struct {
	Code    string `json:"code"`
	Request []byte `json:"request"`
}

// quickConnectRequest is sealed before it leaves the app, as its secret can be exchanged for a token.
type quickConnectRequest struct {
	UserID    int64
	ServerURL string
	DeviceID  string
	Secret    string
}

// CheckJellyfin returns ErrAlreadyAdded or the jellyfin.Client errors when the server cannot be added.
func (s *Service) CheckJellyfin(ctx context.Context, userID int64, rawURL string) (JellyfinServerInfo, error) {
	serverURL, err := s.checkNewJellyfin(ctx, userID, rawURL)
	if err != nil {
		return JellyfinServerInfo{}, err
	}
	enabled, err := s.jellyfin.client.QuickConnectEnabled(ctx, serverURL)
	return JellyfinServerInfo{QuickConnectEnabled: enabled}, err
}

// StartJellyfinQuickConnect returns the same errors as CheckJellyfin, or jellyfin.ErrQuickConnectDisabled.
func (s *Service) StartJellyfinQuickConnect(ctx context.Context, userID int64, rawURL string) (QuickConnect, error) {
	serverURL, err := s.checkNewJellyfin(ctx, userID, rawURL)
	if err != nil {
		return QuickConnect{}, err
	}
	return s.jellyfin.startQuickConnect(ctx, userID, serverURL)
}

// AddJellyfinWithQuickConnect returns nil while the code awaits approval, and jellyfin.ErrQuickConnectExpired for a request that has expired or belongs to another User or server.
func (s *Service) AddJellyfinWithQuickConnect(ctx context.Context, userID int64, rawURL string, request []byte) (*MediaSource, error) {
	serverURL, err := media.NormalizeServerURL(rawURL)
	if err != nil {
		return nil, err
	}
	signIn, err := s.jellyfin.finishQuickConnect(ctx, userID, serverURL, request)
	if err != nil || signIn == nil {
		return nil, err
	}
	// Approval already signed the app in, so a User who leaves now must still get the source.
	src, err := s.saveJellyfin(context.WithoutCancel(ctx), userID, serverURL, *signIn)
	if err != nil {
		return nil, err
	}
	return &src, nil
}

func (j jellyfinConnector) startQuickConnect(ctx context.Context, userID int64, serverURL string) (QuickConnect, error) {
	deviceID := uuid.NewString()
	started, err := j.client.StartQuickConnect(ctx, serverURL, deviceID)
	if err != nil {
		return QuickConnect{}, err
	}
	plain, err := json.Marshal(quickConnectRequest{UserID: userID, ServerURL: serverURL, DeviceID: deviceID, Secret: started.Secret})
	if err != nil {
		return QuickConnect{}, err
	}
	sealed, err := j.box.Seal(plain)
	return QuickConnect{Code: started.Code, Request: sealed}, err
}

// finishQuickConnect returns nil while the code awaits approval.
func (j jellyfinConnector) finishQuickConnect(ctx context.Context, userID int64, serverURL string, sealed []byte) (*jellyfin.SignIn, error) {
	var request quickConnectRequest
	plain, err := j.box.Open(sealed)
	if err != nil || json.Unmarshal(plain, &request) != nil || request.UserID != userID || request.ServerURL != serverURL {
		return nil, jellyfin.ErrQuickConnectExpired
	}
	approved, err := j.client.QuickConnectApproved(ctx, serverURL, request.Secret)
	if err != nil || !approved {
		return nil, err
	}
	signIn, err := j.client.SignInWithQuickConnect(context.WithoutCancel(ctx), serverURL, request.DeviceID, request.Secret)
	if err != nil {
		return nil, err
	}
	return &signIn, nil
}
