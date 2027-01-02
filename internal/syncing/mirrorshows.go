package syncing

import (
	"context"
	"errors"
	"slices"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const maxConcurrentShows = 4

var errStillOnServer = errors.New("an item remembered of the show is still on the server, but not in it")

// mirrorShows mirrors only the Shows that are waiting, by the same rules as a Mirror of everything. It fails like readMirrorPool.
func (sy *syncer) mirrorShows(ctx context.Context, userID int64, waiting []*waitingShow) error {
	setUp, err := sy.setUpMirror(ctx, userID)
	if err != nil {
		return err
	}
	remembered, err := sy.db.ListMirrorItems(ctx, userID)
	if err != nil {
		return err
	}
	if waiting, err = sy.leaveOutKnown(ctx, userID, waiting, setUp.servers, remembered); err != nil {
		return err
	}
	if len(waiting) == 0 {
		sy.logNothingMirrored(ctx, ignoredKnown)
		return nil
	}
	found, unread, err := sy.findShows(ctx, userID, waiting, setUp)
	if err != nil {
		return err
	}
	sy.keepWebhookFailure(ctx, userID, unread)
	if len(found) == 0 {
		sy.logNothingMirrored(ctx, "no show to read")
		return nil
	}
	pool, err := sy.readWhatCanBe(ctx, userID, setUp, sy.readOnly(idsOf(found)))
	if err != nil {
		return err
	}
	pool.found = sy.confirm(ctx, found, pool)
	pool.only = idsOf(pool.found)
	missed := missedByUnavailable(pool, remembered)
	if err := setUp.whyTooFew(pool); err != nil {
		sy.keepWebhookFailure(ctx, userID, missed)
		return err
	}
	if err := sy.leaveOutUnsure(ctx, &pool, remembered); err != nil {
		return err
	}
	if len(pool.only) == 0 {
		sy.logNothingMirrored(ctx, "no show that could be read whole")
		return nil
	}
	work, err := sy.compareWithMemory(ctx, userID, pool)
	if err != nil {
		return err
	}
	run := newMirrorRun(triggerWebhook)
	if err := sy.carryOut(ctx, userID, work, &run); err != nil || len(run.Failed) > 0 {
		return err
	}
	sy.keepWebhookFailure(ctx, userID, missed)
	return nil
}

// leaveOutKnown drops each Show of which every message only says what is already remembered of its item, such as those about Mirror's own changes.
func (sy *syncer) leaveOutKnown(ctx context.Context, userID int64, waiting []*waitingShow, servers []selection, remembered []store.MirrorItem) ([]*waitingShow, error) {
	owners := map[int64]*store.MirrorItemOwner{}
	var out []*waitingShow
	for _, s := range waiting {
		owner, isAsked := owners[s.mediaSourceID]
		if !isAsked && !s.mustRead {
			var err error
			if owner, err = sy.ownerNow(ctx, userID, s.mediaSourceID, servers); err != nil {
				return nil, err
			}
			owners[s.mediaSourceID] = owner
		}
		if s.mustRead || owner == nil || !areAllKnown(s, *owner, remembered) {
			out = append(out, s)
			continue
		}
		sy.logShowIgnored(ctx, s, ignoredKnown)
	}
	return out, nil
}

// ownerNow returns nil when it can't be told whose watched state the Media Source gives.
func (sy *syncer) ownerNow(ctx context.Context, userID, sourceID int64, servers []selection) (*store.MirrorItemOwner, error) {
	at := slices.IndexFunc(servers, func(s selection) bool { return s.isReachedBy(sourceID) })
	if at < 0 {
		return nil, nil
	}
	opened, unavailableCause, err := sy.openSource(ctx, userID, servers[at].source)
	if err != nil || unavailableCause != nil {
		return nil, err
	}
	accountID, err := accountRead(ctx, sourceRead{selection: servers[at], opened: opened})
	if err != nil {
		sy.log(ctx).Warn("could not confirm whose watched state a media source gives", "media_source_id", sourceID, "error", err)
		return nil, nil
	}
	return &store.MirrorItemOwner{ServerIdentity: servers[at].identity, AccountID: accountID}, nil
}

func areAllKnown(s *waitingShow, owner store.MirrorItemOwner, remembered []store.MirrorItem) bool {
	known := map[string]bool{}
	for _, item := range remembered {
		saysPlayed, isClaimed := s.claims[item.ItemID]
		if !isClaimed || item.MediaSourceID != s.mediaSourceID {
			continue
		}
		// One that still shows a play unwatched elsewhere can have been played again.
		if item.MirrorItemOwner != owner || item.Watched != saysPlayed || !item.CopiedFrom || item.OutstandingSince != nil {
			return false
		}
		known[item.ItemID] = true
	}
	return len(known) == len(s.claims)
}

// foundShow is a Show to read.
type foundShow struct {
	tvdbID int64
	title  string
	named  *waitingShow
	// isUnlisted means its Libraries didn't list it, so it may be a copy in another Library.
	isUnlisted bool
}

func idsOf(found []foundShow) shownIDs {
	out := shownIDs{}
	for _, f := range found {
		out[f.tvdbID] = true
	}
	return out
}

// findShows lists the mirrored Libraries of the servers the messages came from, to learn which Show each is about. It also gives the last that couldn't be
// told because its server is Unavailable.
func (sy *syncer) findShows(ctx context.Context, userID int64, waiting []*waitingShow, setUp mirrorSetUp) (out []foundShow, unread *keptWebhookFailure, err error) {
	isFrom := func(s selection) bool {
		return s.direction.CanCopyFrom() && slices.ContainsFunc(waiting, func(w *waitingShow) bool { return s.isReachedBy(w.mediaSourceID) })
	}
	from := slices.DeleteFunc(slices.Clone(setUp.servers), func(s selection) bool { return !isFrom(s) })
	reads, unavailable, err := sy.readServers(ctx, userID, from, readListed)
	if err != nil {
		return nil, nil, err
	}
	unavailable = append(unavailable, setUp.unidentified...)
	for _, w := range waiting {
		at := slices.IndexFunc(reads, func(r sourceRead) bool { return r.isReachedBy(w.mediaSourceID) })
		if at < 0 {
			reason := ignoredNotCopiedFrom
			if u := slices.IndexFunc(unavailable, func(u unavailableSource) bool { return u.source.ID == w.mediaSourceID }); u >= 0 {
				reason, unread = ignoredUnreadable, unnamedFailure(w, unavailable[u])
			}
			sy.logShowIgnored(ctx, w, reason)
			continue
		}
		found, ignored, err := sy.findShow(ctx, w, reads[at])
		if err != nil {
			return nil, nil, err
		}
		if ignored == ignoredUnreadable {
			unread = unnamedFailure(w, unavailableSource{source: reads[at].source})
		}
		if ignored != "" {
			sy.logShowIgnored(ctx, w, ignored)
			continue
		}
		out = append(out, found)
	}
	return out, unread, nil
}

func (sy *syncer) findShow(ctx context.Context, w *waitingShow, listed sourceRead) (out foundShow, ignored string, err error) {
	at := slices.IndexFunc(listed.shows, func(s media.Show) bool { return s.ID == w.showID })
	var named media.Show
	if at >= 0 {
		named = listed.shows[at]
	} else {
		named, err = listed.opened.UnlistedShow(ctx, w.showID)
		switch {
		case ctx.Err() != nil:
			return foundShow{}, "", ctx.Err()
		case errors.Is(err, media.ErrItemGone):
			return foundShow{}, ignoredNotMirrored, nil
		case err != nil:
			sy.log(ctx).Warn("could not read the show of a webhook message", "media_source_id", listed.source.ID, "error", err)
			return foundShow{}, ignoredUnreadable, nil
		}
		out.isUnlisted = true
	}
	identified, err := sy.identified(ctx, []media.Show{named})
	if err != nil {
		return foundShow{}, "", err
	}
	out.tvdbID, out.title, out.named = identified[0].tvdbID, named.Title, w
	return out, identified[0].missingTVDBReason(), nil
}

func (sy *syncer) identified(ctx context.Context, shows []media.Show) ([]show, error) {
	out := make([]show, len(shows))
	for i, s := range shows {
		out[i] = newShow(store.MediaSource{}, s)
	}
	return out, sy.resolveTVDBIDs(ctx, out)
}

func readListed(ctx context.Context, _ int64, opened mediasource.OpenSource, key string) ([]media.Show, error) {
	return opened.ListShows(ctx, key)
}

// readOnly reads every Show with one of these IDs whole, as matching needs all its Episodes.
func (sy *syncer) readOnly(only shownIDs) libraryReader {
	return func(ctx context.Context, _ int64, opened mediasource.OpenSource, key string) ([]media.Show, error) {
		listed, err := opened.ListShows(ctx, key)
		if err != nil {
			return nil, err
		}
		if listed, err = sy.withOnly(ctx, listed, only); err != nil {
			return nil, err
		}
		perShow := make([][]media.Show, len(listed))
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(maxConcurrentShows)
		for i, s := range listed {
			g.Go(func() (err error) {
				perShow[i], err = opened.ShowWithFiles(gctx, s)
				return err
			})
		}
		if err := g.Wait(); err != nil {
			return nil, err
		}
		// Another copy of a Show can have other IDs.
		out, err := sy.withOnly(ctx, slices.Concat(perShow...), only)
		for i := range out {
			out[i].LibraryKey = key
		}
		return out, err
	}
}

func (sy *syncer) withOnly(ctx context.Context, shows []media.Show, only shownIDs) ([]media.Show, error) {
	identified, err := sy.identified(ctx, shows)
	if err != nil {
		return nil, err
	}
	var out []media.Show
	for i, s := range shows {
		if only.has(identified[i].tvdbID) {
			out = append(out, s)
		}
	}
	return out, nil
}

// confirm drops the Shows that turned out not to be in a mirrored Library of the server that sent the message.
func (sy *syncer) confirm(ctx context.Context, found []foundShow, pool mirrorPoolRead) []foundShow {
	return slices.DeleteFunc(slices.Clone(found), func(f foundShow) bool {
		if !f.isUnlisted {
			return false
		}
		isRead := slices.ContainsFunc(pool.reads, func(r sourceRead) bool {
			return r.isReachedBy(f.named.mediaSourceID) && slices.ContainsFunc(r.shows, func(s media.Show) bool { return s.ID == f.named.showID })
		})
		if !isRead {
			sy.logShowIgnored(ctx, f.named, ignoredNotMirrored)
		}
		return !isRead
	})
}

// leaveOutUnsure drops each Show that a server has an item of outside what was read, as a Mirror of everything would see more of it.
func (sy *syncer) leaveOutUnsure(ctx context.Context, pool *mirrorPoolRead, remembered []store.MirrorItem) error {
	for _, read := range pool.reads {
		listed := itemsListed(read)
		asked := map[string]bool{}
		for _, item := range remembered {
			if item.ServerIdentity != read.identity || !read.isReachedBy(item.MediaSourceID) || listed[item.ItemID] || asked[item.ItemID] || !pool.only.isAbout(item) {
				continue
			}
			asked[item.ItemID] = true
			_, err := read.opened.PlayState(ctx, item.ItemID)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, media.ErrItemGone) {
				continue
			}
			tvdbIDs, idsErr := showsOfItem(item)
			if idsErr != nil {
				return idsErr
			}
			for _, tvdbID := range tvdbIDs {
				sy.log(ctx).Warn("show left alone, as it may not have been read whole", "media_source_id", read.source.ID, "item_id", item.ItemID, "tvdb_id", tvdbID, "error", errors.Join(errStillOnServer, err))
				delete(pool.only, tvdbID)
			}
		}
	}
	for i := range pool.reads {
		only, err := sy.withOnly(ctx, pool.reads[i].shows, pool.only)
		if err != nil {
			return err
		}
		pool.reads[i].shows = only
	}
	return nil
}

func showsOfItem(item store.MirrorItem) ([]int64, error) {
	if len(item.WaitingEpisodes) == 0 {
		return []int64{item.ShowTVDBID}, nil
	}
	episodes, err := waitingEpisodesOf(item)
	var out []int64
	for _, e := range episodes {
		out = append(out, e.TVDBID)
	}
	return out, err
}
