package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// WebhookFailure is the last change from a webhook message that failed.
type WebhookFailure struct {
	webhookFailureContent
	FailedAt time.Time `json:"failedAt"`
}

type webhookFailureContent struct {
	// ShowTitle is empty, and Episode nil, when the server that sent the message couldn't be read.
	ShowTitle   string             `json:"showTitle"`
	Episode     *mirror.EpisodeRef `json:"episode"`
	MarkAs      mirror.MarkAs      `json:"markAs,omitempty"`
	MediaSource mirror.MediaSource `json:"mediaSource"`
	Reason      string             `json:"reason"`
}

// keptWebhookFailure also has what tells whether a later run was about the same Show.
type keptWebhookFailure struct {
	webhookFailureContent
	// ShowTVDBID is 0 when not even that is known, and the Show is then the one a message named.
	ShowTVDBID int64     `json:"showTvdbId"`
	NamedBy    namedShow `json:"namedBy"`
}

// namedShow is a Show as one Media Source names it.
type namedShow struct {
	MediaSourceID int64  `json:"mediaSourceId"`
	ShowID        string `json:"showId"`
}

// LastWebhookFailure returns nil when none failed, or a later run has succeeded for its Show.
func (sy *syncer) LastWebhookFailure(ctx context.Context, userID int64) (*WebhookFailure, error) {
	kept, failedAt, err := sy.keptWebhookFailure(ctx, userID)
	if err != nil || kept == nil {
		return nil, err
	}
	return &WebhookFailure{webhookFailureContent: kept.webhookFailureContent, FailedAt: failedAt}, nil
}

