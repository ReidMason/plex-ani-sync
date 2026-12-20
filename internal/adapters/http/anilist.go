package httpadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
)

const (
	anilistTimeout    = 15 * time.Second
	defaultRetryAfter = time.Minute
)

// AniList is the HTTP transport for AniList's GraphQL API.
type AniList struct {
	url  string
	http *http.Client
	now  func() time.Time
}

// NewAniList posts to url; now is used to read an HTTP-date Retry-After and defaults to time.Now.
func NewAniList(url string, now func() time.Time) *AniList {
	if now == nil {
		now = time.Now
	}
	return &AniList{url: url, http: &http.Client{Timeout: anilistTimeout}, now: now}
}

func (a *AniList) Do(ctx context.Context, token, query string, vars map[string]any) (*anilist.Envelope, error) {
	payload, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &anilist.RateLimitedError{RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), a.now())}
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, anilist.ErrUnauthorised
	}
	var env anilist.Envelope
	decodeErr := json.NewDecoder(resp.Body).Decode(&env)
	if resp.StatusCode != http.StatusOK && (decodeErr != nil || len(env.Errors) == 0) {
		return nil, fmt.Errorf("anilist: unexpected status %d", resp.StatusCode)
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("anilist: %w", decodeErr)
	}
	return &env, nil
}

func parseRetryAfter(h string, now time.Time) time.Duration {
	if secs, err := strconv.Atoi(h); err == nil && secs >= 0 {
		return time.Duration(secs) * time.Second
	}
	if at, err := http.ParseTime(h); err == nil {
		return max(at.Sub(now), 0)
	}
	return defaultRetryAfter
}

// AniListOAuth exchanges authorisation codes at AniList's token endpoint.
type AniListOAuth struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	HTTP         *http.Client
}

func NewAniListOAuth(baseURL, clientID, clientSecret, redirectURI string) *AniListOAuth {
	return &AniListOAuth{BaseURL: baseURL, ClientID: clientID, ClientSecret: clientSecret, RedirectURI: redirectURI, HTTP: &http.Client{Timeout: anilistTimeout}}
}

func (o *AniListOAuth) Exchange(ctx context.Context, code string) (string, error) {
	payload, err := json.Marshal(map[string]string{
		"grant_type": "authorization_code", "client_id": o.ClientID, "client_secret": o.ClientSecret, "redirect_uri": o.RedirectURI, "code": code,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.BaseURL+"/token", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
	}
	decodeErr := json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != http.StatusOK || decodeErr != nil || body.AccessToken == "" {
		return "", fmt.Errorf("anilist: token exchange failed with status %d", resp.StatusCode)
	}
	return body.AccessToken, nil
}
