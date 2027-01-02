package syncing

import (
	"context"
	"errors"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type ScheduledMirrorView struct {
	Enabled  bool       `json:"enabled"`
	Timezone string     `json:"timezone"`
	NextRun  *time.Time `json:"nextRunAt,omitempty"`
	// WillRetry is true while today's run is still to be made, so that the hourly check tries one that couldn't happen again.
	WillRetry bool `json:"willRetry"`
}

func (sc *schedule) ScheduledMirror(ctx context.Context, userID int64) (ScheduledMirrorView, error) {
	row, err := sc.scheduledMirror(ctx, userID)
	return ScheduledMirrorView{Enabled: row.Enabled, Timezone: sc.scheduler.loc.String(), NextRun: sc.nextScheduledRun(row.Enabled), WillRetry: sc.isScheduledMirrorDue(row)}, err
}

// SetScheduledMirror also gives unwatches their starting point in the background when it turns it on. That waits for any run of the User's that is active.
func (sc *schedule) SetScheduledMirror(ctx context.Context, userID int64, enabled bool) error {
	return sc.switchMirror(ctx, "scheduled mirror switched", sc.db.SetScheduledMirror, userID, enabled)
}

type setMirrorSwitch func(ctx context.Context, userID int64, enabled bool, now time.Time) (needsStartingPoint bool, err error)

func (sc *schedule) switchMirror(ctx context.Context, msg string, set setMirrorSwitch, userID int64, enabled bool) error {
	needsStartingPoint, err := set(ctx, userID, enabled, sc.now())
	if err != nil {
		return err
	}
	sc.logger.Info(msg, "user_id", userID, "enabled", enabled)
	// One left over by the app stopping is set at the next start.
	if needsStartingPoint && sc.sync.runCtx.Err() == nil {
		sc.setStartingPointSoon(sc.sync.runCtx, userID)
	}
	return nil
}

func (sc *schedule) scheduledMirror(ctx context.Context, userID int64) (store.ScheduledMirror, error) {
	row, err := sc.db.ScheduledMirror(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return store.ScheduledMirror{}, nil
	}
	return row, err
}

func (sc *schedule) logScheduledMirrorError(ctx context.Context, userID int64, err error) {
	if ctx.Err() == nil {
		sc.logger.Error("read mirror settings failed", "user_id", userID, "error", err)
	}
}

func (sc *schedule) isMirrorDue(ctx context.Context, userID int64) bool {
	row, err := sc.scheduledMirror(ctx, userID)
	if err != nil {
		sc.logScheduledMirrorError(ctx, userID, err)
		return false
	}
	return sc.isScheduledMirrorDue(row)
}

func (sc *schedule) isScheduledMirrorDue(row store.ScheduledMirror) bool {
	return row.Enabled && sc.isDue(row.EnabledAt, row.LastSucceededAt)
}

// runScheduledMirror needs the User's exclusive turn. Single changes that failed are left for the next night, but a run that couldn't happen or was cut short is due again.
func (sc *schedule) runScheduledMirror(ctx context.Context, userID int64) {
	startedAt := sc.now()
	// The run logs and keeps why it failed.
	if run, _ := sc.sync.runMirror(ctx, userID, triggerScheduled); run.Failure != "" {
		return
	}
	if err := sc.db.MarkScheduledMirrorSucceeded(context.WithoutCancel(ctx), userID, startedAt); err != nil {
		sc.logger.Error("mark scheduled mirror succeeded", "user_id", userID, "error", err)
	}
}

func (sc *schedule) startingPointRun() reportedRun {
	return reportedRun{mirror: &ActiveMirror{Kind: ActiveMirrorStartingPoint, StartedAt: sc.now()}}
}

func (sc *schedule) setStartingPointSoon(ctx context.Context, userID int64) {
	// Taken before answering where possible, so that the page sees it.
	release, ok := sc.coordinator.exclusive(userID, sc.startingPointRun())
	sc.scheduler.runs.Go(func() {
		for !ok {
			if sc.coordinator.awaitIdle(ctx, userID) != nil {
				return
			}
			release, ok = sc.coordinator.exclusive(userID, sc.startingPointRun())
		}
		defer release()
		sc.setStartingPoint(ctx, userID)
	})
}

// setMissedStartingPoint is for one the app stopped before.
func (sc *schedule) setMissedStartingPoint(ctx context.Context, userID int64) {
	if needed, err := sc.startingPointsNeeded(ctx, userID); err != nil || len(needed) == 0 {
		return
	}
	if release, ok := sc.coordinator.exclusive(userID, sc.startingPointRun()); ok {
		defer release()
		sc.setStartingPoint(ctx, userID)
	}
}

// startingPointNeeded is for a setting that was turned on, and finish notes that it was set.
type startingPointNeeded struct {
	enabledAt time.Time
	finish    func(ctx context.Context, userID int64, enabledAt time.Time) error
}

func (sc *schedule) startingPointsNeeded(ctx context.Context, userID int64) ([]startingPointNeeded, error) {
	scheduled, err := sc.scheduledMirror(ctx, userID)
	if err != nil {
		return nil, err
	}
	webhook, err := sc.sync.webhookMirror(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []startingPointNeeded
	if scheduled.Enabled && scheduled.NeedsStartingPoint && scheduled.EnabledAt != nil {
		out = append(out, startingPointNeeded{*scheduled.EnabledAt, sc.db.FinishStartingPoint})
	}
	if webhook.Enabled && webhook.NeedsStartingPoint && webhook.EnabledAt != nil {
		out = append(out, startingPointNeeded{*webhook.EnabledAt, sc.db.FinishWebhookStartingPoint})
	}
	return out, nil
}

// setStartingPoint needs the User's exclusive turn. It does nothing if the setting was turned off, or a run or another call has set it since.
func (sc *schedule) setStartingPoint(ctx context.Context, userID int64) {
	needed, err := sc.startingPointsNeeded(ctx, userID)
	if err != nil {
		sc.logScheduledMirrorError(ctx, userID, err)
		return
	}
	if len(needed) == 0 {
		return
	}
	ctx = sc.sync.startMirrorLog(ctx, userID, ActiveMirrorStartingPoint, triggerManual)
	if err := sc.sync.rememberWithoutMirroring(ctx, userID); err != nil {
		sc.sync.logMirrorFailure(ctx, err)
		if reason := whyMirrorFailed(ctx, err); reason == mirrorFailedInterrupted || reason == mirrorFailedInternal {
			return
		}
	}
	for _, each := range needed {
		if err := each.finish(ctx, userID, each.enabledAt); err != nil && ctx.Err() == nil {
			sc.logger.Error("could not note that the starting point was set", "user_id", userID, "error", err)
		}
	}
}

// rememberWithoutMirroring keeps what is Watched on each server that can be read, along with every unwatch that no run has carried out yet.
func (sy *syncer) rememberWithoutMirroring(ctx context.Context, userID int64) error {
	setUp, err := sy.setUpMirror(ctx, userID)
	if err != nil {
		return err
	}
	pool, err := sy.readWhatCanBe(ctx, userID, setUp, readWithFiles)
	if err != nil {
		return err
	}
	if len(pool.reads) > 0 {
		work, err := sy.compareWithMemory(ctx, userID, pool)
		if err != nil {
			return err
		}
		if len(pool.unavailable) > 0 {
			work.plan.keepFinishedUnwatches()
		}
		if err := sy.remember(ctx, work, nil); err != nil {
			return err
		}
	}
	sy.log(ctx).Info("mirror finished", "outcome", "remembered", "media_sources", len(pool.reads), "unavailable_media_sources", len(pool.unavailable))
	return nil
}

// keepFinishedUnwatches is for when a server that couldn't be read may still have the Episodes Watched.
func (p *mirrorPlanContent) keepFinishedUnwatches() {
	for i := range p.Unwatches {
		if p.Unwatches[i].Outcome == mirror.UnwatchFinished {
			p.Unwatches[i].Outcome = mirror.UnwatchWaiting
		}
	}
}
