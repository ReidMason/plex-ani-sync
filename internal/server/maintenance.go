package server

import (
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

func (sy *syncer) registerMaintenance(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("DELETE /api/maintenance/anilist-metadata", a.authenticated(sy.clearAniListMetadata))
	mux.HandleFunc("DELETE /api/maintenance/sync-caches", a.authenticated(sy.clearSyncCaches))
	mux.HandleFunc("POST /api/maintenance/mapping-dataset/refresh", a.authenticated(sy.refreshMappingDataset))
	mux.HandleFunc("DELETE /api/sync/plan", a.authenticated(sy.clearSyncPlan))
}

func (sy *syncer) clearAniListMetadata(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	if err := sy.queries.DeleteAniListMedia(r.Context()); err != nil {
		internalError(w, sy.logger, err)
		return
	}
	sy.logger.Info("anilist metadata cache cleared", "user_id", s.UserID)
	w.WriteHeader(http.StatusNoContent)
}

func (sy *syncer) clearSyncCaches(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	if err := sy.store.Clear(r.Context()); err != nil {
		internalError(w, sy.logger, err)
		return
	}
	sy.logger.Info("sync caches cleared", "user_id", s.UserID)
	w.WriteHeader(http.StatusNoContent)
}

func (sy *syncer) refreshMappingDataset(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	if err := sy.datasets.refresh(r.Context()); err != nil {
		sy.logger.Warn("could not refresh mapping dataset", "error", err)
		writeError(w, http.StatusBadGateway, codeDatasetUnavailable)
		return
	}
	sy.logger.Info("mapping dataset refresh requested", "user_id", s.UserID)
	w.WriteHeader(http.StatusNoContent)
}

func (sy *syncer) clearSyncPlan(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	if err := sy.queries.DeleteSyncPlan(r.Context(), s.UserID); err != nil {
		internalError(w, sy.logger, err)
		return
	}
	sy.logger.Info("stored sync plan cleared", "user_id", s.UserID)
	w.WriteHeader(http.StatusNoContent)
}
