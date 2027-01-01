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
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	runIDLength = 12

	reasonWatchedElsewhere = "Watched on another server"
	reasonNoShowID         = "No TVDB ID found for the show"
)

// log gives every line of a Mirror Plan or a run its ID.
func (sy *syncer) log(ctx context.Context) *slog.Logger { return logging.From(ctx, sy.logger) }

func (sy *syncer) startMirrorLog(ctx context.Context, userID int64, kind ActiveMirrorKind, trigger syncTrigger) context.Context {
	logger := sy.logger.With("run_id", ids.Random()[:runIDLength], "mirror_kind", kind)
	logger.Info("mirror started", "user_id", userID, "trigger", trigger)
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
	episodes := 0
	for _, c := range changes {
		episodes += c.Count()
		sy.logChange(ctx, c, "planned", reasonWatchedElsewhere)
	}
	sy.logSkipped(ctx, plan.Skipped)
	sy.log(ctx).Info("mirror finished", "outcome", "planned", "shows", len(plan.Shows), "changes", episodes, "skipped", countLeft(plan.Skipped), "unavailable_media_sources", len(plan.Unavailable))
}

func (sy *syncer) logMirrored(ctx context.Context, run mirrorRunContent, changes []*mirrorChange) {
	for _, c := range changes {
		switch outcome, failure := c.outcome(); outcome {
		case copyKept:
			sy.logChange(ctx, c, "failed", failure)
		case copyWritten:
			sy.logChange(ctx, c, "marked", reasonWatchedElsewhere)
		case copyNotNeeded:
			sy.logChange(ctx, c, "not_needed", "Played since it was read")
		}
	}
	sy.logSkipped(ctx, run.Skipped)
	sy.logByReason(ctx, "mirror changes failed", run.Failed)
	outcome := "succeeded"
	if run.Failure != "" {
		outcome = string(run.Failure)
	}
	sy.log(ctx).Info("mirror finished", "outcome", outcome, "marked", run.Marked, "not_needed", run.NotNeeded, "failed", countLeft(run.Failed), "skipped", countLeft(run.Skipped), "unavailable_media_sources", len(run.Unavailable))
}

func (sy *syncer) logChange(ctx context.Context, c *mirrorChange, outcome, reason string) {
	sy.log(ctx).Debug("mirror change", "show", c.showTitle, "episode", placeOf(c.EpisodeRef), "media_source_id", c.mediaSource.ID, "media_source_kind", c.mediaSource.Kind, "marked_as", store.MarkedAsWatched, "outcome", outcome, "reason", reason)
}

func (sy *syncer) logSkipped(ctx context.Context, skipped []mirror.Skipped) {
	for _, s := range skipped {
		if len(s.Episodes) == 0 {
			sy.log(ctx).Debug("mirror skip", "show", s.Title, "media_source_id", s.MediaSource.ID, "media_source_kind", s.MediaSource.Kind, "reason", s.Reason)
		}
		for _, e := range s.Episodes {
			sy.log(ctx).Debug("mirror skip", "show", s.Title, "episode", placeOf(e), "media_source_id", s.MediaSource.ID, "media_source_kind", s.MediaSource.Kind, "reason", s.Reason)
		}
	}
	sy.logByReason(ctx, "mirror skipped", skipped)
}

func (sy *syncer) logByReason(ctx context.Context, msg string, left []mirror.Skipped) {
	type tally struct{ shows, episodes int }
	tallies := map[string]tally{}
	for _, s := range left {
		if len(s.Episodes) == 0 {
			// The reason of each Show can name its own ID.
			tallies[reasonNoShowID] = tally{shows: tallies[reasonNoShowID].shows + 1}
			continue
		}
		tallies[s.Reason] = tally{episodes: tallies[s.Reason].episodes + countLeft([]mirror.Skipped{s})}
	}
	for _, reason := range slices.Sorted(maps.Keys(tallies)) {
		sy.log(ctx).Info(msg, "reason", reason, "shows", tallies[reason].shows, "episodes", tallies[reason].episodes)
	}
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
