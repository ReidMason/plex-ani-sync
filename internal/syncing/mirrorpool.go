package syncing

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const minMirrorSources = 2

var (
	// ErrMirrorAllOff means no Media Source of the User takes part in Mirror.
	ErrMirrorAllOff = errors.New("no media source is in mirror")
	// ErrNothingToCopyFrom means no Media Source in Mirror can be copied from.
	ErrNothingToCopyFrom = errors.New("no media source can be copied from in mirror")
	// ErrNothingToCopyTo means no Media Source in Mirror can be copied to, apart from the only one to copy from.
	ErrNothingToCopyTo = errors.New("no different media source can be copied to in mirror")
	// ErrMirrorPoolSameServer means the Media Sources to copy from and to are all one server and account.
	ErrMirrorPoolSameServer = errors.New("the media sources in mirror are the same server")
)

// TooFewReachableError means a server to copy from, or a different one to copy to, is missing only because these could not be read.
type TooFewReachableError struct{ Unavailable []unavailableJSON }

func (e TooFewReachableError) Error() string {
	return "the media sources needed for mirror could not be read"
}

type mirrorPoolRead struct {
	reads       []sourceRead
	unavailable []unavailableSource
	// unread has the unavailable ones whose server wasn't read through another Media Source either.
	unread  []unavailableSource
	sources []mirror.Source
	// only has the TVDB IDs of the Shows that were read, and is nil when everything was.
	only shownIDs
	// found has the Shows the messages were about, when only some Shows were read.
	found []foundShow
}

type shownIDs map[int64]bool

func (o shownIDs) has(tvdbID int64) bool { return o == nil || o[tvdbID] }

// mirrorSetUp is the servers in Mirror as they are set up now.
type mirrorSetUp struct {
	servers      []selection
	unidentified []unavailableSource
}

// readMirrorPool needs a server to copy from and a different one to copy to. It fails like setUpMirror when they aren't set up, and returns a
// TooFewReachableError when they can't be read.
func (sy *syncer) readMirrorPool(ctx context.Context, userID int64) (out mirrorPoolRead, err error) {
	setUp, err := sy.setUpMirror(ctx, userID)
	if err != nil {
		return out, err
	}
	if out, err = sy.readWhatCanBe(ctx, userID, setUp, readWithFiles); err != nil {
		return out, err
	}
	return out, setUp.whyTooFew(out)
}

// setUpMirror returns ErrMirrorAllOff, ErrNothingToCopyFrom, ErrNothingToCopyTo or ErrMirrorPoolSameServer when there is nothing to mirror between.
func (sy *syncer) setUpMirror(ctx context.Context, userID int64) (out mirrorSetUp, err error) {
	pool, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return out, err
	}
	if err := whatIsMissing(pool); err != nil {
		return out, err
	}
	if out.servers, out.unidentified, err = sy.identifyServers(ctx, userID, pool); err != nil {
		return out, err
	}
	if len(out.servers)+len(out.unidentified) < minMirrorSources {
		return out, ErrMirrorPoolSameServer
	}
	return out, nil
}

func (sy *syncer) readWhatCanBe(ctx context.Context, userID int64, setUp mirrorSetUp, read libraryReader) (out mirrorPoolRead, err error) {
	if out.reads, out.unavailable, err = sy.readServers(ctx, userID, setUp.servers, read); err != nil {
		return out, err
	}
	readAtOnce(out.reads)
	out.unavailable = append(out.unavailable, setUp.unidentified...)
	slices.SortFunc(out.unavailable, func(a, b unavailableSource) int { return cmp.Compare(a.source.ID, b.source.ID) })
	out.unread = slices.DeleteFunc(slices.Clone(out.unavailable), func(u unavailableSource) bool {
		return slices.ContainsFunc(setUp.servers, func(s selection) bool {
			return s.isReachedBy(u.source.ID) && slices.ContainsFunc(out.reads, func(r sourceRead) bool { return s.isReachedBy(r.source.ID) })
		})
	})
	return out, nil
}

// readAtOnce gives them all the earliest time, which tells what one run read from what a later one did.
func readAtOnce(reads []sourceRead) {
	if len(reads) == 0 {
		return
	}
	began := slices.MinFunc(reads, func(a, b sourceRead) int { return a.readAt.Compare(b.readAt) }).readAt
	for i := range reads {
		reads[i].readAt = began
	}
}

// whyTooFew returns a TooFewReachableError unless there is a server to copy from and a different one to copy to among those read.
func (s mirrorSetUp) whyTooFew(pool mirrorPoolRead) error {
	all := slices.Clone(s.servers)
	for _, u := range s.unidentified {
		all = append(all, newSelection(u.source, nil))
	}
	needed := neededServers(all, pool.reads)
	if len(needed) == 0 {
		return nil
	}
	isNotNeeded := func(u unavailableSource) bool {
		return !slices.ContainsFunc(needed, func(s selection) bool { return s.isReachedBy(u.source.ID) })
	}
	return TooFewReachableError{Unavailable: toUnavailableJSON(slices.DeleteFunc(slices.Clone(pool.unavailable), isNotNeeded))}
}

// whatIsMissing is for servers that each take part, so any two with a way to copy from and to are enough.
func whatIsMissing(servers []selection) error {
	canCopyFrom := slices.ContainsFunc(servers, func(s selection) bool { return s.direction.CanCopyFrom() })
	canCopyTo := slices.ContainsFunc(servers, func(s selection) bool { return s.direction.CanCopyTo() })
	switch {
	case len(servers) == 0:
		return ErrMirrorAllOff
	case !canCopyFrom:
		return ErrNothingToCopyFrom
	case !canCopyTo || len(servers) < minMirrorSources:
		return ErrNothingToCopyTo
	}
	return nil
}

