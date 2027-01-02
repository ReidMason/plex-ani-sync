package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"
	_ "time/tzdata" // zones must resolve in minimal container images

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

const (
	triggerScheduled syncTrigger = "scheduled"

	noticeNotAuthorised = "not_authorised"

	scheduleModeDryRun syncMode = "dry_run"
	scheduleModeApply  syncMode = "apply"

	scheduleCheckInterval = time.Hour
)

type syncTrigger string

type syncMode string

type ScheduleView struct {
	Enabled  bool       `json:"enabled"`
	Mode     syncMode   `json:"mode"`
	Timezone string     `json:"timezone"`
	NextRun  *time.Time `json:"nextRunAt,omitempty"`
}

type scheduler struct {
	loc  *time.Location
	runs sync.WaitGroup

	mu sync.Mutex
	// checking has the Users being checked, and whether another check fell due meanwhile.
	checking map[int64]bool
}

func newScheduler(loc *time.Location) *scheduler {
	return &scheduler{loc: loc, checking: map[int64]bool{}}
}

// check runs fn in the background, never twice at once for a User. A call during a run makes it run once more afterwards.
func (s *scheduler) check(userID int64, fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, running := s.checking[userID]; running {
		s.checking[userID] = true
		return
	}
	s.checking[userID] = false
	s.runs.Go(func() {
		fn()
		for s.dueAgain(userID) {
			fn()
		}
	})
}

func (s *scheduler) dueAgain(userID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.checking[userID] {
		s.checking[userID] = false
		return true
	}
	delete(s.checking, userID)
	return false
}

type schedule struct {
	sync        *syncer
	trackers    *trackers.Service
	scheduler   *scheduler
	coordinator *runCoordinator
	activity    *activityPublisher
	lists       *aniListListCache
	db          store.Store
	logger      *slog.Logger
	now         func() time.Time
	backupLimit time.Duration
	// backingUp holds a value for each User whose daily Backup is being made.
	backingUp chan struct{}
}

var ErrInvalidSchedule = errors.New("invalid schedule")

func (sc *schedule) Schedule(ctx context.Context, userID int64) (ScheduleView, error) {
	out := ScheduleView{Mode: scheduleModeDryRun, Timezone: sc.scheduler.loc.String()}
	row, err := sc.db.Schedule(ctx, userID)
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return ScheduleView{}, err
	default:
		out.Enabled, out.Mode = row.Enabled, syncMode(row.Mode)
	}
	out.NextRun = sc.nextScheduledRun(out.Enabled)
	return out, nil
}

func (sc *schedule) nextScheduledRun(enabled bool) *time.Time {
	if !enabled {
		return nil
	}
	next := sc.midnight(1)
	return &next
}

func (sc *schedule) midnight(daysAhead int) time.Time {
	year, month, day := sc.now().In(sc.scheduler.loc).Date()
	return time.Date(year, month, day+daysAhead, 0, 0, 0, 0, sc.scheduler.loc)
}

// PutSchedule returns ErrInvalidSchedule unless mode is "dry_run" or "apply".
func (sc *schedule) PutSchedule(ctx context.Context, userID int64, enabled bool, mode string) (ScheduleView, error) {
	m := syncMode(mode)
	if m != scheduleModeDryRun && m != scheduleModeApply {
		return ScheduleView{}, ErrInvalidSchedule
	}
	if err := sc.db.UpsertSchedule(ctx, userID, enabled, mode, sc.now()); err != nil {
		return ScheduleView{}, err
	}
	sc.logger.Info("schedule updated", "user_id", userID, "enabled", enabled, "mode", m)
	return ScheduleView{Enabled: enabled, Mode: m, Timezone: sc.scheduler.loc.String(), NextRun: sc.nextScheduledRun(enabled)}, nil
}

// isToday is false for a time after today, which a clock that was wrong can have left behind.
func (sc *schedule) isToday(at *time.Time) bool {
	return at != nil && !at.Before(sc.midnight(0)) && at.Before(sc.midnight(1))
}

