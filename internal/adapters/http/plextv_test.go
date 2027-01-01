package httpadapter_test

import (
	"context"
	"errors"
	"testing"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plextest"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

func TestHTTPClientPINFlowAgainstPlexTV(t *testing.T) {
	t.Parallel()
	tv := plextest.New(t)
	client := httpadapter.NewPlexTV(tv.URL)
	ctx := context.Background()

	pin, err := client.CreatePIN(ctx, "client-1")
	if err != nil {
		t.Fatal(err)
	}
	if pin.ID == 0 || pin.Code == "" {
		t.Fatalf("pin = %+v", pin)
	}

	token, err := client.CheckPIN(ctx, "client-1", pin)
	if err != nil || token != "" {
		t.Fatalf("pending pin: token %q err %v", token, err)
	}

	tv.Approve(pin.Code, "tok-1", "alice")
	token, err = client.CheckPIN(ctx, "client-1", pin)
	if err != nil || token != "tok-1" {
		t.Fatalf("approved pin: token %q err %v", token, err)
	}

	name, err := client.Username(ctx, "client-1", "tok-1")
	if err != nil || name != "alice" {
		t.Fatalf("username %q err %v", name, err)
	}
}

func TestPlexTVAccountIDOutlivesItsNameAndSignIn(t *testing.T) {
	t.Parallel()
	tv := plextest.New(t)
	client := httpadapter.NewPlexTV(tv.URL)
	idOf := func(token string) string {
		t.Helper()
		id, err := client.AccountID(context.Background(), "client-1", token)
		if err != nil || id == "" {
			t.Fatalf("account ID %q err %v", id, err)
		}
		return id
	}
	tv.Approve("", "tok-1", "alice")
	tv.Approve("", "tok-2", "alice")
	tv.Approve("", "tok-3", "bea")
	before := idOf("tok-1")
	tv.SetUsername("tok-1", "alice-again")

	if after, again, other := idOf("tok-1"), idOf("tok-2"), idOf("tok-3"); after != before || again != before || other == before {
		t.Errorf("account %q, renamed %q, signed in again %q, another %q", before, after, again, other)
	}
	if _, err := client.AccountID(context.Background(), "client-1", "never-issued"); !errors.Is(err, plex.ErrUnauthorized) {
		t.Errorf("err = %v, want %v", err, plex.ErrUnauthorized)
	}
}

func TestHTTPClientReportsRevokedToken(t *testing.T) {
	t.Parallel()
	tv := plextest.New(t)
	client := httpadapter.NewPlexTV(tv.URL)

	_, err := client.Username(context.Background(), "client-1", "never-issued")
	if !errors.Is(err, plex.ErrUnauthorized) {
		t.Errorf("err = %v, want ErrUnauthorized", err)
	}
}

func TestHTTPClientErrorsWhenPlexTVIsDown(t *testing.T) {
	t.Parallel()
	tv := plextest.New(t)
	tv.SetDown(true)
	client := httpadapter.NewPlexTV(tv.URL)

	_, err := client.Username(context.Background(), "client-1", "tok")
	if err == nil || errors.Is(err, plex.ErrUnauthorized) {
		t.Errorf("err = %v, want a non-unauthorized error", err)
	}
	if _, err := client.CreatePIN(context.Background(), "client-1"); err == nil {
		t.Error("CreatePIN should fail")
	}
}
