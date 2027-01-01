package httpadapter

import (
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

func (h *handlers) makeRestorePlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var body struct {
		BackupID int64 `json:"backupId"`
		// MediaSourceID is left out to restore to the server the Backup was made of.
		MediaSourceID int64 `json:"mediaSourceId"`
	}
	if !decodeJSON(w, r, &body, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	plan, err := h.Sync.MakeRestorePlan(s.UserID, body.BackupID, body.MediaSourceID)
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
	case writeAniListRestoreError(w, err):
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, plan)
	}
}

func (h *handlers) applyRestorePlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var approved syncing.RestoreApproval
	if !decodeJSON(w, r, &approved, MaxRestoreApplyBodyBytes, codeInvalidItems) {
		return
	}
	applied, err := h.Sync.ApplyRestorePlan(s.UserID, approved)
	var unavailable syncing.RestoreTargetUnavailableError
	switch {
	case errors.Is(err, syncing.ErrInvalidItems):
		writeError(w, http.StatusBadRequest, codeInvalidItems)
	case errors.Is(err, syncing.ErrRemovalsNotSupported):
		writeError(w, http.StatusUnprocessableEntity, codeRemovalsNotSupported)
	case errors.Is(err, syncing.ErrNoPlan):
		writeError(w, http.StatusNotFound, codeNoPlan)
	case errors.Is(err, syncing.ErrChangesNotInPlan):
		writeError(w, http.StatusConflict, codeChangesNotInPlan)
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.Is(err, syncing.ErrRestoreTargetMissing):
		writeError(w, http.StatusConflict, codeNoRestoreTarget)
	case errors.Is(err, syncing.ErrRestoreAccountChanged):
		writeError(w, http.StatusConflict, codeRestoreAccountChanged)
	case errors.As(err, &unavailable):
		writeErrorBody(w, http.StatusBadGateway, map[string]any{"error": codeRestoreTargetDown, "unavailableMediaSources": unavailable.Unavailable})
	case writeAniListRestoreError(w, err):
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, applied)
	}
}

// writeAniListRestoreError reports false, and writes nothing, for an error that isn't about AniList.
func writeAniListRestoreError(w http.ResponseWriter, err error) bool {
	var unavailable syncing.RestoreTrackerUnavailableError
	switch {
	case errors.Is(err, syncing.ErrAniListNotLinked):
		writeError(w, http.StatusConflict, codeAniListNotLinked)
	case errors.Is(err, trackers.ErrNotAuthorised):
		writeError(w, http.StatusConflict, codeNotAuthorised)
	case errors.As(err, &unavailable):
		writeErrorBody(w, http.StatusBadGateway, map[string]any{"error": codeRestoreTrackerDown, "failedTracker": unavailable.Failed})
	default:
		return false
	}
	return true
}

func (h *handlers) storedRestorePlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	plan, err := h.Sync.RestorePlan(r.Context(), s.UserID)
	h.writeStoredPlan(w, plan, err)
}

func (h *handlers) restoreRun(w http.ResponseWriter, _ *http.Request, s store.SessionUser) {
	writeJSON(w, h.Sync.RestoreRun(s.UserID))
}
