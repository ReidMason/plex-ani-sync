package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

const minMirrorSources = 2

// ErrMirrorPoolTooSmall means the User has included fewer than two Media Sources in Mirror.
var ErrMirrorPoolTooSmall = errors.New("fewer than two media sources are included in mirror")

// TooFewReachableError means fewer than two Media Sources in the pool could be read.
type TooFewReachableError struct{ Unavailable []unavailableJSON }

func (e TooFewReachableError) Error() string {
	return "fewer than two media sources included in mirror could be read"
}

type mirrorPlanContent struct {
	mirror.Plan
	Unavailable      []unavailableJSON `json:"unavailableMediaSources"`
	WithoutLibraries []mediaSourceJSON `json:"mediaSourcesWithoutAnimeLibraries"`
}

type MirrorPlan struct {
	mirrorPlanContent
	MadeAt time.Time `json:"madeAt"`
}

// MirrorPlan returns ErrNoPlan when the User has never made one.
func (sy *syncer) MirrorPlan(ctx context.Context, userID int64) (MirrorPlan, error) {
	row, err := sy.db.MirrorPlan(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return MirrorPlan{}, ErrNoPlan
	}
	if err != nil {
		return MirrorPlan{}, err
	}
	plan := MirrorPlan{MadeAt: row.MadeAt}
	err = json.Unmarshal(row.Plan, &plan.mirrorPlanContent)
	return plan, err
}

// MakeMirrorPlan replaces the User's Mirror Plan with one made from a fresh read of the Media Sources included in Mirror. It returns
// ErrMirrorPoolTooSmall, a TooFewReachableError, or ErrSyncInProgress while another run is active, and then keeps the earlier plan.
func (sy *syncer) MakeMirrorPlan(userID int64) (MirrorPlan, error) {
	release, ok := sy.coordinator.exclusive(userID)
	if !ok {
		return MirrorPlan{}, ErrSyncInProgress
	}
	defer release()
	// A User who leaves the page midway still gets the plan.
	ctx := sy.runCtx
	content, err := sy.computeMirrorPlan(ctx, userID)
	if err != nil {
		return MirrorPlan{}, err
	}
	plan := MirrorPlan{mirrorPlanContent: content, MadeAt: sy.now()}
	if err := sy.saveMirrorPlan(ctx, userID, plan); err != nil {
		return MirrorPlan{}, err
	}
	sy.logger.Info("mirror plan made", "user_id", userID, "shows", len(plan.Shows), "skipped", len(plan.Skipped), "unavailable_media_sources", len(plan.Unavailable))
	return plan, nil
}

func (sy *syncer) saveMirrorPlan(ctx context.Context, userID int64, plan MirrorPlan) error {
	raw, err := json.Marshal(plan.mirrorPlanContent)
	if err != nil {
		return err
	}
	return sy.db.SaveMirrorPlan(ctx, userID, store.MirrorPlan{Plan: raw, MadeAt: plan.MadeAt})
}

func (sy *syncer) computeMirrorPlan(ctx context.Context, userID int64) (mirrorPlanContent, error) {
	pool, err := sy.readMirrorPool(ctx, userID, minMirrorSources)
	if err != nil {
		return mirrorPlanContent{}, err
	}
	content := mirrorPlanContent{Plan: mirror.NewPlan(pool.sources), Unavailable: toUnavailableJSON(pool.unavailable), WithoutLibraries: []mediaSourceJSON{}}
	for _, read := range pool.reads {
		if len(read.keys) == 0 {
			content.WithoutLibraries = append(content.WithoutLibraries, toMediaSourceJSON(read.source))
		}
	}
	return content, nil
}

type mirrorPoolRead struct {
	reads       []sourceRead
	unavailable []unavailableSource
	sources     []mirror.Source
}

// readMirrorPool returns ErrMirrorPoolTooSmall or a TooFewReachableError when there are fewer Media Sources than atLeast.
func (sy *syncer) readMirrorPool(ctx context.Context, userID int64, atLeast int) (out mirrorPoolRead, err error) {
	pool, err := sy.mirrorPool(ctx, userID)
	if err != nil {
		return out, err
	}
	if len(pool) < atLeast {
		return out, ErrMirrorPoolTooSmall
	}
	out.reads, out.unavailable, err = sy.readSources(ctx, userID, pool, readFresh)
	if err != nil {
		return out, err
	}
	if len(out.reads) < atLeast {
		return out, TooFewReachableError{Unavailable: toUnavailableJSON(out.unavailable)}
	}
	out.sources, err = sy.mirrorSources(ctx, userID, out.reads)
	return out, err
}

func (sy *syncer) mirrorPool(ctx context.Context, userID int64) ([]selection, error) {
	sources, err := sy.db.ListMediaSources(ctx, userID)
	if err != nil {
		return nil, err
	}
	libraries, err := sy.db.ListAnimeLibrariesForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	keys := map[int64][]string{}
	for _, l := range libraries {
		keys[l.MediaSourceID] = append(keys[l.MediaSourceID], l.LibraryKey)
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
		for _, s := range read.shows {
			known := identified[0]
			identified = identified[1:]
			falsePlays.Correct(known.tvdbID, s.Seasons)
			sources[i].Shows = append(sources[i].Shows, mirror.Show{Title: s.Title, TVDBID: known.tvdbID, NoTVDBIDReason: known.missingTVDBReason(), Seasons: s.Seasons})
		}
	}
	return sources, nil
}
