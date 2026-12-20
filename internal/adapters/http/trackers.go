package httpadapter

import (
	"crypto/hmac"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/auth"
	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

const (
	aniListStateCookie    = "plex_ani_sync_anilist_state"
	aniListPreviousCookie = "plex_ani_sync_anilist_previous"
	cookieFieldSep        = "~"
)

var returnPages = map[string]string{"settings": "/settings", "setup": "/setup/anilist"}

func returnPage(returnTo string) string {
	if page, ok := returnPages[returnTo]; ok {
		return page
	}
	return returnPages["settings"]
}

func (h *handlers) getAniListTracker(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	status, linked, err := h.Trackers.Status(r.Context(), s.UserID)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	if linked {
		status.PreviousUsername = takePreviousUsername(w, r)
	}
	writeJSON(w, status)
}

// takePreviousUsername reports, once, the username a just-completed authorisation replaced.
func takePreviousUsername(w http.ResponseWriter, r *http.Request) *string {
	c, err := r.Cookie(aniListPreviousCookie)
	if err != nil {
		return nil
	}
	http.SetCookie(w, clearedCookie(aniListPreviousCookie, "/api/trackers/anilist"))
	previous, err := url.QueryUnescape(c.Value)
	if err != nil || previous == "" {
		return nil
	}
	return &previous
}

func (h *handlers) linkAniListTracker(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	var body struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &body, maxSmallBodyBytes, codeInvalidUsername) {
		return
	}
	status, err := h.Trackers.Link(r.Context(), s.UserID, body.Username)
	var lookup trackers.LookupError
	switch {
	case errors.Is(err, trackers.ErrInvalidUsername):
		writeError(w, http.StatusBadRequest, codeInvalidUsername)
	case errors.As(err, &lookup):
		h.aniListError(w, lookup.Unwrap())
	case err != nil:
		internalError(w, h.Logger, err)
	default:
		writeJSON(w, status)
	}
}

func (h *handlers) unlinkAniListTracker(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	if err := h.Trackers.Unlink(r.Context(), s.UserID); err != nil {
		internalError(w, h.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) aniListError(w http.ResponseWriter, err error) {
	var throttled *anilist.ThrottledError
	switch {
	case errors.Is(err, anilist.ErrUserNotFound):
		writeError(w, http.StatusNotFound, codeUserNotFound)
	case errors.Is(err, anilist.ErrPrivateList):
		writeError(w, http.StatusUnprocessableEntity, codePrivateList)
	case errors.As(err, &throttled):
		writeErrorBody(w, http.StatusTooManyRequests, map[string]string{"error": string(codeThrottled), "until": throttled.Until.UTC().Format(time.RFC3339)})
	default:
		h.Logger.Warn("anilist request failed", "error", err)
		writeError(w, http.StatusBadGateway, codeAniListUnavailable)
	}
}

func (h *handlers) startAniListAuthorisation(w http.ResponseWriter, r *http.Request, _ store.SessionUser) {
	if !h.Trackers.AuthorisationAvailable() {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	returnTo := r.URL.Query().Get("return")
	if _, ok := returnPages[returnTo]; !ok {
		returnTo = "settings"
	}
	state := h.Trackers.NewState(sessionID(r))
	cookie := secureCookie(aniListStateCookie, state+cookieFieldSep+returnTo, "/auth/anilist")
	cookie.MaxAge = int(auth.LoginStateTTL.Seconds())
	http.SetCookie(w, cookie)
	http.Redirect(w, r, h.Trackers.AuthoriseURL(state), http.StatusFound)
}

func (h *handlers) finishAniListAuthorisation(w http.ResponseWriter, r *http.Request, s store.SessionUser) {
	if !h.Trackers.AuthorisationAvailable() {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	c, _ := r.Cookie(aniListStateCookie)
	state, returnTo, _ := strings.Cut(cookieValue(c), cookieFieldSep)
	query := r.URL.Query()
	http.SetCookie(w, clearedCookie(aniListStateCookie, "/auth/anilist"))
	redirect := func(result string) {
		http.Redirect(w, r, returnPage(returnTo)+"?anilist="+result, http.StatusFound)
	}
	if !hmac.Equal([]byte(query.Get("state")), []byte(state)) || !h.Trackers.ValidState(sessionID(r), state) {
		h.Logger.Warn("anilist authorisation rejected, invalid state", "user_id", s.UserID)
		redirect("invalid")
		return
	}
	if query.Get("error") != "" || query.Get("code") == "" {
		h.Logger.Info("anilist authorisation denied", "user_id", s.UserID, "provider_error", query.Get("error"))
		redirect("denied")
		return
	}
	previous, err := h.Trackers.CompleteAuthorisation(r.Context(), s.UserID, query.Get("code"))
	if err != nil {
		h.Logger.Warn("anilist authorisation failed", "user_id", s.UserID, "error", err)
		redirect("failed")
		return
	}
	if previous != "" {
		flash := secureCookie(aniListPreviousCookie, url.QueryEscape(previous), "/api/trackers/anilist")
		flash.MaxAge = int(auth.LoginStateTTL.Seconds())
		http.SetCookie(w, flash)
	}
	h.Logger.Info("anilist authorised", "user_id", s.UserID, "account_changed", previous != "")
	redirect("authorised")
}

func sessionID(r *http.Request) string {
	c, _ := r.Cookie(sessionCookie)
	return cookieValue(c)
}
