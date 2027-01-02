package syncing

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strconv"

	"github.com/ReidMason/plex-ani-sync/internal/ids"
	"github.com/ReidMason/plex-ani-sync/internal/logging"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const (
	runIDLength = 12

	reasonWatchedElsewhere   = "Watched on another server"
	reasonUnwatchedElsewhere = "Marked unwatched on another server"
)

// log gives every line of a Mirror Plan or a run its ID.
func (sy *syncer) log(ctx context.Context) *slog.Logger { return logging.From(ctx, sy.logger) }

func (sy *syncer) startMirrorLog(ctx context.Context, userID int64, kind ActiveMirrorKind, trigger syncTrigger) context.Context {
	return sy.startMirrorLogAs(ctx, newRunID(), userID, kind, trigger)
}

func newRunID() string { return ids.Random()[:runIDLength] }

func (sy *syncer) startMirrorLogAs(ctx context.Context, runID string, userID int64, kind ActiveMirrorKind, trigger syncTrigger, more ...any) context.Context {
	logger := sy.logger.With("run_id", runID, "mirror_kind", kind)
	logger.Info("mirror started", append([]any{"user_id", userID, "trigger", trigger}, more...)...)
	return logging.With(ctx, logger)
}

func (sy *syncer) logMirrorFailure(ctx context.Context, err error) {
	level, reason := slog.LevelWarn, whyMirrorFailed(ctx, err)
	if reason == mirrorFailedInternal {
		level = slog.LevelError
	}
	sy.log(ctx).Log(ctx, level, "mirror finished", "outcome", "failed", "reason", reason, "error", err)
}

func (sy *syncer) logPlannedMirror(ctx context.Context, plan mirrorPlanContent) {
	changes := changesOf(plan.Plan)
	for _, c := range changes {
		sy.logChange(ctx, slog.LevelDebug, c, "planned", whyChanged(c))
	}
	plays, unwatches := splitByKind(changes)
	sy.log(ctx).Info("mirror finished", "outcome", "planned", "shows", len(plan.Shows), "changes", countChanges(plays), "unwatches", countChanges(unwatches), "skipped", countLeft(plan.Skipped), "unavailable_media_sources", len(plan.Unavailable))
}

func (sy *syncer) logMirrored(ctx context.Context, run mirrorRunContent, changes []*mirrorChange) {
	level := slog.LevelDebug
	if run.Trigger == triggerWebhook {
		level = slog.LevelInfo
	}
	for _, c := range changes {
		outcome, failure := c.outcome()
		isUnwatch := c.MarkAs == mirror.MarkAsUnwatched
		switch {
		case outcome == copyKept:
			sy.logChange(ctx, level, c, "failed", failure)
		case outcome == copyPlayedSince:
			sy.logChange(ctx, level, c, "left_alone", "Played again since it was read")
		case outcome == copyWritten:
			sy.logChange(ctx, level, c, "marked", whyChanged(c))
		case isUnwatch:
			sy.logChange(ctx, level, c, "not_needed", "Unwatched since it was read")
		default:
			sy.logChange(ctx, level, c, "not_needed", "Played since it was read")
		}
	}
	failed := make([]mirror.Skipped, len(run.Failed))
	for i, f := range run.Failed {
		failed[i] = f.Skipped
	}
	sy.logByReason(ctx, "mirror changes failed", failed)
	outcome := "succeeded"
	if run.Failure != "" {
		outcome = string(run.Failure)
	}
	sy.log(ctx).Info("mirror finished", "outcome", outcome, "marked", run.Marked, "not_needed", run.NotNeeded, "unwatched", run.Unwatched, "already_unwatched", run.AlreadyUnwatched, "played_since", run.PlayedSince, "failed", countLeft(failed), "skipped", countLeft(run.Skipped), "unavailable_media_sources", len(run.Unavailable))
}

// logUnwatched sums up one server.
func (sy *syncer) logUnwatched(ctx context.Context, userID, sourceID int64, unwatches []*mirrorChange) {
	if len(unwatches) == 0 {
		return
	}
	var on mirrorRunContent
	on.settle(unwatches)
	failed := countChanges(unwatches) - on.Unwatched - on.AlreadyUnwatched - on.PlayedSince
	sy.log(ctx).Info("episodes unwatched on media source", "user_id", userID, "media_source_id", sourceID, "unwatched", on.Unwatched, "not_needed", on.AlreadyUnwatched, "played_since", on.PlayedSince, "failed", failed)
}

func whyChanged(c *mirrorChange) string {
	if c.MarkAs == mirror.MarkAsUnwatched {
		return reasonUnwatchedElsewhere
	}
	return reasonWatchedElsewhere
}

func (sy *syncer) logChange(ctx context.Context, level slog.Level, c *mirrorChange, outcome, reason string) {
	sy.log(ctx).Log(ctx, level, "mirror change", "show", c.showTitle, "episode", placeOf(c.EpisodeRef), "media_source_id", c.mediaSource.ID, "media_source_kind", c.mediaSource.Kind, "marked_as", c.MarkAs, "outcome", outcome, "reason", reason)
}

func (sy *syncer) logByReason(ctx context.Context, msg string, left []mirror.Skipped) {
	episodes := map[string]int{}
	for _, s := range left {
		episodes[s.Reason] += countLeft([]mirror.Skipped{s})
	}
	for _, reason := range slices.Sorted(maps.Keys(episodes)) {
		sy.log(ctx).Info(msg, "reason", reason, "episodes", episodes[reason])
	}
}

func countChanges(changes []*mirrorChange) int {
	total := 0
	for _, c := range changes {
		total += c.Count()
	}
	return total
}

func countLeft(left []mirror.Skipped) int {
	total := 0
	for _, s := range left {
		for _, e := range s.Episodes {
			total += e.Count()
		}
	}
	return total
}

// placeOf reads "1x2", "1x5-6" for a file holding several, or "1x?" without a number.
func placeOf(e mirror.EpisodeRef) string {
	out := strconv.Itoa(e.Season) + "x"
	if e.Number == nil {
		return out + "?"
	}
	out += strconv.Itoa(*e.Number)
	if e.LastNumber != nil {
		out += "-" + strconv.Itoa(*e.LastNumber)
	}
	return out
}
