package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

type applyOutcome string

const (
	resultSynced       applyOutcome = "synced"
	resultFailed       applyOutcome = "failed"
	resultNotAttempted applyOutcome = "not_attempted"
)

var listStatuses = []string{listStatusWatching, listStatusPlanning, listStatusCompleted, listStatusDropped, listStatusPaused, listStatusRepeating}

type ApplyItem struct {
	AniListID int64  `json:"anilistId"`
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
}

type applyResult struct {
	AniListID int64        `json:"anilistId"`
	Result    applyOutcome `json:"result"`
	Reason    string       `json:"reason,omitempty"`
}

type ApplyResponse struct {
	Results []applyResult `json:"results"`
	Until   *time.Time    `json:"until,omitempty"`
}

var (
	ErrInvalidItems        = errors.New("invalid apply items")
	ErrInvalidStatus       = errors.New("invalid list status")
	ErrInvalidProgress     = errors.New("invalid progress")
	ErrMetadataUnavailable = errors.New("cached anilist metadata unavailable")
)

// WriteError marks a failure of the AniList write itself.
type WriteError struct{ error }

func (e WriteError) Unwrap() error { return e.error }

// Apply writes the chosen plan changes to AniList. It returns the validation errors above, ErrSyncInProgress,
// trackers.ErrNotAuthorised, or a WriteError when AniList fails.
func (sy *syncer) Apply(ctx context.Context, userID int64, items []ApplyItem) (ApplyResponse, error) {
	if len(items) == 0 {
		return ApplyResponse{}, ErrInvalidItems
	}
	token, err := sy.trackers.Token(ctx, userID)
	if err != nil {
		return ApplyResponse{}, err
	}
	username, err := sy.trackers.Username(ctx, userID)
	if err != nil || username == nil {
		return ApplyResponse{}, errors.Join(err, errors.New("authorised tracker has no username"))
	}
	release, ok := sy.coordinator.write(userID)
	if !ok {
		sy.logger.Info("manual apply refused, another sync is running", "user_id", userID, "items", len(items))
		return ApplyResponse{}, ErrSyncInProgress
	}
	defer release()

	// Cached data only: queueing a fetch here could take the request slot the write needs.
	var plan SyncPlan
	planLoaded := false
	storedPlan := func() SyncPlan {
		if !planLoaded {
			plan, planLoaded = sy.storedPlanOrEmpty(ctx, userID), true
		}
		return plan
	}
	list, err := sy.lists.get(ctx, aniListListKey(*username), func() ([]anilist.ListEntry, error) { return nil, errListNotCached })
	if err != nil {
		list = listFromPlan(storedPlan())
	}
	if err := sy.validateApplyItems(ctx, list, items); err != nil {
		return ApplyResponse{}, err
	}
	entries := make([]anilist.SaveEntry, len(items))
	for i, item := range items {
		entries[i] = anilist.SaveEntry{MediaID: int(item.AniListID), Status: item.Status, Progress: item.Progress}
	}
	run := sy.activity.begin(userID, triggerManual, scheduleModeApply)
	sy.logger.Info("manual apply started", "user_id", userID, "items", len(items))
	written, err := sy.writeEntries(ctx, writeBatch{run: run, userID: userID, trigger: triggerManual, token: token, username: *username, list: list, entries: entries, titles: planTitles(storedPlan())})
	switch {
	case errors.Is(err, anilist.ErrUnauthorised):
		run.failed(err)
		return ApplyResponse{}, trackers.ErrNotAuthorised
	case err != nil:
		run.failed(err)
		return ApplyResponse{}, WriteError{err}
	}
	sy.recordManualApply(ctx, userID, written.results)
	resp := ApplyResponse{Results: written.results}
	if written.throttled != nil {
		resp.Until = &written.throttled.Until
	}
	return resp, nil
}

var errListNotCached = errors.New("anilist list not cached")

func (sy *syncer) storedPlanOrEmpty(ctx context.Context, userID int64) SyncPlan {
	plan, ok := sy.loadStoredPlan(ctx, userID)
	if !ok {
		sy.logger.Warn("stored plan unavailable for manual sync")
	}
	return plan
}

func (sy *syncer) loadStoredPlan(ctx context.Context, userID int64) (SyncPlan, bool) {
	var plan SyncPlan
	row, err := sy.db.SyncPlan(ctx, userID)
	if err != nil || json.Unmarshal(row.Plan, &plan) != nil {
		return SyncPlan{}, false
	}
	return plan, true
}

func listFromPlan(plan SyncPlan) []anilist.ListEntry {
	var list []anilist.ListEntry
	for _, c := range plan.Changes {
		if c.Current != nil {
			list = append(list, anilist.ListEntry{MediaID: int(c.AniListID), Status: c.Current.Status, Progress: c.Current.Progress})
		}
	}
	return list
}

func planTitles(plan SyncPlan) map[int64]string {
	titles := make(map[int64]string, len(plan.Changes))
	for _, c := range plan.Changes {
		titles[c.AniListID] = c.Title
	}
	return titles
}

type writeBatch struct {
	run      *runActivity
	userID   int64
	trigger  syncTrigger
	token    string
	username string
	list     []anilist.ListEntry
	entries  []anilist.SaveEntry
	titles   map[int64]string
}

type writeResult struct {
	results   []applyResult
	throttled *anilist.ThrottledError
}

