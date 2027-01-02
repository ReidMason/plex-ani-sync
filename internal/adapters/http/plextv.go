package httpadapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

// PlexTV is the plex.tv client: the PIN sign-in flow, the username lookup and the server list.
type PlexTV struct {
	baseURL string
	http    *http.Client
}

func NewPlexTV(baseURL string) *PlexTV {
	return &PlexTV{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: 10 * time.Second}}
}

func (c *PlexTV) CreatePIN(ctx context.Context, clientID string) (plex.PIN, error) {
	var body struct {
		ID   int64  `json:"id"`
		Code string `json:"code"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/v2/pins?strong=true", clientID, "", &body); err != nil {
		return plex.PIN{}, err
	}
	return plex.PIN{ID: body.ID, Code: body.Code}, nil
}

func (c *PlexTV) CheckPIN(ctx context.Context, clientID string, pin plex.PIN) (string, error) {
	var body struct {
		AuthToken *string `json:"authToken"`
	}
	path := "/api/v2/pins/" + strconv.FormatInt(pin.ID, 10) + "?code=" + url.QueryEscape(pin.Code)
	if err := c.do(ctx, http.MethodGet, path, clientID, "", &body); err != nil {
		return "", err
	}
	if body.AuthToken == nil {
		return "", nil
	}
	return *body.AuthToken, nil
}

func (c *PlexTV) Username(ctx context.Context, clientID, token string) (string, error) {
	var body struct {
		Username string `json:"username"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v2/user", clientID, token, &body); err != nil {
		return "", err
	}
	return body.Username, nil
}

func (c *PlexTV) AccountID(ctx context.Context, clientID, token string) (string, error) {
	var body struct {
		ID int64 `json:"id"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v2/user", clientID, token, &body); err != nil {
		return "", err
	}
	if body.ID == 0 {
		return "", errors.New("plex.tv gave no account ID")
	}
	return strconv.FormatInt(body.ID, 10), nil
}

func (c *PlexTV) Servers(ctx context.Context, clientID, token string) ([]plex.Server, error) {
	var body []struct {
		ID          string `json:"clientIdentifier"`
		Name        string `json:"name"`
		Provides    string `json:"provides"`
		Owned       bool   `json:"owned"`
		Connections []struct {
			URI   string `json:"uri"`
			Local bool   `json:"local"`
			Relay bool   `json:"relay"`
		} `json:"connections"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v2/resources?includeHttps=1", clientID, token, &body); err != nil {
		return nil, err
	}
	var out []plex.Server
	for _, r := range body {
		if !slices.Contains(strings.Split(r.Provides, ","), "server") {
			continue
		}
		srv := plex.Server{ID: r.ID, Name: r.Name, Owned: r.Owned}
		for _, conn := range r.Connections {
			switch {
			case conn.Relay:
			case conn.Local:
				srv.LocalConnections = append(srv.LocalConnections, conn.URI)
			default:
				srv.RemoteConnections = append(srv.RemoteConnections, conn.URI)
			}
		}
		out = append(out, srv)
	}
	return out, nil
}

func (c *PlexTV) do(ctx context.Context, method, path, clientID, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	setPlexHeaders(req, clientID, token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return plex.ErrUnauthorized
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("plex.tv %s %s: status %d", method, strings.SplitN(path, "?", 2)[0], resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func setPlexHeaders(req *http.Request, clientID, token string) {
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Plex-Client-Identifier", clientID)
	req.Header.Set("X-Plex-Product", plex.ProductName)
	if token != "" {
		req.Header.Set("X-Plex-Token", token)
	}
}
