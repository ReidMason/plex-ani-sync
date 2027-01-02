package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

var errReadAsSomeoneElse = errors.New("the media source was signed in to again or replaced while it was read")

// mirrorMemory is what earlier runs remembered of the servers in a pool.
type mirrorMemory struct {
	// servers are the ones read, in the order of the pool's reads, followed by what couldn't be compared of any server.
	servers []rememberedServer
	// gone are items that were not waiting and are no longer on their server, or belong to a server or an account the Media Source no longer reads.
	gone []store.MirrorItemKey
}

type rememberedServer struct {
	owner  store.MirrorItemOwner
	source store.MediaSource
	// isUnowned means it was read, but not certainly as whom, so nothing read there is compared or saved.
	isUnowned bool
	// onlyUndated means an unwatch is only settled when a later run couldn't see why.
	onlyUndated bool
	// direction is only for one that couldn't be compared.
	direction store.MirrorDirection
	// sourceIDs are the Media Sources that reach it.
	sourceIDs []int64
	// items has the latest row of each item, and rows has all of them.
	items map[string]store.MirrorItem
	rows  []store.MirrorItem
	// marks has what was marked there without it being remembered, by item.
	marks map[string][]store.MirrorMark
}

// isAbout says whether the item was last known to hold an Episode of a Show that was read. One that held others too doesn't count.
func (o shownIDs) isAbout(item store.MirrorItem) bool {
	if o == nil {
		return true
	}
	if len(item.WaitingEpisodes) == 0 {
		return o[item.ShowTVDBID]
	}
	episodes, err := waitingEpisodesOf(item)
	return err == nil && len(episodes) > 0 && !slices.ContainsFunc(episodes, func(e mirror.WaitingEpisode) bool { return !o[e.TVDBID] })
}

func waitingEpisodesOf(i store.MirrorItem) (episodes []mirror.WaitingEpisode, err error) {
	err = json.Unmarshal(i.WaitingEpisodes, &episodes)
	return episodes, err
}

func (s *rememberedServer) add(item store.MirrorItem) {
	s.rows = append(s.rows, item)
	known, isKnown := s.items[item.ItemID]
	isAsRecent := known.ReadAt.Equal(item.ReadAt)
	if !isKnown || known.ReadAt.Before(item.ReadAt) || isAsRecent && item.CopiedFrom && !known.CopiedFrom {
		s.items[item.ItemID] = item
	}
	if !slices.Contains(s.sourceIDs, item.MediaSourceID) {
		s.sourceIDs = append(s.sourceIDs, item.MediaSourceID)
	}
}

func (sy *syncer) recall(ctx context.Context, userID int64, pool mirrorPoolRead) (mirrorMemory, error) {
	accounts := sy.accountsRead(ctx, userID, pool)
	rows, err := sy.db.ListMirrorItems(ctx, userID)
	if err != nil {
		return mirrorMemory{}, err
	}
	marks, err := sy.db.ListMirrorMarksSinceRead(ctx, userID)
	if err != nil {
		return mirrorMemory{}, err
	}
	memory := recallFrom(rows, pool, accounts)
	memory.addMarks(marks)
	return memory, nil
}

func (m mirrorMemory) addMarks(marks []store.MirrorMark) {
	for i := range m.servers {
		server := &m.servers[i]
		server.marks = map[string][]store.MirrorMark{}
		for _, mark := range marks {
			known, isKnown := server.items[mark.ItemID]
			if isKnown && mark.MediaSourceIdentity == server.owner.ServerIdentity && !mark.AttemptedAt.Before(known.ReadAt) {
				server.marks[mark.ItemID] = append(server.marks[mark.ItemID], mark)
			}
		}
	}
}

// knownAccounts has the account of each Media Source, by ID, and lacks those it couldn't be confirmed for.
type knownAccounts map[int64]string

func (a knownAccounts) isAnother(row store.MirrorItem, sourceID int64) bool {
	accountID, isKnown := a[sourceID]
	return isKnown && accountID != row.AccountID
}

