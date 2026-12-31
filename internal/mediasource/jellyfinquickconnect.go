package mediasource

import (
	"context"
	"encoding/json"
	"errors"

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

// quickConnectPurpose is all that a request may be used for.
type quickConnectPurpose struct {
	UserID    int64
	ServerURL string
	// MediaSourceID is the Media Source to sign in to again, or 0 to add the server.
	MediaSourceID int64
}

// quickConnectRequest is sealed before it leaves the app, as its secret can be exchanged for a token.
type quickConnectRequest struct {
	quickConnectPurpose
	// ReplacesDeviceID is the sign-in the Media Source had when the code was given out.
	ReplacesDeviceID string
	DeviceID         string
	Secret           string
}

// CheckJellyfin returns ErrAlreadyAdded or the jellyfin.Client errors when the server cannot be added.
func (s *Service) CheckJellyfin(ctx context.Context, userID int64, rawURL string) (JellyfinServerInfo, error) {
	serverURL, err := s.checkNewJellyfin(ctx, userID, rawURL)
	if err != nil {
		return JellyfinServerInfo{}, err
	}
	return s.jellyfin.serverInfo(ctx, serverURL)
}

func (j jellyfinConnector) serverInfo(ctx context.Context, serverURL string) (JellyfinServerInfo, error) {
	enabled, err := j.client.QuickConnectEnabled(ctx, serverURL)
	return JellyfinServerInfo{QuickConnectEnabled: enabled}, err
}

// StartJellyfinQuickConnect returns the same errors as CheckJellyfin, or jellyfin.ErrQuickConnectDisabled.
func (s *Service) StartJellyfinQuickConnect(ctx context.Context, userID int64, rawURL string) (QuickConnect, error) {
	serverURL, err := s.checkNewJellyfin(ctx, userID, rawURL)
	if err != nil {
		return QuickConnect{}, err
	}
	return s.jellyfin.startQuickConnect(ctx, quickConnectPurpose{UserID: userID, ServerURL: serverURL}, "")
}

// AddJellyfinWithQuickConnect returns nil while the code awaits approval, and jellyfin.ErrQuickConnectExpired for a request that has expired or belongs to another User or server.
func (s *Service) AddJellyfinWithQuickConnect(ctx context.Context, userID int64, rawURL string, request []byte) (*MediaSource, error) {
	serverURL, err := media.NormalizeServerURL(rawURL)
	if err != nil {
		return nil, err
	}
	opened, err := s.jellyfin.openQuickConnect(quickConnectPurpose{UserID: userID, ServerURL: serverURL}, request)
	if err != nil {
		return nil, err
	}
	signIn, err := s.jellyfin.finishQuickConnect(ctx, opened)
	if err != nil || signIn == nil {
		return nil, err
	}
	// Approval already signed the app in, so a User who leaves now must still get the source.
	src, err := s.saveJellyfin(context.WithoutCancel(ctx), userID, serverURL, *signIn, func(ctx context.Context) error {
		return s.jellyfin.confirmQuickConnect(ctx, serverURL, *signIn)
	})
	if err != nil {
		return nil, err
	}
	return &src, nil
}

func (j jellyfinConnector) startQuickConnect(ctx context.Context, purpose quickConnectPurpose, replacesDeviceID string) (QuickConnect, error) {
	deviceID := uuid.NewString()
	started, err := j.client.StartQuickConnect(ctx, purpose.ServerURL, deviceID)
	if err != nil {
		return QuickConnect{}, err
	}
	plain, err := json.Marshal(quickConnectRequest{quickConnectPurpose: purpose, ReplacesDeviceID: replacesDeviceID, DeviceID: deviceID, Secret: started.Secret})
	if err != nil {
		return QuickConnect{}, err
	}
	sealed, err := j.box.Seal(plain)
	return QuickConnect{Code: started.Code, Request: sealed}, err
}

// openQuickConnect returns jellyfin.ErrQuickConnectExpired for a request issued for any other purpose.
func (j jellyfinConnector) openQuickConnect(purpose quickConnectPurpose, sealed []byte) (quickConnectRequest, error) {
	var request quickConnectRequest
	plain, err := j.box.Open(sealed)
	if err != nil || json.Unmarshal(plain, &request) != nil || request.quickConnectPurpose != purpose {
		return quickConnectRequest{}, jellyfin.ErrQuickConnectExpired
	}
	return request, nil
}

// confirmQuickConnect is needed because Jellyfin hands out the same token for a code even after it was revoked.
func (j jellyfinConnector) confirmQuickConnect(ctx context.Context, serverURL string, signIn jellyfin.SignIn) error {
	err := j.client.CheckSignIn(ctx, serverURL, signIn)
	if errors.Is(err, jellyfin.ErrSignInRejected) {
		return jellyfin.ErrQuickConnectExpired
	}
	return err
}

// finishQuickConnect returns nil while the code awaits approval.
func (j jellyfinConnector) finishQuickConnect(ctx context.Context, request quickConnectRequest) (*jellyfin.SignIn, error) {
	approved, err := j.client.QuickConnectApproved(ctx, request.ServerURL, request.Secret)
	if err != nil || !approved {
		return nil, err
	}
	signIn, err := j.client.SignInWithQuickConnect(context.WithoutCancel(ctx), request.ServerURL, request.DeviceID, request.Secret)
	if err != nil {
		return nil, err
	}
	return &signIn, nil
}
