package server

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

const probeTimeout = 2 * time.Second

type discoveredServerJSON struct {
	Name         string  `json:"name"`
	Owned        bool    `json:"owned"`
	Added        bool    `json:"added"`
	ReachableURL *string `json:"reachableUrl"`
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
	added := make([]string, 0, len(sources))
	for _, src := range sources {
		added = append(added, src.Url)
	}

	out := make([]discoveredServerJSON, len(servers))
	var wg sync.WaitGroup
	for i, srv := range servers {
		out[i] = discoveredServerJSON{Name: srv.Name, Owned: srv.Owned, Added: anyAdded(srv, added)}
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i].ReachableURL = p.firstReachable(r.Context(), token, srv.LocalConnections)
		}()
	}
	wg.Wait()
	writeJSON(w, out)
}

func anyAdded(srv plex.Server, added []string) bool {
	return slices.ContainsFunc(srv.LocalConnections, func(uri string) bool {
		normalized, err := plex.NormalizeServerURL(uri)
		return err == nil && slices.Contains(added, normalized)
	})
}

// firstReachable probes every connection in parallel and returns the first to answer, or nil.
func (p *plexLink) firstReachable(ctx context.Context, token string, uris []string) *string {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	won := make(chan string, len(uris))
	var wg sync.WaitGroup
	for _, uri := range uris {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p.server.CheckAccess(ctx, p.clientID, uri, token) == nil {
				won <- uri
			}
		}()
	}
	go func() { wg.Wait(); close(won) }()
	if uri, ok := <-won; ok {
		return &uri
	}
	return nil
}