// accountsRead asks with the credentials each server was read with, as the User can sign in as someone else at any time.
func (sy *syncer) accountsRead(ctx context.Context, userID int64, pool mirrorPoolRead) knownAccounts {
	out := knownAccounts{}
	var mu sync.Mutex
	var asking sync.WaitGroup
	keep := func(sourceID int64, accountID string) {
		mu.Lock()
		defer mu.Unlock()
		out[sourceID] = accountID
	}
	for _, read := range pool.reads {
		asking.Go(func() {
			accountID, err := accountRead(ctx, read)
			if err != nil {
				sy.log(ctx).Warn("unwatches not compared, as whose watched state was read could not be confirmed", "user_id", userID, "media_source_id", read.source.ID, "error", err)
				return
			}
			keep(read.source.ID, accountID)
		})
	}
	for _, u := range pool.unavailable {
		if mediasource.Kind(u.source.Kind).IdentityNamesUser() {
			continue
		}
		asking.Go(func() {
			opened, unavailableCause, err := sy.openSource(ctx, userID, u.source)
			if err != nil || unavailableCause != nil {
				return
			}
			if accountID, err := opened.AccountID(ctx); err == nil {
				keep(u.source.ID, accountID)
			}
		})
	}
	asking.Wait()
	return out
}

func accountRead(ctx context.Context, read sourceRead) (string, error) {
	identity, err := read.opened.Identity(ctx)
	if err != nil {
		return "", err
	}
	if identity != read.identity {
		return "", errReadAsSomeoneElse
	}
	return read.opened.AccountID(ctx)
}

func recallFrom(rows []store.MirrorItem, pool mirrorPoolRead, accounts knownAccounts) mirrorMemory {
	var memory mirrorMemory
	readBy, inPool := map[int64]int{}, map[int64]store.MediaSource{}
	listed := make([]map[string]bool, len(pool.reads))
	for i, read := range pool.reads {
		accountID, isOwned := accounts[read.source.ID]
		server := rememberedServer{
			owner: store.MirrorItemOwner{ServerIdentity: read.identity, AccountID: accountID}, source: read.source, isUnowned: !isOwned, items: map[string]store.MirrorItem{},
		}
		for _, source := range append([]store.MediaSource{read.source}, read.sameAs...) {
			readBy[source.ID], inPool[source.ID] = i, source
			server.sourceIDs = append(server.sourceIDs, source.ID)
		}
		memory.servers = append(memory.servers, server)
		listed[i] = itemsListed(read)
	}
	for _, u := range pool.unavailable {
		inPool[u.source.ID] = u.source
	}
	var uncompared []rememberedServer
	for _, row := range rows {
		source, isInPool := inPool[row.MediaSourceID]
		if !isInPool {
			continue
		}
		i, isRead := readBy[row.MediaSourceID]
		at := slices.IndexFunc(pool.reads, func(r sourceRead) bool { return r.identity == row.ServerIdentity })
		isUnowned := at >= 0 && memory.servers[at].isUnowned
		isAbout := pool.only.isAbout(row)
		isListed := at >= 0 && !isUnowned && listed[at][row.ItemID]
		isGoneOrMissing := isRead && !memory.servers[i].isUnowned || at >= 0 && accounts.isAnother(row, pool.reads[at].source.ID) || accounts.isAnother(row, row.MediaSourceID)
		switch {
		case !isAbout && !isListed && isGoneOrMissing:
			continue
		case isRead && at != i && !memory.servers[i].isUnowned,
			at >= 0 && accounts.isAnother(row, pool.reads[at].source.ID),
			accounts.isAnother(row, row.MediaSourceID):
			memory.gone = append(memory.gone, keyOf(row))
			continue
		case isListed:
			memory.servers[at].add(row)
			continue
		case isRead && !memory.servers[i].isUnowned && row.OutstandingSince != nil:
			// The item is missing, which can be for a while only.
			continue
		case isRead && !memory.servers[i].isUnowned && row.UnwatchedSince == nil:
			memory.gone = append(memory.gone, keyOf(row))
			continue
		}
		n := slices.IndexFunc(uncompared, func(s rememberedServer) bool { return s.owner == row.MirrorItemOwner })
		if n < 0 {
			n = len(uncompared)
			uncompared = append(uncompared, rememberedServer{owner: row.MirrorItemOwner, source: source, items: map[string]store.MirrorItem{}})
		}
		uncompared[n].onlyUndated = uncompared[n].onlyUndated || isUnowned || isRead && memory.servers[i].isUnowned
		uncompared[n].direction = uncompared[n].direction.With(source.MirrorDirection)
		if !isAbout {
			// Whether it is Watched still matters to the others, but not what waits for it.
			row.WaitingEpisodes = nil
		}
		uncompared[n].add(row)
	}
	memory.servers = append(memory.servers, uncompared...)
	return memory
}

func itemsListed(read sourceRead) map[string]bool {
	out := map[string]bool{}
	for _, show := range read.shows {
		for _, season := range show.Seasons {
			for _, e := range season.Episodes {
				for _, c := range e.Copies {
					out[c.ItemID] = true
				}
			}
		}
	}
	return out
}