func (sy *syncer) writeEntries(ctx context.Context, w writeBatch) (writeResult, error) {
	before := auditStatesBefore(w.list)
	started := sy.now()
	outcomes, err := sy.aniListClient.SaveEntries(ctx, w.token, w.entries)
	sy.lists.invalidate(ctx, aniListListKey(w.username))
	var throttled *anilist.ThrottledError
	if anilist.IsThrottled(err) {
		errors.As(err, &throttled)
	} else if err != nil {
		sy.logger.Warn("anilist write aborted", "user_id", w.userID, "trigger", w.trigger, "requested", len(w.entries), "sent_or_attempted", len(outcomes), "duration", sy.now().Sub(started).Round(time.Millisecond), "error", err)
		return writeResult{}, err
	}
	requested := make(map[int64]anilist.SaveEntry, len(w.entries))
	for _, e := range w.entries {
		requested[int64(e.MediaID)] = e
	}
	results := make([]applyResult, len(outcomes))
	changes := make([]auditChange, len(outcomes))
	for i, o := range outcomes {
		id := int64(o.MediaID)
		entry := requested[id]
		results[i] = applyResult{AniListID: id, Result: resultSynced}
		changes[i] = auditChange{AniListID: id, After: auditState{Status: entry.Status, Progress: entry.Progress}, Outcome: outcomeSucceeded}
		if prev, ok := before[id]; ok {
			changes[i].Before = &prev
		}
		switch {
		case errors.Is(o.Err, anilist.ErrNotAttempted):
			results[i].Result, changes[i].Outcome = resultNotAttempted, outcomeNotAttempted
		case o.Err != nil:
			results[i].Result, results[i].Reason = resultFailed, o.Err.Error()
			changes[i].Outcome = outcomeFailed
		}
	}
	sy.logWrite(w, results, throttled, err, sy.now().Sub(started))
	sy.recordAudit(ctx, w.userID, w.trigger, changes)
	var runErr error
	if throttled != nil {
		runErr = throttled
	}
	sy.reportChanges(ctx, w.run, changes, results, w.titles, runErr)
	return writeResult{results: results, throttled: throttled}, nil
}

const maxLoggedFailures = 5

func (sy *syncer) logWrite(w writeBatch, results []applyResult, throttled *anilist.ThrottledError, saveErr error, took time.Duration) {
	counts := map[applyOutcome]int{}
	var failures []string
	for _, r := range results {
		counts[r.Result]++
		if r.Result == resultFailed && len(failures) < maxLoggedFailures {
			failures = append(failures, fmt.Sprintf("%d: %s", r.AniListID, r.Reason))
		}
	}
	attrs := []any{
		"user_id", w.userID, "trigger", w.trigger, "requested", len(w.entries), "returned", len(results),
		"synced", counts[resultSynced], "failed", counts[resultFailed], "not_attempted", counts[resultNotAttempted],
		"duration", took.Round(time.Millisecond),
	}
	if throttled != nil {
		attrs = append(attrs, "throttled_until", throttled.Until)
	}
	if len(failures) > 0 {
		attrs = append(attrs, "failures", failures)
	}
	level := slog.LevelInfo
	if saveErr != nil && !anilist.IsThrottled(saveErr) || len(results) != len(w.entries) {
		level = slog.LevelWarn
		attrs = append(attrs, "error", saveErr)
	}
	sy.logger.Log(context.Background(), level, "anilist write finished", attrs...)
}

func (sy *syncer) validateApplyItems(ctx context.Context, list []anilist.ListEntry, items []ApplyItem) error {
	for _, item := range items {
		if item.AniListID <= 0 {
			return ErrInvalidItems
		}
		if !slices.Contains(listStatuses, item.Status) {
			return ErrInvalidStatus
		}
		if item.Progress < 0 {
			return ErrInvalidProgress
		}
	}
	totals := map[int64]*int{}
	for _, e := range list {
		totals[int64(e.MediaID)] = e.Episodes
	}
	ids := make([]int, len(items))
	for i, item := range items {
		ids[i] = int(item.AniListID)
	}
	media, _, err := sy.aniListMetadata.cachedMedia(ctx, ids)
	if err != nil {
		sy.logger.Error("read cached episode totals to validate apply", "error", err)
		return ErrMetadataUnavailable
	}
	for _, item := range items {
		total := totals[item.AniListID]
		if total == nil {
			total = media[int(item.AniListID)].Episodes
		}
		if total != nil && item.Progress > *total {
			return ErrInvalidProgress
		}
	}
	return nil
}

func (sy *syncer) recordManualApply(ctx context.Context, userID int64, results []applyResult) {
	row, err := sy.db.SyncPlan(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return
	}
	var plan SyncPlan
	var failed []failedEntryJSON
	if err == nil {
		err = errors.Join(json.Unmarshal(row.Plan, &plan), json.Unmarshal(row.Failed, &failed))
	}
	if err != nil {
		sy.logger.Error("read stored plan to record manual sync", "error", err)
		return
	}
	titles := map[int64]string{}
	for _, c := range plan.Changes {
		titles[c.AniListID] = c.Title
	}
	attempted, synced := map[int64]bool{}, map[int64]bool{}
	newFailed := []failedEntryJSON{}
	for _, r := range results {
		switch r.Result {
		case resultSynced:
			attempted[r.AniListID], synced[r.AniListID] = true, true
		case resultFailed:
			attempted[r.AniListID] = true
			newFailed = append(newFailed, failedEntryJSON{AniListID: r.AniListID, Title: titles[r.AniListID], Reason: r.Reason})
		}
	}
	plan.Changes = slices.DeleteFunc(plan.Changes, func(c planChange) bool { return synced[c.AniListID] })
	for _, f := range failed {
		if !attempted[f.AniListID] {
			newFailed = append(newFailed, f)
		}
	}
	rawPlan, _ := json.Marshal(plan)
	rawFailed, _ := json.Marshal(newFailed)
	err = sy.db.RecordManualApply(ctx, store.ManualApply{UserID: userID, Plan: rawPlan, Written: len(synced), Failed: rawFailed})
	if err != nil {
		sy.logger.Error("record manual sync on stored plan", "error", err)
	}
}
