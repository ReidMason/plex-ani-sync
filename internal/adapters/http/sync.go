package httpadapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

func (h *handlers) anime(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	list, err := h.Sync.Anime(r.Context(), s.UserID)
	if err != nil {
		h.mediaError(w, err)
		return
	}
	writeJSON(w, list)
}

func (h *handlers) syncNow(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	username, err := h.Trackers.Username(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	if username == nil {
		writeError(w, http.StatusConflict, codeAniListNotLinked)
		return
	}
	plan, err := h.Sync.SyncNow(r.Context(), s.UserID, *username)
	var mediaErr syncing.MediaError
	switch {
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.As(err, &mediaErr):
		h.mediaError(w, mediaErr.Unwrap())
	case err != nil:
		h.aniListError(w, err)
	default:
		writeJSON(w, plan)
	}
}

func (h *handlers) storedPlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	plan, err := h.Sync.StoredPlan(r.Context(), s.UserID)
	h.writeStoredPlan(w, plan, err)
}

func (h *handlers) writeStoredPlan(w http.ResponseWriter, plan any, err error) {
	switch {
	case errors.Is(err, syncing.ErrNoPlan):
		writeError(w, http.StatusNotFound, codeNoPlan)
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, plan)
	}
}

func (h *handlers) applySync(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var body struct {
		Items []syncing.ApplyItem `json:"items"`
	}
	if !decodeJSON(w, r, &body, MaxApplyBodyBytes, codeInvalidItems) {
		return
	}
	resp, err := h.Sync.Apply(r.Context(), s.UserID, body.Items)
	var writeErr syncing.WriteError
	switch {
	case errors.Is(err, syncing.ErrInvalidItems):
		writeError(w, http.StatusBadRequest, codeInvalidItems)
	case errors.Is(err, syncing.ErrInvalidStatus):
		writeError(w, http.StatusBadRequest, codeInvalidStatus)
	case errors.Is(err, syncing.ErrInvalidProgress):
		writeError(w, http.StatusBadRequest, codeInvalidProgress)
	case errors.Is(err, syncing.ErrHeldBack):
		writeError(w, http.StatusConflict, codeChangesHeldBack)
	case errors.Is(err, syncing.ErrMetadataUnavailable):
		writeError(w, http.StatusServiceUnavailable, codeAniListUnavailable)
	case errors.Is(err, trackers.ErrNotAuthorised):
		writeError(w, http.StatusConflict, codeNotAuthorised)
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.As(err, &writeErr):
		h.aniListError(w, writeErr.Unwrap())
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, resp)
	}
}

func (h *handlers) listAuditRecords(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	out, err := h.Sync.AuditRecords(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, out)
}

func (h *handlers) clearAniListMetadata(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	h.noContent(w, h.Sync.ClearAniListMetadata(r.Context(), s.UserID))
}

func (h *handlers) clearSyncCaches(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	h.noContent(w, h.Sync.ClearSyncCaches(r.Context(), s.UserID))
}

func (h *handlers) clearSyncPlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	h.noContent(w, h.Sync.ClearSyncPlan(r.Context(), s.UserID))
}

func (h *handlers) refreshMappingDataset(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	if err := h.Sync.RefreshMappingDataset(r.Context(), s.UserID); err != nil {
		writeError(w, http.StatusBadGateway, codeDatasetUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) noContent(w http.ResponseWriter, err error) {
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) getSchedule(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	out, err := h.Sync.Schedule(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, out)
}

func (h *handlers) putSchedule(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var body struct {
		Enabled bool   `json:"enabled"`
		Mode    string `json:"mode"`
	}
	if !decodeJSON(w, r, &body, maxSmallBodyBytes, codeInvalidSchedule) {
		return
	}
	out, err := h.Sync.PutSchedule(r.Context(), s.UserID, body.Enabled, body.Mode)
	switch {
	case errors.Is(err, syncing.ErrInvalidSchedule):
		writeError(w, http.StatusBadRequest, codeInvalidSchedule)
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, out)
	}
}

func (h *handlers) streamActivity(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, codeStreamingUnsupported)
		return
	}
	replay, live, cancel := h.Sync.Subscribe(s.UserID)
	defer cancel()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	send := func(e syncing.ActivityEvent) bool {
		raw, err := json.Marshal(e)
		if err != nil {
			return false
		}
		_, err = fmt.Fprintf(w, "data: %s\n\n", raw)
		flusher.Flush()
		return err == nil
	}
	for _, e := range replay {
		if !send(e) {
			return
		}
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case e, open := <-live:
			if !open {
				_, _ = fmt.Fprint(w, "event: dropped\ndata: {}\n\n")
				flusher.Flush()
				return
			}
			if !send(e) {
				return
			}
		}
	}
}
