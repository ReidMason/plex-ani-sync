package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

// mirrorPoolJSON says what each Media Source in the pool brought to a Mirror Plan or a run, unless it was simply read.
type mirrorPoolJSON struct {
	Unavailable      []unavailableJSON `json:"unavailableMediaSources"`
	WithoutLibraries []mediaSourceJSON `json:"mediaSourcesWithoutLibraries,omitempty"`
	SameServers      []sameServerJSON  `json:"sameServers,omitempty"`
}

type mirrorPlanContent struct {
	mirror.Plan
	mirrorPoolJSON
}

// sameServerJSON is a Media Source left out because SameAs reaches the same server and account.
type sameServerJSON struct {
	mediaSourceJSON
	SameAs mediaSourceJSON `json:"sameAs"`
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

// ActiveMirror returns nil when the User has no Mirror Plan being made and no Mirror running.
func (sy *syncer) ActiveMirror(userID int64) *ActiveMirror {
	return sy.coordinator.reported(userID).mirror
}

// MakeMirrorPlan replaces the User's Mirror Plan with one made from a fresh read of the Media Sources included in Mirror, and changes nothing on them. It returns
// ErrMirrorPoolTooSmall, ErrMirrorPoolSameServer, a TooFewReachableError, or ErrSyncInProgress while another run is active, and then keeps the earlier plan.
func (sy *syncer) MakeMirrorPlan(userID int64) (MirrorPlan, error) {
	release, ok := sy.coordinator.exclusive(userID, reportedRun{mirror: &ActiveMirror{Kind: ActiveMirrorPlan, StartedAt: sy.now()}})
	if !ok {
		sy.logger.Info("mirror plan refused, another run is active", "user_id", userID)
		return MirrorPlan{}, ErrSyncInProgress
	}
	defer release()
	// A User who leaves the page midway still gets the plan.
	ctx := sy.startMirrorLog(sy.runCtx, userID, ActiveMirrorPlan, triggerManual)
	plan, err := sy.makeMirrorPlan(ctx, userID)
	if err != nil {
		sy.logMirrorFailure(ctx, err)
		return MirrorPlan{}, err
	}
	sy.logPlannedMirror(ctx, plan.mirrorPlanContent)
	return plan, nil
}

func (sy *syncer) makeMirrorPlan(ctx context.Context, userID int64) (MirrorPlan, error) {
	_, _, content, err := sy.workOutMirror(ctx, userID)
	if err != nil {
		return MirrorPlan{}, err
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return MirrorPlan{}, err
	}
	plan := MirrorPlan{mirrorPlanContent: content, MadeAt: sy.now()}
	return plan, sy.db.SaveMirrorPlan(ctx, userID, store.MirrorPlan{Plan: raw, MadeAt: plan.MadeAt})
}

// workOutMirror reads the pool afresh and compares it with what is remembered, without changing that. It fails like readMirrorPool.
func (sy *syncer) workOutMirror(ctx context.Context, userID int64) (mirrorPoolRead, mirrorMemory, mirrorPlanContent, error) {
	pool, err := sy.readMirrorPool(ctx, userID)
	if err != nil {
		return mirrorPoolRead{}, mirrorMemory{}, mirrorPlanContent{}, err
	}
	memory, err := sy.recall(ctx, userID, pool)
	if err != nil {
		return mirrorPoolRead{}, mirrorMemory{}, mirrorPlanContent{}, err
	}
	sources, err := memory.addTo(pool.sources)
	if err != nil {
		return mirrorPoolRead{}, mirrorMemory{}, mirrorPlanContent{}, err
	}
	content := mirrorPlanContent{Plan: mirror.NewPlan(sources), mirrorPoolJSON: mirrorPoolJSON{Unavailable: toUnavailableJSON(pool.unavailable)}}
	logMatching(sy.log(ctx), content.Report)
	logUnwatches(sy.log(ctx), content.Plan)
	for _, read := range pool.reads {
		for _, source := range read.sameAs {
			content.SameServers = append(content.SameServers, sameServerJSON{mediaSourceJSON: toMediaSourceJSON(source), SameAs: toMediaSourceJSON(read.source)})
		}
		if len(read.keys) == 0 {
			content.WithoutLibraries = append(content.WithoutLibraries, toMediaSourceJSON(read.source))
		}
	}
	return pool, memory, content, nil
}
