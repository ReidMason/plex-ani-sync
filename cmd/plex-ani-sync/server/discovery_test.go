package server_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plexservertest"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/http/plextest"
)

type discoveredServer struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	Owned          bool         `json:"owned"`
	MediaSourceID  *int64       `json:"mediaSourceId"`
	DefaultURL     *string      `json:"defaultUrl"`
	Connections    []connection `json:"connections"`
	MediaSourceURL *string      `json:"mediaSourceUrl"`
}

type connection struct {
	URL       string `json:"url"`
	Local     bool   `json:"local"`
	Reachable bool   `json:"reachable"`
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

func TestOwnedAndSharedServersAreListedWithTheirDefaultConnection(t *testing.T) {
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
	if got[0].ID != "id-mine" || got[0].Name != "Mine" || !got[0].Owned || got[0].DefaultURL == nil || *got[0].DefaultURL != mine.URL {
		t.Errorf("owned = %+v", got[0])
	}
	if got[1].Name != "Friend's" || got[1].Owned || got[1].DefaultURL == nil || *got[1].DefaultURL != friends.URL {
		t.Errorf("shared = %+v", got[1])
	}
}

func TestRelayConnectionsAreNeverProbed(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	relaySrv := plexservertest.New(t)
	relaySrv.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{relay(relaySrv.URL)}})

	_, got := b.discoveredServers()

	if relaySrv.Requests() != 0 || got[0].DefaultURL != nil {
		t.Errorf("probed relay %d times, got %+v", relaySrv.Requests(), got)
	}
}

func TestRemoteConnectionIsTheDefaultWhenNoLocalConnectionResponds(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	remoteSrv := plexservertest.New(t)
	remoteSrv.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{local(plexservertest.NewUnreachable(t)), remote(remoteSrv.URL)}})

	_, got := b.discoveredServers()

	if got[0].DefaultURL == nil || *got[0].DefaultURL != remoteSrv.URL {
		t.Fatalf("got %+v", got)
	}
}

func TestLocalConnectionWinsATieInLengthOverRemote(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	localSrv, remoteSrv := plexservertest.New(t), plexservertest.New(t)
	localSrv.Allow("tok-a")
	remoteSrv.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{remote(remoteSrv.URL), local(localSrv.URL)}})

	_, got := b.discoveredServers()

	if got[0].DefaultURL == nil || *got[0].DefaultURL != localSrv.URL {
		t.Fatalf("got %+v", got)
	}
}

func TestServerWithNoRespondingConnectionHasNullDefaultURL(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Away", Connections: []plextest.Connection{local(plexservertest.NewUnreachable(t))}})

	status, got := b.discoveredServers()

	if status != http.StatusOK || len(got) != 1 || got[0].Name != "Away" || got[0].DefaultURL != nil {
		t.Errorf("status %d got %+v", status, got)
	}
}

func TestUnreachableConnectionsAreNeverTheDefault(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	srv := plexservertest.New(t)
	srv.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{local(plexservertest.NewUnreachable(t)), local(srv.URL)}})

	_, got := b.discoveredServers()

	if len(got) != 1 || got[0].DefaultURL == nil || *got[0].DefaultURL != srv.URL {
		t.Errorf("got %+v", got)
	}
}

func TestServerAlreadyAddedAsAMediaSourceReportsItsMediaSourceID(t *testing.T) {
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

	if len(got) != 2 || got[0].MediaSourceID == nil || got[1].MediaSourceID != nil {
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

	if len(got) != 1 || got[0].DefaultURL == nil || *got[0].DefaultURL != srv.URL {
		t.Fatalf("got %+v", got)
	}
}

func TestShortestReachableConnectionIsTheDefault(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	longer, shorter := plexservertest.New(t), plexservertest.New(t)
	longer.Allow("tok-a")
	shorter.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{local(longer.URL + "/"), remote(shorter.URL)}})

	_, got := b.discoveredServers()

	if len(got) != 1 || got[0].DefaultURL == nil || *got[0].DefaultURL != shorter.URL {
		t.Fatalf("got %+v", got)
	}
}

func TestEveryNonRelayConnectionIsListedWithItsReachability(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	up, down, relaySrv := plexservertest.New(t), plexservertest.NewUnreachable(t), plexservertest.New(t)
	up.Allow("tok-a")
	p.tv.SetServers("tok-a", plextest.Resource{Name: "Mine", Owned: true, Connections: []plextest.Connection{remote(up.URL), local(down), relay(relaySrv.URL)}})

	_, got := b.discoveredServers()

	want := []connection{{URL: down, Local: true, Reachable: false}, {URL: up.URL, Reachable: true}}
	if len(got) != 1 || !slices.Equal(got[0].Connections, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestAddedServerReportsTheAddressItWasSavedWith(t *testing.T) {
	t.Parallel()
	p := startApp(t)
	b := p.signedIn("sub-alice", "Alice")
	b.link(p, "tok-a", "alice_plex")
	chosen, other := plexservertest.New(t), plexservertest.New(t)
	chosen.Allow("tok-a")
	other.Allow("tok-a")
	b.mustAdd(chosen.URL)
	p.tv.SetServers("tok-a",
		plextest.Resource{Name: "Added", Owned: true, Connections: []plextest.Connection{remote(chosen.URL), local(other.URL)}},
		plextest.Resource{Name: "Other", Owned: true, Connections: []plextest.Connection{local(plexservertest.NewUnreachable(t))}},
	)

	_, got := b.discoveredServers()

	if len(got) != 2 || got[0].MediaSourceURL == nil || *got[0].MediaSourceURL != chosen.URL || got[1].MediaSourceURL != nil {
		t.Errorf("got %+v", got)
	}
}
