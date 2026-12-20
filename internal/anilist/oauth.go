package anilist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

const viewerQuery = `query { Viewer { name } }`

// ErrUnauthorised means AniList rejected the access token.
var ErrUnauthorised = errors.New("anilist: token rejected")

// CodeExchanger trades an authorisation code for an access token.
type CodeExchanger interface {
	Exchange(ctx context.Context, code string) (string, error)
}

// OAuth runs the authorization-code grant against AniList.
type OAuth struct {
	BaseURL     string
	ClientID    string
	RedirectURI string
	Exchanger   CodeExchanger
}

func (o OAuth) AuthoriseURL(state string) string {
	q := url.Values{"client_id": {o.ClientID}, "redirect_uri": {o.RedirectURI}, "response_type": {"code"}, "state": {state}}
	return o.BaseURL + "/authorize?" + q.Encode()
}

// Exchange trades an authorisation code for an access token.
func (o OAuth) Exchange(ctx context.Context, code string) (string, error) {
	return o.Exchanger.Exchange(ctx, code)
}

// Viewer returns the username of the account token belongs to, or ErrUnauthorised.
func (c *Client) Viewer(ctx context.Context, token string) (string, error) {
	env, err := c.send(ctx, interactive, token, viewerQuery, nil)
	if err != nil {
		return "", err
	}
	for _, e := range env.Errors {
		if e.Status == statusUnauthorized {
			return "", ErrUnauthorised
		}
	}
	if len(env.Errors) > 0 {
		return "", fmt.Errorf("anilist: %s", env.Errors[0].Message)
	}
	var data struct {
		Viewer struct {
			Name string `json:"name"`
		} `json:"Viewer"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil || data.Viewer.Name == "" {
		return "", fmt.Errorf("anilist: viewer response unreadable")
	}
	return data.Viewer.Name, nil
}
