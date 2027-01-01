package syncing

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"golang.org/x/sync/errgroup"

	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/mirror"
)

const minMirrorSources = 2

var (
	// ErrMirrorPoolTooSmall means the User has included fewer than two Media Sources in Mirror.
	ErrMirrorPoolTooSmall = errors.New("fewer than two media sources are included in mirror")
	// ErrMirrorPoolSameServer means the Media Sources included in Mirror are all one server and account.
	ErrMirrorPoolSameServer = errors.New("the media sources included in mirror are the same server")
)

// TooFewReachableError means fewer than two Media Sources in the pool could be read.
type TooFewReachableError struct{ Unavailable []unavailableJSON }

func (e TooFewReachableError) Error() string {
	return "fewer than two media sources included in mirror could be read"
}

type mirrorPoolRead struct {
	reads       []sourceRead
	unavailable []unavailableSource
	sources     []mirror.Source
}

// readMirrorPool returns ErrMirrorPoolTooSmall, ErrMirrorPoolSameServer or a TooFewReachableError when there are fewer than two servers.
func (sy *syncer) readMirrorPool(ctx context.Context, userID int64) (out mirrorPoolRead, err error) {
	pool, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return out, err
	}
	if len(pool) < minMirrorSources {
		return out, ErrMirrorPoolTooSmall
	}
	servers, unidentified, err := sy.identifyServers(ctx, userID, pool)
	if err != nil {
		return out, err
	}
	if len(servers)+len(unidentified) < minMirrorSources {
		return out, ErrMirrorPoolSameServer
	}
	out.reads, out.unavailable, err = sy.readServers(ctx, userID, servers)
	if err != nil {
		return out, err
	}
	out.unavailable = append(out.unavailable, unidentified...)
	slices.SortFunc(out.unavailable, func(a, b unavailableSource) int { return cmp.Compare(a.source.ID, b.source.ID) })
	if len(out.reads) < minMirrorSources {
		return out, TooFewReachableError{Unavailable: toUnavailableJSON(out.unavailable)}
	}
	out.sources, err = sy.mirrorSources(ctx, userID, out.reads)
	return out, err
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
		same := &servers[at]
		same.sameAs = append(same.sameAs, read.source)
		same.keys = append(slices.Clone(same.keys), read.keys...)
		slices.Sort(same.keys)
		same.keys = slices.Compact(same.keys)
	}
	return servers, unidentified, err
}

// readServers reads each server through the first of its Media Sources that works.
func (sy *syncer) readServers(ctx context.Context, userID int64, servers []selection) (reads []sourceRead, unavailable []unavailableSource, err error) {
	for len(servers) > 0 {
		readable, failed, err := sy.readSources(ctx, userID, servers, readWithFiles)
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
		if source.IncludedInMirror {
			pool = append(pool, selection{source: source, keys: keys[source.ID]})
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
