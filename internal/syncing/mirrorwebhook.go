package syncing

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/logging"
	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/webhooks"
)

const (
	triggerWebhook syncTrigger = "webhook"

	webhookQuietTime = 30 * time.Second
	// maxWebhookWait keeps messages that never stop from putting a group off forever.
	maxWebhookWait = 5 * time.Minute
	// A sender can make up any number of Shows and items.
	maxWaitingShows  = 200
	maxWaitingClaims = 5000
)

const (
	ignoredWebhookMirrorOff = "webhook mirror is off"
	ignoredNotCopiedFrom    = "mirror does not copy from this media source"
	ignoredWithoutShow      = "the message names no show"
	ignoredTooManyShows     = "too many shows are waiting"
	ignoredInternalError    = "internal error"
	ignoredKnown            = "mirror already knows this"
	ignoredNotMirrored      = "not in a mirrored library"
	ignoredUnreadable       = "the media source could not be read"
	ignoredStopping         = "the app is stopping"
)

type WebhookMirrorView struct {
	Enabled bool `json:"enabled"`
}

// webhookMirror reads as off when the User has never set it.
func (sy *syncer) webhookMirror(ctx context.Context, userID int64) (store.WebhookMirror, error) {
	row, err := sy.db.WebhookMirror(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return store.WebhookMirror{}, nil
	}
	return row, err
}

func (sc *schedule) WebhookMirror(ctx context.Context, userID int64) (WebhookMirrorView, error) {
	row, err := sc.sync.webhookMirror(ctx, userID)
	return WebhookMirrorView{Enabled: row.Enabled}, err
}

// SetWebhookMirror gives unwatches their starting point as SetScheduledMirror does.
func (sc *schedule) SetWebhookMirror(ctx context.Context, userID int64, enabled bool) error {
	return sc.switchMirror(ctx, "webhook mirror switched", sc.db.SetWebhookMirror, userID, enabled)
}

// webhookMirrors gathers the Shows that webhook messages are about, and mirrors those of a User together.
type webhookMirrors struct {
	sync *syncer
	runs *sync.WaitGroup
	wait func(context.Context, time.Duration) error

	mu      sync.Mutex
	waiting map[int64]*webhookGroup
}

// webhookGroup is what waits to be mirrored in one run.
type webhookGroup struct {
	runID           string
	firstAt, lastAt time.Time
	messages        int
	claims          int
	shows           []*waitingShow
}

// waitingShow is a Show as one Media Source names it.
type waitingShow struct {
	mediaSourceID int64
	showID        string
	// mustRead means no claim can make reading it unnecessary.
	mustRead bool
	// claims has what the messages said of the played state, by item ID. They only ever decide whether to read the Show.
	claims map[string]bool
}

// MirrorMessage makes the Show a message is about wait to be mirrored, unless the message can be ignored at once.
func (w *webhookMirrors) MirrorMessage(ctx context.Context, m webhooks.Message) {
	log := logging.From(ctx, w.sync.logger).With("item_id", loggableID(m.ItemID), "show_id", loggableID(m.ShowID))
	if ignored := w.whyIgnored(ctx, log, m); ignored != "" {
		log.Info("webhook message not mirrored", "reason", ignored)
		return
	}
	runID, shows, ok := w.add(m)
	if !ok {
		log.Warn("webhook message not mirrored", "reason", ignoredTooManyShows)
		return
	}
	log.Info("webhook message waits to be mirrored", "run_id", runID, "waiting_shows", shows)
}

func (w *webhookMirrors) whyIgnored(ctx context.Context, log *slog.Logger, m webhooks.Message) string {
	setting, err := w.sync.webhookMirror(ctx, m.UserID)
	if err == nil && !setting.Enabled {
		return ignoredWebhookMirrorOff
	}
	var pool []selection
	if err == nil {
		pool, err = w.sync.mirrorPool(ctx, m.UserID)
	}
	if err != nil {
		log.Error("could not check whether to mirror a webhook message", "error", err)
		return ignoredInternalError
	}
	switch {
	case !mayBeCopiedFrom(pool, m.MediaSourceID):
		return ignoredNotCopiedFrom
	case m.ShowID == "":
		return ignoredWithoutShow
	}
	return ""
}

// mayBeCopiedFrom also counts another Media Source of the same kind, as that can reach the same server and account.
func mayBeCopiedFrom(pool []selection, sourceID int64) bool {
	at := slices.IndexFunc(pool, func(s selection) bool { return s.source.ID == sourceID })
	return at >= 0 && slices.ContainsFunc(pool, func(s selection) bool {
		return s.source.Kind == pool[at].source.Kind && s.direction.CanCopyFrom() && len(s.keys) > 0
	})
}

