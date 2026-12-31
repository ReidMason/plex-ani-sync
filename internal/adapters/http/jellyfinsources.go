package httpadapter

import (
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func (h *handlers) addJellyfin(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var in struct {
		URL      string `json:"url"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	src, err := h.MediaSources.AddJellyfinWithPassword(r.Context(), s.UserID, in.URL, in.Username, in.Password)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, src)
}

func decodeServerURL(w http.ResponseWriter, r *http.Request) (string, bool) {
	var in struct {
		URL string `json:"url"`
	}
	ok := decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidBody)
	return in.URL, ok
}

func (h *handlers) checkJellyfin(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	serverURL, ok := decodeServerURL(w, r)
	if !ok {
		return
	}
	info, err := h.MediaSources.CheckJellyfin(r.Context(), s.UserID, serverURL)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	writeJSON(w, info)
}

func (h *handlers) startJellyfinQuickConnect(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	serverURL, ok := decodeServerURL(w, r)
	if !ok {
		return
	}
	started, err := h.MediaSources.StartJellyfinQuickConnect(r.Context(), s.UserID, serverURL)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	writeJSON(w, started)
}

func (h *handlers) pollJellyfinQuickConnect(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var in struct {
		URL     string `json:"url"`
		Request []byte `json:"request"`
	}
	if !decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	src, err := h.MediaSources.AddJellyfinWithQuickConnect(r.Context(), s.UserID, in.URL, in.Request)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	writeQuickConnectPoll(w, src, "added")
}

func writeQuickConnectPoll(w http.ResponseWriter, src *mediasource.MediaSource, approvedStatus string) {
	if src == nil {
		writeJSON(w, map[string]string{"status": "pending"})
		return
	}
	writeJSON(w, map[string]any{"status": approvedStatus, "mediaSource": src})
}

func (h *handlers) jellyfinError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, codeNotFound)
	case errors.Is(err, media.ErrInvalidURL):
		writeError(w, http.StatusBadRequest, codeInvalidURL)
	case errors.Is(err, media.ErrUnreachable):
		writeError(w, http.StatusBadGateway, codeUnreachable)
	case errors.Is(err, jellyfin.ErrNotJellyfin):
		h.Logger.Warn("jellyfin returned an unexpected response", "error", err)
		writeError(w, http.StatusUnprocessableEntity, codeNotJellyfinServer)
	case errors.Is(err, jellyfin.ErrUnsupportedVersion):
		writeError(w, http.StatusUnprocessableEntity, codeJellyfinTooOld)
	case errors.Is(err, jellyfin.ErrSetupUnfinished):
		writeError(w, http.StatusUnprocessableEntity, codeJellyfinSetupUnfinished)
	case errors.Is(err, jellyfin.ErrWrongCredentials):
		writeError(w, http.StatusForbidden, codeWrongCredentials)
	case errors.Is(err, jellyfin.ErrQuickConnectDisabled):
		writeError(w, http.StatusConflict, codeQuickConnectDisabled)
	case errors.Is(err, jellyfin.ErrQuickConnectExpired):
		writeError(w, http.StatusNotFound, codeQuickConnectExpired)
	case errors.Is(err, media.ErrNoAccess):
		writeError(w, http.StatusForbidden, codeNoAccess)
	case errors.Is(err, mediasource.ErrAlreadyAdded):
		writeError(w, http.StatusConflict, codeAlreadyAdded)
	default:
		internalError(w, h.Logger, err)
	}
}
