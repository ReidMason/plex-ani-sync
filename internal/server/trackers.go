package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
)

const trackerKindAniList = "anilist"

type trackers struct {
	aniListOAuth  *anilist.OAuth
	stateKey      []byte
	aniListClient *anilist.Client
	box           *secretbox.Box
	queries       *dbgen.Queries
	logger        *slog.Logger
	now           func() time.Time
}

func (t *trackers) register(mux *http.ServeMux, a *auth) {
	t.registerAniListAuthorisation(mux, a)
	mux.HandleFunc("GET /api/trackers/anilist", a.authenticated(t.getAniListTracker))
	mux.HandleFunc("PUT /api/trackers/anilist", a.authenticated(t.linkAniListTracker))
	mux.HandleFunc("DELETE /api/trackers/anilist", a.authenticated(t.unlinkAniListTracker))
}

func (t *trackers) aniListUsername(ctx context.Context, userID int64) (*string, error) {
	name, err := t.queries.GetTrackerUsername(ctx, dbgen.GetTrackerUsernameParams{UserID: userID, Kind: trackerKindAniList})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &name, nil
}

func (t *trackers) getAniListTracker(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	row, err := t.queries.GetTrackerStatus(r.Context(), dbgen.GetTrackerStatusParams{UserID: s.UserID, Kind: trackerKindAniList})
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, t.trackerStatus(nil, false, nil))
		return
	}
	if err != nil {
		internalError(w, t.logger, err)
		return
	}
	writeJSON(w, t.trackerStatus(&row.Username, row.Authorised, takePreviousUsername(w, r)))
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

func (t *trackers) trackerStatus(username *string, authorised bool, previous *string) trackerStatus {
	return trackerStatus{Username: username, Authorised: authorised, AuthorisationAvailable: t.aniListOAuth != nil, PreviousUsername: previous}
}

type trackerStatus struct {
	Username               *string `json:"username"`
	Authorised             bool    `json:"authorised"`
	AuthorisationAvailable bool    `json:"authorisationAvailable"`
	PreviousUsername       *string `json:"previousUsername"`
}

func (t *trackers) linkAniListTracker(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	var body struct {
		Username string `json:"username"`
	}
	if !decodeJSON(w, r, &body, maxSmallBodyBytes, codeInvalidUsername) {
		return
	}
	username := strings.TrimSpace(body.Username)
	if username == "" {
		writeError(w, http.StatusBadRequest, codeInvalidUsername)
		return
	}
	if _, err := t.aniListClient.UserList(r.Context(), username); err != nil {
		t.writeAniListError(w, err)
		return
	}
	if err := t.queries.UpsertTracker(r.Context(), dbgen.UpsertTrackerParams{UserID: s.UserID, Kind: trackerKindAniList, Username: username}); err != nil {
		internalError(w, t.logger, err)
		return
	}
	status, err := t.queries.GetTrackerStatus(r.Context(), dbgen.GetTrackerStatusParams{UserID: s.UserID, Kind: trackerKindAniList})
	if err != nil {
		internalError(w, t.logger, err)
		return
	}
	t.logger.Info("anilist tracker linked", "user_id", s.UserID, "authorised", status.Authorised)
	writeJSON(w, t.trackerStatus(&username, status.Authorised, nil))
}

func (t *trackers) unlinkAniListTracker(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	if err := t.queries.DeleteTracker(r.Context(), dbgen.DeleteTrackerParams{UserID: s.UserID, Kind: trackerKindAniList}); err != nil {
		internalError(w, t.logger, err)
		return
	}
	t.logger.Info("anilist tracker unlinked", "user_id", s.UserID)
	w.WriteHeader(http.StatusNoContent)
}

func (t *trackers) writeAniListError(w http.ResponseWriter, err error) {
	var throttled *anilist.ThrottledError
	switch {
	case errors.Is(err, anilist.ErrUserNotFound):
		writeError(w, http.StatusNotFound, codeUserNotFound)
	case errors.Is(err, anilist.ErrPrivateList):
		writeError(w, http.StatusUnprocessableEntity, codePrivateList)
	case errors.As(err, &throttled):
		writeErrorBody(w, http.StatusTooManyRequests, map[string]string{"error": string(codeThrottled), "until": throttled.Until.UTC().Format(time.RFC3339)})
	default:
		t.logger.Warn("anilist request failed", "error", err)
		writeError(w, http.StatusBadGateway, codeAniListUnavailable)
	}
}

var errNotAuthorised = errors.New("tracker not authorised")

func (t *trackers) trackerToken(ctx context.Context, userID int64) (string, error) {
	sealed, err := t.queries.GetTrackerToken(ctx, dbgen.GetTrackerTokenParams{UserID: userID, Kind: trackerKindAniList})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotAuthorised
	}
	if err != nil {
		return "", err
	}
	token, err := t.box.Open(sealed)
	return string(token), err
}
