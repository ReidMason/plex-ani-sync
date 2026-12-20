package syncing

import "context"

func (sy *syncer) ClearAniListMetadata(ctx context.Context, userID int64) error {
	if err := sy.db.DeleteAniListMedia(ctx); err != nil {
		return err
	}
	sy.logger.Info("anilist metadata cache cleared", "user_id", userID)
	return nil
}

func (sy *syncer) ClearSyncCaches(ctx context.Context, userID int64) error {
	if err := sy.store.Clear(ctx); err != nil {
		return err
	}
	sy.logger.Info("sync caches cleared", "user_id", userID)
	return nil
}

func (sy *syncer) RefreshMappingDataset(ctx context.Context, userID int64) error {
	if err := sy.datasets.refresh(ctx); err != nil {
		sy.logger.Warn("could not refresh mapping dataset", "error", err)
		return err
	}
	sy.logger.Info("mapping dataset refresh requested", "user_id", userID)
	return nil
}

func (sy *syncer) ClearSyncPlan(ctx context.Context, userID int64) error {
	if err := sy.db.DeleteSyncPlan(ctx, userID); err != nil {
		return err
	}
	sy.logger.Info("stored sync plan cleared", "user_id", userID)
	return nil
}
