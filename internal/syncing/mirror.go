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

// MirrorPlan returns ErrNoPlan when the User hasn't made one, or the last attempt failed or is still running.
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

// MakeMirrorPlan deletes the User's Mirror Plan, then makes one from a fresh read of the Media Sources in Mirror, and changes nothing on them. It fails like
// readMirrorPool. While another run is active it returns ErrSyncInProgress and keeps the earlier plan.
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
	if err := sy.db.DeleteMirrorPlan(ctx, userID); err != nil {
		return MirrorPlan{}, err
	}
	work, err := sy.workOutMirror(ctx, userID)
	if err != nil {
		return MirrorPlan{}, err
	}
	raw, err := json.Marshal(work.plan)
	if err != nil {
		return MirrorPlan{}, err
	}
	plan := MirrorPlan{mirrorPlanContent: work.plan, MadeAt: sy.now()}
	return plan, sy.db.SaveMirrorPlan(ctx, userID, store.MirrorPlan{Plan: raw, MadeAt: plan.MadeAt})
}

// mirrorWork is what the Media Sources were read as, and what a Mirror would do about it.
type mirrorWork struct {
	pool     mirrorPoolRead
	memory   mirrorMemory
	sources  []mirror.Source
	restored []mirror.RestoredPlay
	plan     mirrorPlanContent
}

// workOutMirror reads the pool afresh and compares it with what is remembered, without changing that. It fails like readMirrorPool.
func (sy *syncer) workOutMirror(ctx context.Context, userID int64) (mirrorWork, error) {
	pool, err := sy.readMirrorPool(ctx, userID)
	if err != nil {
		return mirrorWork{}, err
	}
	return sy.compareWithMemory(ctx, userID, pool)
}

func (sy *syncer) compareWithMemory(ctx context.Context, userID int64, pool mirrorPoolRead) (work mirrorWork, err error) {
	work.pool = pool
	if work.pool.sources, err = sy.mirrorSources(ctx, userID, pool.reads); err != nil {
		return mirrorWork{}, err
	}
	if work.memory, err = sy.recall(ctx, userID, work.pool); err != nil {
		return mirrorWork{}, err
	}
	if work.sources, err = work.memory.addTo(work.pool.sources); err != nil {
		return mirrorWork{}, err
	}
	if work.restored, err = sy.restoredPlays(ctx, userID); err != nil {
		return mirrorWork{}, err
	}
	content := mirrorPlanContent{Plan: mirror.NewPlan(work.sources, work.restored...), mirrorPoolJSON: mirrorPoolJSON{Unavailable: toUnavailableJSON(work.pool.unavailable)}}
	logMatching(sy.log(ctx), content.Report)
	logUnwatches(sy.log(ctx), content.Plan)
	for _, read := range work.pool.reads {
		for _, source := range read.sameAs {
			content.SameServers = append(content.SameServers, sameServerJSON{mediaSourceJSON: toMediaSourceJSON(source), SameAs: toMediaSourceJSON(read.source)})
		}
		if len(read.keys) == 0 {
			content.WithoutLibraries = append(content.WithoutLibraries, toMediaSourceJSON(read.source))
		}
	}
	work.plan = content
	return work, nil
}
