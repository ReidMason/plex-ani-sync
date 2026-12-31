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

func (h *handlers) jellyfinError(w http.ResponseWriter, err error) {
	switch {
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
	case errors.Is(err, media.ErrNoAccess):
		writeError(w, http.StatusForbidden, codeNoAccess)
	case errors.Is(err, mediasource.ErrAlreadyAdded):
		writeError(w, http.StatusConflict, codeAlreadyAdded)
	default:
		internalError(w, h.Logger, err)
	}
}