// neededServers returns the unread servers that would each make up for what is missing from those read, and none when nothing is.
func neededServers(setUp []selection, reads []sourceRead) []selection {
	var read, unread, needed []selection
	for _, r := range reads {
		read = append(read, r.selection)
	}
	if whatIsMissing(read) == nil {
		return nil
	}
	for _, s := range setUp {
		if !slices.ContainsFunc(read, func(r selection) bool { return s.isReachedBy(r.source.ID) }) {
			unread = append(unread, s)
		}
	}
	if len(read) == 0 {
		return unread
	}
	for _, s := range unread {
		if whatIsMissing(append(slices.Clone(read), s)) == nil {
			needed = append(needed, s)
		}
	}
	return needed
}

func newSelection(source store.MediaSource, keys []string) selection {
	return selection{source: source, keys: keys, direction: source.MirrorDirection}
}

func (s selection) isReachedBy(sourceID int64) bool {
	return s.source.ID == sourceID || slices.ContainsFunc(s.sameAs, func(other store.MediaSource) bool { return other.ID == sourceID })
}

// combine adds another Media Source that reaches the same server and account.
func (s *selection) combine(other selection) {
	s.sameAs = append(s.sameAs, other.source)
	s.direction = s.direction.With(other.direction)
	s.keys = append(slices.Clone(s.keys), other.keys...)
	slices.Sort(s.keys)
	s.keys = slices.Compact(s.keys)
}

// identifyServers combines the Media Sources that reach the same server and account, so that none is marked twice. One that can't be identified could be
// any of the others, so it is left out as Unavailable.
func (sy *syncer) identifyServers(ctx context.Context, userID int64, pool []selection) (servers []selection, unidentified []unavailableSource, err error) {
	found := make([]sourceRead, len(pool))
	g, gctx := errgroup.WithContext(ctx)
	for i, sel := range pool {
		g.Go(func() error {
			opened, unavailableCause, err := sy.openSource(gctx, userID, sel.source)
			if err == nil && unavailableCause == nil {
				sel.identity, unavailableCause = opened.Identity(gctx)
			}
			found[i] = sourceRead{selection: sel, unavailableCause: unavailableCause}
			return cmp.Or(err, gctx.Err())
		})
	}
	if err := g.Wait(); err != nil {
		return nil, nil, err
	}
	identified, unidentified, err := sy.splitUnavailable(ctx, userID, found)
	for _, read := range identified {
		at := slices.IndexFunc(servers, func(s selection) bool { return s.identity == read.identity })
		if at < 0 {
			servers = append(servers, read.selection)
			continue
		}
		servers[at].combine(read.selection)
	}
	return servers, unidentified, err
}

// readServers reads each server through the first of its Media Sources that works.
func (sy *syncer) readServers(ctx context.Context, userID int64, servers []selection, read libraryReader) (reads []sourceRead, unavailable []unavailableSource, err error) {
	for len(servers) > 0 {
		readable, failed, err := sy.readSources(ctx, userID, servers, read)
		if err != nil {
			return nil, nil, err
		}
		reads, unavailable = append(reads, readable...), append(unavailable, failed...)
		var remaining []selection
		for _, s := range servers {
			hasFailed := slices.ContainsFunc(failed, func(u unavailableSource) bool { return u.source.ID == s.source.ID })
			if hasFailed && len(s.sameAs) > 0 {
				s.source, s.sameAs = s.sameAs[0], s.sameAs[1:]
				remaining = append(remaining, s)
			}
		}
		servers = remaining
	}
	slices.SortFunc(reads, func(a, b sourceRead) int { return cmp.Compare(a.source.ID, b.source.ID) })
	return reads, unavailable, nil
}

func (sy *syncer) mirrorPool(ctx context.Context, userID int64) ([]selection, error) {
	sources, err := sy.db.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	keys, err := sy.db.MirrorLibraryKeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	var pool []selection
	for _, source := range sources {
		if source.MirrorDirection.CanCopyFrom() || source.MirrorDirection.CanCopyTo() {
			pool = append(pool, newSelection(source, keys[source.ID]))
		}
	}
	return pool, nil
}

func (sy *syncer) mirrorSources(ctx context.Context, userID int64, reads []sourceRead) ([]mirror.Source, error) {
	var identified []show
	for _, read := range reads {
		for _, s := range read.shows {
			identified = append(identified, newShow(read.source, s))
		}
	}
	if err := sy.resolveTVDBIDs(ctx, identified); err != nil {
		return nil, err
	}
	falsePlays, err := sy.falsePlays(ctx, userID)
	if err != nil {
		return nil, err
	}
	sources := make([]mirror.Source, len(reads))
	for i, read := range reads {
		sources[i].MediaSource = mirror.MediaSource(toMediaSourceJSON(read.source))
		sources[i].ServerIdentity, sources[i].ReadAt = read.identity, read.readAt
		sources[i].CanCopyFrom, sources[i].CanCopyTo = read.direction.CanCopyFrom(), read.direction.CanCopyTo()
		sources[i].ListsFilesWhole = mediasource.Kind(read.source.Kind).ListsFilesWhole()
		for _, s := range read.shows {
			known := identified[0]
			identified = identified[1:]
			falsePlays.Correct(read.identity, known.tvdbID, s.Seasons)
			sources[i].Shows = append(sources[i].Shows, mirror.Show{Title: s.Title, TVDBID: known.tvdbID, NoTVDBIDReason: known.missingTVDBReason(), Seasons: s.Seasons})
		}
	}
	return sources, nil
}
