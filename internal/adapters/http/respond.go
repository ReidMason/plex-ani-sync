package httpadapter

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
)

type errorCode string

const (
	codeInvalidItems            errorCode = "invalid_items"
	codeInvalidStatus           errorCode = "invalid_status"
	codeInvalidProgress         errorCode = "invalid_progress"
	codeSyncInProgress          errorCode = "sync_in_progress"
	codeChangesHeldBack         errorCode = "changes_held_back"
	codeInternal                errorCode = "internal_error"
	codeBodyTooLarge            errorCode = "body_too_large"
	codeInvalidLoginState       errorCode = "invalid_login_state"
	codeSignInIncomplete        errorCode = "sign_in_incomplete"
	codeSignInFailed            errorCode = "sign_in_failed"
	codeUnauthenticated         errorCode = "unauthenticated"
	codeDatasetUnavailable      errorCode = "dataset_unavailable"
	codeInvalidSchedule         errorCode = "invalid_schedule"
	codeInvalidURL              errorCode = "invalid_url"
	codeUnreachable             errorCode = "unreachable"
	codeNotPlexServer           errorCode = "not_plex_server"
	codeNotJellyfinServer       errorCode = "not_jellyfin_server"
	codeJellyfinTooOld          errorCode = "jellyfin_too_old"
	codeJellyfinSetupUnfinished errorCode = "jellyfin_setup_unfinished"
	codeWrongCredentials        errorCode = "wrong_credentials"
	codeQuickConnectDisabled    errorCode = "quick_connect_disabled"
	codeQuickConnectExpired     errorCode = "quick_connect_expired"
	codeNoAccess                errorCode = "no_access"
	codeAlreadyAdded            errorCode = "already_added"
	codeInvalidBody             errorCode = "invalid_body"
	codeUnknownLibrary          errorCode = "unknown_library"
	codePlexNotLinked           errorCode = "plex_not_linked"
	codeInvalidUsername         errorCode = "invalid_username"
	codeInvalidPin              errorCode = "invalid_pin"
	codePlexUnavailable         errorCode = "plex_unavailable"
	codeStreamingUnsupported    errorCode = "streaming_unsupported"
	codeDatabaseUnavailable     errorCode = "database_unavailable"
	codeAniListNotLinked        errorCode = "anilist_not_linked"
	codeNoPlan                  errorCode = "no_plan"
	codeNoMediaSources          errorCode = "no_media_sources"
	codeBackupUnrecognised      errorCode = "backup_unrecognised"
	codeBackupDamaged           errorCode = "backup_damaged"
	codeBackupNewerVersion      errorCode = "backup_newer_version"
	codeBackupUnknownKind       errorCode = "backup_unknown_kind"
	codeBackupInvalid           errorCode = "backup_invalid"
	codeMirrorPoolTooSmall      errorCode = "mirror_pool_too_small"
	codeMirrorSameServer        errorCode = "mirror_same_server"
	codeTooFewReachable         errorCode = "too_few_reachable"
	codeChangesNotInPlan        errorCode = "changes_not_in_plan"
	codeSharedFileSplit         errorCode = "shared_file_split"
	codeBackupUnreadable        errorCode = "backup_unreadable"
	codeBackupNotRestorable     errorCode = "backup_not_restorable"
	codeNoRestoreTarget         errorCode = "restore_target_missing"
	codeRestoreTargetDown       errorCode = "restore_target_unavailable"
	codeRestoreAccountChanged   errorCode = "restore_account_changed"
	codeRestoreTrackerDown      errorCode = "restore_tracker_unavailable"
	codeRemovalsNotSupported    errorCode = "removals_not_supported"
	codeNotFound                errorCode = "not_found"
	codeThrottled               errorCode = "throttled"
	codeUserNotFound            errorCode = "user_not_found"
	codePrivateList             errorCode = "private_list"
	codeNotAuthorised           errorCode = "anilist_not_authorised"
	codeAniListUnavailable      errorCode = "anilist_unavailable"
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code errorCode) {
	writeErrorBody(w, status, map[string]string{"error": string(code)})
}

func writeErrorBody(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func internalError(w http.ResponseWriter, logger *slog.Logger, err error) {
	logger.Error("request failed", "error", err)
	writeError(w, http.StatusInternalServerError, codeInternal)
}

// decodeJSON reads at most limit bytes into v, writing 413 or a 400 with invalidCode on failure.
const (
	maxSmallBodyBytes  = 4096
	maxMediumBodyBytes = 65536
	MaxApplyBodyBytes  = 1 << 20
	// A Mirror Plan can hold every Episode of a server.
	MaxMirrorApplyBodyBytes = 8 << 20
	// A Restore Plan can too.
	MaxRestoreApplyBodyBytes = 8 << 20
)

func decodeJSON(w http.ResponseWriter, r *http.Request, v any, limit int64, invalidCode errorCode) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, codeBodyTooLarge)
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
