package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

type applyOutcome string

const (
	resultSynced       applyOutcome = "synced"
	resultFailed       applyOutcome = "failed"
	resultNotAttempted applyOutcome = "not_attempted"
)

var listStatuses = []string{listStatusWatching, listStatusPlanning, listStatusCompleted, listStatusDropped, listStatusPaused, listStatusRepeating}

type applyItem struct {
	AniListID int64  `json:"anilistId"`
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
}

type applyResult struct {
	AniListID int64        `json:"anilistId"`
	Result    applyOutcome `json:"result"`
	Reason    string       `json:"reason,omitempty"`
}

type applyResponse struct {
	Results []applyResult `json:"results"`
	Until   *time.Time    `json:"until,omitempty"`
}

func (sy *syncer) registerApply(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("POST /api/sync/apply", a.authenticated(sy.applySync))
}

func (sy *syncer) applySync(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	var body struct {
		Items []applyItem `json:"items"`
	}
	if !decodeJSON(w, r, &body, maxApplyBodyBytes, codeInvalidItems) {
		return
	}
	if len(body.Items) == 0 {
		writeError(w, http.StatusBadRequest, codeInvalidItems)
		return
	}
	token, err := sy.trackers.trackerToken(r.Context(), s.UserID)
	if errors.Is(err, errNotAuthorised) {
		writeError(w, http.StatusConflict, codeNotAuthorised)
		return
	}
	if err != nil {
		internalError(w, sy.logger, err)
		return
	}
	username, err := sy.trackers.aniListUsername(r.Context(), s.UserID)
	if err != nil || username == nil {
		internalError(w, sy.logger, errors.Join(err, errors.New("authorised tracker has no username")))
		return
	}
	release, ok := sy.coordinator.write(s.UserID)
	if !ok {
		sy.logger.Info("manual apply refused, another sync is running", "user_id", s.UserID, "items", len(body.Items))
		writeError(w, http.StatusConflict, codeSyncInProgress)
		return
	}
	defer release()

	// Cached data only: queueing a fetch here could take the request slot the write needs.
	var plan syncPlanJSON
	planLoaded := false
	storedPlan := func() syncPlanJSON {
		if !planLoaded {
			plan, planLoaded = sy.storedPlanOrEmpty(r.Context(), s.UserID), true
		}
		return plan
	}
	list, err := sy.lists.get(r.Context(), aniListListKey(*username), func() ([]anilist.ListEntry, error) { return nil, errListNotCached })
	if err != nil {
		list = listFromPlan(storedPlan())
	}
	if status, code := sy.validateApplyItems(r, list, body.Items); code != "" {
		writeError(w, status, code)
		return
	}
	entries := make([]anilist.SaveEntry, len(body.Items))
	for i, item := range body.Items {
		entries[i] = anilist.SaveEntry{MediaID: int(item.AniListID), Status: item.Status, Progress: item.Progress}
	}
	run := sy.activity.begin(s.UserID, triggerManual, scheduleModeApply)
	sy.logger.Info("manual apply started", "user_id", s.UserID, "items", len(body.Items))
	written, err := sy.writeEntries(r.Context(), writeBatch{run: run, userID: s.UserID, trigger: triggerManual, token: token, username: *username, list: list, entries: entries, titles: planTitles(storedPlan())})
	switch {
	case errors.Is(err, anilist.ErrUnauthorised):
		run.failed(err)
		writeError(w, http.StatusConflict, codeNotAuthorised)
		return
	case err != nil:
		run.failed(err)
		sy.trackers.writeAniListError(w, err)
		return
	}
	sy.recordManualApply(r.Context(), s.UserID, written.results)
	resp := applyResponse{Results: written.results}
	if written.throttled != nil {
		resp.Until = &written.throttled.Until
	}
	writeJSON(w, resp)
}

var errListNotCached = errors.New("anilist list not cached")

func (sy *syncer) storedPlanOrEmpty(ctx context.Context, userID int64) syncPlanJSON {
	plan, ok := sy.loadStoredPlan(ctx, userID)
	if !ok {
		sy.logger.Warn("stored plan unavailable for manual sync")
	}
	return plan
}

func (sy *syncer) loadStoredPlan(ctx context.Context, userID int64) (syncPlanJSON, bool) {
	var plan syncPlanJSON
	row, err := sy.queries.GetSyncPlan(ctx, userID)
	if err != nil || json.Unmarshal(row.Plan, &plan) != nil {
		return syncPlanJSON{}, false
	}
	return plan, true
}

func listFromPlan(plan syncPlanJSON) []anilist.ListEntry {
	var list []anilist.ListEntry
	for _, c := range plan.Changes {
		if c.Current != nil {
			list = append(list, anilist.ListEntry{MediaID: int(c.AniListID), Status: c.Current.Status, Progress: c.Current.Progress})
		}
	}
	return list
}

func planTitles(plan syncPlanJSON) map[int64]string {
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

func (sy *syncer) validateApplyItems(r *http.Request, list []anilist.ListEntry, items []applyItem) (int, errorCode) {
	for _, item := range items {
		if item.AniListID <= 0 {
			return http.StatusBadRequest, codeInvalidItems
		}
		if !slices.Contains(listStatuses, item.Status) {
			return http.StatusBadRequest, codeInvalidStatus
		}
		if item.Progress < 0 {
			return http.StatusBadRequest, codeInvalidProgress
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
	media, _, err := sy.aniListMetadata.cachedMedia(r.Context(), ids)
	if err != nil {
		sy.logger.Error("read cached episode totals to validate apply", "error", err)
		return http.StatusServiceUnavailable, codeAniListUnavailable
	}
	for _, item := range items {
		total := totals[item.AniListID]
		if total == nil {
			total = media[int(item.AniListID)].Episodes
		}
		if total != nil && item.Progress > *total {
			return http.StatusBadRequest, codeInvalidProgress
		}
	}
	return http.StatusOK, ""
}

func (sy *syncer) recordManualApply(ctx context.Context, userID int64, results []applyResult) {
	row, err := sy.queries.GetSyncPlan(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	var plan syncPlanJSON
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
	err = sy.queries.RecordManualApply(ctx, dbgen.RecordManualApplyParams{UserID: userID, Plan: rawPlan, Written: int32(len(synced)), Failed: rawFailed})
	if err != nil {
		sy.logger.Error("record manual sync on stored plan", "error", err)
	}
}
