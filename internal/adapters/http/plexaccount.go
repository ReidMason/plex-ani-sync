package httpadapter

import (
	"errors"
	"net/http"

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
