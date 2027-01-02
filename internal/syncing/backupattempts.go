package syncing

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// backupFailure is a stored code for why a Backup was not made.
type backupFailure string

const (
	failedSignIn      backupFailure = "sign_in"
	failedEmpty       backupFailure = "empty"
	failedTooLarge    backupFailure = "too_large"
	failedNoAccess    backupFailure = "no_access"
	failedUnreachable backupFailure = "unreachable"
	failedUnknownKind backupFailure = "unknown_kind"
	failedUnreadable  backupFailure = "unreadable"
	failedTooSlow     backupFailure = "too_slow"
	// failedLibrariesMissing is failedEmpty for a server that something is to be restored to, which had Episodes once.
	failedLibrariesMissing backupFailure = "libraries_missing"

	failedAniListLimited      backupFailure = "anilist_limited"
	failedAniListPrivate      backupFailure = "anilist_private"
	failedAniListUserNotFound backupFailure = "anilist_user_not_found"
	failedAniListOtherAccount backupFailure = "anilist_other_account"
	failedAniListTooLong      backupFailure = "anilist_too_long"
	failedAniListEmpty        backupFailure = "anilist_empty"
	failedAniListUnreachable  backupFailure = "anilist_unreachable"
	failedAniListUnreadable   backupFailure = "anilist_unreadable"
)

var backupFailureReasons = map[backupFailure]string{
	failedSignIn:           "Its sign-in no longer works",
	failedEmpty:            "It has no episodes to back up",
	failedTooLarge:         "It has more episodes than a backup can hold",
	failedNoAccess:         "It refused access to its libraries",
	failedUnreachable:      "It could not be reached",
	failedUnknownKind:      "This version can't read this kind of server",
	failedUnreadable:       "Its answer could not be read",
	failedTooSlow:          "It took too long to read",
	failedLibrariesMissing: "It has no episodes, so its libraries may be missing",

	failedAniListLimited:      "AniList is limiting requests. Try again in a few minutes",
	failedAniListPrivate:      "Its list is private",
	failedAniListUserNotFound: "AniList has no user with this name",
	failedAniListOtherAccount: "AniList was authorised as a different account. Authorise it again",
	failedAniListTooLong:      "Its list is too long to be read whole",
	failedAniListEmpty:        "It has no entries to back up",
	failedAniListUnreachable:  "AniList could not be reached",
	failedAniListUnreadable:   "AniList's answer could not be read",
}

func (f backupFailure) reason() string {
	if reason, ok := backupFailureReasons[f]; ok {
		return reason
	}
	return "It could not be backed up"
}

var errTooSlow = errors.New("not read within the time it was given")

// asTooSlow makes running out of time a failure of what was being read, rather than of this project.
func asTooSlow(unavailableCause, err error) (error, error) {
	if errors.Is(err, context.DeadlineExceeded) {
		return errTooSlow, nil
	}
	return unavailableCause, err
}

func sourceFailure(u unavailableSource) backupFailure {
	switch {
	case u.needsSignIn:
		return failedSignIn
	case errors.Is(u.cause, errTooSlow):
		return failedTooSlow
	case errors.Is(u.cause, errNoEpisodes):
		return failedEmpty
	case errors.Is(u.cause, backup.ErrTooLarge):
		return failedTooLarge
	case errors.Is(u.cause, media.ErrNoAccess):
		return failedNoAccess
	case errors.Is(u.cause, media.ErrUnreachable):
		return failedUnreachable
	case isUnknownKind(u.cause):
		return failedUnknownKind
	default:
		return failedUnreadable
	}
}

func aniListFailure(cause error) backupFailure {
	var limited *anilist.RateLimitedError
	switch {
	case errors.Is(cause, errTooSlow):
		return failedTooSlow
	case anilist.IsThrottled(cause), errors.As(cause, &limited):
		return failedAniListLimited
	case errors.Is(cause, anilist.ErrPrivateList):
		return failedAniListPrivate
	case errors.Is(cause, anilist.ErrUserNotFound):
		return failedAniListUserNotFound
	case errors.Is(cause, anilist.ErrOtherAccount):
		return failedAniListOtherAccount
	case errors.Is(cause, anilist.ErrListTooLong), errors.Is(cause, backup.ErrTooLarge):
		return failedAniListTooLong
	case errors.Is(cause, errNoEntries):
		return failedAniListEmpty
	case errors.Is(cause, anilist.ErrUnavailable):
		return failedAniListUnreachable
	default:
		return failedAniListUnreadable
	}
}