func (w *webhookMirrors) add(m webhooks.Message) (runID string, shows int, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.sync.now()
	group, isWaiting := w.waiting[m.UserID]
	if !isWaiting {
		group = &webhookGroup{runID: newRunID(), firstAt: now}
	}
	if !group.add(m) {
		return "", 0, false
	}
	group.messages++
	group.lastAt = now
	if !isWaiting {
		w.waiting[m.UserID] = group
		w.runs.Go(func() { w.mirrorOnceQuiet(w.sync.runCtx, m.UserID, group) })
	}
	return group.runID, len(group.shows), true
}

func (g *webhookGroup) add(m webhooks.Message) bool {
	at := slices.IndexFunc(g.shows, func(s *waitingShow) bool { return s.mediaSourceID == m.MediaSourceID && s.showID == m.ShowID })
	if at < 0 {
		if len(g.shows) >= maxWaitingShows {
			return false
		}
		at = len(g.shows)
		g.shows = append(g.shows, &waitingShow{mediaSourceID: m.MediaSourceID, showID: m.ShowID, claims: map[string]bool{}})
	}
	s := g.shows[at]
	earlier, isClaimed := s.claims[m.ItemID]
	switch {
	case s.mustRead:
	case m.Event != webhooks.PlayedStateChanged, isClaimed && earlier != m.SaysPlayed, !isClaimed && g.claims >= maxWaitingClaims:
		g.claims -= len(s.claims)
		s.mustRead, s.claims = true, nil
	case !isClaimed:
		s.claims[m.ItemID] = m.SaysPlayed
		g.claims++
	}
	return true
}

// mirrorOnceQuiet waits until no message has arrived for a while and no other run of the User's is active.
func (w *webhookMirrors) mirrorOnceQuiet(ctx context.Context, userID int64, group *webhookGroup) {
	for w.awaitQuiet(ctx, group) == nil {
		release, ok := w.sync.coordinator.exclusive(userID, reportedRun{mirror: &ActiveMirror{Kind: ActiveMirrorRun, StartedAt: w.sync.now()}})
		if ok {
			defer release()
			w.take(userID)
			w.mirror(ctx, userID, group)
			return
		}
		// More can arrive meanwhile, and are waited for again.
		if w.sync.coordinator.awaitIdle(ctx, userID) != nil {
			break
		}
	}
	w.take(userID)
	w.sync.logger.Warn("webhook messages not mirrored", "run_id", group.runID, "user_id", userID, "reason", ignoredStopping, "messages", group.messages, "shows", len(group.shows))
}

func (w *webhookMirrors) awaitQuiet(ctx context.Context, group *webhookGroup) error {
	for left := w.timeLeft(group); left > 0; left = w.timeLeft(group) {
		if err := w.wait(ctx, left); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (w *webhookMirrors) timeLeft(group *webhookGroup) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := w.sync.now()
	return min(group.lastAt.Add(webhookQuietTime).Sub(now), group.firstAt.Add(maxWebhookWait).Sub(now))
}

// take makes later messages start another group.
func (w *webhookMirrors) take(userID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.waiting, userID)
}

// mirror needs the User's exclusive turn. A failure is only logged, as the next Mirror of everything covers it.
func (w *webhookMirrors) mirror(ctx context.Context, userID int64, group *webhookGroup) {
	waited := w.sync.now().Sub(group.firstAt)
	ctx = w.sync.startMirrorLogAs(ctx, group.runID, userID, ActiveMirrorRun, triggerWebhook, "messages", group.messages, "shows", len(group.shows), "waited", waited)
	setting, err := w.sync.webhookMirror(ctx, userID)
	switch {
	case err != nil:
	case !setting.Enabled:
		w.sync.logNothingMirrored(ctx, ignoredWebhookMirrorOff)
		return
	default:
		err = w.sync.mirrorShows(ctx, userID, group.shows)
	}
	if err != nil {
		w.sync.logMirrorFailure(ctx, err)
	}
}

func (sy *syncer) logNothingMirrored(ctx context.Context, reason string) {
	sy.log(ctx).Info("mirror finished", "outcome", "nothing_read", "reason", reason)
}

func (sy *syncer) logShowIgnored(ctx context.Context, s *waitingShow, reason string) {
	var items []string
	for id := range s.claims {
		items = append(items, loggableID(id))
	}
	slices.Sort(items)
	sy.log(ctx).Info("webhook show not mirrored", "media_source_id", s.mediaSourceID, "show_id", loggableID(s.showID), "item_ids", items, "reason", reason)
}

// Too short for the secret of an address, which a sender could put in place of an ID.
var loggableIDs = regexp.MustCompile(`^[A-Za-z0-9-]{1,40}$`)

func loggableID(id string) string {
	if !loggableIDs.MatchString(id) {
		return "unrecognised"
	}
	return id
}
