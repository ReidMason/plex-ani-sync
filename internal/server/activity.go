package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
)

const (
	eventStarted        = "started"
	eventReadingPlex    = "reading_plex"
	eventReadingAniList = "reading_anilist"
	eventChangeWritten  = "change_written"
	eventChangeFailed   = "change_failed"
	eventFinished       = "finished"
	eventFailed         = "failed"

	reasonThrottled          = "throttled"
	reasonUserNotFound       = "user_not_found"
	reasonPrivateList        = "private_list"
	reasonNotAuthorised      = "anilist_not_authorised"
	reasonPlexUnavailable    = "plex_unavailable"
	reasonAniListUnavailable = "anilist_unavailable"

	subscriberBuffer = 256
)

type activityEvent struct {
	Type      string      `json:"type"`
	At        time.Time   `json:"at"`
	Trigger   string      `json:"trigger,omitempty"`
	Mode      string      `json:"mode,omitempty"`
	AniListID int64       `json:"anilistId,omitempty"`
	Title     string      `json:"title,omitempty"`
	Before    *auditState `json:"before,omitempty"`
	After     *auditState `json:"after,omitempty"`
	Changes   *int        `json:"changes,omitempty"`
	Written   *int        `json:"written,omitempty"`
	Failed    *int        `json:"failed,omitempty"`
	Reason    string      `json:"reason,omitempty"`
	Until     *time.Time  `json:"until,omitempty"`
}

type userActivity struct {
	current []activityEvent
	running bool
	subs    map[chan activityEvent]struct{}
}

// activityPublisher fans a User's run events out to their open streams and remembers the run in progress for late joiners.
// Every run path calls begin and reports through the returned runActivity; the coordinator guarantees one run per User.
type activityPublisher struct {
	mu    sync.Mutex
	now   func() time.Time
	users map[int64]*userActivity
}

func newActivityPublisher(now func() time.Time) *activityPublisher {
	return &activityPublisher{now: now, users: map[int64]*userActivity{}}
}

type runActivity struct {
	pub    *activityPublisher
	userID int64
}

// begin starts a run for the User, replacing any run state left behind, and emits started.
func (a *activityPublisher) begin(userID int64, trigger, mode string) *runActivity {
	a.mu.Lock()
	u := a.user(userID)
	u.current, u.running = nil, true
	a.mu.Unlock()
	r := &runActivity{pub: a, userID: userID}
	r.emit(activityEvent{Type: eventStarted, Trigger: trigger, Mode: mode})
	return r
}

func (r *runActivity) readingPlex()    { r.emit(activityEvent{Type: eventReadingPlex}) }
func (r *runActivity) readingAniList() { r.emit(activityEvent{Type: eventReadingAniList}) }

func (r *runActivity) changeWritten(id int64, title string, before *auditState, after auditState) {
	r.emit(activityEvent{Type: eventChangeWritten, AniListID: id, Title: title, Before: before, After: &after})
}

func (r *runActivity) changeFailed(id int64, title string, before *auditState, after auditState, reason string) {
	r.emit(activityEvent{Type: eventChangeFailed, AniListID: id, Title: title, Before: before, After: &after, Reason: reason})
}

// finished ends the run with totals: changes planned, written and failed.
func (r *runActivity) finished(changes, written, failed int) {
	r.emit(activityEvent{Type: eventFinished, Changes: &changes, Written: &written, Failed: &failed})
	r.end()
}

// failed ends the run with a reason code and, when AniList is throttling, when it can be called again.
func (r *runActivity) failed(err error) {
	reason, until := activityFailure(err)
	r.emit(activityEvent{Type: eventFailed, Reason: reason, Until: until})
	r.end()
}

func (r *runActivity) end() {
	r.pub.mu.Lock()
	defer r.pub.mu.Unlock()
	u := r.pub.user(r.userID)
	u.current, u.running = nil, false
}

