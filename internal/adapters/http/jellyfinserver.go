package httpadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
)

const (
	jellyfinProductName  = "Jellyfin Server"
	minJellyfinVersion   = 12
	jellyfinClientName   = "Plex Ani Sync"
	jellyfinClientDevice = "Server"
)

// JellyfinServer talks to one Jellyfin server at a time, given per call.
type JellyfinServer struct {
	http    *http.Client
	library *http.Client
	version string
	turns   readTurns
}

var _ jellyfin.Client = (*JellyfinServer)(nil)

// NewJellyfinServer takes the app version to identify itself with.
func NewJellyfinServer(version string) *JellyfinServer {
	return &JellyfinServer{http: newMediaServerClient(), library: newLibraryClient(), version: version}
}

// Field names are camelCase until setup is finished, which encoding/json matches too.
type jellyfinPublicInfo struct {
	ID                     string
	ProductName            string
	Version                string
	StartupWizardCompleted *bool
}

func (c *JellyfinServer) publicInfo(ctx context.Context, serverURL string) (info jellyfinPublicInfo, err error) {
	resp, err := c.send(ctx, http.MethodGet, serverURL, "/System/Info/Public", "", nil)
	if err != nil {
		return info, err
	}
	defer resp.Body.Close()
	err = decodeJellyfin(resp, &info)
	return info, err
}

func (c *JellyfinServer) ServerID(ctx context.Context, serverURL string) (string, error) {
	info, err := c.publicInfo(ctx, serverURL)
	if err != nil {
		return "", err
	}
	if info.ID == "" {
		return "", fmt.Errorf("%w: no server ID", jellyfin.ErrNotJellyfin)
	}
	return info.ID, nil
}

func (c *JellyfinServer) CheckServer(ctx context.Context, serverURL string) error {
	info, err := c.publicInfo(ctx, serverURL)
	if err != nil {
		return err
	}
	if info.ProductName != jellyfinProductName {
		return jellyfin.ErrNotJellyfin
	}
	major, _, _ := strings.Cut(info.Version, ".")
	switch n, err := strconv.Atoi(major); {
	case err != nil:
		return fmt.Errorf("%w: unreadable version", jellyfin.ErrNotJellyfin)
	case n < minJellyfinVersion:
		return jellyfin.ErrUnsupportedVersion
	case info.StartupWizardCompleted != nil && !*info.StartupWizardCompleted:
		return jellyfin.ErrSetupUnfinished
	}
	return nil
}

