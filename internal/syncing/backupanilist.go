package syncing

import (
	"context"
	"errors"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

var errNoEntries = errors.New("anilist list has no entries")

type failedTrackerJSON struct {
	Kind     string    `json:"kind"`
	Username string    `json:"username"`
	Reason   string    `json:"reason"`
	FailedAt time.Time `json:"failedAt"`
}

// backUpAniList saves nothing unless the whole list, or all that is public of it, was read. It returns either the Backup or why there is none.
func (sy *syncer) backUpAniList(ctx context.Context, userID int64, username string, trigger backupTrigger, madeAt time.Time) (*Backup, *failedTrackerJSON, error) {
	row, unreadable, err := sy.saveAniList(ctx, userID, username, trigger, madeAt)
	unreadable, err = asTooSlow(unreadable, err)
	if err != nil {
		return nil, nil, err
	}
	// How it went is kept even when time ran out.
	recordCtx := context.WithoutCancel(ctx)
	if unreadable != nil {
		failed, err := sy.recordAniListFailure(recordCtx, userID, username, unreadable, trigger)
		return nil, failed, err
	}
	sy.logger.Info("backup made", "user_id", userID, "backup_id", row.ID, "tracker", backup.KindAniList, "trigger", trigger, "items", row.Items, "whole", row.IncompleteReason == "")
	return &row, nil, sy.db.RecordTrackerBackedUp(recordCtx, userID, backup.KindAniList, username, madeAt)
}

func (sy *syncer) saveAniList(ctx context.Context, userID int64, username string, trigger backupTrigger, madeAt time.Time) (row Backup, unreadable, err error) {
	list, incomplete, unreadable, err := sy.readAniList(ctx, userID, username)
	if err != nil || unreadable != nil {
		return Backup{}, unreadable, err
	}
	if len(list.Entries) == 0 {
		return Backup{}, errNoEntries, nil
	}
	row, err = sy.saveBackup(ctx, userID, backup.OfAniList(madeAt, list, incomplete), trigger)
	if errors.Is(err, backup.ErrInvalid) || errors.Is(err, backup.ErrTooLarge) {
		return Backup{}, err, nil
	}
	return row, nil, err
}

func (sy *syncer) readAniList(ctx context.Context, userID int64, username string) (list anilist.DetailedList, incomplete backup.Incompleteness, unreadable, err error) {
	token, err := sy.trackers.Token(ctx, userID)
	switch {
	case errors.Is(err, trackers.ErrNotAuthorised):
		incomplete = backup.NotAuthorised
	case err != nil:
		return list, "", nil, err
	}
	list, unreadable = sy.aniListClient.DetailedList(ctx, token, username)
	if token != "" && errors.Is(unreadable, anilist.ErrUnauthorised) {
		incomplete = backup.AuthorisationRefused
		list, unreadable = sy.aniListClient.DetailedList(ctx, "", username)
	}
	return list, incomplete, unreadable, ctx.Err()
}

func whyIncomplete(incomplete backup.Incompleteness) string {
	switch incomplete {
	case "":
		return ""
	case backup.NotAuthorised:
		return "AniList wasn't authorised, so only what is public was saved. Private entries and notes may be missing"
	case backup.AuthorisationRefused:
		return "AniList no longer accepts its authorisation, so only what is public was saved. Private entries and notes may be missing"
	default:
		return "Some of it may be missing"
	}
}
