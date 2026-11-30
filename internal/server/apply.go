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

var errListNotCached = errors.New("anilist list not cached")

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
	if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Items) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_items")
		return
	}
	token, err := p.trackerToken(r.Context(), s.UserID)
	if errors.Is(err, errNotAuthorised) {
		writeError(w, http.StatusConflict, "anilist_not_authorised")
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
	list, _ := p.lists.get(r.Context(), *username, func() ([]anilist.ListEntry, error) { return nil, errListNotCached })
	if code := p.validateApplyItems(r, list, body.Items); code != "" {
		writeError(w, http.StatusBadRequest, code)
		return
	}
	entries := make([]anilist.SaveEntry, len(body.Items))
	for i, item := range body.Items {
		entries[i] = anilist.SaveEntry{MediaID: int(item.AniListID), Status: item.Status, Progress: item.Progress}
	}
	run := p.activity.begin(s.UserID, triggerManual)
	results, throttled, err := p.writeEntries(r.Context(), run, s.UserID, triggerManual, token, *username, list, entries)
	switch {
	case errors.Is(err, anilist.ErrUnauthorised):
		run.failed(err)
		writeError(w, http.StatusConflict, "anilist_not_authorised")
		return
	case err != nil:
		run.failed(err)
		p.writeAniListError(w, err)
		return
	}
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

// writeEntries saves entries to AniList and audits each attempt; a throttle is returned alongside results for the entries that did not go through.
func (p *plexLink) writeEntries(ctx context.Context, run *runActivity, userID int64, trigger, token, username string, list []anilist.ListEntry, entries []anilist.SaveEntry) ([]applyResult, *anilist.ThrottledError, error) {
	before := auditStatesBefore(list)
	outcomes, err := p.anilistClient.SaveEntries(ctx, token, entries)
	p.lists.invalidate(ctx, username)
	var throttled *anilist.ThrottledError
	if err != nil && !errors.As(err, &throttled) {
		return nil, nil, err
	}
	results := make([]applyResult, len(outcomes))
	changes := make([]auditChange, len(outcomes))
	for i, o := range outcomes {
		id := int64(o.MediaID)
		results[i] = applyResult{AniListID: id, Result: resultSynced}
		changes[i] = auditChange{AniListID: id, After: auditState{Status: entries[i].Status, Progress: entries[i].Progress}, Outcome: outcomeSucceeded}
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
	p.recordAudit(ctx, userID, trigger, changes)
	var runErr error
	if throttled != nil {
		runErr = throttled
	}
	p.reportChanges(ctx, run, userID, changes, results, runErr)
	return results, throttled, nil
}

func (p *plexLink) validateApplyItems(r *http.Request, list []anilist.ListEntry, items []applyItem) string {
	for _, item := range items {
		if item.AniListID <= 0 {
			return "invalid_items"
		}
		if !slices.Contains(listStatuses, item.Status) {
			return "invalid_status"
		}
		if item.Progress < 0 {
			return "invalid_progress"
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
	media, _ := p.anilist.cachedMedia(r.Context(), ids)
	for _, item := range items {
		total := totals[item.AniListID]
		if total == nil {
			total = media[int(item.AniListID)].Episodes
		}
		if total != nil && item.Progress > *total {
			return "invalid_progress"
		}
	}
	return ""
}