func (c *JellyfinServer) SignInWithPassword(ctx context.Context, serverURL, deviceID, username, password string) (jellyfin.SignIn, error) {
	resp, err := c.send(ctx, http.MethodPost, serverURL, "/Users/AuthenticateByName", c.authorization(deviceID, ""), map[string]string{"Username": username, "Pw": password})
	if err != nil {
		return jellyfin.SignIn{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return jellyfin.SignIn{}, jellyfin.ErrWrongCredentials
	}
	return decodeJellyfinSignIn(resp, deviceID)
}

func (c *JellyfinServer) QuickConnectEnabled(ctx context.Context, serverURL string) (bool, error) {
	resp, err := c.send(ctx, http.MethodGet, serverURL, "/QuickConnect/Enabled", "", nil)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	var enabled bool
	err = decodeJellyfin(resp, &enabled)
	return enabled, err
}

func (c *JellyfinServer) StartQuickConnect(ctx context.Context, serverURL, deviceID string) (jellyfin.QuickConnect, error) {
	resp, err := c.send(ctx, http.MethodPost, serverURL, "/QuickConnect/Initiate", c.authorization(deviceID, ""), nil)
	if err != nil {
		return jellyfin.QuickConnect{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return jellyfin.QuickConnect{}, jellyfin.ErrQuickConnectDisabled
	}
	var body struct{ Code, Secret string }
	if err := decodeJellyfin(resp, &body); err != nil {
		return jellyfin.QuickConnect{}, err
	}
	if body.Code == "" || body.Secret == "" {
		return jellyfin.QuickConnect{}, fmt.Errorf("%w: quick connect returned no code or secret", jellyfin.ErrNotJellyfin)
	}
	return jellyfin.QuickConnect{Code: body.Code, Secret: body.Secret}, nil
}

func (c *JellyfinServer) QuickConnectApproved(ctx context.Context, serverURL, secret string) (bool, error) {
	resp, err := c.send(ctx, http.MethodGet, serverURL, "/QuickConnect/Connect?"+url.Values{"secret": {secret}}.Encode(), "", nil)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if temporaryFailure(resp.StatusCode) {
		return false, media.ErrUnreachable
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return false, jellyfin.ErrQuickConnectDisabled
	}
	if resp.StatusCode == http.StatusNotFound {
		// Jellyfin explains itself in JSON, unlike a reverse proxy that has lost its server.
		var reason string
		if json.NewDecoder(resp.Body).Decode(&reason) != nil {
			return false, media.ErrUnreachable
		}
		return false, jellyfin.ErrQuickConnectExpired
	}
	var body struct{ Authenticated bool }
	err = decodeJellyfin(resp, &body)
	return body.Authenticated, err
}

func (c *JellyfinServer) SignInWithQuickConnect(ctx context.Context, serverURL, deviceID, secret string) (jellyfin.SignIn, error) {
	resp, err := c.send(ctx, http.MethodPost, serverURL, "/Users/AuthenticateWithQuickConnect", c.authorization(deviceID, ""), map[string]string{"Secret": secret})
	if err != nil {
		return jellyfin.SignIn{}, err
	}
	defer resp.Body.Close()
	if temporaryFailure(resp.StatusCode) {
		return jellyfin.SignIn{}, media.ErrUnreachable
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return jellyfin.SignIn{}, jellyfin.ErrQuickConnectDisabled
	case http.StatusNotFound:
		return jellyfin.SignIn{}, jellyfin.ErrQuickConnectExpired
	}
	return decodeJellyfinSignIn(resp, deviceID)
}

func temporaryFailure(status int) bool {
	return status >= http.StatusInternalServerError || status == http.StatusTooManyRequests
}

func decodeJellyfinSignIn(resp *http.Response, deviceID string) (jellyfin.SignIn, error) {
	if resp.StatusCode == http.StatusForbidden {
		return jellyfin.SignIn{}, media.ErrNoAccess
	}
	var body struct {
		AccessToken string
		User        struct{ ID string }
	}
	if err := decodeJellyfin(resp, &body); err != nil {
		return jellyfin.SignIn{}, err
	}
	if body.AccessToken == "" || body.User.ID == "" {
		return jellyfin.SignIn{}, fmt.Errorf("%w: sign-in returned no token or user", jellyfin.ErrNotJellyfin)
	}
	return jellyfin.SignIn{Token: body.AccessToken, UserID: body.User.ID, DeviceID: deviceID}, nil
}

func (c *JellyfinServer) CheckSignIn(ctx context.Context, serverURL string, s jellyfin.SignIn) error {
	resp, err := c.send(ctx, http.MethodGet, serverURL, "/Users/Me", c.authorization(s.DeviceID, s.Token), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case temporaryFailure(resp.StatusCode):
		return media.ErrUnreachable
	case resp.StatusCode == http.StatusUnauthorized:
		return jellyfin.ErrSignInRejected
	case resp.StatusCode == http.StatusForbidden:
		return media.ErrNoAccess
	}
	var user struct{ ID string }
	if err := decodeJellyfin(resp, &user); err != nil {
		return err
	}
	if user.ID != s.UserID {
		return fmt.Errorf("%w: sign-in belongs to another user", jellyfin.ErrNotJellyfin)
	}
	return nil
}

func (c *JellyfinServer) SignOut(ctx context.Context, serverURL string, s jellyfin.SignIn) error {
	resp, err := c.send(ctx, http.MethodPost, serverURL, "/Sessions/Logout", c.authorization(s.DeviceID, s.Token), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusUnauthorized {
		return fmt.Errorf("%w: sign-out returned %d", jellyfin.ErrNotJellyfin, resp.StatusCode)
	}
	return nil
}

func (c *JellyfinServer) authorization(deviceID, token string) string {
	header := fmt.Sprintf(`MediaBrowser Client="%s", Device="%s", DeviceId="%s", Version="%s"`, jellyfinClientName, jellyfinClientDevice, deviceID, c.version)
	if token != "" {
		header += fmt.Sprintf(`, Token="%s"`, token)
	}
	return header
}

func (c *JellyfinServer) send(ctx context.Context, method, serverURL, path, authorization string, body any) (*http.Response, error) {
	return sendJellyfin(ctx, c.http, method, serverURL, path, authorization, body)
}

func sendJellyfin(ctx context.Context, client *http.Client, method, serverURL, path, authorization string, body any) (*http.Response, error) {
	serverURL, err := media.NormalizeServerURL(serverURL)
	if err != nil {
		return nil, err
	}
	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, serverURL+path, &payload)
	if err != nil {
		return nil, media.ErrInvalidURL
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, unreachable(req, err)
	}
	switch resp.StatusCode {
	// A reverse proxy answers these for a server that is down, and Jellyfin the last one while it starts.
	case http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusServiceUnavailable:
		resp.Body.Close()
		return nil, unreachable(req, fmt.Errorf("returned %d", resp.StatusCode))
	}
	return resp, nil
}

func decodeJellyfin(resp *http.Response, into any) error {
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", jellyfin.ErrNotJellyfin, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return fmt.Errorf("%w: unreadable response: %v", jellyfin.ErrNotJellyfin, err)
	}
	return nil
}
