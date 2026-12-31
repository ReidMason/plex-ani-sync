package httpadapter

import (
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func (h *handlers) createPIN(w http.ResponseWriter, r *http.Request, _ store.SessionUser) {
	pin, err := h.Plex.CreatePIN(r.Context())
	if err != nil {
		h.plexError(w, err)
		return
	}
	writeJSON(w, pin)
}

func (h *handlers) pollPIN(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	id, validID := pathID(r)
	code := r.URL.Query().Get("code")
	if !validID || code == "" {
		writeError(w, http.StatusBadRequest, codeInvalidPin)
		return
	}
	result, err := h.Plex.PollPIN(r.Context(), s.UserID, id, code)
	if err != nil {
		h.plexError(w, err)
		return
	}
	writeJSON(w, result)
}

func (h *handlers) me(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	profile, err := h.Plex.Profile(r.Context(), s)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, profile)
}

func (h *handlers) plexError(w http.ResponseWriter, err error) {
	var upstream plexaccount.UpstreamError
	if errors.As(err, &upstream) {
		h.Logger.Warn("plex.tv request failed", "error", upstream.Unwrap())
		writeError(w, http.StatusBadGateway, codePlexUnavailable)
		return
	}
	internalError(w, h.Logger, err)
}

func (h *handlers) removeMediaSource(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	deleted, err := h.Plex.RemoveMediaSource(r.Context(), id, s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	if !deleted {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) listMediaSources(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	out, err := h.Plex.ListMediaSources(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	writeJSON(w, out)
}

func (h *handlers) addMediaSource(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var in struct {
		URL string `json:"url"`
	}
	if !decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidURL) {
		return
	}
	src, err := h.Plex.AddMediaSource(r.Context(), s.UserID, in.URL)
	switch {
	case errors.Is(err, media.ErrInvalidURL):
		writeError(w, http.StatusBadRequest, codeInvalidURL)
	case errors.Is(err, plex.ErrUnreachable):
		writeError(w, http.StatusBadGateway, codeUnreachable)
	case errors.Is(err, plex.ErrNoAccess):
		writeError(w, http.StatusForbidden, codeNoAccess)
	case errors.Is(err, plexaccount.ErrAlreadyAdded):
		writeError(w, http.StatusConflict, codeAlreadyAdded)
	case err != nil:
		h.mediaError(w, err)
	default:
		w.WriteHeader(http.StatusCreated)
		writeJSON(w, src)
	}
}

func (h *handlers) listLibraries(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	out, err := h.Plex.ListLibraries(r.Context(), s.UserID, id)
	if err != nil {
		h.libraryError(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *handlers) selectAnimeLibraries(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var in struct {
		Keys []string `json:"keys"`
	}
	if !decodeJSON(w, r, &in, maxMediumBodyBytes, codeInvalidBody) {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	if err := h.Plex.SelectAnimeLibraries(r.Context(), s.UserID, id, in.Keys); err != nil {
		if errors.Is(err, plexaccount.ErrUnknownLibrary) {
			writeError(w, http.StatusUnprocessableEntity, codeUnknownLibrary)
			return
		}
		h.libraryError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) libraryError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	h.mediaError(w, err)
}

func (h *handlers) listDiscoveredServers(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	out, err := h.Plex.DiscoverServers(r.Context(), s.UserID)
	if err != nil {
		var upstream plexaccount.UpstreamError
		if errors.As(err, &upstream) {
			h.plexError(w, err)
			return
		}
		h.mediaError(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *handlers) mediaError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, plexaccount.ErrNotLinked):
		writeError(w, http.StatusConflict, codePlexNotLinked)
	case errors.Is(err, media.ErrUnreachable):
		writeError(w, http.StatusBadGateway, codeUnreachable)
	case errors.Is(err, media.ErrNoAccess):
		writeError(w, http.StatusForbidden, codeNoAccess)
	case errors.Is(err, plex.ErrNotPlexServer):
		h.Logger.Warn("plex returned an unexpected response", "error", err)
		writeError(w, http.StatusUnprocessableEntity, codeNotPlexServer)
	default:
		internalError(w, h.Logger, err)
	}
}