// failureLevel keeps a daily Backup that is retried every hour from repeating the same warning.
func failureLevel(trigger backupTrigger, before store.BackupAttempts, failure backupFailure) slog.Level {
	if trigger == backupDaily && before.Failure == string(failure) {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}

// backupSubject is what a Backup is of, in the log and in the record of how its last attempt went.
type backupSubject struct {
	name         string
	logged       slog.Attr
	recordMade   func(ctx context.Context, at time.Time) error
	recordFailed func(ctx context.Context, failure backupFailure, at time.Time) error
}

func (sy *syncer) sourceSubject(sourceID int64) backupSubject {
	return backupSubject{
		name: "media source", logged: slog.Int64("media_source_id", sourceID),
		recordMade: func(ctx context.Context, at time.Time) error {
			return sy.db.RecordMediaSourceBackedUp(ctx, sourceID, at)
		},
		recordFailed: func(ctx context.Context, failure backupFailure, at time.Time) error {
			return sy.db.RecordMediaSourceBackupFailed(ctx, sourceID, string(failure), at)
		},
	}
}

func (sy *syncer) aniListSubject(userID int64, username string) backupSubject {
	return backupSubject{
		name: "anilist", logged: slog.String("tracker", backup.KindAniList),
		recordMade: func(ctx context.Context, at time.Time) error {
			return sy.db.RecordTrackerBackedUp(ctx, userID, backup.KindAniList, username, at)
		},
		recordFailed: func(ctx context.Context, failure backupFailure, at time.Time) error {
			return sy.db.RecordTrackerBackupFailed(ctx, userID, backup.KindAniList, username, string(failure), at)
		},
	}
}

// saveAndRecord returns either the Backup or why the document can't be one, which is left to the caller to record.
func (sy *syncer) saveAndRecord(ctx context.Context, userID int64, of backupSubject, document backup.Document, trigger backupTrigger) (saved *Backup, unsaveable, err error) {
	row, err := sy.saveBackup(ctx, userID, document, trigger)
	if errors.Is(err, backup.ErrInvalid) || errors.Is(err, backup.ErrTooLarge) {
		return nil, err, nil
	}
	if err != nil {
		return nil, nil, err
	}
	sy.log(ctx).Info("backup made", "user_id", userID, "backup_id", row.ID, of.logged, "trigger", trigger, "items", row.Items, "whole", row.IncompleteReason == "")
	// How it went is kept even when time ran out.
	return &row, nil, of.recordMade(context.WithoutCancel(ctx), row.MadeAt)
}

func (sy *syncer) logAndRecordFailure(ctx context.Context, userID int64, of backupSubject, level slog.Level, failure backupFailure, cause error) (failedAt time.Time, err error) {
	failedAt = sy.now()
	sy.log(ctx).Log(ctx, level, of.name+" could not be backed up", "user_id", userID, of.logged, "error", cause)
	// How it went is kept even when time ran out.
	return failedAt, of.recordFailed(context.WithoutCancel(ctx), failure, failedAt)
}

func (sy *syncer) recordSourceFailure(ctx context.Context, userID int64, u unavailableSource, trigger backupTrigger, before store.BackupAttempts) (failedBackupJSON, error) {
	failure := sourceFailure(u)
	at, err := sy.logAndRecordFailure(ctx, userID, sy.sourceSubject(u.source.ID), failureLevel(trigger, before, failure), failure, u.cause)
	return failedSource(u.source, failure, at), err
}

func failedSource(source store.MediaSource, failure backupFailure, at time.Time) failedBackupJSON {
	described := toUnavailableJSON([]unavailableSource{{source: source, needsSignIn: failure == failedSignIn}})[0]
	return failedBackupJSON{unavailableJSON: described, Reason: failure.reason(), FailedAt: at.UTC(), failure: failure}
}

func (sy *syncer) recordAniListFailure(ctx context.Context, userID int64, username string, cause error, trigger backupTrigger) (*failedTrackerJSON, error) {
	before, err := sy.db.TrackerBackupAttempts(context.WithoutCancel(ctx), userID, backup.KindAniList)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	failure := aniListFailure(cause)
	at, err := sy.logAndRecordFailure(ctx, userID, sy.aniListSubject(userID, username), failureLevel(trigger, before, failure), failure, cause)
	return failedAniList(username, failure, at), err
}

func failedAniList(username string, failure backupFailure, at time.Time) *failedTrackerJSON {
	return &failedTrackerJSON{Kind: backup.KindAniList, Username: username, Reason: failure.reason(), FailedAt: at.UTC(), failure: failure}
}

// lastFailures has each Media Source, and AniList when linked, whose last attempt failed.
func (sy *syncer) lastFailures(ctx context.Context, userID int64) ([]failedBackupJSON, []failedTrackerJSON, error) {
	sources, err := sy.db.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	ofSources, err := sy.db.MediaSourceBackupAttempts(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	failedSources, failedTrackers := []failedBackupJSON{}, []failedTrackerJSON{}
	for _, source := range sources {
		if last := ofSources[source.ID]; last.Failure != "" && last.FailedAt != nil {
			failedSources = append(failedSources, failedSource(source, backupFailure(last.Failure), *last.FailedAt))
		}
	}
	username, err := sy.trackers.Username(ctx, userID)
	if err != nil || username == nil {
		return failedSources, failedTrackers, err
	}
	last, err := sy.db.TrackerBackupAttempts(ctx, userID, backup.KindAniList)
	if errors.Is(err, store.ErrNotFound) {
		return failedSources, failedTrackers, nil
	}
	if last.Failure != "" && last.FailedAt != nil {
		failedTrackers = append(failedTrackers, *failedAniList(*username, backupFailure(last.Failure), *last.FailedAt))
	}
	return failedSources, failedTrackers, err
}
