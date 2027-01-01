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
	Kind     string `json:"kind"`
	Username string `json:"username"`
	Reason   string `json:"reason"`
}

// backUpAniList saves nothing unless the whole list, or all that is public of it, was read. It returns nil and remembers why when it wasn't.
func (sy *syncer) backUpAniList(ctx context.Context, userID int64, username string, trigger backupTrigger, madeAt time.Time) (*Backup, error) {
	list, incomplete, unreadable, err := sy.readAniList(ctx, userID, username)
	if err != nil {
		return nil, err
	}
	if unreadable == nil && len(list.Entries) == 0 {
		unreadable = errNoEntries
	}
	var row Backup
	if unreadable == nil {
		row, err = sy.saveBackup(ctx, userID, backup.OfAniList(madeAt, list, incomplete), trigger)
		switch {
		case errors.Is(err, backup.ErrInvalid), errors.Is(err, backup.ErrTooLarge):
			unreadable = err
		case err != nil:
			return nil, err
		}
	}
	if unreadable != nil {
		sy.logger.Warn("anilist could not be backed up", "user_id", userID, "error", unreadable)
		sy.failedBackups.setAniList(userID, failedTrackerJSON{Kind: backup.KindAniList, Username: username, Reason: whyAniListNotBackedUp(unreadable)})
		return nil, nil
	}
	sy.failedBackups.clearAniList(userID)
	sy.logger.Info("backup made", "user_id", userID, "backup_id", row.ID, "tracker", backup.KindAniList, "trigger", trigger, "items", row.Items, "incomplete", string(incomplete))
	return &row, nil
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

func whyAniListNotBackedUp(cause error) string {
	var limited *anilist.RateLimitedError
	switch {
	case anilist.IsThrottled(cause), errors.As(cause, &limited):
		return "AniList is limiting requests. Try again in a few minutes"
	case errors.Is(cause, anilist.ErrPrivateList):
		return "Its list is private"
	case errors.Is(cause, anilist.ErrUserNotFound):
		return "AniList has no user with this name"
	case errors.Is(cause, anilist.ErrOtherAccount):
		return "AniList was authorised as a different account. Authorise it again"
	case errors.Is(cause, anilist.ErrListTooLong), errors.Is(cause, backup.ErrTooLarge):
		return "Its list is too long to be read whole"
	case errors.Is(cause, errNoEntries):
		return "It has no entries to back up"
	case errors.Is(cause, anilist.ErrUnavailable):
		return "AniList could not be reached"
	default:
		return "AniList's answer could not be read"
	}
}

func (f *failedBackups) setAniList(userID int64, failed failedTrackerJSON) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aniListByUser[userID] = failed
}

func (f *failedBackups) clearAniList(userID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.aniListByUser, userID)
}

// ofTracker has nothing for an account that is no longer the one linked.
func (f *failedBackups) ofTracker(userID int64, username *string) []failedTrackerJSON {
	f.mu.Lock()
	defer f.mu.Unlock()
	failed, ok := f.aniListByUser[userID]
	if !ok || username == nil || failed.Username != *username {
		return []failedTrackerJSON{}
	}
	return []failedTrackerJSON{failed}
}
