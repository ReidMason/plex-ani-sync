package server

import (
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

func (p *plexLink) registerMaintenance(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("DELETE /api/maintenance/anilist-metadata", a.authenticated(p.clearAniListMetadata))
	mux.HandleFunc("DELETE /api/maintenance/sync-caches", a.authenticated(p.clearSyncCaches))
	mux.HandleFunc("POST /api/maintenance/mapping-dataset/refresh", a.authenticated(p.refreshMappingDataset))
	mux.HandleFunc("DELETE /api/sync/plan", a.authenticated(p.clearSyncPlan))
}

func (p *plexLink) clearAniListMetadata(w http.ResponseWriter, r *http.Request, _ dbgen.GetSessionUserRow) {
	if err := p.queries.DeleteAniListMedia(r.Context()); err != nil {
		internalError(w, p.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *plexLink) clearSyncCaches(w http.ResponseWriter, r *http.Request, _ dbgen.GetSessionUserRow) {
	if err := p.store.Clear(r.Context()); err != nil {
		internalError(w, p.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *plexLink) refreshMappingDataset(w http.ResponseWriter, r *http.Request, _ dbgen.GetSessionUserRow) {
	if err := p.datasets.refresh(r.Context()); err != nil {
		p.logger.Warn("could not refresh mapping dataset", "error", err)
		writeError(w, http.StatusBadGateway, "dataset_unavailable")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *plexLink) clearSyncPlan(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	if err := p.queries.DeleteSyncPlan(r.Context(), s.UserID); err != nil {
		internalError(w, p.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
