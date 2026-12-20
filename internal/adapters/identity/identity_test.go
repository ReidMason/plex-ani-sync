package identity_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/identity"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/identity/oidctest"
	coreidentity "github.com/ReidMason/plex-ani-sync/internal/identity"
)

func newProvider(t *testing.T, fake *oidctest.Provider) coreidentity.Provider {
	t.Helper()
	p, err := identity.New(context.Background(), identity.Config{
		IssuerURL: fake.URL, ClientID: "plex-ani-sync", ClientSecret: "secret", RedirectURL: "https://app.test/auth/callback",
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func authorise(t *testing.T, p coreidentity.Provider, nonce, verifier string) string {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(p.AuthCodeURL("state-1", nonce, verifier))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if got := loc.Query().Get("state"); got != "state-1" {
		t.Fatalf("state = %q", got)
	}
	return loc.Query().Get("code")
}

func TestExchangeReturnsVerifiedUser(t *testing.T) {
	t.Parallel()
	fake := oidctest.New(t)
	fake.SignInAs("sub-42", "Ada")
	p := newProvider(t, fake)

	code := authorise(t, p, "nonce-1", "verifier-1")
	got, err := p.Exchange(context.Background(), code, "nonce-1", "verifier-1")
	if err != nil {
		t.Fatal(err)
	}
	want := coreidentity.User{Issuer: fake.URL, Subject: "sub-42", Name: "Ada"}
	if got != want {
		t.Errorf("user = %+v, want %+v", got, want)
	}
}

func TestExchangeRejectsNonceMismatch(t *testing.T) {
	t.Parallel()
	fake := oidctest.New(t)
	p := newProvider(t, fake)

	code := authorise(t, p, "nonce-1", "verifier-1")
	_, err := p.Exchange(context.Background(), code, "other", "verifier-1")
	if !errors.Is(err, coreidentity.ErrRejected) {
		t.Errorf("err = %v, want ErrRejected", err)
	}
}

func TestExchangeReportsUnreadableClaimsDistinctly(t *testing.T) {
	t.Parallel()
	fake := oidctest.New(t)
	fake.SignInWithMalformedClaims("sub-1")
	p := newProvider(t, fake)

	code := authorise(t, p, "nonce-1", "verifier-1")
	_, err := p.Exchange(context.Background(), code, "nonce-1", "verifier-1")
	if !errors.Is(err, coreidentity.ErrClaimsUnreadable) {
		t.Errorf("err = %v, want ErrClaimsUnreadable", err)
	}
	if errors.Is(err, coreidentity.ErrRejected) {
		t.Errorf("err = %v, must not be ErrRejected", err)
	}
}

func TestExchangeFailsOnUnknownCode(t *testing.T) {
	t.Parallel()
	p := newProvider(t, oidctest.New(t))

	_, err := p.Exchange(context.Background(), "bogus", "n", "v")
	if !errors.Is(err, coreidentity.ErrExchangeFailed) {
		t.Errorf("err = %v, want ErrExchangeFailed", err)
	}
}

func TestNewFailsWhenDiscoveryFails(t *testing.T) {
	t.Parallel()
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	if _, err := identity.New(context.Background(), identity.Config{IssuerURL: dead.URL}); err == nil {
		t.Error("expected discovery error")
	}
}
