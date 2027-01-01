package syncing

import (
	"context"
	"time"
)

// runInOneTurn makes the daily Backup, the Scheduled Mirror and the Scheduled Sync, whichever are due, with no other run of the User's in between. Each goes ahead
// whatever became of the one before. All wait for the next check if another run is active.
func (sc *schedule) runInOneTurn(ctx context.Context, userID int64) {
	toBackUp, err := sc.dueOrigins(ctx, userID)
	if err != nil {
		sc.logDailyError(ctx, userID, err)
	}
	isBackupDue := err == nil && !toBackUp.none()
	_, isSyncDue := sc.dueSync(ctx, userID)
	isMirrorDue := sc.isMirrorDue(ctx, userID)
	if !isBackupDue && !isMirrorDue && !isSyncDue {
		return
	}
	limit := dailyBackupLimitWithoutSync
	if isMirrorDue || isSyncDue {
		limit = sc.backupLimit
	}
	stopBackingUp := func() {}
	if isBackupDue {
		// Before the turn, so that waiting for other Users doesn't keep this one from starting anything.
		if stopBackingUp, isBackupDue = sc.awaitBackupSlot(ctx, limit); !isBackupDue {
			sc.logger.Info("daily backup put off until the next check", "user_id", userID, "reason", errNoTurn)
		}
	}
	turn, ok := sc.coordinator.takeTurn(userID, reportedRun{})
	if !ok {
		stopBackingUp()
		sc.logger.Info("daily work put off until the next check, another run is active", "user_id", userID)
		return
	}
	defer turn.end()
	if isBackupDue {
		turn.report(reportedRun{backup: &BackupRun{StartedAt: sc.now()}})
		sc.backUpDue(ctx, userID, limit)
		stopBackingUp()
	}
	// Each is looked up again, as the User may have changed it during the one before.
	if ctx.Err() == nil && sc.isMirrorDue(ctx, userID) {
		turn.report(reportedRun{mirror: &ActiveMirror{Kind: ActiveMirrorRun, StartedAt: sc.now()}})
		sc.runScheduledMirror(ctx, userID)
		turn.report(reportedRun{})
	}
	if ctx.Err() != nil {
		return
	}
	if row, due := sc.dueSync(ctx, userID); due {
		sc.runScheduled(ctx, userID, row.Username, syncMode(row.Mode), turn.compute)
	}
}

func (sc *schedule) awaitBackupSlot(ctx context.Context, limit time.Duration) (release func(), ok bool) {
	waiting, stopWaiting := context.WithTimeout(ctx, limit)
	defer stopWaiting()
	select {
	case sc.backingUp <- struct{}{}:
		return func() { <-sc.backingUp }, true
	case <-waiting.Done():
		return func() {}, false
	}
}
