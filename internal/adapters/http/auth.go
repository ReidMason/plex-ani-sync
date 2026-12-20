package httpadapter

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/auth"
	"github.com/ReidMason/plex-ani-sync/internal/identity"
	"github.com/ReidMason/plex-ani-sync/internal/ids"
)

const (
	sessionCookie = "plex_ani_sync_session"
	loginCookie   = "plex_ani_sync_login"
)

func (h *handlers) login(w http.ResponseWriter, r *http.Request) {
	state, nonce, verifier := ids.Random(), ids.Random(), ids.Random()
	loginState := secureCookie(loginCookie, strings.Join([]string{state, nonce, verifier}, "."), "/auth")
	loginState.MaxAge = int(auth.LoginStateTTL.Seconds())
	http.SetCookie(w, loginState)
	http.Redirect(w, r, h.Auth.AuthCodeURL(state, nonce, verifier), http.StatusFound)
}

func (h *handlers) callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(loginCookie)
	parts := strings.Split(cookieValue(c), ".")
	if err != nil || len(parts) != 3 || parts[0] == "" ||
		subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(parts[0])) != 1 {
		h.Logger.Warn("login callback rejected, state or login cookie missing or mismatched")
		writeError(w, http.StatusBadRequest, codeInvalidLoginState)
		return
	}
	nonce, verifier := parts[1], parts[2]
	http.SetCookie(w, clearedCookie(loginCookie, "/auth"))
	if providerErr := r.URL.Query().Get("error"); providerErr != "" {
		h.Logger.Warn("provider returned error", "error", providerErr, "description", r.URL.Query().Get("error_description"))
		writeError(w, http.StatusBadRequest, codeSignInIncomplete)
		return
	}

	user, err := h.Auth.Exchange(r.Context(), r.URL.Query().Get("code"), nonce, verifier)
	if errors.Is(err, identity.ErrExchangeFailed) {
		h.Logger.Warn("code exchange failed", "error", err)
		writeError(w, http.StatusBadGateway, codeSignInFailed)
		return
	}
	if errors.Is(err, identity.ErrClaimsUnreadable) {
		writeError(w, http.StatusUnauthorized, codeSignInFailed)
		return
	}
	if err != nil {
		h.Logger.Warn("id token rejected", "error", err)
		writeError(w, http.StatusUnauthorized, codeSignInFailed)
		return
	}

	session, err := h.Auth.StartSession(r.Context(), user)
	if err != nil {
		internalError(w, h.Logger, err)
		return
	}
	cookie := secureCookie(sessionCookie, session.ID, "/")
	cookie.Expires = session.Expires
	http.SetCookie(w, cookie)
	http.Redirect(w, r, "/", http.StatusFound)
}

func (h *handlers) logout(w http.ResponseWriter, r *http.Request) {
	var sessionID string
	if c, err := r.Cookie(sessionCookie); err == nil {
		sessionID = c.Value
	}
	if err := h.Auth.EndSession(r.Context(), sessionID); err != nil {
		internalError(w, h.Logger, err)
		return
	}
	http.SetCookie(w, clearedCookie(sessionCookie, "/"))
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) authenticated(next authedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, codeUnauthenticated)
			return
		}
		session, err := h.Auth.Authenticate(r.Context(), c.Value)
		if err != nil {
			writeError(w, http.StatusUnauthorized, codeUnauthenticated)
			return
		}
		next(w, r, session)
	}
}

func secureCookie(name, value, path string) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: path, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
}

func clearedCookie(name, path string) *http.Cookie {
	c := secureCookie(name, "", path)
	c.MaxAge = -1
	return c
}

func cookieValue(c *http.Cookie) string {
	if c == nil {
		return ""
	}
	return c.Value
}
