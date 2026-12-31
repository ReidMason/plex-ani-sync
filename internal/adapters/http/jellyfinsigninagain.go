package httpadapter

import (
	"net/http"

	"github.com/ReidMason/plex-ani-sync/internal/store"
)

func withSourceID(next func(http.ResponseWriter, *http.Request, store.SessionUser, int64)) authedHandler {
	return func(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
		id, ok := pathID(r)
		if !ok {
			writeError(w, http.StatusNotFound, codeNotFound)
			return
		}
		next(w, r, s, id)
	}
}

func (h *handlers) checkJellyfinSource(w http.ResponseWriter, r *http.Request, s store.SessionUser, sourceID int64) {
	info, err := h.MediaSources.CheckJellyfinSource(r.Context(), s.UserID, sourceID)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	writeJSON(w, info)
}

func (h *handlers) signInToJellyfinAgain(w http.ResponseWriter, r *http.Request, s store.SessionUser, sourceID int64) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	src, err := h.MediaSources.SignInToJellyfinAgain(r.Context(), s.UserID, sourceID, in.Username, in.Password)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	writeJSON(w, src)
}

func (h *handlers) startJellyfinQuickConnectAgain(w http.ResponseWriter, r *http.Request, s store.SessionUser, sourceID int64) {
	started, err := h.MediaSources.StartJellyfinQuickConnectAgain(r.Context(), s.UserID, sourceID)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	writeJSON(w, started)
}

func (h *handlers) pollJellyfinQuickConnectAgain(w http.ResponseWriter, r *http.Request, s store.SessionUser, sourceID int64) {
	var in struct {
		Request []byte `json:"request"`
	}
	if !decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidBody) {
		return
	}
	src, err := h.MediaSources.SignInToJellyfinAgainWithQuickConnect(r.Context(), s.UserID, sourceID, in.Request)
	if err != nil {
		h.jellyfinError(w, err)
		return
	}
	writeQuickConnectPoll(w, src, "signed_in")
}
