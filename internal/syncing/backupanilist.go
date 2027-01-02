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
	failure  backupFailure
}

// backUpAniList saves nothing unless the whole list, or all that is public of it, was read. It returns either the Backup or why there is none.
func (sy *syncer) backUpAniList(ctx context.Context, userID int64, username string, trigger backupTrigger, madeAt time.Time) (*Backup, *failedTrackerJSON, error) {
	saved, unreadable, err := sy.saveAniList(ctx, userID, username, trigger, madeAt)
	unreadable, err = asTooSlow(unreadable, err)
	if err != nil || unreadable == nil {
		return saved, nil, err
	}
	failed, err := sy.recordAniListFailure(ctx, userID, username, unreadable, trigger)
	return nil, failed, err
}

func (sy *syncer) saveAniList(ctx context.Context, userID int64, username string, trigger backupTrigger, madeAt time.Time) (saved *Backup, unreadable, err error) {
	list, incomplete, unreadable, err := sy.readAniList(ctx, userID, username)
	if err != nil || unreadable != nil {
		return nil, unreadable, err
	}
	if len(list.Entries) == 0 {
		return nil, errNoEntries, nil
	}
	return sy.saveAndRecord(ctx, userID, sy.aniListSubject(userID, username), backup.OfAniList(madeAt, list, incomplete), trigger)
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
