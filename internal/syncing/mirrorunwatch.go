package syncing

import (
	"context"
	"errors"

	"github.com/ReidMason/plex-ani-sync/internal/backup"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/restore"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const (
	failureAccountUnsure       = "Not tried, because it could not be confirmed that the server is still signed in to as the same person"
	failureNotBackedUp         = "Not tried, because the server could not be backed up first"
	failureIdentifiedSinceRead = "Not tried, because it has been identified differently since it was read"
)

// backedUpServer is the only thing a Mirror can unwatch items on.
type backedUpServer struct {
	opened mediasource.UnwatchingSource
	items  restore.Items
}

// unwatchMirrored leaves the outcome of each change in its copies. playsCount says whether a play on this server cancels an unwatch.
func (w *serverWrites) unwatchMirrored(ctx context.Context, read sourceRead, remembered rememberedServer, changes []*mirrorChange, playsCount func() bool) {
	failure := w.whyNotTried(ctx)
	if failure == "" {
		failure = w.stopUnlessAllowed(ctx)
	}
	if failure == "" && remembered.isUnowned {
		failure = failureAccountUnsure
	}
	var server backedUpServer
	if failure == "" {
		server, failure = w.backUpBeforeUnwatching(ctx, remembered.owner)
	}
	if failure != "" {
		failAll(copiesOf(changes), failure)
		return
	}
	showOf, keepsLaterPlays := showsByItem(read), playsCount()
	var together [][]*copyToMark
	for _, copies := range groupForUnwatching(changes) {
		if played := server.playedAsRead(showOf, copies, keepsLaterPlays); len(played) > 0 {
			together = append(together, played)
		}
	}
	w.unwatchAll(ctx, server.opened, together)
}

// groupForUnwatching keeps the copies of an Episode together with everything to unwatch in the same files.
func groupForUnwatching(changes []*mirrorChange) [][]*copyToMark {
	changeOf := map[string]*mirrorChange{}
	for _, c := range changes {
		for _, each := range c.copies {
			changeOf[each.itemID] = c
		}
	}
	var out [][]*copyToMark
	seen := map[*mirrorChange]bool{}
	for _, c := range changes {
		if seen[c] {
			continue
		}
		seen[c] = true
		var copies []*copyToMark
		for linked := []*mirrorChange{c}; len(linked) > 0; linked = linked[1:] {
			copies = append(copies, linked[0].copies...)
			for _, each := range linked[0].copies {
				for _, id := range each.SharesFileWith {
					if other := changeOf[id]; other != nil && !seen[other] {
						seen[other] = true
						linked = append(linked, other)
					}
				}
			}
		}
		out = append(out, copies)
	}
	return out
}

// backUpBeforeUnwatching opens the server with the sign-in it has now, which must still be of whoever was compared. What it returns keeps that sign-in.
func (w *serverWrites) backUpBeforeUnwatching(ctx context.Context, compared store.MirrorItemOwner) (server backedUpServer, failure string) {
	opened, openErr := w.mediaSources.OpenToUnwatch(ctx, w.userID, w.source)
	unavailableCause, err := splitOpenError(openErr)
	var document backup.Document
	if err == nil && unavailableCause == nil {
		document, unavailableCause, err = w.readDocument(ctx, w.userID, w.source, opened, w.now())
	}
	if err == nil && unavailableCause == nil {
		if document.Origin.Identity != compared.ServerIdentity || document.Origin.AccountID != compared.AccountID {
			w.log(ctx).Warn("nothing unwatched, as the server could not be confirmed to be signed in to as the same person", "user_id", w.userID, "media_source_id", w.source.ID)
			return backedUpServer{}, failureAccountUnsure
		}
		_, unavailableCause, err = w.saveAndRecord(ctx, w.userID, w.sourceSubject(w.source.ID), document, backupBeforeMirror)
	}
	switch {
	case ctx.Err() != nil:
		return backedUpServer{}, failureStopping
	case err != nil:
		w.log(ctx).Error("could not back up before unwatching", "user_id", w.userID, "media_source_id", w.source.ID, "error", err)
		return backedUpServer{}, failureNotBackedUp
	case unavailableCause != nil:
		return backedUpServer{}, failureNotBackedUp + ". " + w.noteNotBackedUp(ctx, unavailableCause)
	}
	return backedUpServer{opened: opened, items: restore.ItemsOf(*document.MediaSource)}, ""
}

func (w *serverWrites) noteNotBackedUp(ctx context.Context, cause error) (reason string) {
	unavailable := []unavailableSource{{source: w.source, cause: cause}}
	signInErr := w.findExpiredSignIns(ctx, w.userID, unavailable)
	failed, err := w.recordSourceFailure(ctx, w.userID, unavailable[0], backupBeforeMirror, store.BackupAttempts{})
	if err := errors.Join(signInErr, err); err != nil {
		w.log(ctx).Error("could not record why a backup failed", "user_id", w.userID, "media_source_id", w.source.ID, "error", err)
	}
	return failed.Reason
}

// showsByItem has the Show of each item as it was read.
func showsByItem(read sourceRead) map[string]restore.ShowChanges {
	out := map[string]restore.ShowChanges{}
	for _, show := range read.shows {
		ids := backup.ExternalIDs(show.ExternalIDs)
		for _, season := range show.Seasons {
			for _, e := range season.Episodes {
				for _, c := range e.Copies {
					out[c.ItemID] = restore.ShowChanges{Title: show.Title, ExternalIDs: &ids}
				}
			}
		}
	}
	return out
}

// playedAsRead returns the copies the Backup has as they were read, or with any later play unless those are kept, and settles the others. They are of one
// Episode or file, so a doubt about any is about all.
func (s backedUpServer) playedAsRead(showOf map[string]restore.ShowChanges, copies []*copyToMark, keepsLaterPlays bool) []*copyToMark {
	var played []*copyToMark
	for _, c := range copies {
		ids := backup.ExternalIDs(c.ExternalIDs)
		now, doubt := s.items.Recheck(showOf[c.itemID], restore.EpisodeChange{EpisodeRef: c.EpisodeRef, ItemID: c.itemID, ExternalIDs: &ids})
		if doubt == "" && now.ExternalIDs != c.ExternalIDs {
			doubt = failureIdentifiedSinceRead
		}
		switch {
		case doubt != "":
			failAll(copies, doubt)
			return nil
		case !now.Watched:
			c.outcome = copyNotNeeded
		case keepsLaterPlays && !isSameDate(now.ShownPlayedAt, c.ShownPlayedAt):
			leavePlayed(copies)
			return nil
		default:
			c.backedUpPlayedAt = now.ShownPlayedAt
			played = append(played, c)
		}
	}
	return played
}
