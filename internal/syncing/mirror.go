package syncing

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/mirror"
	"github.com/ReidMason/plex-ani-sync/internal/store"
)

type mirrorPlanContent struct {
	mirror.Plan
	Unavailable      []unavailableJSON `json:"unavailableMediaSources"`
	WithoutLibraries []mediaSourceJSON `json:"mediaSourcesWithoutLibraries,omitempty"`
	SameServers      []sameServerJSON  `json:"sameServers,omitempty"`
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

// MirrorRun returns nil when no Mirror Plan is being made or applied for the User.
func (sy *syncer) MirrorRun(userID int64) *MirrorRun { return sy.coordinator.reported(userID).mirror }

// MakeMirrorPlan replaces the User's Mirror Plan with one made from a fresh read of the Media Sources included in Mirror. It returns
// ErrMirrorPoolTooSmall, ErrMirrorPoolSameServer, a TooFewReachableError, or ErrSyncInProgress while another run is active, and then keeps the earlier plan.
func (sy *syncer) MakeMirrorPlan(userID int64) (MirrorPlan, error) {
	release, ok := sy.coordinator.exclusive(userID, reportedRun{mirror: &MirrorRun{Kind: MirrorRunPlan, StartedAt: sy.now()}})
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
	pool, err := sy.readMirrorPool(ctx, userID)
	if err != nil {
		return mirrorPlanContent{}, err
	}
	content := mirrorPlanContent{Plan: mirror.NewPlan(pool.sources), Unavailable: toUnavailableJSON(pool.unavailable)}
	logMatching(sy.logger.With("user_id", userID, "plan", "mirror"), content.Report)
	for _, read := range pool.reads {
		for _, source := range read.sameAs {
			content.SameServers = append(content.SameServers, sameServerJSON{mediaSourceJSON: toMediaSourceJSON(source), SameAs: toMediaSourceJSON(read.source)})
		}
		if len(read.keys) == 0 {
			content.WithoutLibraries = append(content.WithoutLibraries, toMediaSourceJSON(read.source))
		}
	}
	return content, nil
}