func (sc *schedule) runDailyWork(ctx context.Context) {
	sc.deleteExpiredBackups(ctx)
	users, err := sc.db.ListUsersWithDailyWork(ctx)
	if err != nil {
		sc.logger.Error("list users with daily work failed", "error", err)
		return
	}
	for _, userID := range users {
		sc.scheduler.check(userID, func() { sc.runDailyWorkOf(ctx, userID) })
	}
}

func (sc *schedule) runDailyWorkOf(ctx context.Context, userID int64) {
	sc.runDueWorkOf(ctx, userID)
	if ctx.Err() == nil {
		sc.setMissedStartingPoint(ctx, userID)
	}
}

func (sc *schedule) runDueWorkOf(ctx context.Context, userID int64) {
	scheduled, err := sc.scheduledMirror(ctx, userID)
	if err != nil {
		sc.logScheduledMirrorError(ctx, userID, err)
		return
	}
	webhook, err := sc.sync.webhookMirror(ctx, userID)
	if err != nil {
		sc.logScheduledMirrorError(ctx, userID, err)
		return
	}
	// Messages that waited for the Backup would otherwise be mirrored before the Sync, which then waits an hour.
	if scheduled.Enabled || webhook.Enabled {
		sc.runInOneTurn(ctx, userID)
		return
	}
	limit := dailyBackupLimitWithoutSync
	if _, due := sc.dueSync(ctx, userID); due {
		limit = sc.backupLimit
	}
	if mayWrite := sc.backUpIfDue(ctx, userID, limit); !mayWrite || ctx.Err() != nil {
		return
	}
	// Read again, as the User may have changed it during the Backup.
	if row, due := sc.dueSync(ctx, userID); due {
		sc.runScheduled(ctx, userID, row.Username, syncMode(row.Mode), func(fn func() (SyncPlan, error)) (SyncPlan, bool, error) {
			return sc.coordinator.tryCompute(userID, fn)
		})
	}
}

func (sc *schedule) dueSync(ctx context.Context, userID int64) (row store.EnabledSchedule, due bool) {
	row, err := sc.db.EnabledSchedule(ctx, userID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			sc.logger.Error("read scheduled sync failed", "user_id", userID, "error", err)
		}
		return row, false
	}
	return row, sc.isDue(row.EnabledAt, row.LastSucceededAt)
}

func (sc *schedule) isDue(enabledAt, lastSucceededAt *time.Time) bool {
	return enabledAt != nil && enabledAt.Before(sc.midnight(0)) && !sc.isToday(lastSucceededAt)
}

type computeSync func(fn func() (SyncPlan, error)) (plan SyncPlan, ok bool, err error)

func (sc *schedule) runScheduled(ctx context.Context, userID int64, username string, mode syncMode, compute computeSync) {
	startedAt := sc.now()
	var applied appliedRun
	log := sc.logger.With("user_id", userID, "mode", mode)
	plan, ok, err := compute(func() (SyncPlan, error) {
		log.Info("scheduled sync started")
		run := sc.activity.begin(userID, triggerScheduled, mode)
		plan, err := sc.sync.computeSyncPlan(ctx, run, userID, username, triggerScheduled, mode)
		switch {
		case err != nil:
			run.failed(err)
		case mode == scheduleModeApply:
			applied = sc.applyPlan(ctx, run, userID, username, plan)
		default:
			run.finished(len(plan.Changes), 0, 0)
		}
		return plan, err
	})
	if !ok {
		log.Info("scheduled sync skipped, another sync is running")
		return
	}
	if ctx.Err() != nil {
		log.Warn("scheduled sync interrupted", "error", ctx.Err())
		return
	}
	at := sc.now()
	if err != nil {
		sc.logger.Warn("scheduled sync failed", "user_id", userID, "mode", mode, "error", err)
		if err := sc.db.RecordFailedSyncPlan(ctx, userID, at, string(triggerScheduled)); err != nil {
			sc.logger.Error("record failed scheduled sync", "error", err)
		}
		return
	}
	if mode == scheduleModeApply {
		sc.recordApplied(ctx, userID, plan, applied)
	}
	log.Info("scheduled sync finished", "changes", len(plan.Changes), "written", applied.written, "failed", len(applied.failed), "will_retry", applied.retry, "notice", applied.notice)
	if applied.retry {
		return
	}
	if err := sc.db.MarkScheduleSucceeded(ctx, userID, startedAt); err != nil {
		sc.logger.Error("mark scheduled sync succeeded", "error", err)
	}
}

