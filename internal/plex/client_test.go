package plex_test

import (
	"strings"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

func TestAuthURLCarriesClientIdentifierAndCode(t *testing.T) {
	t.Parallel()
	u := plex.AuthURL("client-1", plex.PIN{ID: 5, Code: "abcd"})
	for _, want := range []string{"https://app.plex.tv/auth", "clientID=client-1", "code=abcd"} {
		if !strings.Contains(u, want) {
			t.Errorf("%q missing %q", u, want)
		}
	}
}
