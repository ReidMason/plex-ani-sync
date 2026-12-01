package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const (
	resultSynced       = "synced"
	resultFailed       = "failed"
	resultNotAttempted = "not_attempted"
)

var listStatuses = []string{listStatusWatching, "PLANNING", listStatusCompleted, listStatusDropped, listStatusPaused, listStatusRepeating}

type applyItem struct {
	AniListID int64  `json:"anilistId"`
	Status    string `json:"status"`
	Progress  int    `json:"progress"`
}

type applyResult struct {
	AniListID int64  `json:"anilistId"`
	Result    string `json:"result"`
	Reason    string `json:"reason,omitempty"`
}

type applyResponse struct {
	Results []applyResult `json:"results"`
	Until   *time.Time    `json:"until,omitempty"`
}

func (p *plexLink) registerApply(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("POST /api/sync/apply", a.authenticated(p.applySync))
}

func (p *plexLink) applySync(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	var body struct {
		Items []applyItem `json:"items"`
	}
	if !decodeJSON(w, r, &body, maxApplyBodyBytes, "invalid_items") {
		return
	}
	if len(body.Items) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_items")
		return
	}
	token, err := p.trackerToken(r.Context(), s.UserID)
	if errors.Is(err, errNotAuthorised) {
		writeError(w, http.StatusConflict, reasonNotAuthorised)
		return
	}
	if err != nil {
		internalError(w, p.logger, err)
		return
	}
	username, err := p.aniListUsername(r.Context(), s.UserID)
	if err != nil || username == nil {
		internalError(w, p.logger, errors.Join(err, errors.New("authorised tracker has no username")))
		return
	}
	release, ok := p.coordinator.write(s.UserID)
	if !ok {
		writeError(w, http.StatusConflict, "sync_in_progress")
		return
	}
	defer release()

	// Cached data only: queueing a fetch here could take the request slot the write needs.
	list, err := p.lists.get(r.Context(), *username, func() ([]anilist.ListEntry, error) { return nil, errListNotCached })
	if err != nil {
		list = p.listFromStoredPlan(r.Context(), s.UserID)
	}
	if status, code := p.validateApplyItems(r, list, body.Items); code != "" {
		writeError(w, status, code)
		return
	}
	entries := make([]anilist.SaveEntry, len(body.Items))
	for i, item := range body.Items {
		entries[i] = anilist.SaveEntry{MediaID: int(item.AniListID), Status: item.Status, Progress: item.Progress}
	}
	run := p.activity.begin(s.UserID, triggerManual, scheduleModeApply)
	results, throttled, err := p.writeEntries(r.Context(), writeBatch{run: run, userID: s.UserID, trigger: triggerManual, token: token, username: *username, list: list, entries: entries})
	switch {
	case errors.Is(err, anilist.ErrUnauthorised):
		run.failed(err)
		writeError(w, http.StatusConflict, reasonNotAuthorised)
		return
	case err != nil:
		run.failed(err)
		p.writeAniListError(w, err)
		return
	}
	p.recordManualApply(r.Context(), s.UserID, results)
	resp := applyResponse{Results: results}
	if throttled != nil {
		resp.Until = &throttled.Until
	}
	writeJSON(w, resp)
}

var errNotAuthorised = errors.New("tracker not authorised")

func (p *plexLink) trackerToken(ctx context.Context, userID int64) (string, error) {
	sealed, err := p.queries.GetTrackerToken(ctx, dbgen.GetTrackerTokenParams{UserID: userID, Kind: trackerKindAniList})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNotAuthorised
	}
	if err != nil {
		return "", err
	}
	token, err := p.box.Open(sealed)
	return string(token), err
}

var errListNotCached = errors.New("anilist list not cached")

func (p *plexLink) listFromStoredPlan(ctx context.Context, userID int64) []anilist.ListEntry {
	row, err := p.queries.GetSyncPlan(ctx, userID)
	if err != nil {
		return nil
	}
	var plan syncPlanJSON
	if json.Unmarshal(row.Plan, &plan) != nil {
		return nil
	}
	var list []anilist.ListEntry
	for _, c := range plan.Changes {
		if c.Current != nil {
			list = append(list, anilist.ListEntry{MediaID: int(c.AniListID), Status: c.Current.Status, Progress: c.Current.Progress})
		}
	}
	return list
}

type writeBatch struct {
	run      *runActivity
	userID   int64
	trigger  string
	token    string
	username string
	list     []anilist.ListEntry
	entries  []anilist.SaveEntry
}

func (p *plexLink) writeEntries(ctx context.Context, w writeBatch) ([]applyResult, *anilist.ThrottledError, error) {
	before := auditStatesBefore(w.list)
	outcomes, err := p.anilistClient.SaveEntries(ctx, w.token, w.entries)
	p.lists.invalidate(ctx, w.username)
	var throttled *anilist.ThrottledError
	if err != nil && !errors.As(err, &throttled) {
		return nil, nil, err
	}
	results := make([]applyResult, len(outcomes))
	changes := make([]auditChange, len(outcomes))
	for i, o := range outcomes {
		id := int64(o.MediaID)
		results[i] = applyResult{AniListID: id, Result: resultSynced}
		changes[i] = auditChange{AniListID: id, After: auditState{Status: w.entries[i].Status, Progress: w.entries[i].Progress}, Outcome: outcomeSucceeded}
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
	p.recordAudit(ctx, w.userID, w.trigger, changes)
	var runErr error
	if throttled != nil {
		runErr = throttled
	}
	p.reportChanges(ctx, w.run, w.userID, changes, results, runErr)
	return results, throttled, nil
}

func (p *plexLink) validateApplyItems(r *http.Request, list []anilist.ListEntry, items []applyItem) (int, string) {
	for _, item := range items {
		if item.AniListID <= 0 {
			return http.StatusBadRequest, "invalid_items"
		}
		if !slices.Contains(listStatuses, item.Status) {
			return http.StatusBadRequest, "invalid_status"
		}
		if item.Progress < 0 {
			return http.StatusBadRequest, "invalid_progress"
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
	media, _, err := p.anilist.cachedMedia(r.Context(), ids)
	if err != nil {
		p.logger.Error("read cached episode totals to validate apply", "error", err)
		return http.StatusServiceUnavailable, reasonAniListUnavailable
	}
	for _, item := range items {
		total := totals[item.AniListID]
		if total == nil {
			total = media[int(item.AniListID)].Episodes
		}
		if total != nil && item.Progress > *total {
			return http.StatusBadRequest, "invalid_progress"
		}
	}
	return http.StatusOK, ""
}

func (p *plexLink) recordManualApply(ctx context.Context, userID int64, results []applyResult) {
	row, err := p.queries.GetSyncPlan(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	var plan syncPlanJSON
	var failed []failedEntryJSON
	if err == nil {
		err = errors.Join(json.Unmarshal(row.Plan, &plan), json.Unmarshal(row.Failed, &failed))
	}
	if err != nil {
		p.logger.Error("read stored plan to record manual sync", "error", err)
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
	err = p.queries.RecordManualApply(ctx, dbgen.RecordManualApplyParams{UserID: userID, Plan: rawPlan, Written: int32(len(synced)), Failed: rawFailed})
	if err != nil {
		p.logger.Error("record manual sync on stored plan", "error", err)
	}
}