type failedEntryJSON struct {
	AniListID int64  `json:"anilistId"`
	Title     string `json:"title"`
	Reason    string `json:"reason"`
}

type appliedRun struct {
	written int
	synced  map[int64]bool
	failed  []failedEntryJSON
	notice  string
	retry   bool
}

func (sc *schedule) applyPlan(ctx context.Context, run *runActivity, userID int64, username string, plan SyncPlan) appliedRun {
	out := appliedRun{failed: []failedEntryJSON{}, synced: map[int64]bool{}}
	token, err := sc.trackers.Token(ctx, userID)
	if err != nil {
		if errors.Is(err, trackers.ErrNotAuthorised) {
			out.notice = noticeNotAuthorised
			run.finished(len(plan.Changes), 0, 0)
		} else {
			sc.logger.Error("read tracker token for scheduled sync", "error", err)
			out.retry = true
			run.failed(err)
		}
		return out
	}
	if len(plan.Changes) == 0 {
		run.finished(0, 0, 0)
		return out
	}
	entries := make([]anilist.SaveEntry, len(plan.Changes))
	titles := make(map[int64]string, len(plan.Changes))
	for i, c := range plan.Changes {
		entries[i] = anilist.SaveEntry{MediaID: int(c.AniListID), Status: c.Proposed.Status, Progress: c.Proposed.Progress}
		titles[c.AniListID] = c.Title
	}
	list, _ := sc.lists.get(ctx, aniListListKey(username), func() ([]anilist.ListEntry, error) { return nil, errListNotCached })
	written, err := sc.sync.writeEntries(ctx, writeBatch{run: run, userID: userID, trigger: triggerScheduled, token: token, username: username, list: list, entries: entries, titles: titles})
	if errors.Is(err, anilist.ErrUnauthorised) {
		out.notice = noticeNotAuthorised
		run.finished(len(plan.Changes), 0, 0)
		return out
	}
	if err != nil {
		sc.logger.Warn("scheduled sync write failed", "error", err)
		run.failed(err)
		out.retry = true
		return out
	}
	for _, r := range written.results {
		switch r.Result {
		case resultSynced:
			out.written++
			out.synced[r.AniListID] = true
		case resultFailed:
			out.failed = append(out.failed, failedEntryJSON{AniListID: r.AniListID, Title: titles[r.AniListID], Reason: r.Reason})
		case resultNotAttempted:
			out.retry = true
		}
	}
	out.retry = out.retry || written.throttled != nil
	return out
}

func (sc *schedule) recordApplied(ctx context.Context, userID int64, plan SyncPlan, run appliedRun) {
	plan.Changes = slices.DeleteFunc(slices.Clone(plan.Changes), func(c planChange) bool { return run.synced[c.AniListID] })
	rawPlan, _ := json.Marshal(plan)
	mode, outcome := scheduleModeApply, outcomeSucceeded
	if run.notice != "" {
		mode = scheduleModeDryRun
	}
	if run.retry {
		outcome = outcomeFailed
	}
	failed, _ := json.Marshal(run.failed)
	err := sc.db.RecordSyncPlanApplied(ctx, store.AppliedSyncPlan{
		UserID: userID, Mode: string(mode), Written: run.written, Failed: failed,
		Notice: run.notice, Outcome: string(outcome), Plan: rawPlan,
	})
	if err != nil {
		sc.logger.Error("record applied scheduled sync", "error", err)
	}
}
