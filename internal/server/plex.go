package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
)

const clientIdentifierSetting = "plex_client_identifier"

type plexAccount struct {
	version   string
	usernames *usernameCache
	client    plex.Client
	server    plex.ServerClient
	sources   map[mediaKind]media.Source
	clientID  string
	box       *secretbox.Box
	queries   *dbgen.Queries
	pool      *pgxpool.Pool
	logger    *slog.Logger
}

func (pa *plexAccount) register(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/me", a.authenticated(pa.me))
	mux.HandleFunc("POST /api/plex/pins", a.authenticated(pa.createPIN))
	mux.HandleFunc("POST /api/plex/pins/{id}/poll", a.authenticated(pa.pollPIN))
	pa.registerMediaSources(mux, a)
	pa.registerDiscovery(mux, a)
}

// loadClientIdentifier returns the install-wide Plex client identifier, generating it on first use.
func loadClientIdentifier(ctx context.Context, q *dbgen.Queries) (string, error) {
	if err := q.InsertSettingIfMissing(ctx, dbgen.InsertSettingIfMissingParams{Key: clientIdentifierSetting, Value: uuid.NewString()}); err != nil {
		return "", err
	}
	return q.GetSetting(ctx, clientIdentifierSetting)
}

func (pa *plexAccount) createPIN(w http.ResponseWriter, r *http.Request, _ dbgen.GetSessionUserRow) {
	pin, err := pa.client.CreatePIN(r.Context(), pa.clientID)
	if err != nil {
		pa.upstreamError(w, err)
		return
	}
	writeJSON(w, map[string]any{"id": pin.ID, "code": pin.Code, "authUrl": plex.AuthURL(pa.clientID, pin)})
}

func (pa *plexAccount) pollPIN(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	id, validID := pathID(r)
	code := r.URL.Query().Get("code")
	if !validID || code == "" {
		writeError(w, http.StatusBadRequest, codeInvalidPin)
		return
	}
	token, err := pa.client.CheckPIN(r.Context(), pa.clientID, plex.PIN{ID: id, Code: code})
	if err != nil {
		pa.upstreamError(w, err)
		return
	}
	if token == "" {
		writeJSON(w, map[string]string{"status": "pending"})
		return
	}
	username, err := pa.client.Username(r.Context(), pa.clientID, token)
	if err != nil {
		pa.upstreamError(w, err)
		return
	}
	sealed, err := pa.box.Seal([]byte(token))
	if err != nil {
		internalError(w, pa.logger, err)
		return
	}
	if err := pa.queries.UpsertPlexAccount(r.Context(), dbgen.UpsertPlexAccountParams{UserID: s.UserID, TokenEncrypted: sealed}); err != nil {
		internalError(w, pa.logger, err)
		return
	}
	pa.usernames.evict(s.UserID)
	pa.logger.Info("plex account linked", "user_id", s.UserID)
	writeJSON(w, map[string]string{"status": "linked", "username": username})
}

func (pa *plexAccount) me(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	body := map[string]any{"displayName": s.DisplayName, "version": pa.version}
	tokenEncrypted, err := pa.queries.GetPlexAccount(r.Context(), s.UserID)
	switch {
	case err == nil:
		username, needsReSignIn := pa.refreshUsername(r.Context(), s.UserID, tokenEncrypted)
		plexBody := map[string]any{"needsReSignIn": needsReSignIn}
		if username != "" {
			plexBody["username"] = username
		}
		body["plex"] = plexBody
	case !errors.Is(err, pgx.ErrNoRows):
		internalError(w, pa.logger, err)
		return
	}
	writeJSON(w, body)
}

func (pa *plexAccount) refreshUsername(ctx context.Context, userID int64, tokenEncrypted []byte) (string, bool) {
	if name, ok := pa.usernames.fresh(userID); ok {
		return name, false
	}
	token, err := pa.box.Open(tokenEncrypted)
	if err != nil {
		pa.logger.Warn("open plex token failed", "error", err)
		pa.usernames.evict(userID)
		return "", true
	}
	username, err := pa.client.Username(ctx, pa.clientID, string(token))
	if errors.Is(err, plex.ErrUnauthorized) {
		pa.usernames.evict(userID)
		return "", true
	}
	if err != nil {
		pa.logger.Warn("plex username refresh failed", "error", err)
		name, _ := pa.usernames.stale(userID)
		return name, false
	}
	pa.usernames.store(userID, username)
	return username, false
}

func (pa *plexAccount) upstreamError(w http.ResponseWriter, err error) {
	pa.logger.Warn("plex.tv request failed", "error", err)
	writeError(w, http.StatusBadGateway, codePlexUnavailable)
}
