package syncing

import (
	"context"
	"slices"
	"sync"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	failureUnreadable    = "Not tried, because this server could not be read"
	failureStopped       = "Not tried, because the server stopped answering"
	failureLeftMirror    = "Not tried, because this server is no longer included in Mirror"
	failureSignIn        = "The server rejected its sign-in. Sign in to it again"
	failureNoAccess      = "The server refused to mark it"
	failureItemGone      = "The server no longer has it"
	failureUnconfirmed   = "The server gave no clear answer, so it may or may not have been marked"
	failureServerError   = "The server answered with an error"
	failureNotRecordable = "Not tried, because it could not be recorded in the history"
)

type mirrorChange struct {
	mirror.EpisodeChange
	showTitle   string
	mediaSource mirror.MediaSource
	copies      []*copyToMark
}

type copyOutcome int

const (
	copyKept copyOutcome = iota
	copyWritten
	copyNotNeeded
)

type copyToMark struct {
	itemID    string
	tvdbID    int64
	showTitle string
	mirror.EpisodeRef
	mirror.ItemDetails
	outcome copyOutcome
	failure string
}

func changesOf(plan mirror.Plan, as mirror.MarkAs) []*mirrorChange {
	var out []*mirrorChange
	for _, show := range plan.Shows {
		for _, source := range show.MediaSources {
			for _, e := range source.Episodes {
				if e.MarkAs != as {
					continue
				}
				c := &mirrorChange{EpisodeChange: e, showTitle: show.Title, mediaSource: source.MediaSource}
				for _, id := range e.ItemIDs {
					c.copies = append(c.copies, &copyToMark{itemID: id, tvdbID: show.TVDBID, showTitle: show.Title, EpisodeRef: e.EpisodeRef, ItemDetails: e.Details[id]})
				}
				out = append(out, c)
			}
		}
	}
	return out
}

// applyMirror makes each change on its own, leaving its outcome in its copies.
func (sy *syncer) applyMirror(ctx context.Context, userID int64, pool mirrorPoolRead, changes []*mirrorChange) error {
	// Reading whole Libraries can take minutes, and the User may have changed their mind since.
	included, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return err
	}
	var servers sync.WaitGroup
	for _, read := range pool.reads {
		var copies []*copyToMark
		for _, c := range changes {
			if c.mediaSource.ID == read.source.ID {
				copies = append(copies, c.copies...)
			}
		}
		isIncluded := slices.ContainsFunc(included, func(s selection) bool { return s.source.ID == read.source.ID && len(s.keys) > 0 })
		switch {
		case len(copies) == 0:
		case !isIncluded:
			failAll(copies, failureLeftMirror)
		default:
			servers.Go(func() {
				// Opening it again could mark them for someone else, if the User has signed in to it as another person since.
				defer sy.dropCachedShows(context.WithoutCancel(ctx), read.selection, read.opened.SignInID())
				sy.newServerWrites(userID, read.source, read.identity, read.opened, store.WrittenByMirror).writeAll(ctx, copies)
			})
		}
	}
	servers.Wait()
	return nil
}

// outcome is copyKept, with why, when any copy couldn't be marked.
func (c *mirrorChange) outcome() (out copyOutcome, failure string) {
	out = copyNotNeeded
	for _, each := range c.copies {
		switch each.outcome {
		case copyKept:
			return copyKept, each.failure
		case copyWritten:
			out = copyWritten
		}
	}
	return out, ""
}

func (r *mirrorRunContent) settle(changes []*mirrorChange) {
	for _, c := range changes {
		switch outcome, failure := c.outcome(); outcome {
		case copyKept:
			r.addFailed(c, failure)
		case copyWritten:
			r.Marked += c.Count()
		case copyNotNeeded:
			r.NotNeeded += c.Count()
		}
	}
}

func (r *mirrorRunContent) addFailed(c *mirrorChange, reason string) {
	at := slices.IndexFunc(r.Failed, func(f mirror.Skipped) bool {
		return f.Title == c.showTitle && f.MediaSource == c.mediaSource && f.Reason == reason
	})
	if at < 0 {
		at = len(r.Failed)
		r.Failed = append(r.Failed, mirror.Skipped{Title: c.showTitle, MediaSource: c.mediaSource, Reason: reason})
	}
	r.Failed[at].Episodes = append(r.Failed[at].Episodes, c.EpisodeRef)
}

// falsePlays must be loaded after the Media Sources are read, so that it has every mark a read could see.
func (sy *syncer) falsePlays(ctx context.Context, userID int64) (mirror.FalsePlays, error) {
	rows, err := sy.db.ListFalsePlays(ctx, userID)
	if err != nil {
		return mirror.FalsePlays{}, err
	}
	plays := make([]mirror.FalsePlay, len(rows))
	for i, r := range rows {
		e := r.Episode
		plays[i] = mirror.FalsePlay{
			ServerIdentity: r.MediaSourceIdentity, ItemID: r.ItemID, AttemptedAt: r.AttemptedAt,
			TVDBID: e.ShowTVDBID, EpisodeRef: mirror.EpisodeRef{Season: e.Season, Number: e.Number, LastNumber: e.LastNumber},
			ExternalIDs:   media.ExternalIDs{TVDB: e.TVDBID, TMDB: e.TMDBID, IMDB: e.IMDBID},
			ShownPlayedAt: r.ShownPlayedAt, RealPlayedAt: r.RealPlayedAt, UnwatchedAt: r.UnwatchedAt,
		}
	}
	return mirror.NewFalsePlays(plays), nil
}
