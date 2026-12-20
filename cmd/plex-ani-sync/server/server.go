// Package server wires the core services to their adapters and serves the app over HTTP.
package server

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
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
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
)

// Clock is the app's source of time: the current instant and periodic ticks.
type Clock = syncing.Clock

type Config struct {
	// Version is shown to signed-in users; it defaults to "dev".
	Version      string
	Env          config.Config
	Assets       fs.FS
	Logger       *slog.Logger
	ExternalURLs ExternalURLs
	// CustomMappings replaces the embedded Custom Mappings, for tests.
	CustomMappings []mappings.Mapping
	// DatasetRefreshInterval is how often the mapping datasets are re-downloaded; it defaults to 24 hours.
	DatasetRefreshInterval time.Duration
	// AniListPollInterval is how often the AniList worker rechecks its queue; it defaults to 1 second.
	AniListPollInterval time.Duration
	// Cache stores shows pulled from media sources; it defaults to an in-memory cache.
	Cache cache.Cache
	// ShowsTTL is how long a library's shows are cached; it defaults to 5 minutes.
	ShowsTTL time.Duration
	// AniListListTTL is how long a User's AniList list is cached; it defaults to 5 minutes.
	AniListListTTL time.Duration
	// Clock drives sessions, caches and dataset refresh; it defaults to the real clock.
	Clock Clock
	// UsernameTTL is how long a plex.tv username is cached; it defaults to 5 minutes.
	UsernameTTL time.Duration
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
	provider, err := identity.New(ctx, identity.Config{
		IssuerURL:    cfg.Env.OIDCIssuerURL,
		ClientID:     cfg.Env.OIDCClientID,
		ClientSecret: cfg.Env.OIDCClientSecret,
		RedirectURL:  cfg.Env.RedirectURI(),
	})
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	box, err := secretbox.New(cfg.Env.EncryptionKey)
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	clientID, err := plexaccount.LoadClientIdentifier(ctx, db)
	if err != nil {
		db.Close()
		return nil, nil, fmt.Errorf("load plex client identifier: %w", err)
	}

	aniListClient := anilist.New(anilist.Options{Transport: httpadapter.NewAniList(cfg.ExternalURLs.AniList, cfg.Clock.Now), Now: cfg.Clock.Now, Wait: cfg.Clock.Wait, RequestsPerMinute: cfg.Env.AniListRequestsPerMinute, Logger: cfg.Logger})
	plexServer := httpadapter.NewPlexServer()
	plexService := plexaccount.New(plexaccount.Options{
		Version:     cfg.Version,
		Client:      httpadapter.NewPlexTV(cfg.ExternalURLs.PlexTV),
		Server:      plexServer,
		Sources:     map[plexaccount.Kind]media.Source{plexaccount.KindPlex: plexServer.Source(clientID)},
		ClientID:    clientID,
		Box:         box,
		Store:       db,
		Logger:      cfg.Logger,
		Now:         cfg.Clock.Now,
		UsernameTTL: cfg.UsernameTTL,
	})
	trackerOptions := trackers.Options{Client: aniListClient, Box: box, Store: db, Logger: cfg.Logger, Now: cfg.Clock.Now}
	if cfg.Env.AniListAuthorisationAvailable() {
		trackerOptions.OAuth = &anilist.OAuth{BaseURL: cfg.ExternalURLs.AniListOAuth, ClientID: cfg.Env.AniListClientID, RedirectURI: cfg.Env.AniListRedirectURI(), Exchanger: httpadapter.NewAniListOAuth(cfg.ExternalURLs.AniListOAuth, cfg.Env.AniListClientID, cfg.Env.AniListClientSecret, cfg.Env.AniListRedirectURI())}
		stateKey := hmac.New(sha256.New, cfg.Env.EncryptionKey)
		stateKey.Write([]byte("plex-ani-sync/anilist-oauth-state"))
		trackerOptions.StateKey = stateKey.Sum(nil)
	}
	trackerService := trackers.New(trackerOptions)

	syncService, err := syncing.New(ctx, syncing.Options{
		Store:                  db,
		Plex:                   plexService,
		Trackers:               trackerService,
		AniListClient:          aniListClient,
		Datasets:               httpadapter.NewDatasets(cfg.ExternalURLs.Fribb, cfg.ExternalURLs.AnimeLists),
		CustomMappings:         cfg.CustomMappings,
		Cache:                  cfg.Cache,
		Clock:                  cfg.Clock,
		Logger:                 cfg.Logger,
		ScheduleLocation:       scheduleLoc,
		DatasetRefreshInterval: cfg.DatasetRefreshInterval,
		AniListPollInterval:    cfg.AniListPollInterval,
		ShowsTTL:               cfg.ShowsTTL,
		AniListListTTL:         cfg.AniListListTTL,
	})
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	handler := httpadapter.NewHandler(httpadapter.Deps{
		Auth:     auth.New(provider, db, cfg.Clock.Now, cfg.Logger),
		Plex:     plexService,
		Trackers: trackerService,
		Sync:     syncService,
		Database: db,
		Assets:   cfg.Assets,
		Logger:   cfg.Logger,
	})
	return handler, func() {
		syncService.Close()
		db.Close()
	}, nil
}
