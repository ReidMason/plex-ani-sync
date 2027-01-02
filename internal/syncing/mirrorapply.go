package syncing

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	failureUnreadable    = "Not tried, because this server could not be read"
	failureStopped       = "Not tried, because the server stopped answering"
	failureLeftMirror    = "Not tried, because this server is no longer included in Mirror"
	failureNotCopiedTo   = "Not tried, because Mirror can no longer copy to this server"
	failureNotChecked    = "Not tried, because the Mirror choice for this server could not be checked"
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
	// copyPlayedSince is only for one to unwatch.
	copyPlayedSince
)

type copyToMark struct {
	itemID    string
	tvdbID    int64
	showTitle string
	mirror.EpisodeRef
	mirror.ItemDetails
	// backedUpPlayedAt is the date the server gave when it was backed up, for one to unwatch.
	backedUpPlayedAt *time.Time
	// markedPlayedAt is the date the server gave once it was played, if it did. isPlayedMeanwhile means the User did so first.
	markedPlayedAt    *time.Time
	isPlayedMeanwhile bool

	outcome copyOutcome
	failure string
}

func changesOf(plan mirror.Plan) []*mirrorChange {
	var out []*mirrorChange
	for _, show := range plan.Shows {
		for _, source := range show.MediaSources {
			for _, e := range source.Episodes {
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
func (sy *syncer) applyMirror(ctx context.Context, userID int64, work mirrorWork, changes []*mirrorChange, trigger syncTrigger) error {
	if len(changes) == 0 {
		return nil
	}
	// Reading whole Libraries can take minutes, and the User may have changed their mind or signed in as someone else since.
	current, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return err
	}
	identified, unidentified, err := sy.identifyServers(ctx, userID, current)
	if err != nil {
		return err
	}
	var servers sync.WaitGroup
	for i, read := range work.pool.reads {
		onServer := slices.DeleteFunc(slices.Clone(changes), func(c *mirrorChange) bool { return c.mediaSource.ID != read.source.ID })
		if len(onServer) == 0 {
			continue
		}
		toWatch, toUnwatch := splitByKind(onServer)
		server, failure := findAgain(read, identified, unidentified)
		if failure = cmp.Or(failure, whyNotCopiedTo(read.source.ID, server)); failure != "" {
			failAll(copiesOf(onServer), failure)
			sy.logUnwatched(ctx, userID, read.source.ID, toUnwatch)
			continue
		}
		servers.Go(func() {
			// Opening it again could mark them for someone else, if the User has signed in to it as another person since.
			defer sy.dropCachedShows(context.WithoutCancel(ctx), read.selection, read.opened.SignInID())
			writes := sy.newServerWrites(userID, read.source, read.identity, read.opened, store.WrittenByMirror, trigger)
			writes.whyNotAllowed = func(ctx context.Context) string { return sy.whyNoLongerCopiedTo(ctx, userID, read.source.ID, server) }
			if len(toWatch) > 0 {
				writes.writeAll(ctx, copiesOf(toWatch))
			}
			if len(toUnwatch) > 0 {
				writes.unwatchMirrored(ctx, read, work.memory.servers[i], toUnwatch, func() bool {
					return read.direction.CanCopyFrom() || sy.canCopyFromNow(ctx, userID, server)
				})
				sy.logUnwatched(ctx, userID, read.source.ID, toUnwatch)
			}
		})
	}
	servers.Wait()
	return nil
}

// findAgain returns the server that was read as it is set up now, or why it can't be told.
func findAgain(read sourceRead, identified []selection, unidentified []unavailableSource) (server selection, failure string) {
	for _, u := range unidentified {
		switch {
		case u.source.ID != read.source.ID:
		case u.needsSignIn:
			return selection{}, failureSignIn
		default:
			return selection{}, failureUnreadable
		}
	}
	if at := slices.IndexFunc(identified, func(s selection) bool { return s.identity == read.identity }); at >= 0 {
		server = identified[at]
	}
	return server, ""
}

// whyNotCopiedTo is empty when the server can be changed through the Media Source.
func whyNotCopiedTo(sourceID int64, server selection) string {
	switch {
	case !server.isReachedBy(sourceID) || len(server.keys) == 0:
		return failureLeftMirror
	case !server.direction.CanCopyTo():
		return failureNotCopiedTo
	}
	return ""
}

// whyNoLongerCopiedTo checks again while the server is being changed, as that can take minutes too.
func (sy *syncer) whyNoLongerCopiedTo(ctx context.Context, userID, sourceID int64, server selection) string {
	now, err := sy.setUpNow(ctx, userID, server)
	if err != nil {
		sy.log(ctx).Error("could not check the mirror direction", "user_id", userID, "media_source_id", sourceID, "error", err)
		return failureNotChecked
	}
	return whyNotCopiedTo(sourceID, now)
}

// canCopyFromNow is true when it can't be told, as that keeps what was played.
func (sy *syncer) canCopyFromNow(ctx context.Context, userID int64, server selection) bool {
	now, err := sy.setUpNow(ctx, userID, server)
	return err != nil || now.direction.CanCopyFrom()
}

func (sy *syncer) setUpNow(ctx context.Context, userID int64, server selection) (now selection, err error) {
	current, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return selection{}, err
	}
	for _, s := range current {
		switch {
		case !server.isReachedBy(s.source.ID):
		case now.source.ID == 0:
			now = s
		default:
			now.combine(s)
		}
	}
	return now, nil
}

func splitByKind(changes []*mirrorChange) (toWatch, toUnwatch []*mirrorChange) {
	for _, c := range changes {
		if c.MarkAs == mirror.MarkAsUnwatched {
			toUnwatch = append(toUnwatch, c)
			continue
		}
		toWatch = append(toWatch, c)
	}
	return toWatch, toUnwatch
}

func copiesOf(changes []*mirrorChange) []*copyToMark {
	var out []*copyToMark
	for _, c := range changes {
		out = append(out, c.copies...)
	}
	return out
}

// outcome is copyKept, with why, when any copy couldn't be marked.
func (c *mirrorChange) outcome() (out copyOutcome, failure string) {
	out = copyNotNeeded
	for _, each := range c.copies {
		switch each.outcome {
		case copyKept:
			return copyKept, each.failure
		case copyPlayedSince:
			out = copyPlayedSince
		case copyWritten:
			if out == copyNotNeeded {
				out = copyWritten
			}
		}
	}
	return out, ""
}

func (r *mirrorRunContent) settle(changes []*mirrorChange) {
	for _, c := range changes {
		outcome, failure := c.outcome()
		isUnwatch := c.MarkAs == mirror.MarkAsUnwatched
		switch {
		case outcome == copyKept:
			r.addFailed(c, failure)
		case outcome == copyPlayedSince:
			r.PlayedSince += c.Count()
		case outcome == copyWritten && isUnwatch:
			r.Unwatched += c.Count()
		case outcome == copyWritten:
			r.Marked += c.Count()
		case isUnwatch:
			r.AlreadyUnwatched += c.Count()
		default:
			r.NotNeeded += c.Count()
		}
	}
}

func (r *mirrorRunContent) addFailed(c *mirrorChange, reason string) {
	at := slices.IndexFunc(r.Failed, func(f failedChanges) bool {
		return f.MarkAs == c.MarkAs && f.Title == c.showTitle && f.MediaSource == c.mediaSource && f.Reason == reason
	})
	if at < 0 {
		at = len(r.Failed)
		r.Failed = append(r.Failed, failedChanges{MarkAs: c.MarkAs, Skipped: mirror.Skipped{Title: c.showTitle, MediaSource: c.mediaSource, Reason: reason}})
	}
	r.Failed[at].Episodes = append(r.Failed[at].Episodes, c.EpisodeRef)
}

func (sy *syncer) restoredPlays(ctx context.Context, userID int64) ([]mirror.RestoredPlay, error) {
	rows, err := sy.db.ListRestoredPlays(ctx, userID)
	if err != nil {
		return nil, err
	}
	plays := make([]mirror.RestoredPlay, len(rows))
	for i, r := range rows {
		e := r.Episode
		plays[i] = mirror.RestoredPlay{
			TVDBID: e.ShowTVDBID, EpisodeRef: mirror.EpisodeRef{Season: e.Season, Number: e.Number, LastNumber: e.LastNumber},
			ExternalIDs: media.ExternalIDs{TVDB: e.TVDBID, TMDB: e.TMDBID, IMDB: e.IMDBID}, ServerIdentity: r.MediaSourceIdentity, ItemID: r.ItemID, At: r.AttemptedAt,
		}
	}
	return plays, nil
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
			TVDBID: e.ShowTVDBID, EpisodeRef: mirror.EpisodeRef{Season: e.Season, Number: e.Number, LastNumber: e.LastNumber, Title: r.EpisodeTitle},
			ExternalIDs:   media.ExternalIDs{TVDB: e.TVDBID, TMDB: e.TMDBID, IMDB: e.IMDBID},
			ShownPlayedAt: r.ShownPlayedAt, RealPlayedAt: r.RealPlayedAt, UnwatchedAt: r.UnwatchedAt,
		}
	}
	return mirror.NewFalsePlays(plays), nil
}
