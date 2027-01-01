package httpadapter

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func (h *handlers) downloadBackup(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	saved, file, err := h.Sync.BackupFile(r.Context(), s.UserID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	name := fmt.Sprintf("plex-ani-sync-backup-%d-%s-%s.json.gz", id, saved.OriginKind, saved.MadeAt.UTC().Format(time.DateOnly))
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(file)
}

func (h *handlers) uploadBackup(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	file, err := io.ReadAll(http.MaxBytesReader(w, r.Body, backup.MaxEncodedBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, codeBodyTooLarge)
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, codeInvalidBody)
		return
	}
	saved, err := h.Sync.UploadBackup(r.Context(), s.UserID, file)
	if err == nil {
		writeJSON(w, saved)
		return
	}
	if errors.Is(err, backup.ErrTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, codeBodyTooLarge)
		return
	}
	for refused, code := range map[error]errorCode{
		backup.ErrUnrecognised: codeBackupUnrecognised,
		backup.ErrDamaged:      codeBackupDamaged,
		backup.ErrNewerVersion: codeBackupNewerVersion,
		backup.ErrUnknownKind:  codeBackupUnknownKind,
		backup.ErrInvalid:      codeBackupInvalid,
	} {
		if errors.Is(err, refused) {
			writeError(w, http.StatusBadRequest, code)
			return
		}
	}
	internalError(w, h.Logger, err)
}
