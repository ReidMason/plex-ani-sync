// Package identity adapts an OIDC provider to the core identity port.
package identity

import (
	"context"
	"fmt"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	coreidentity "github.com/ReidMason/plex-ani-sync/internal/identity"
)

const discoveryTimeout = 10 * time.Second

type Config struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string
	RedirectURL  string
}

type provider struct {
	oauth    *oauth2.Config
	issuer   string
	verifier *oidc.IDTokenVerifier
}

// New performs OIDC discovery and returns a provider for the configured issuer.
func New(ctx context.Context, cfg Config) (coreidentity.Provider, error) {
	discoverCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	p, err := oidc.NewProvider(discoverCtx, cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery failed for OIDC_ISSUER_URL %q: %w", cfg.IssuerURL, err)
	}
	return &provider{
		oauth: &oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     p.Endpoint(),
			RedirectURL:  cfg.RedirectURL,
			Scopes:       []string{oidc.ScopeOpenID, "profile"},
		},
		issuer:   cfg.IssuerURL,
		verifier: p.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
	}, nil
}

func (p *provider) AuthCodeURL(state, nonce, verifier string) string {
	return p.oauth.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
}

func (p *provider) Exchange(ctx context.Context, code, nonce, verifier string) (coreidentity.User, error) {
	token, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return coreidentity.User{}, fmt.Errorf("%w: %w", coreidentity.ErrExchangeFailed, err)
	}
	rawID, _ := token.Extra("id_token").(string)
	idToken, err := p.verifier.Verify(ctx, rawID)
	if err != nil {
		return coreidentity.User{}, fmt.Errorf("%w: %w", coreidentity.ErrRejected, err)
	}
	if idToken.Nonce != nonce {
		return coreidentity.User{}, fmt.Errorf("%w: nonce mismatch", coreidentity.ErrRejected)
	}
	var claims struct {
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return coreidentity.User{}, fmt.Errorf("%w: %w", coreidentity.ErrClaimsUnreadable, err)
	}
	return coreidentity.User{Issuer: p.issuer, Subject: idToken.Subject, Name: claims.Name, PreferredUsername: claims.PreferredUsername}, nil
}
