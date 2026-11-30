package server

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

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

func (p *plexLink) registerDiscovery(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/plex/servers", a.authenticated(p.listDiscoveredServers))
}

func (p *plexLink) listDiscoveredServers(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	token, err := p.accountToken(r.Context(), s.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusConflict, "plex_not_linked")
		return
	}
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	servers, err := p.client.Servers(r.Context(), p.clientID, token)
	if err != nil {
		p.upstreamError(w, err)
		return
	}
	sources, err := p.queries.ListMediaSources(r.Context(), s.UserID)
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	sourceIDs := make(map[string]int64, len(sources))
	for _, src := range sources {
		sourceIDs[src.Url] = src.ID
	}

	out := make([]discoveredServerJSON, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		p.logger.Info("discovered server", "name", srv.Name, "owned", srv.Owned, "local", srv.LocalConnections, "remote", srv.RemoteConnections)
		out[i] = discoveredServerJSON{ID: srv.ID, Name: srv.Name, Owned: srv.Owned, MediaSourceID: srv.MediaSourceID(sourceIDs)}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].ReachableURL = p.firstReachable(r.Context(), token, srv.LocalConnections)
			if out[i].ReachableURL == nil {
				out[i].ReachableURL = p.firstReachable(r.Context(), token, srv.RemoteConnections)
			}
		}()
	}
	wg.Wait()
	writeJSON(w, out)
}

// firstReachable probes every connection in parallel and returns the first to answer, or nil.
func (p *plexLink) firstReachable(ctx context.Context, token string, uris []string) *string {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	reachable := make(chan string, len(uris))
	var wg sync.WaitGroup
	for _, uri := range uris {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := p.server.CheckAccess(ctx, p.clientID, uri, token)
			p.logger.Info("probed connection", "uri", uri, "error", err)
			if err == nil {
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
