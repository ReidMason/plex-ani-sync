package server_test

import (
	"bytes"
	"net/http"
	"testing"
	"time"
)

func assertNeedsSignIn(t *testing.T, got []mediaSource, want bool) {
	t.Helper()
	if len(got) != 2 {
		t.Fatalf("media sources %+v, want 2", got)
	}
	for _, s := range got {
		if s.NeedsSignIn != want {
			t.Errorf("%s needsSignIn = %v, want %v", s.URL, s.NeedsSignIn, want)
		}
	}
}

func TestMediaSourcesNeedSignInFromARevokedPlexAccountUntilTheUserSignsInAgain(t *testing.T) {
	t.Parallel()
	p, b, _, _ := readableAndFailing(t)
	before := b.mediaSources()
	assertNeedsSignIn(t, before, false)

	p.tv.RevokeToken("tok-a")
	p.clock.Advance(usernameTTL + time.Second)
	assertNeedsSignIn(t, b.mediaSources(), true)

	b.link(p, "tok-b", "alice_plex")
	after := b.mediaSources()
	assertNeedsSignIn(t, after, false)
	for i := range before {
		if after[i].ID != before[i].ID || after[i].URL != before[i].URL {
			t.Errorf("media source %+v, want %+v kept", after[i], before[i])
		}
	}
}

func TestMediaSourcesNeedSignInWhenTheStoredPlexAccountCannotBeRead(t *testing.T) {
	t.Parallel()
	p, b, _, _ := readableAndFailing(t)
	rotated := startApp(t, restartOf(p), withEncryptionKey(bytes.Repeat([]byte{7}, 32)))
	b2 := rotated.browser()
	b2.cookies = b.cookies

	assertNeedsSignIn(t, b2.mediaSources(), true)
}

func TestAPlexTVOutageDoesNotMarkMediaSourcesAsNeedingSignIn(t *testing.T) {
	t.Parallel()
	p, b, _, _ := readableAndFailing(t)
	p.tv.SetDown(true)

	assertNeedsSignIn(t, b.mediaSources(), false)
}

func TestMediaSourcesNeedSignInAsSoonAsASyncFindsThePlexAccountRevoked(t *testing.T) {
	t.Parallel()
	p, b, _, failing := readableAndFailing(t)
	linkedToList(p, b)
	assertNeedsSignIn(t, b.mediaSources(), false)
	p.tv.RevokeToken("tok-a")
	failing.Reject("tok-a")

	b.syncNow()

	assertNeedsSignIn(t, b.mediaSources(), true)
}

func TestMediaSourcesNeedSignInAsSoonAsAReadFindsEveryMediaSourceRejectingThePlexAccount(t *testing.T) {
	t.Parallel()
	for name, read := range map[string]func(*browser) (status int, code string){
		"sync": func(b *browser) (int, string) {
			status, plan := b.syncNow()
			return status, plan.Error
		},
		"mappings list": func(b *browser) (int, string) {
			status, list := b.animeList()
			return status, list.Error
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, b, first, second := readableAndFailing(t)
			linkedToList(p, b)
			assertNeedsSignIn(t, b.mediaSources(), false)
			p.tv.RevokeToken("tok-a")
			first.Reject("tok-a")
			second.Reject("tok-a")

			status, code := read(b)

			if status != http.StatusForbidden || code != "no_access" {
				t.Errorf("status %d error %q", status, code)
			}
			assertNeedsSignIn(t, b.mediaSources(), true)
			if !b.plexNeedsReSignIn() {
				t.Error("the User isn't asked to sign in to Plex again")
			}
		})
	}
}
