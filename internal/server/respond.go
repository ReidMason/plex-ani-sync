package server

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
)

type errorCode string

const (
	codeThrottled          errorCode = "throttled"
	codeUserNotFound       errorCode = "user_not_found"
	codePrivateList        errorCode = "private_list"
	codeNotAuthorised      errorCode = "anilist_not_authorised"
	codeAniListUnavailable errorCode = "anilist_unavailable"
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code errorCode) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": string(code)})
}

func internalError(w http.ResponseWriter, logger *slog.Logger, err error) {
	logger.Error("request failed", "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error")
}

// decodeJSON reads at most limit bytes into v, writing 413 or a 400 with invalidCode on failure.
const (
	maxSmallBodyBytes  = 4096
	maxMediumBodyBytes = 65536
	maxApplyBodyBytes  = 1 << 20
)

func decodeJSON(w http.ResponseWriter, r *http.Request, v any, limit int64, invalidCode errorCode) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large")
		return false
	case err != nil:
		writeError(w, http.StatusBadRequest, invalidCode)
		return false
	}
	return true
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil
}
