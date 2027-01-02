package httpadapter

import (
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
)

func (h *handlers) makeMirrorPlan(w http.ResponseWriter, _ *http.Request, s store.SessionUser) {
	plan, err := h.Sync.MakeMirrorPlan(s.UserID)
	writeMirrored(w, plan, err)
}

func (h *handlers) mirrorNow(w http.ResponseWriter, _ *http.Request, s store.SessionUser) {
	run, err := h.Sync.MirrorNow(s.UserID)
	writeMirrored(w, run, err)
}

// writeMirrored leaves logging an unexpected error to the run, which does so with its ID.
func writeMirrored(w http.ResponseWriter, result any, err error) {
	var tooFew syncing.TooFewReachableError
	switch {
	case errors.Is(err, syncing.ErrSyncInProgress):
		writeError(w, http.StatusConflict, codeSyncInProgress)
	case errors.As(err, &tooFew):
		writeErrorBody(w, http.StatusBadGateway, map[string]any{"error": codeTooFewReachable, "unavailableMediaSources": tooFew.Unavailable})
	case errors.Is(err, syncing.ErrMirrorPoolSameServer):
		writeError(w, http.StatusConflict, codeMirrorSameServer)
	case errors.Is(err, syncing.ErrMirrorAllOff):
		writeError(w, http.StatusConflict, codeMirrorAllOff)
	case errors.Is(err, syncing.ErrNothingToCopyFrom):
		writeError(w, http.StatusConflict, codeMirrorNothingToCopyFrom)
	case errors.Is(err, syncing.ErrNothingToCopyTo):
		writeError(w, http.StatusConflict, codeMirrorNothingToCopyTo)
	case err != nil:
		writeError(w, http.StatusInternalServerError, codeInternal)
	default:
		writeJSON(w, result)
	}
}

func (h *handlers) storedMirrorPlan(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	plan, err := h.Sync.MirrorPlan(r.Context(), s.UserID)
	h.writeStoredPlan(w, plan, err)
}

func (h *handlers) lastMirrorRun(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	run, err := h.Sync.LastMirrorRun(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, run)
}

func (h *handlers) activeMirror(w http.ResponseWriter, _ *http.Request, s store.SessionUser) {
	writeJSON(w, h.Sync.ActiveMirror(s.UserID))
}

func (h *handlers) listMirrorRecords(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	records, err := h.Sync.MirrorRecords(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, records)
}

func (h *handlers) scheduledMirror(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	scheduled, err := h.Sync.ScheduledMirror(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, scheduled)
}

func (h *handlers) setScheduledMirror(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	if enabled, ok := decodeSwitch(w, r); ok {
		h.noContent(w, h.Sync.SetScheduledMirror(r.Context(), s.UserID, enabled))
	}
}

func (h *handlers) webhookMirror(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	setting, err := h.Sync.WebhookMirror(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, setting)
}

func (h *handlers) setWebhookMirror(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	if enabled, ok := decodeSwitch(w, r); ok {
		h.noContent(w, h.Sync.SetWebhookMirror(r.Context(), s.UserID, enabled))
	}
}

func (h *handlers) lastWebhookFailure(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	failure, err := h.Sync.LastWebhookFailure(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, failure)
}
