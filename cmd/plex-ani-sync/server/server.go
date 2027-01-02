// Package server wires the core services to their adapters and serves the app over HTTP.
package server

import (
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/identity"
	"github.com/ReidMason/plex-ani-sync/internal/adapters/postgres"
	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/auth"
	"github.com/ReidMason/plex-ani-sync/internal/cache"
	"github.com/ReidMason/plex-ani-sync/internal/config"
	"github.com/ReidMason/plex-ani-sync/internal/mappings"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
	"github.com/ReidMason/plex-ani-sync/internal/webhooks"
)

// Clock is the app's source of time: the current instant and periodic ticks.
type Clock = syncing.Clock

type Config struct {
	Version      string
	Env          config.Config
	Assets       fs.FS
	Logger       *slog.Logger
	ExternalURLs ExternalURLs
	// CustomMappings replaces the embedded Custom Mappings, for tests.
	CustomMappings         []mappings.Mapping
	DatasetRefreshInterval time.Duration
	AniListPollInterval    time.Duration
	Cache                  cache.Cache
	ShowsTTL               time.Duration
	AniListListTTL         time.Duration
	Clock                  Clock
	UsernameTTL            time.Duration
	DailyBackupLimit       time.Duration
	// OnWebhookMessage gets each message that is passed on, for tests.
	OnWebhookMessage func(context.Context, webhooks.Message)
}

// ExternalURLs locate the external services the app calls; all are required.
type ExternalURLs struct {
	PlexTV     string
	Fribb      string
	AnimeLists string
	AniList    string
	// AniListOAuth is the base URL of AniList's OAuth endpoints; it is required only when AniList credentials are set.
	AniListOAuth string
}

