package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const probeTimeout = 2 * time.Second

type discoveredServerJSON struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Owned         bool    `json:"owned"`
	MediaSourceID *int64  `json:"mediaSourceId"`
	ReachableURL  *string `json:"reachableUrl"`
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
		out[i] = discoveredServerJSON{ID: srv.ID, Name: srv.Name, Owned: srv.Owned, MediaSourceID: srv.MediaSourceID(sourceIDs)}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].ReachableURL = pa.firstReachable(r.Context(), token, srv.LocalConnections)
			if out[i].ReachableURL == nil {
				out[i].ReachableURL = pa.firstReachable(r.Context(), token, srv.RemoteConnections)
			}
		}()
	}
	wg.Wait()
	writeJSON(w, out)
}

// firstReachable probes every connection in parallel and returns the first to answer, or nil.
func (pa *plexAccount) firstReachable(ctx context.Context, token string, uris []string) *string {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	reachable := make(chan string, len(uris))
	var wg sync.WaitGroup
	for _, uri := range uris {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if pa.server.CheckAccess(ctx, pa.clientID, uri, token) == nil {
				reachable <- uri
			}
		}()
	}
	go func() { wg.Wait(); close(reachable) }()
	if uri, ok := <-reachable; ok {
		return &uri
	}
	return nil
}
