package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

const probeTimeout = 2 * time.Second

type connectionJSON struct {
	URL       string `json:"url"`
	Local     bool   `json:"local"`
	Reachable bool   `json:"reachable"`
}

type discoveredServerJSON struct {
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Owned          bool             `json:"owned"`
	MediaSourceID  *int64           `json:"mediaSourceId"`
	MediaSourceURL *string          `json:"mediaSourceUrl"`
	Connections    []connectionJSON `json:"connections"`
	DefaultURL     *string          `json:"defaultUrl"`
}

func (pa *plexAccount) registerDiscovery(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/plex/servers", a.authenticated(pa.listDiscoveredServers))
}

func (pa *plexAccount) listDiscoveredServers(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	token, err := pa.accountToken(r.Context(), s.UserID)
	if err != nil {
		pa.writeMediaError(w, err)
		return
	}
	servers, err := pa.client.Servers(r.Context(), pa.clientID, token)
	if err != nil {
		pa.upstreamError(w, err)
		return
	}
	sources, err := pa.queries.ListMediaSources(r.Context(), s.UserID)
	if err != nil {
		internalError(w, pa.logger, err)
		return
	}
	sourceIDs := make(map[string]int64, len(sources))
	for _, src := range sources {
		sourceIDs[src.Url] = src.ID
	}

	out := make([]discoveredServerJSON, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		out[i] = discoveredServerJSON{ID: srv.ID, Name: srv.Name, Owned: srv.Owned, MediaSourceURL: srv.SavedURL(sourceIDs)}
		if out[i].MediaSourceURL != nil {
			id := sourceIDs[*out[i].MediaSourceURL]
			out[i].MediaSourceID = &id
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].Connections = pa.probeConnections(r.Context(), token, srv)
			out[i].DefaultURL = defaultConnectionURL(out[i].Connections)
		}()
	}
	wg.Wait()
	writeJSON(w, out)
}

// probeConnections checks every connection in parallel, listing local ones before remote ones.
func (pa *plexAccount) probeConnections(ctx context.Context, token string, srv plex.Server) []connectionJSON {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	conns := make([]connectionJSON, 0, len(srv.LocalConnections)+len(srv.RemoteConnections))
	for _, uri := range srv.LocalConnections {
		conns = append(conns, connectionJSON{URL: uri, Local: true})
	}
	for _, uri := range srv.RemoteConnections {
		conns = append(conns, connectionJSON{URL: uri})
	}
	var wg sync.WaitGroup
	for i := range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			conns[i].Reachable = pa.server.CheckAccess(ctx, pa.clientID, conns[i].URL, token) == nil
		}()
	}
	wg.Wait()
	return conns
}

// defaultConnectionURL prefers short URLs to avoid long plex.direct addresses.
func defaultConnectionURL(conns []connectionJSON) *string {
	var best *string
	for _, c := range conns {
		if c.Reachable && (best == nil || len(c.URL) < len(*best)) {
			best = &c.URL
		}
	}
	return best
}
