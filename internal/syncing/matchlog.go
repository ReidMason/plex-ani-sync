package syncing

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

// logMatching never logs the title of an Episode, as a server without metadata takes it from the file name.
func logMatching(logger *slog.Logger, report mirror.Report) {
	matched := map[mirror.Method]int{}
	onlyByFile := 0
	for _, e := range report.Matched {
		matched[e.By] += e.Count()
		if e.WithoutFile.IsOnlyByFile() {
			onlyByFile += e.Count()
		}
		if e.By == mirror.ByFile {
			logger.Debug("episode matched by file", append(describeEpisode(e.ReportedEpisode), "without_file", e.WithoutFile)...)
		}
	}
	skipped, skippedBy := 0, map[string]int{}
	for _, e := range report.Skipped {
		skipped += e.Count()
		skippedBy[groupedReason(e)] += e.Count()
		logger.Debug("episode skipped", append(describeEpisode(e.ReportedEpisode), "reason", e.Reason, slog.Group("file", describeNotes(e.Files)...))...)
	}
	for _, f := range report.WholeFiles {
		logger.Debug("file compared as a whole", append(describeEpisode(f.ReportedEpisode), slog.Group("stopped_by", describeStopping(f.StoppedBy)...))...)
	}
	for _, n := range report.Numberings {
		about := []any{"show", n.ShowTitle, "tvdb_id", n.TVDBID}
		if n.MediaSourceIDs != [2]int64{} {
			about = append(about, "between", fmt.Sprintf("%d,%d", n.MediaSourceIDs[0], n.MediaSourceIDs[1]))
		}
		logger.Debug("show numbering compared", append(about, "alike", n.IsAlike, "files_alike", n.Alike.Files, "ids_alike", n.Alike.IDs, "files_different", n.Different.Files, "ids_different", n.Different.IDs)...)
	}
	for _, s := range report.SkippedShows {
		logger.Debug("show skipped", "show", s.Title, "media_source_id", s.MediaSourceID, "reason", s.Reason)
	}
	logger.Info("episodes matched", "by_file", matched[mirror.ByFile], "by_id", matched[mirror.ByID], "by_number", matched[mirror.ByNumber],
		"only_by_file", onlyByFile, "skipped", skipped, "shows_without_tvdb_id", len(report.SkippedShows))
	for _, reason := range slices.Sorted(maps.Keys(skippedBy)) {
		logger.Info("episodes skipped", "reason", reason, "episodes", skippedBy[reason])
	}
}

// groupedReason leaves out the TMDB ID that the reason of a Show without a TVDB ID can have.
func groupedReason(e mirror.SkippedEpisode) string {
	if e.TVDBID <= 0 {
		return "No TVDB ID found"
	}
	return e.Reason
}

func describeEpisode(e mirror.ReportedEpisode) []any {
	out := []any{"show", e.ShowTitle, "tvdb_id", e.TVDBID, "season", e.Season, "number", describeNumber(e.EpisodeRef)}
	if e.MediaSourceID != 0 {
		out = append(out, "media_source_id", e.MediaSourceID)
	}
	return out
}

func describeNumber(e mirror.EpisodeRef) string {
	if e.Number == nil {
		return "none"
	}
	number := strconv.Itoa(*e.Number)
	if e.LastNumber != nil {
		number += "-" + strconv.Itoa(*e.LastNumber)
	}
	return number
}

// describeStopping reads stopped_by.media_source_2="1x5,1x6", or stopped_by.other="..." in a Restore.
func describeStopping(stopping []mirror.EpisodesOn) []any {
	var out []any
	for _, on := range stopping {
		places := make([]string, len(on.Episodes))
		for i, e := range on.Episodes {
			places[i] = strconv.Itoa(e.Season) + "x" + describeNumber(e)
		}
		out = append(out, describeServer(on.MediaSourceID), strings.Join(places, ","))
	}
	return out
}

func describeServer(mediaSourceID int64) string {
	if mediaSourceID == 0 {
		return "other"
	}
	return "media_source_" + strconv.FormatInt(mediaSourceID, 10)
}

// describeNotes reads file.media_source_2="no such file on the other server", or file.other="..." in a Restore.
func describeNotes(notes []mirror.FileNote) []any {
	var out []any
	for _, n := range notes {
		out = append(out, describeServer(n.MediaSourceID), n.Note)
	}
	return out
}

func logUnwatches(logger *slog.Logger, plan mirror.Plan) {
	found, outcomes := 0, map[mirror.UnwatchOutcome]int{}
	for _, u := range plan.Unwatches {
		if u.IsNew {
			found += u.Count()
		}
		outcomes[u.Outcome] += u.Count()
		logger.Debug("episode unwatched", append(describeEpisode(u.ReportedEpisode), "outcome", u.Outcome, "reason", u.Reason)...)
	}
	for _, s := range plan.Report.NewStarts {
		logger.Debug("episode has a new starting point", append(describeEpisode(s.ReportedEpisode), "reason", s.Reason)...)
	}
	logger.Info("unwatches compared", "found", found, "waiting", outcomes[mirror.UnwatchWaiting], "cancelled", outcomes[mirror.UnwatchCancelled])
}
