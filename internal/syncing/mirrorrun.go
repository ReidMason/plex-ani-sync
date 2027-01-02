package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// mirrorFailure is why a Mirror couldn't happen, or stopped early.
type mirrorFailure string

const (
	mirrorFailedAllOff         mirrorFailure = "mirror_all_off"
	mirrorFailedNoneToCopyFrom mirrorFailure = "mirror_nothing_to_copy_from"
	mirrorFailedNoneToCopyTo   mirrorFailure = "mirror_nothing_to_copy_to"
	mirrorFailedSameServer     mirrorFailure = "mirror_same_server"
	mirrorFailedTooFewRead     mirrorFailure = "too_few_reachable"
	mirrorFailedInterrupted    mirrorFailure = "interrupted"
	mirrorFailedInternal       mirrorFailure = "internal_error"
)

// MirrorRun is what one Mirror did. It has a Failure when it couldn't happen, or was cut short by the app stopping.
type MirrorRun struct {
	mirrorRunContent
	RanAt time.Time `json:"ranAt"`
}

// mirrorRunContent counts Episodes.
type mirrorRunContent struct {
	Trigger   syncTrigger   `json:"trigger"`
	Failure   mirrorFailure `json:"failure,omitempty"`
	Marked    int           `json:"marked"`
	Unwatched int           `json:"unwatched"`
	// NotNeeded ones were played between being read and being marked, and AlreadyUnwatched ones marked as unwatched.
	NotNeeded        int `json:"notNeeded"`
	AlreadyUnwatched int `json:"alreadyUnwatched"`
	// PlayedSince were to be unwatched, but were played after they were read.
	PlayedSince int              `json:"playedSince"`
	Failed      []failedChanges  `json:"failed"`
	Skipped     []mirror.Skipped `json:"skipped"`
	mirrorPoolJSON
}

// failedChanges weren't made. They are tried again by the next run, if still needed.
type failedChanges struct {
	mirror.Skipped
	MarkAs mirror.MarkAs `json:"markAs"`
}

// LastMirrorRun returns nil when the User has never mirrored.
func (sy *syncer) LastMirrorRun(ctx context.Context, userID int64) (*MirrorRun, error) {
	row, err := sy.db.LastMirrorRun(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	run := &MirrorRun{RanAt: row.RanAt}
	return run, json.Unmarshal(row.Run, &run.mirrorRunContent)
}

// MirrorNow reads the Media Sources in Mirror afresh and makes every change found. It fails like MakeMirrorPlan, and then changes nothing.
func (sy *syncer) MirrorNow(userID int64) (MirrorRun, error) {
	release, ok := sy.coordinator.exclusive(userID, reportedRun{mirror: &ActiveMirror{Kind: ActiveMirrorRun, StartedAt: sy.now()}})
	if !ok {
		sy.logger.Info("mirror refused, another run is active", "user_id", userID)
		return MirrorRun{}, ErrSyncInProgress
	}
	defer release()
	// A User who leaves the page midway still gets everything mirrored.
	return sy.runMirror(sy.runCtx, userID, triggerManual)
}

func newMirrorRun(trigger syncTrigger) mirrorRunContent {
	return mirrorRunContent{Trigger: trigger, Failed: []failedChanges{}, Skipped: []mirror.Skipped{}, mirrorPoolJSON: mirrorPoolJSON{Unavailable: []unavailableJSON{}}}
}

// runMirror mirrors everything. The caller must hold the User's exclusive turn. The run is kept as their last one, even when
// it returns why it couldn't happen.
func (sy *syncer) runMirror(ctx context.Context, userID int64, trigger syncTrigger) (MirrorRun, error) {
	ctx = sy.startMirrorLog(ctx, userID, ActiveMirrorRun, trigger)
	run := MirrorRun{RanAt: sy.now(), mirrorRunContent: newMirrorRun(trigger)}
	runErr := sy.mirrorEverything(ctx, userID, &run.mirrorRunContent)
	if runErr != nil {
		run.Failure = whyMirrorFailed(ctx, runErr)
		var tooFew TooFewReachableError
		if errors.As(runErr, &tooFew) {
			run.Unavailable = tooFew.Unavailable
		}
		sy.logMirrorFailure(ctx, runErr)
	}
	saveErr := sy.saveMirrorRun(context.WithoutCancel(ctx), userID, run)
	if saveErr != nil {
		sy.log(ctx).Error("could not keep the last mirror run", "error", saveErr)
	}
	return run, errors.Join(runErr, saveErr)
}

func (sy *syncer) saveMirrorRun(ctx context.Context, userID int64, run MirrorRun) error {
	raw, err := json.Marshal(run.mirrorRunContent)
	if err != nil {
		return err
	}
	return sy.db.SaveMirrorRun(ctx, userID, store.MirrorRun{Run: raw, RanAt: run.RanAt})
}

func (sy *syncer) mirrorEverything(ctx context.Context, userID int64, run *mirrorRunContent) error {
	work, err := sy.workOutMirror(ctx, userID)
	if err != nil {
		return err
	}
	return sy.carryOut(ctx, userID, work, run)
}

// carryOut makes the changes and remembers what was read and marked.
func (sy *syncer) carryOut(ctx context.Context, userID int64, work mirrorWork, run *mirrorRunContent) error {
	changes := changesOf(work.plan.Plan)
	if err := sy.applyMirror(ctx, userID, work, changes, run.Trigger); err != nil {
		return err
	}
	run.Skipped, run.mirrorPoolJSON = work.plan.Skipped, work.plan.mirrorPoolJSON
	run.settle(changes)
	if ctx.Err() != nil && len(run.Failed) > 0 {
		run.Failure = mirrorFailedInterrupted
	}
	sy.logMirrored(ctx, *run, changes)
	// What was marked must be remembered even when the app is stopping.
	if err := sy.remember(context.WithoutCancel(ctx), work, changes); err != nil {
		// The marks were made, and forgetting them can only miss an unwatch.
		sy.log(ctx).Error("could not remember what was watched", "error", err)
	}
	sy.forgetWebhookFailure(ctx, userID, work.pool, changes)
	if run.Trigger == triggerWebhook {
		sy.keepWebhookFailure(ctx, userID, failureOf(changes))
	}
	return nil
}

func whyMirrorFailed(ctx context.Context, err error) mirrorFailure {
	var tooFew TooFewReachableError
	switch {
	case ctx.Err() != nil:
		return mirrorFailedInterrupted
	case errors.Is(err, ErrMirrorAllOff):
		return mirrorFailedAllOff
	case errors.Is(err, ErrNothingToCopyFrom):
		return mirrorFailedNoneToCopyFrom
	case errors.Is(err, ErrNothingToCopyTo):
		return mirrorFailedNoneToCopyTo
	case errors.Is(err, ErrMirrorPoolSameServer):
		return mirrorFailedSameServer
	case errors.As(err, &tooFew):
		return mirrorFailedTooFewRead
	}
	return mirrorFailedInternal
}
