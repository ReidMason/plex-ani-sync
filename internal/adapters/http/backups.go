package httpadapter

import (
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
)

func (h *handlers) listBackups(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	backups, err := h.Sync.Backups(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, backups)
}

func (h *handlers) makeBackups(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var body syncing.BackupTarget
	if !decodeJSON(w, r, &body, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	if body.MediaSourceID != nil && body.Tracker != nil {
		writeError(w, http.StatusBadRequest, codeInvalidBody)
		return
	}
	made, err := h.Sync.MakeBackups(s.UserID, body)
	switch {
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.Is(err, syncing.ErrNoMediaSources):
		writeError(w, http.StatusConflict, codeNoMediaSources)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound)
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, made)
	}
}

func (h *handlers) backupStatus(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	status, err := h.Sync.BackupStatus(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, status)
}

func (h *handlers) deleteBackup(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	deleted, err := h.Sync.DeleteBackup(r.Context(), s.UserID, id)
	if err == nil && !deleted {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	h.noContent(w, err)
}
