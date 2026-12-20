// Package identity defines the port core uses to sign users in through an identity provider.
package identity

import (
	"context"
	"errors"
)

var (
	ErrExchangeFailed   = errors.New("code exchange failed")
	ErrRejected         = errors.New("identity rejected")
	ErrClaimsUnreadable = errors.New("identity claims unreadable")
)

// User is a verified identity returned by the provider.
type User struct {
	Issuer            string
	Subject           string
	Name              string
	PreferredUsername string
}

type Provider interface {
	AuthCodeURL(state, nonce, verifier string) string
	// Exchange returns ErrExchangeFailed, ErrRejected or ErrClaimsUnreadable (wrapped) on failure.
	Exchange(ctx context.Context, code, nonce, verifier string) (User, error)
}
