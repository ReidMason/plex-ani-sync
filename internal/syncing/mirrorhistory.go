package syncing

import (
	"context"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type mirroredOnJSON struct {
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

// MirrorRecord has a Failure unless its Outcome is succeeded. Its Media Source may have been removed since.
type MirrorRecord struct {
	ID          int64               `json:"id"`
	WrittenBy   store.MirrorWriter  `json:"writtenBy"`
	Trigger     string              `json:"trigger"`
	MarkedAs    store.MarkedAs      `json:"markedAs"`
	AttemptedAt time.Time           `json:"attemptedAt"`
	ShowTitle   string              `json:"showTitle"`
	Episode     mirror.EpisodeRef   `json:"episode"`
	MediaSource mirroredOnJSON      `json:"mediaSource"`
	Outcome     store.MirrorOutcome `json:"outcome"`
	Failure     string              `json:"failure,omitempty"`
}

// MirrorRecords returns the newest first.
func (sy *syncer) MirrorRecords(ctx context.Context, userID int64) ([]MirrorRecord, error) {
	rows, err := sy.db.ListMirrorRecords(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]MirrorRecord, len(rows))
	for i, r := range rows {
		out[i] = MirrorRecord{
			ID: r.ID, WrittenBy: r.WrittenBy, Trigger: r.Trigger, MarkedAs: r.MarkedAs, AttemptedAt: r.AttemptedAt.UTC(), ShowTitle: r.ShowTitle,
			Episode:     mirror.EpisodeRef{Season: r.Episode.Season, Number: r.Episode.Number, LastNumber: r.Episode.LastNumber, Title: r.EpisodeTitle},
			MediaSource: mirroredOnJSON{URL: r.MediaSourceURL, Kind: r.MediaSourceKind},
			Outcome:     r.Result.Outcome, Failure: r.Result.Failure,
		}
	}
	return out, nil
}
