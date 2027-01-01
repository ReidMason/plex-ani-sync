package httpadapter

import (
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
)

func (h *handlers) makeRestorePlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var body struct {
		BackupID int64 `json:"backupId"`
	}
	if !decodeJSON(w, r, &body, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	plan, err := h.Sync.MakeRestorePlan(s.UserID, body.BackupID)
	var unavailable syncing.RestoreTargetUnavailableError
	switch {
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound)
	case errors.Is(err, syncing.ErrBackupUnreadable):
		writeError(w, http.StatusUnprocessableEntity, codeBackupUnreadable)
	case errors.Is(err, syncing.ErrBackupNotRestorable):
		writeError(w, http.StatusUnprocessableEntity, codeBackupNotRestorable)
	case errors.Is(err, syncing.ErrRestoreTargetMissing):
		writeError(w, http.StatusConflict, codeNoRestoreTarget)
	case errors.As(err, &unavailable):
		writeErrorBody(w, http.StatusBadGateway, map[string]any{"error": codeRestoreTargetDown, "unavailableMediaSources": unavailable.Unavailable})
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, plan)
	}
}

func (h *handlers) storedRestorePlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	plan, err := h.Sync.RestorePlan(r.Context(), s.UserID)
	h.writeStoredPlan(w, plan, err)
}

func (h *handlers) restoreRun(w http.ResponseWriter, _ *http.Request, s store.SessionUser) {
	writeJSON(w, h.Sync.RestoreRun(s.UserID))
}
