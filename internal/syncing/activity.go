package syncing

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
)

type activityReason string

const (
	eventStarted             = "started"
	eventReadingMediaSources = "reading_media_sources"
	eventReadingAniList      = "reading_anilist"
	eventChangeWritten       = "change_written"
	eventChangeFailed        = "change_failed"
	eventFinished            = "finished"
	eventFailed              = "failed"

	subscriberBuffer = 256
)

const (
	reasonThrottled              = activityReason("throttled")
	reasonUserNotFound           = activityReason("user_not_found")
	reasonPrivateList            = activityReason("private_list")
	reasonNotAuthorised          = activityReason("anilist_not_authorised")
	reasonMediaSourceUnavailable = activityReason("media_source_unavailable")
	reasonAniListUnavailable     = activityReason("anilist_unavailable")
	reasonInternal               = activityReason("internal_error")
)

type ActivityEvent struct {
	Type        string            `json:"type"`
	At          time.Time         `json:"at"`
	Trigger     syncTrigger       `json:"trigger,omitempty"`
	Mode        syncMode          `json:"mode,omitempty"`
	AniListID   int64             `json:"anilistId,omitempty"`
	Title       string            `json:"title,omitempty"`
	Before      *auditState       `json:"before,omitempty"`
	After       *auditState       `json:"after,omitempty"`
	Changes     *int              `json:"changes,omitempty"`
	Written     *int              `json:"written,omitempty"`
	Failed      *int              `json:"failed,omitempty"`
	Reason      string            `json:"reason,omitempty"`
	Until       *time.Time        `json:"until,omitempty"`
	Unavailable []unavailableJSON `json:"unavailableMediaSources,omitempty"`
}

type userActivity struct {
	current []ActivityEvent
	running bool
	subs    map[chan ActivityEvent]struct{}
}

// activityPublisher replays the run in progress to late joiners; the coordinator guarantees one run per User.
type activityPublisher struct {
	mu    sync.Mutex
	now   func() time.Time
	users map[int64]*userActivity
}

func newActivityPublisher(now func() time.Time) *activityPublisher {
	return &activityPublisher{now: now, users: map[int64]*userActivity{}}
}

type runActivity struct {
	pub         *activityPublisher
	userID      int64
	unavailable []unavailableJSON
}

func (a *activityPublisher) begin(userID int64, trigger syncTrigger, mode syncMode) *runActivity {
	a.mu.Lock()
	u := a.user(userID)
	u.current, u.running = nil, true
	a.mu.Unlock()
	r := &runActivity{pub: a, userID: userID}
	r.emit(ActivityEvent{Type: eventStarted, Trigger: trigger, Mode: mode})
	return r
}

func (r *runActivity) readingMediaSources() { r.emit(ActivityEvent{Type: eventReadingMediaSources}) }
func (r *runActivity) readingAniList()      { r.emit(ActivityEvent{Type: eventReadingAniList}) }

func (r *runActivity) changeWritten(id int64, title string, before *auditState, after auditState) {
	r.emit(ActivityEvent{Type: eventChangeWritten, AniListID: id, Title: title, Before: before, After: &after})
}

func (r *runActivity) changeFailed(id int64, title string, before *auditState, after auditState, reason string) {
	r.emit(ActivityEvent{Type: eventChangeFailed, AniListID: id, Title: title, Before: before, After: &after, Reason: reason})
}

func (r *runActivity) finished(changes, written, failed int) {
	r.emit(ActivityEvent{Type: eventFinished, Changes: &changes, Written: &written, Failed: &failed, Unavailable: r.unavailable})
	r.end()
}

func (r *runActivity) failed(err error) {
	reason, until := activityFailure(err)
	r.emit(ActivityEvent{Type: eventFailed, Reason: string(reason), Until: until})
	r.end()
}

func (r *runActivity) end() {
	r.pub.mu.Lock()
	defer r.pub.mu.Unlock()
	u := r.pub.user(r.userID)
	u.current, u.running = nil, false
}

func (r *runActivity) emit(e ActivityEvent) {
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
		u = &userActivity{subs: map[chan ActivityEvent]struct{}{}}
		a.users[id] = u
	}
	return u
}

// Subscribe closes the live channel when the client falls too far behind; its reconnect then replays the run so far.
func (a *activityPublisher) Subscribe(userID int64) (replay []ActivityEvent, live <-chan ActivityEvent, cancel func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	u := a.user(userID)
	ch := make(chan ActivityEvent, subscriberBuffer)
	u.subs[ch] = struct{}{}
	return append([]ActivityEvent(nil), u.current...), ch, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if _, ok := u.subs[ch]; ok {
			delete(u.subs, ch)
			close(ch)
		}
	}
}

func (sy *syncer) reportChanges(ctx context.Context, run *runActivity, changes []auditChange, results []applyResult, planTitles map[int64]string, runErr error) {
	ids := make([]int, len(changes))
	for i, c := range changes {
		ids[i] = int(c.AniListID)
	}
	cached, _, _ := sy.aniListMetadata.cachedMedia(ctx, ids)
	titles := map[int64]string{}
	for id, m := range cached {
		titles[int64(id)] = mediaTitle(m)
	}
	maps.Copy(titles, planTitles)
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

func activityFailure(err error) (activityReason, *time.Time) {
	var throttled *anilist.ThrottledError
	var media MediaError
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
		return reasonMediaSourceUnavailable, nil
	case errors.Is(err, anilist.ErrUnavailable):
		return reasonAniListUnavailable, nil
	default:
		return reasonInternal, nil
	}
}