func keyOf(i store.MirrorItem) store.MirrorItemKey {
	return store.MirrorItemKey{MediaSourceID: i.MediaSourceID, LibraryKey: i.LibraryKey, ItemID: i.ItemID}
}

// addTo gives the Sources that were read what is remembered of them, and adds one for each server with items that couldn't be compared.
func (m mirrorMemory) addTo(sources []mirror.Source) ([]mirror.Source, error) {
	out := slices.Clone(sources)
	for i, server := range m.servers {
		if server.isUnowned {
			continue
		}
		remembered := make(map[string]mirror.Remembered, len(server.items))
		for id, item := range server.items {
			r, err := rememberedOf(item)
			if err != nil {
				return nil, err
			}
			for _, mark := range server.marks[id] {
				if mark.MarkedAs == store.MarkedAsUnwatched {
					r.MayBeUnwatched = true
					continue
				}
				r.MarkedPlays = append(r.MarkedPlays, mirror.MarkedPlay{ShownAt: mark.ShownPlayedAt, RealAt: mark.RealPlayedAt})
			}
			remembered[id] = r
		}
		if i < len(sources) {
			out[i].Remembered = remembered
			continue
		}
		waiting := mirror.WaitingOn(mirror.MediaSource(toMediaSourceJSON(server.source)), remembered)
		waiting.ServerIdentity = server.owner.ServerIdentity
		waiting.ListsFilesWhole = mediasource.Kind(server.source.Kind).ListsFilesWhole()
		waiting.CanCopyFrom = server.direction.CanCopyFrom()
		out = append(out, waiting)
	}
	return out, nil
}

func rememberedOf(i store.MirrorItem) (mirror.Remembered, error) {
	out := mirror.Remembered{Watched: i.Watched, AddedAt: i.AddedAt, SeenWatchedAt: i.UnwatchedSince, ShownPlayedAt: i.ShownPlayedAt, PlayNoticedAt: i.PlayNoticedAt}
	if i.Watched && i.CopiedFrom {
		out.SeenWatchedAt = &i.ReadAt
	}
	if len(i.Episodes) > 0 {
		if err := json.Unmarshal(i.Episodes, &out.Episodes); err != nil {
			return mirror.Remembered{}, err
		}
	}
	if len(i.WaitingEpisodes) == 0 {
		return out, nil
	}
	episodes, err := waitingEpisodesOf(i)
	if err != nil {
		return mirror.Remembered{}, err
	}
	if i.OutstandingSince == nil {
		out.Waiting = episodes
	} else if len(episodes) > 0 {
		out.Outstanding = &mirror.Outstanding{Since: *i.OutstandingSince, Episodes: episodes}
	}
	return out, nil
}

type sourceItem struct {
	sourceID int64
	itemID   string
}