func (u ExternalURLs) requireAll() error {
	var missing []string
	for _, field := range []struct{ name, value string }{
		{"ExternalURLs.PlexTV", u.PlexTV},
		{"ExternalURLs.Fribb", u.Fribb},
		{"ExternalURLs.AnimeLists", u.AnimeLists},
		{"ExternalURLs.AniList", u.AniList},
	} {
		if field.value == "" {
			missing = append(missing, field.name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("server config missing required %s", strings.Join(missing, ", "))
	}
	return nil
}

// New opens the database, applies migrations and returns the HTTP handler plus a cleanup func.
func New(ctx context.Context, cfg Config) (http.Handler, func(), error) {
	if err := cfg.ExternalURLs.requireAll(); err != nil {
		return nil, nil, err
	}
	if cfg.Env.AniListAuthorisationAvailable() && cfg.ExternalURLs.AniListOAuth == "" {
		return nil, nil, fmt.Errorf("server config missing required ExternalURLs.AniListOAuth")
	}
	cfg.Version = cmp.Or(cfg.Version, "dev")
	cfg.Logger = cmp.Or(cfg.Logger, slog.Default())
	cfg.Clock = cmp.Or[Clock](cfg.Clock, syncing.RealClock{})
	cfg.Env.AniListRequestsPerMinute = cmp.Or(cfg.Env.AniListRequestsPerMinute, config.DefaultAniListRequestsPerMinute)
	scheduleLoc, err := time.LoadLocation(cfg.Env.ScheduleTimezone)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid schedule timezone %q: %w", cfg.Env.ScheduleTimezone, err)
	}
	db, err := postgres.Open(ctx, cfg.Env.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	opened := false
	defer func() {
		if !opened {
			db.Close()
		}
	}()
	provider, err := identity.New(ctx, identity.Config{
		IssuerURL:    cfg.Env.OIDCIssuerURL,
		ClientID:     cfg.Env.OIDCClientID,
		ClientSecret: cfg.Env.OIDCClientSecret,
		RedirectURL:  cfg.Env.RedirectURI(),
	})
	if err != nil {
		return nil, nil, err
	}
	box, err := secretbox.New(cfg.Env.EncryptionKey)
	if err != nil {
		return nil, nil, err
	}
	clientID, err := plexaccount.LoadClientIdentifier(ctx, db)
	if err != nil {
		return nil, nil, fmt.Errorf("load plex client identifier: %w", err)
	}

	aniListClient := anilist.New(anilist.Options{Transport: httpadapter.NewAniList(cfg.ExternalURLs.AniList, cfg.Clock.Now), Now: cfg.Clock.Now, Wait: cfg.Clock.Wait, RequestsPerMinute: cfg.Env.AniListRequestsPerMinute, Logger: cfg.Logger})
	plexServer := httpadapter.NewPlexServer()
	plexService := plexaccount.New(plexaccount.Options{
		Version:     cfg.Version,
		Client:      httpadapter.NewPlexTV(cfg.ExternalURLs.PlexTV),
		Server:      plexServer,
		ClientID:    clientID,
		Box:         box,
		Store:       db,
		Logger:      cfg.Logger,
		Now:         cfg.Clock.Now,
		UsernameTTL: cfg.UsernameTTL,
	})
	mediaSourceService := mediasource.New(mediasource.Options{
		PlexAccount: plexService,
		PlexServers: plexServer.Source(clientID),
		Jellyfin:    httpadapter.NewJellyfinServer(cfg.Version),
		Box:         box,
		Store:       db,
		Logger:      cfg.Logger,
		Now:         cfg.Clock.Now,
	})
	trackerOptions := trackers.Options{Client: aniListClient, Box: box, Store: db, Logger: cfg.Logger, Now: cfg.Clock.Now}
	if cfg.Env.AniListAuthorisationAvailable() {
		trackerOptions.OAuth = &anilist.OAuth{BaseURL: cfg.ExternalURLs.AniListOAuth, ClientID: cfg.Env.AniListClientID, RedirectURI: cfg.Env.AniListRedirectURI(), Exchanger: httpadapter.NewAniListOAuth(cfg.ExternalURLs.AniListOAuth, cfg.Env.AniListClientID, cfg.Env.AniListClientSecret, cfg.Env.AniListRedirectURI())}
		trackerOptions.StateKey = trackers.DeriveStateKey(cfg.Env.EncryptionKey)
	}
	trackerService := trackers.New(trackerOptions)

	syncService, err := syncing.New(ctx, syncing.Options{
		Store:                  db,
		MediaSources:           mediaSourceService,
		Trackers:               trackerService,
		AniListClient:          aniListClient,
		Datasets:               httpadapter.NewDatasets(cfg.ExternalURLs.Fribb, cfg.ExternalURLs.AnimeLists),
		CustomMappings:         cfg.CustomMappings,
		Cache:                  cfg.Cache,
		Box:                    box,
		Clock:                  cfg.Clock,
		Logger:                 cfg.Logger,
		ScheduleLocation:       scheduleLoc,
		DatasetRefreshInterval: cfg.DatasetRefreshInterval,
		AniListPollInterval:    cfg.AniListPollInterval,
		ShowsTTL:               cfg.ShowsTTL,
		AniListListTTL:         cfg.AniListListTTL,
		DailyBackupLimit:       cfg.DailyBackupLimit,
	})
	if err != nil {
		return nil, nil, err
	}
	webhookService := webhooks.New(webhooks.Options{
		Store:        db,
		Box:          box,
		MediaSources: mediaSourceService,
		Readers:      httpadapter.WebhookReaders(),
		BaseURL:      cfg.Env.PublicURL(httpadapter.WebhookPath),
		Now:          cfg.Clock.Now,
		Logger:       cfg.Logger,
	})
	webhookService.Subscribe(syncService.MirrorMessage)
	if cfg.OnWebhookMessage != nil {
		webhookService.Subscribe(cfg.OnWebhookMessage)
	}
	handler := httpadapter.NewHandler(httpadapter.Deps{
		Auth:         auth.New(provider, db, cfg.Clock.Now, cfg.Logger),
		Plex:         plexService,
		MediaSources: mediaSourceService,
		Trackers:     trackerService,
		Sync:         syncService,
		Webhooks:     webhookService,
		Database:     db,
		Assets:       cfg.Assets,
		Logger:       cfg.Logger,
	})
	opened = true
	return handler, func() {
		webhookService.Close()
		syncService.Close()
		db.Close()
	}, nil
}
