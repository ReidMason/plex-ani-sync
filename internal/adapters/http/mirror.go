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
	case errors.Is(err, syncing.ErrMirrorPoolSameServer):
		writeError(w, http.StatusConflict, codeMirrorSameServer)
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

func (h *handlers) mirrorRun(w http.ResponseWriter, _ *http.Request, s store.SessionUser) {
	writeJSON(w, h.Sync.MirrorRun(s.UserID))
}

func (h *handlers) applyMirrorPlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var body struct {
		Changes []syncing.MirrorChange `json:"changes"`
	}
	if !decodeJSON(w, r, &body, MaxMirrorApplyBodyBytes, codeInvalidItems) {
		return
	}
	applied, err := h.Sync.ApplyMirrorPlan(s.UserID, body.Changes)
	switch {
	case errors.Is(err, syncing.ErrInvalidItems):
		writeError(w, http.StatusBadRequest, codeInvalidItems)
	case errors.Is(err, syncing.ErrNoPlan):
		writeError(w, http.StatusNotFound, codeNoPlan)
	case errors.Is(err, syncing.ErrChangesNotInPlan):
		writeError(w, http.StatusConflict, codeChangesNotInPlan)
	case errors.Is(err, syncing.ErrSharedFileSplit):
		writeError(w, http.StatusUnprocessableEntity, codeSharedFileSplit)
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, applied)
	}
}

func (h *handlers) listMirrorRecords(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	records, err := h.Sync.MirrorRecords(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, records)
}
