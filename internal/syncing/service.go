// Package syncing plans and applies syncs from the user's media sources to their trackers, on demand and on a schedule.
package syncing

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/cache"
	"github.com/ReidMason/plex-ani-sync/internal/mappings"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

type Options struct {
	Store         store.Store
	MediaSources  *mediasource.Service
	Trackers      *trackers.Service
	AniListClient *anilist.Client
	Datasets      mappings.DatasetSource
	// Box encrypts the contents of Backups.
	Box            *secretbox.Box
	CustomMappings []mappings.Mapping
	// Cache stores shows pulled from media sources; it defaults to an in-memory cache.
	Cache            cache.Cache
	Clock            Clock
	Logger           *slog.Logger
	ScheduleLocation *time.Location
	// DatasetRefreshInterval defaults to 24 hours.
	DatasetRefreshInterval time.Duration
	// AniListPollInterval defaults to 1 second.
	AniListPollInterval time.Duration
	// ShowsTTL defaults to 5 minutes.
	ShowsTTL time.Duration
	// AniListListTTL defaults to 5 minutes.
	AniListListTTL time.Duration
	// DailyBackupLimit is how long a daily Backup may hold up that day's Scheduled Sync while it waits for its turn, and again while it is made. It defaults to 10 minutes.
	DailyBackupLimit time.Duration
}

// Service runs the sync use cases and the background work behind them.
type Service struct {
	*syncer
	*schedule
	*webhookMirrors
	stop func()
}

type stopFuncs []func()

func (s *stopFuncs) add(f func()) { *s = append(*s, f) }

func (s stopFuncs) runReversed() {
	for i := len(s) - 1; i >= 0; i-- {
		s[i]()
	}
}

// New loads the mapping dataset and starts the background workers; call Close to stop them, once MirrorMessage is no longer called.
func New(ctx context.Context, o Options) (*Service, error) {
	o.Clock = cmp.Or[Clock](o.Clock, RealClock{})
	o.DatasetRefreshInterval = cmp.Or(o.DatasetRefreshInterval, defaultDatasetRefreshInterval)
	o.AniListPollInterval = cmp.Or(o.AniListPollInterval, time.Second)
	o.ShowsTTL = cmp.Or(o.ShowsTTL, defaultShowsTTL)
	o.AniListListTTL = cmp.Or(o.AniListListTTL, defaultAniListListTTL)
	o.DailyBackupLimit = cmp.Or(o.DailyBackupLimit, defaultDailyBackupLimit)
	custom := o.CustomMappings
	if custom == nil {
		var err error
		if custom, err = mappings.Custom(); err != nil {
			return nil, err
		}
	}
	var stops stopFuncs
	datasets := datasetSync{db: o.Store, source: o.Datasets, custom: custom, logger: o.Logger}
	if err := datasets.loadAtStartup(ctx); err != nil {
		return nil, fmt.Errorf("load mapping dataset: %w", err)
	}
	refreshCtx, cancelRefresh := context.WithCancel(ctx)
	stops.add(cancelRefresh)
	stops.add(o.Clock.Every(o.DatasetRefreshInterval, func() { datasets.refreshOnTick(refreshCtx) }))

	metadata := newAniListCache(o.AniListClient, o.Store, o.Clock, defaultAniListMetadataTTL, o.AniListPollInterval, o.Logger)
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		metadata.run(workerCtx)
	}()
	stops.add(func() {
		stopWorker()
		<-workerDone
	})

	shared := o.Cache
	if shared == nil {
		shared = cache.NewMemory(o.Clock.Now)
	}
	lists := &aniListListCache{store: shared, ttl: o.AniListListTTL, name: "anilist list", logger: o.Logger}
	shows := &showsCache{store: shared, ttl: o.ShowsTTL, name: "shows", logger: o.Logger}
	coordinator := newRunCoordinator()
	activity := newActivityPublisher(o.Clock.Now)
	runCtx, stopRuns := context.WithCancel(ctx)
	sy := &syncer{mediaSources: o.MediaSources, trackers: o.Trackers, aniListMetadata: metadata, aniListClient: o.AniListClient, lists: lists, shows: shows, showsVersions: &showsVersions{bySource: map[int64]int{}}, store: shared, datasets: datasets, coordinator: coordinator, activity: activity, runCtx: runCtx, db: o.Store, box: o.Box, logger: o.Logger, now: o.Clock.Now}
	sc := &schedule{sync: sy, trackers: o.Trackers, scheduler: newScheduler(o.ScheduleLocation), coordinator: coordinator, activity: activity, lists: lists, db: o.Store, logger: o.Logger, now: o.Clock.Now, backupLimit: o.DailyBackupLimit, backingUp: make(chan struct{}, dailyBackupsAtOnce)}

	stops.add(coordinator.awaitAll)
	stops.add(sc.scheduler.runs.Wait)
	stops.add(o.Clock.Every(scheduleCheckInterval, func() { sc.runDailyWork(runCtx) }))
	stops.add(stopRuns)
	sc.runDailyWork(runCtx)
	mirrors := &webhookMirrors{sync: sy, runs: &sc.scheduler.runs, wait: o.Clock.Wait, waiting: map[int64]*webhookGroup{}}
	return &Service{syncer: sy, schedule: sc, webhookMirrors: mirrors, stop: stops.runReversed}, nil
}

func (s *Service) Close() { s.stop() }
