package httpadapter

import (
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
)

func (h *handlers) makeMirrorPlan(w http.ResponseWriter, _ *http.Request, s store.SessionUser) {
	plan, err := h.Sync.MakeMirrorPlan(s.UserID)
	var tooFew syncing.TooFewReachableError
	switch {
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.As(err, &tooFew):
		writeErrorBody(w, http.StatusBadGateway, map[string]any{"error": codeTooFewReachable, "unavailableMediaSources": tooFew.Unavailable})
	case errors.Is(err, syncing.ErrMirrorPoolTooSmall):
		writeError(w, http.StatusConflict, codeMirrorPoolTooSmall)
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, plan)
	}
}

func (h *handlers) storedMirrorPlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	plan, err := h.Sync.MirrorPlan(r.Context(), s.UserID)
	h.writeStoredPlan(w, plan, err)
}
