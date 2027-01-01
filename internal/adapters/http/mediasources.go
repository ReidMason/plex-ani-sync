package httpadapter

import (
	"context"
	"errors"
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/jellyfin"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func (h *handlers) removeMediaSource(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	deleted, err := h.MediaSources.Remove(r.Context(), s.UserID, id)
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

func (h *handlers) setMirrorDirection(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var in struct {
		Direction store.MirrorDirection `json:"direction"`
	}
	if !decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	if !in.Direction.IsKnown() {
		writeError(w, http.StatusBadRequest, codeInvalidBody)
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	updated, err := h.MediaSources.SetMirrorDirection(r.Context(), s.UserID, id, in.Direction)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	if !updated {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) listMediaSources(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	out, err := h.MediaSources.List(r.Context(), s.UserID)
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
	src, err := h.MediaSources.AddPlex(r.Context(), s.UserID, in.URL)
	switch {
	case errors.Is(err, media.ErrInvalidURL):
		writeError(w, http.StatusBadRequest, codeInvalidURL)
	case errors.Is(err, plex.ErrUnreachable):
		writeError(w, http.StatusBadGateway, codeUnreachable)
	case errors.Is(err, plex.ErrNoAccess):
		writeError(w, http.StatusForbidden, codeNoAccess)
	case errors.Is(err, mediasource.ErrAlreadyAdded):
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
	out, err := h.MediaSources.ListLibraries(r.Context(), s.UserID, id)
	if err != nil {
		h.libraryError(w, err)
		return
	}
	writeJSON(w, out)
}

func (h *handlers) selectAnimeLibraries(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	h.selectLibraries(w, r, s, h.MediaSources.SelectAnimeLibraries)
}

func (h *handlers) selectMirrorLibraries(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	h.selectLibraries(w, r, s, h.MediaSources.SelectMirrorLibraries)
}

func (h *handlers) selectLibraries(
	w http.ResponseWriter, r *http.Request, s store.SessionUser, choose func(ctx context.Context, userID, sourceID int64, keys []string) error,
) {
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
	if err := choose(r.Context(), s.UserID, id, in.Keys); err != nil {
		if errors.Is(err, mediasource.ErrUnknownLibrary) {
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
	case errors.Is(err, jellyfin.ErrNotJellyfin):
		h.Logger.Warn("jellyfin returned an unexpected response", "error", err)
		writeError(w, http.StatusUnprocessableEntity, codeNotJellyfinServer)
	default:
		internalError(w, h.Logger, err)
	}
}
