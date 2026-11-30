package server_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/plextest"
)

type discoveredServer struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Owned        bool    `json:"owned"`
	Added        bool    `json:"added"`
	ReachableURL *string `json:"reachableUrl"`
}

func (b *browser) discoveredServers() (int, []discoveredServer) {
	b.t.Helper()
	resp := b.do(http.MethodGet, b.app.URL+"/api/plex/servers")
	defer resp.Body.Close()
	var out []discoveredServer
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func local(uri string) plextest.Connection  { return plextest.Connection{URI: uri, Local: true} }
func remote(uri string) plextest.Connection { return plextest.Connection{URI: uri} }
func relay(uri string) plextest.Connection  { return plextest.Connection{URI: uri, Relay: true} }

func TestOwnedAndSharedServersAreListedWithTheirReachableLocalConnection(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	mine, friends := plexservertest.New(t), plexservertest.New(t)
	mine.Allow("tok-a")
	friends.Allow("tok-a")
	p.tv.SetServers("tok-a",
		plextest.Resource{ID: "id-mine", Name: "Mine", Owned: true, Connections: []plextest.Connection{local(mine.URL)}},
		plextest.Resource{Name: "Friend's", Connections: []plextest.Connection{local(friends.URL)}},
	)

	status, got := b.discoveredServers()

	if status != http.StatusOK || len(got) != 2 {
		t.Fatalf("status %d got %+v", status, got)
	}
	if got[0].ID != "id-mine" || got[0].Name != "Mine" || !got[0].Owned || got[0].ReachableURL == nil || *got[0].ReachableURL != mine.URL {
		t.Errorf("owned = %+v", got[0])
	}
	if got[1].Name != "Friend's" || got[1].Owned || got[1].ReachableURL == nil || *got[1].ReachableURL != friends.URL {
		t.Errorf("shared = %+v", got[1])
	}
}

func TestRemoteAndRelayConnectionsAreNeverProbed(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	remoteSrv, relaySrv := plexservertest.New(t), plexservertest.New(t)
	remoteSrv.Allow("tok-a")
	relaySrv.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{remote(remoteSrv.URL), relay(relaySrv.URL)}})

	_, got := b.discoveredServers()

	if len(got) != 1 || got[0].ReachableURL != nil {
		t.Errorf("got %+v, want null reachableUrl", got)
	}
	if remoteSrv.Requests() != 0 || relaySrv.Requests() != 0 {
		t.Errorf("probed remote %d relay %d times", remoteSrv.Requests(), relaySrv.Requests())
	}
}

func TestServerWithNoRespondingLocalConnectionHasNullReachableURL(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Away", Connections: []plextest.Connection{local(plexservertest.NewUnreachable(t))}})

	status, got := b.discoveredServers()

	if status != http.StatusOK || len(got) != 1 || got[0].Name != "Away" || got[0].ReachableURL != nil {
		t.Errorf("status %d got %+v", status, got)
	}
}

func TestFirstRespondingLocalConnectionBecomesTheReachableURL(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	srv := plexservertest.New(t)
	srv.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{local(plexservertest.NewUnreachable(t)), local(srv.URL)}})

	_, got := b.discoveredServers()

	if len(got) != 1 || got[0].ReachableURL == nil || *got[0].ReachableURL != srv.URL {
		t.Errorf("got %+v", got)
	}
}

func TestServerAlreadyAddedAsAMediaSourceIsMarkedAdded(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	added, other := plexservertest.New(t), plexservertest.New(t)
	added.Allow("tok-a")
	other.Allow("tok-a")
	b.mustAdd(added.URL)
	p.tv.SetServers("tok-a",
		plextest.Resource{Name: "Added", Owned: true, Connections: []plextest.Connection{local(added.URL)}},
		plextest.Resource{Name: "Other", Owned: true, Connections: []plextest.Connection{local(other.URL)}},
	)

	_, got := b.discoveredServers()

	if len(got) != 2 || !got[0].Added || got[1].Added {
		t.Errorf("got %+v", got)
	}
}

func TestPlexTVFailureListingServersIsAnUpstreamError(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	p.tv.SetDown(true)

	status, _ := b.discoveredServers()

	if status != http.StatusBadGateway {
		t.Errorf("status %d, want 502", status)
	}
}

func TestListingServersWithoutALinkedPlexAccountIsRejected(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")

	resp := b.do(http.MethodGet, b.app.URL+"/api/plex/servers")
	defer resp.Body.Close()
	var e mediaError
	_ = json.NewDecoder(resp.Body).Decode(&e)

	if resp.StatusCode != http.StatusConflict || e.Error != "plex_not_linked" {
		t.Errorf("got %d %q", resp.StatusCode, e.Error)
	}
}

func TestHTTPSLocalConnectionsAreDiscovered(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	srv := plexservertest.New(t)
	srv.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Secure", Owned: true, Connections: []plextest.Connection{{URI: srv.URL, Local: true, HTTPS: true}}})

	_, got := b.discoveredServers()

	if len(got) != 1 || got[0].ReachableURL == nil || *got[0].ReachableURL != srv.URL {
		t.Fatalf("got %+v", got)
	}
}
