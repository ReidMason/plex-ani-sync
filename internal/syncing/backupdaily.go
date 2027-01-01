package syncing

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	defaultDailyBackupLimit     = 10 * time.Minute
	dailyBackupLimitWithoutSync = time.Hour
	// dailyBackupsAtOnce keeps Backups of many Users from taking all of the memory and of AniList's request limit.
	dailyBackupsAtOnce = 3

	backupsKeptFor = 30 * 24 * time.Hour
)

var errNoTurn = errors.New("too many other users are being backed up")

// DailyBackupsView says whether daily Backups are on, and which time zone's midnight they are made after.
type DailyBackupsView struct {
	Enabled  bool   `json:"enabled"`
	Timezone string `json:"timezone"`
}

func (sc *schedule) DailyBackups(ctx context.Context, userID int64) (DailyBackupsView, error) {
	enabled, err := sc.db.DailyBackups(ctx, userID)
	return DailyBackupsView{Enabled: enabled, Timezone: sc.scheduler.loc.String()}, err
}

func (sc *schedule) SetDailyBackups(ctx context.Context, userID int64, enabled bool) error {
	err := sc.db.SetDailyBackups(ctx, userID, enabled)
	if err == nil {
		sc.logger.Info("daily backups switched", "user_id", userID, "enabled", enabled)
	}
	return err
}

// backUpIfDue backs up what has no Backup of today. It reports false when another run was active all along, so a Sync must not go first either.
func (sc *schedule) backUpIfDue(ctx context.Context, userID int64, limit time.Duration) (mayWrite bool) {
	due, err := sc.dueOrigins(ctx, userID)
	if err != nil {
		sc.logDailyError(ctx, userID, err)
		return true
	}
	if due.none() {
		return true
	}
	waiting, stopWaiting := context.WithTimeout(ctx, limit)
	defer stopWaiting()
	release, err := sc.takeTurn(waiting, userID)
	if err != nil {
		sc.logger.Info("daily backup put off until the next check", "user_id", userID, "reason", err)
		return !errors.Is(err, ErrSyncInProgress)
	}
	defer release()
	sc.backUpDue(ctx, userID, limit)
	return true
}

func (sc *schedule) backUpDue(ctx context.Context, userID int64, limit time.Duration) {
	reading, stopReading := context.WithTimeout(ctx, limit)
	defer stopReading()
	// Read again, as the run waited for may have made some.
	due, err := sc.dueOrigins(reading, userID)
	if err == nil && !due.none() {
		_, err = sc.sync.backUp(reading, userID, due, backupDaily, sc.now())
	}
	if err != nil {
		sc.logDailyError(ctx, userID, err)
	}
}

func (sc *schedule) logDailyError(ctx context.Context, userID int64, err error) {
	if ctx.Err() == nil {
		sc.logger.Error("daily backup failed", "user_id", userID, "error", err)
	}
}

// takeTurn waits until the User has no other run and few enough other Users are being backed up.
func (sc *schedule) takeTurn(ctx context.Context, userID int64) (release func(), err error) {
	for {
		if sc.coordinator.awaitIdle(ctx, userID) != nil {
			return nil, ErrSyncInProgress
		}
		select {
		case sc.backingUp <- struct{}{}:
		case <-ctx.Done():
			return nil, errNoTurn
		}
		endRun, ok := sc.coordinator.exclusive(userID, reportedRun{backup: &BackupRun{StartedAt: sc.now()}})
		if ok {
			return func() { endRun(); <-sc.backingUp }, nil
		}
		<-sc.backingUp
	}
}

func (o backupOrigins) none() bool { return len(o.sources) == 0 && o.aniListUsername == nil }

// dueOrigins has the Media Sources and Tracker not backed up today, by whichever means, unless daily Backups are off.
func (sc *schedule) dueOrigins(ctx context.Context, userID int64) (backupOrigins, error) {
	enabled, err := sc.db.DailyBackups(ctx, userID)
	if err != nil || !enabled {
		return backupOrigins{}, err
	}
	due, err := sc.sync.originsToBackUp(ctx, userID, BackupTarget{})
	if errors.Is(err, ErrNothingToBackUp) {
		return backupOrigins{}, nil
	}
	if err != nil {
		return backupOrigins{}, err
	}
	attempts, err := sc.db.MediaSourceBackupAttempts(ctx, userID)
	if err != nil {
		return backupOrigins{}, err
	}
	due.sources = slices.DeleteFunc(due.sources, func(s store.MediaSource) bool { return sc.isToday(attempts[s.ID].LastMadeAt) })
	if due.aniListUsername == nil {
		return due, nil
	}
	ofAniList, err := sc.db.TrackerBackupAttempts(ctx, userID, backup.KindAniList)
	if errors.Is(err, store.ErrNotFound) || sc.isToday(ofAniList.LastMadeAt) {
		due.aniListUsername, err = nil, nil
	}
	return due, err
}

func (sc *schedule) deleteExpiredBackups(ctx context.Context) {
	now := sc.now()
	deleted, err := sc.db.DeleteExpiredBackups(ctx, now.Add(-backupsKeptFor), now)
	if err != nil {
		sc.logger.Error("delete expired backups failed", "error", err)
		return
	}
	for _, b := range deleted {
		sc.logger.Info("expired backup deleted", "user_id", b.UserID, "backup_id", b.ID)
	}
}
