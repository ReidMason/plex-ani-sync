package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plex"
)

type mediaKind string

const mediaKindPlex mediaKind = "plex"

type mediaSourceJSON struct {
	ID   int64     `json:"id"`
	URL  string    `json:"url"`
	Kind mediaKind `json:"kind"`
}

func (pa *plexAccount) registerMediaSources(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/media-sources", a.authenticated(pa.listMediaSources))
	mux.HandleFunc("POST /api/media-sources", a.authenticated(pa.addMediaSource))
	mux.HandleFunc("GET /api/media-sources/{id}/libraries", a.authenticated(pa.listLibraries))
	mux.HandleFunc("PUT /api/media-sources/{id}/anime-libraries", a.authenticated(pa.selectAnimeLibraries))
	mux.HandleFunc("DELETE /api/media-sources/{id}", a.authenticated(pa.removeMediaSource))
}

func (pa *plexAccount) removeMediaSource(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	n, err := pa.queries.DeleteMediaSource(r.Context(), dbgen.DeleteMediaSourceParams{ID: id, UserID: s.UserID})
	if err != nil {
		internalError(w, pa.logger, err)
		return
	}
	if n == 0 {
		writeError(w, http.StatusNotFound, codeNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (pa *plexAccount) listMediaSources(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	rows, err := pa.queries.ListMediaSources(r.Context(), s.UserID)
	if err != nil {
		internalError(w, pa.logger, err)
		return
	}
	out := make([]mediaSourceJSON, 0, len(rows))
	for _, row := range rows {
		out = append(out, mediaSourceJSON{ID: row.ID, URL: row.Url, Kind: mediaKind(row.Kind)})
	}
	writeJSON(w, out)
}

func (pa *plexAccount) addMediaSource(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	var in struct {
		URL string `json:"url"`
	}
	if !decodeJSON(w, r, &in, maxSmallBodyBytes, codeInvalidURL) {
		return
	}
	serverURL, err := plex.NormalizeServerURL(in.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, codeInvalidURL)
		return
	}
	token, err := pa.accountToken(r.Context(), s.UserID)
	if err != nil {
		pa.writeMediaError(w, err)
		return
	}
	switch err := pa.server.CheckAccess(r.Context(), pa.clientID, serverURL, token); {
	case errors.Is(err, plex.ErrUnreachable):
		writeError(w, http.StatusBadGateway, codeUnreachable)
		return
	case errors.Is(err, plex.ErrNotPlexServer):
		pa.logger.Warn("plex returned an unexpected response", "error", err)
		writeError(w, http.StatusUnprocessableEntity, codeNotPlexServer)
		return
	case errors.Is(err, plex.ErrNoAccess):
		writeError(w, http.StatusForbidden, codeNoAccess)
		return
	case err != nil:
		internalError(w, pa.logger, err)
		return
	}
	row, err := pa.queries.InsertMediaSource(r.Context(), dbgen.InsertMediaSourceParams{UserID: s.UserID, Url: serverURL, Kind: string(mediaKindPlex)})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusConflict, codeAlreadyAdded)
		return
	}
	if err != nil {
		internalError(w, pa.logger, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	writeJSON(w, mediaSourceJSON{ID: row.ID, URL: row.Url, Kind: mediaKind(row.Kind)})
}

var errPlexNotLinked = errors.New("plex account not linked")

func (pa *plexAccount) accountToken(ctx context.Context, userID int64) (string, error) {
	sealed, err := pa.queries.GetPlexAccount(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errPlexNotLinked
	}
	if err != nil {
		return "", err
	}
	token, err := pa.box.Open(sealed)
	return string(token), err
}

type libraryJSON struct {
	Key      string `json:"key"`
	Title    string `json:"title"`
	Selected bool   `json:"selected"`
}

func (pa *plexAccount) listLibraries(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	src, libs, ok := pa.loadLibraries(w, r, s)
	if !ok {
		return
	}
	keys, err := pa.queries.ListAnimeLibraryKeys(r.Context(), src.ID)
	if err != nil {
		internalError(w, pa.logger, err)
		return
	}
	out := make([]libraryJSON, 0, len(libs))
	for _, l := range libs {
		out = append(out, libraryJSON{Key: l.Key, Title: l.Title, Selected: slices.Contains(keys, l.Key)})
	}
	writeJSON(w, out)
}

func (pa *plexAccount) selectAnimeLibraries(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	var in struct {
		Keys []string `json:"keys"`
	}
	if !decodeJSON(w, r, &in, maxMediumBodyBytes, codeInvalidBody) {
		return
	}
	src, libs, ok := pa.loadLibraries(w, r, s)
	if !ok {
		return
	}
	for _, k := range in.Keys {
		if !slices.ContainsFunc(libs, func(l media.Library) bool { return l.Key == k }) {
			writeError(w, http.StatusUnprocessableEntity, codeUnknownLibrary)
			return
		}
	}
	if err := pa.replaceAnimeLibraries(r.Context(), src.ID, in.Keys); err != nil {
		internalError(w, pa.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (pa *plexAccount) replaceAnimeLibraries(ctx context.Context, sourceID int64, keys []string) error {
	tx, err := pa.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := pa.queries.WithTx(tx)
	if err := q.ClearAnimeLibraries(ctx, sourceID); err != nil {
		return err
	}
	if err := q.AddAnimeLibraries(ctx, dbgen.AddAnimeLibrariesParams{MediaSourceID: sourceID, LibraryKeys: slices.Compact(slices.Sorted(slices.Values(keys)))}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// loadLibraries writes the error response itself and reports ok=false when it cannot return the libraries.
func (pa *plexAccount) loadLibraries(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) (dbgen.GetMediaSourceRow, []media.Library, bool) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, codeNotFound)
		return dbgen.GetMediaSourceRow{}, nil, false
	}
	src, err := pa.queries.GetMediaSource(r.Context(), dbgen.GetMediaSourceParams{ID: id, UserID: s.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, codeNotFound)
		return src, nil, false
	}
	if err != nil {
		internalError(w, pa.logger, err)
		return src, nil, false
	}
	token, err := pa.accountToken(r.Context(), s.UserID)
	if err != nil {
		pa.writeMediaError(w, err)
		return src, nil, false
	}
	libs, err := pa.librariesOf(r.Context(), src.Kind, media.Connection{URL: src.Url, Token: token})
	if err != nil {
		pa.writeMediaError(w, err)
		return src, nil, false
	}
	return src, libs, true
}

func (pa *plexAccount) librariesOf(ctx context.Context, kind string, c media.Connection) ([]media.Library, error) {
	source, ok := pa.sources[mediaKind(kind)]
	if !ok {
		return nil, fmt.Errorf("no media source for kind %q", kind)
	}
	return source.Libraries(ctx, c)
}

func (pa *plexAccount) writeMediaError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errPlexNotLinked):
		writeError(w, http.StatusConflict, codePlexNotLinked)
	case errors.Is(err, media.ErrUnreachable):
		writeError(w, http.StatusBadGateway, codeUnreachable)
	case errors.Is(err, media.ErrNoAccess):
		writeError(w, http.StatusForbidden, codeNoAccess)
	case errors.Is(err, plex.ErrNotPlexServer):
		pa.logger.Warn("plex returned an unexpected response", "error", err)
		writeError(w, http.StatusUnprocessableEntity, codeNotPlexServer)
	default:
		internalError(w, pa.logger, err)
	}
}