// remember keeps what a run read and marked. Anything it didn't read stays as it was, apart from unwatches that are settled.
func (sy *syncer) remember(ctx context.Context, work mirrorWork, changes []*mirrorChange) error {
	pool, memory := work.pool, work.memory
	marked := sy.markedByRun(changes)
	after := work.planAfter(marked)
	found := map[sourceItem]mirror.Unwatch{}
	for _, u := range after.Unwatches {
		found[sourceItem{u.MediaSourceID, u.ItemID}] = u
	}
	outstanding := map[sourceItem]mirror.Outstanding{}
	for _, o := range after.Outstanding {
		outstanding[sourceItem{o.MediaSourceID, o.ItemID}] = o.Outstanding
	}
	states := make([][]store.MirrorItemState, len(memory.servers))
	for i, server := range memory.servers {
		var err error
		switch {
		case server.isUnowned:
		case i < len(pool.reads):
			states[i], err = statesRead(pool.reads[i], work.sources[i], marked, found, outstanding)
		default:
			states[i] = statesSettled(server, found)
		}
		if err != nil {
			return err
		}
	}
	return sy.db.InTx(ctx, func(tx store.Store) error {
		if err := tx.ForgetMirrorItems(ctx, memory.gone); err != nil {
			return err
		}
		for i, server := range memory.servers {
			if err := tx.SaveMirrorItems(ctx, server.owner, server.sourceIDs, states[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// markedItem is what an item certainly is since a run, whether or not the run had to mark it.
type markedItem struct {
	as mirror.MarkAs
	// shownPlayedAt and playNoticedAt are as in a store.MirrorItemState.
	shownPlayedAt, playNoticedAt *time.Time
}

func (sy *syncer) markedByRun(changes []*mirrorChange) map[sourceItem]markedItem {
	now := sy.now()
	out := map[sourceItem]markedItem{}
	for _, c := range changes {
		for _, each := range c.copies {
			marked := markedItem{as: c.MarkAs, shownPlayedAt: each.markedPlayedAt}
			switch {
			case each.outcome == copyNotNeeded && c.MarkAs == mirror.MarkAsWatched:
				if !each.isPlayedMeanwhile {
					continue
				}
				marked.playNoticedAt = &now
			case each.outcome != copyWritten && each.outcome != copyNotNeeded:
				continue
			}
			out[sourceItem{c.mediaSource.ID, each.itemID}] = marked
		}
	}
	return out
}

// planAfter finds the unwatches of the User again, as one is finished once it has been carried out everywhere.
func (w mirrorWork) planAfter(marked map[sourceItem]markedItem) mirror.Plan {
	sources := slices.Clone(w.sources)
	isAnyUnwatched := false
	for item, m := range marked {
		if m.as != mirror.MarkAsUnwatched {
			continue
		}
		isAnyUnwatched = true
		at := slices.IndexFunc(sources, func(s mirror.Source) bool { return s.MediaSource.ID == item.sourceID && !s.Unavailable })
		if sources[at].Unwatched == nil {
			sources[at].Unwatched = map[string]bool{}
		}
		sources[at].Unwatched[item.itemID] = true
	}
	if !isAnyUnwatched {
		return w.plan.Plan
	}
	return mirror.NewPlan(sources, w.restored...)
}

// listing is an item as listed in one Library.
type listing struct{ libraryKey, itemID string }

func statesRead(read sourceRead, identified mirror.Source, marked map[sourceItem]markedItem, unwatches map[sourceItem]mirror.Unwatch, outstanding map[sourceItem]mirror.Outstanding) ([]store.MirrorItemState, error) {
	seen := map[listing]bool{}
	var out []store.MirrorItemState
	for n, show := range read.shows {
		memory := identified.ToRemember(identified.Shows[n])
		for _, season := range show.Seasons {
			for _, e := range season.Episodes {
				for _, c := range e.Copies {
					at := listing{show.LibraryKey, c.ItemID}
					if seen[at] {
						continue
					}
					seen[at] = true
					item := sourceItem{read.source.ID, c.ItemID}
					state := store.MirrorItemState{LibraryKey: show.LibraryKey, ItemID: c.ItemID, Watched: c.Watched, CopiedFrom: read.direction.CanCopyFrom(), AddedAt: c.AddedAt, ReadAt: read.readAt, ShowTVDBID: identified.Shows[n].TVDBID, ShownPlayedAt: c.ShownWatchedAt(), PlayNoticedAt: memory[c.ItemID].PlayNoticedAt}
					if m, isMarked := marked[item]; isMarked {
						state.Watched, state.ShownPlayedAt, state.PlayNoticedAt = m.as != mirror.MarkAsUnwatched, m.shownPlayedAt, m.playNoticedAt
					}
					var err error
					if state.Episodes, err = json.Marshal(memory[c.ItemID].Episodes); err != nil {
						return nil, err
					}
					if u, isUnwatched := unwatches[item]; isUnwatched && !state.Watched && u.Outcome == mirror.UnwatchWaiting {
						episodes, err := json.Marshal(u.Episodes)
						if err != nil {
							return nil, err
						}
						state.UnwatchedSince, state.WaitingEpisodes = &u.SeenWatchedAt, episodes
					}
					if o, isOutstanding := outstanding[item]; isOutstanding && state.Watched {
						episodes, err := json.Marshal(o.Episodes)
						if err != nil {
							return nil, err
						}
						state.OutstandingSince, state.WaitingEpisodes = &o.Since, episodes
					}
					out = append(out, state)
				}
			}
		}
	}
	return out, nil
}

// statesSettled has the items that couldn't be compared and have nothing left waiting.
func statesSettled(server rememberedServer, unwatches map[sourceItem]mirror.Unwatch) []store.MirrorItemState {
	seen := map[listing]bool{}
	var out []store.MirrorItemState
	for _, item := range server.rows {
		u, isFound := unwatches[sourceItem{server.source.ID, item.ItemID}]
		at := listing{item.LibraryKey, item.ItemID}
		if !isFound || u.Outcome == mirror.UnwatchWaiting || server.onlyUndated && !u.ByPlaySinceRead || seen[at] {
			continue
		}
		seen[at] = true
		state := item.MirrorItemState
		state.UnwatchedSince, state.WaitingEpisodes = nil, nil
		out = append(out, state)
	}
	return out
}