func (r *runActivity) emit(e activityEvent) {
	a := r.pub
	e.At = a.now().UTC()
	a.mu.Lock()
	defer a.mu.Unlock()
	u := a.user(r.userID)
	if u.running {
		u.current = append(u.current, e)
	}
	for ch := range u.subs {
		select {
		case ch <- e:
		default:
			delete(u.subs, ch)
			close(ch)
		}
	}
}

func (a *activityPublisher) user(id int64) *userActivity {
	u, ok := a.users[id]
	if !ok {
		u = &userActivity{subs: map[chan activityEvent]struct{}{}}
		a.users[id] = u
	}
	return u
}

// subscribe returns the current run's events so far, then live ones until cancel is called or the stream falls too far behind.
// A dropped stream ends with a dropped event, and the client's reconnect replays the run so far.
func (a *activityPublisher) subscribe(userID int64) (replay []activityEvent, live <-chan activityEvent, cancel func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	u := a.user(userID)
	ch := make(chan activityEvent, subscriberBuffer)
	u.subs[ch] = struct{}{}
	return append([]activityEvent(nil), u.current...), ch, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if _, ok := u.subs[ch]; ok {
			delete(u.subs, ch)
			close(ch)
		}
	}
}

// reportChanges publishes each write's outcome and ends the run, failed when throttling cut the batch short.
func (p *plexLink) reportChanges(ctx context.Context, run *runActivity, userID int64, changes []auditChange, results []applyResult, runErr error) {
	ids := make([]int, len(changes))
	for i, c := range changes {
		ids[i] = int(c.AniListID)
	}
	cached, _ := p.anilist.cachedMedia(ctx, ids)
	titles := map[int64]string{}
	for id, m := range cached {
		titles[int64(id)] = mediaTitle(m)
	}
	if row, err := p.queries.GetSyncPlan(ctx, userID); err == nil {
		var plan syncPlanJSON
		if json.Unmarshal(row.Plan, &plan) == nil {
			for _, c := range plan.Changes {
				titles[c.AniListID] = c.Title
			}
		}
	}
	written, failed := 0, 0
	for i, c := range changes {
		title := titles[c.AniListID]
		switch results[i].Result {
		case resultSynced:
			written++
			run.changeWritten(c.AniListID, title, c.Before, c.After)
		case resultFailed:
			failed++
			run.changeFailed(c.AniListID, title, c.Before, c.After, results[i].Reason)
		}
	}
	if runErr != nil {
		run.failed(runErr)
		return
	}
	run.finished(len(changes), written, failed)
}

func activityFailure(err error) (string, *time.Time) {
	var throttled *anilist.ThrottledError
	var media mediaError
	switch {
	case errors.As(err, &throttled):
		until := throttled.Until.UTC()
		return reasonThrottled, &until
	case errors.Is(err, anilist.ErrUserNotFound):
		return reasonUserNotFound, nil
	case errors.Is(err, anilist.ErrPrivateList):
		return reasonPrivateList, nil
	case errors.Is(err, anilist.ErrUnauthorised):
		return reasonNotAuthorised, nil
	case errors.As(err, &media):
		return reasonPlexUnavailable, nil
	default:
		return reasonAniListUnavailable, nil
	}
}

func (p *plexLink) registerActivity(mux *http.ServeMux, a *auth) {
	mux.HandleFunc("GET /api/sync/activity", a.authenticated(p.streamActivity))
}

func (p *plexLink) streamActivity(w http.ResponseWriter, r *http.Request, s dbgen.GetSessionUserRow) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	replay, live, cancel := p.activity.subscribe(s.UserID)
	defer cancel()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	send := func(e activityEvent) bool {
		raw, err := json.Marshal(e)
		if err != nil {
			return false
		}
		_, err = fmt.Fprintf(w, "data: %s\n\n", raw)
		flusher.Flush()
		return err == nil
	}
	for _, e := range replay {
		if !send(e) {
			return
		}
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case e, open := <-live:
			if !open {
				_, _ = fmt.Fprint(w, "event: dropped\ndata: {}\n\n")
				flusher.Flush()
				return
			}
			if !send(e) {
				return
			}
		}
	}
}