func (sy *syncer) keptWebhookFailure(ctx context.Context, userID int64) (*keptWebhookFailure, time.Time, error) {
	row, err := sy.db.WebhookFailure(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	var kept keptWebhookFailure
	return &kept, row.FailedAt, json.Unmarshal(row.Failure, &kept)
}

func (sy *syncer) keepWebhookFailure(ctx context.Context, userID int64, failure *keptWebhookFailure) {
	if failure == nil {
		return
	}
	raw, err := json.Marshal(failure)
	if err == nil {
		err = sy.db.SaveWebhookFailure(context.WithoutCancel(ctx), userID, store.WebhookFailure{Failure: raw, FailedAt: sy.now()})
	}
	if err != nil {
		sy.log(ctx).Error("could not keep the webhook change that failed", "error", err)
	}
}

// forgetWebhookFailure is for after any run that changed what it could. The failure stays unless its Show was read, its server too, and nothing of it failed.
func (sy *syncer) forgetWebhookFailure(ctx context.Context, userID int64, pool mirrorPoolRead, changes []*mirrorChange) {
	kept, _, err := sy.keptWebhookFailure(context.WithoutCancel(ctx), userID)
	if err == nil && kept != nil && ctx.Err() == nil && pool.covers(*kept) && lastFailed(changes, kept.isOf) == nil {
		err = sy.db.DeleteWebhookFailure(ctx, userID)
	}
	if err != nil {
		sy.log(ctx).Error("could not check the last webhook change that failed", "error", err)
	}
}

func (f keptWebhookFailure) isOf(c *mirrorChange) bool {
	return f.ShowTVDBID == 0 || c.copies[0].tvdbID == f.ShowTVDBID
}

func (p mirrorPoolRead) covers(f keptWebhookFailure) bool {
	if slices.ContainsFunc(p.unread, func(u unavailableSource) bool { return u.source.ID == f.MediaSource.ID }) {
		return false
	}
	if p.only == nil || f.ShowTVDBID != 0 {
		return p.only.has(f.ShowTVDBID)
	}
	return slices.ContainsFunc(p.found, func(s foundShow) bool { return s.named.name() == f.NamedBy && p.only.has(s.tvdbID) })
}

func (s *waitingShow) name() namedShow {
	return namedShow{MediaSourceID: s.mediaSourceID, ShowID: s.showID}
}

func lastFailed(changes []*mirrorChange, isWanted func(*mirrorChange) bool) *mirrorChange {
	for _, c := range slices.Backward(changes) {
		if outcome, _ := c.outcome(); outcome == copyKept && isWanted(c) {
			return c
		}
	}
	return nil
}

// failureOf returns nil when every change was made.
func failureOf(changes []*mirrorChange) *keptWebhookFailure {
	c := lastFailed(changes, func(*mirrorChange) bool { return true })
	if c == nil {
		return nil
	}
	_, reason := c.outcome()
	return &keptWebhookFailure{ShowTVDBID: c.copies[0].tvdbID, webhookFailureContent: webhookFailureContent{
		ShowTitle: c.showTitle, Episode: &c.EpisodeRef, MarkAs: c.MarkAs, MediaSource: c.mediaSource, Reason: reason,
	}}
}

func unreadFailure(u unavailableSource) webhookFailureContent {
	reason := failureUnreadable
	if u.needsSignIn {
		reason = failureSignIn
	}
	return webhookFailureContent{MediaSource: mirror.MediaSource(toMediaSourceJSON(u.source)), Reason: reason}
}

func unnamedFailure(w *waitingShow, u unavailableSource) *keptWebhookFailure {
	return &keptWebhookFailure{webhookFailureContent: unreadFailure(u), NamedBy: w.name()}
}

// missedByUnavailable looks for a Show that changed since Mirror last saw it, and that an Unavailable server should have been brought up to date with.
func missedByUnavailable(pool mirrorPoolRead, remembered []store.MirrorItem) *keptWebhookFailure {
	for _, f := range slices.Backward(pool.found) {
		for _, u := range pool.unread {
			if u.source.ID == f.named.mediaSourceID {
				out := &keptWebhookFailure{webhookFailureContent: unreadFailure(u), ShowTVDBID: f.tvdbID}
				out.ShowTitle = f.title
				return out
			}
			if !u.source.MirrorDirection.CanCopyTo() || !mayHold(u.source.ID, f.tvdbID, remembered) {
				continue
			}
			if out := newsOf(f, pool.reads, remembered); out != nil {
				out.MediaSource, out.Reason = unreadFailure(u).MediaSource, unreadFailure(u).Reason
				return out
			}
		}
	}
	return nil
}

// mayHold is false only for a server Mirror has read before without finding the Show.
func mayHold(sourceID, tvdbID int64, remembered []store.MirrorItem) bool {
	hasOthers := false
	for _, item := range remembered {
		if item.MediaSourceID == sourceID {
			if item.ShowTVDBID == tvdbID || item.ShowTVDBID == 0 {
				return true
			}
			hasOthers = true
		}
	}
	return !hasOthers
}

func newsOf(f foundShow, reads []sourceRead, remembered []store.MirrorItem) *keptWebhookFailure {
	for _, read := range reads {
		if !read.isReachedBy(f.named.mediaSourceID) {
			continue
		}
		for _, show := range read.shows {
			for _, season := range slices.Backward(show.Seasons) {
				for _, e := range slices.Backward(season.Episodes) {
					at := slices.IndexFunc(e.Copies, func(c media.Copy) bool { return c.Watched != wasWatched(read, c.ItemID, remembered) })
					if at < 0 || !f.isIn(show) {
						continue
					}
					out := &keptWebhookFailure{ShowTVDBID: f.tvdbID}
					out.ShowTitle, out.Episode, out.MarkAs = show.Title, &mirror.EpisodeRef{Season: season.Number, Title: e.Title}, mirror.MarkAsWatched
					if !e.Unnumbered {
						out.Episode.Number = &e.Number
					}
					if !e.Copies[at].Watched {
						out.MarkAs = mirror.MarkAsUnwatched
					}
					return out
				}
			}
		}
	}
	return nil
}

func (f foundShow) isIn(s media.Show) bool { return s.ID == f.named.showID }

func wasWatched(read sourceRead, itemID string, remembered []store.MirrorItem) bool {
	return slices.ContainsFunc(remembered, func(i store.MirrorItem) bool {
		return i.ItemID == itemID && i.Watched && i.ServerIdentity == read.identity
	})
}
