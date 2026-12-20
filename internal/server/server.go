package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	httpadapter "github.com/ReidMason/plex-ani-sync/internal/adapters/http"
	"github.com/ReidMason/plex-ani-sync/internal/anilist"
	"github.com/ReidMason/plex-ani-sync/internal/cache"
	"github.com/ReidMason/plex-ani-sync/internal/config"
	"github.com/ReidMason/plex-ani-sync/internal/db"
	"github.com/ReidMason/plex-ani-sync/internal/db/dbgen"
	"github.com/ReidMason/plex-ani-sync/internal/mappings"
	"github.com/ReidMason/plex-ani-sync/internal/media"
	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
)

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

func (c Config) withDefaults() Config {
	c.Version = cmp.Or(c.Version, "dev")
	c.Logger = cmp.Or(c.Logger, slog.Default())
	c.Clock = cmp.Or[Clock](c.Clock, realClock{})
	c.DatasetRefreshInterval = cmp.Or(c.DatasetRefreshInterval, defaultDatasetRefreshInterval)
	c.AniListPollInterval = cmp.Or(c.AniListPollInterval, time.Second)
	c.ShowsTTL = cmp.Or(c.ShowsTTL, defaultShowsTTL)
	c.AniListListTTL = cmp.Or(c.AniListListTTL, defaultAniListListTTL)
	c.UsernameTTL = cmp.Or(c.UsernameTTL, defaultUsernameTTL)
	c.Env.AniListRequestsPerMinute = cmp.Or(c.Env.AniListRequestsPerMinute, config.DefaultAniListRequestsPerMinute)
	return c
}

type stopFuncs []func()

func (s *stopFuncs) add(f func()) { *s = append(*s, f) }

func (s stopFuncs) runReversed() {
	for i := len(s) - 1; i >= 0; i-- {
		s[i]()
	}
}

// New opens the database, applies migrations and returns the HTTP handler plus a cleanup func.
func New(ctx context.Context, cfg Config) (http.Handler, func(), error) {
	if err := cfg.ExternalURLs.requireAll(); err != nil {
		return nil, nil, err
	}
	if cfg.Env.AniListAuthorisationAvailable() && cfg.ExternalURLs.AniListOAuth == "" {
		return nil, nil, fmt.Errorf("server config missing required ExternalURLs.AniListOAuth")
	}
	cfg = cfg.withDefaults()
	scheduleLoc, err := time.LoadLocation(cfg.Env.ScheduleTimezone)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid schedule timezone %q: %w", cfg.Env.ScheduleTimezone, err)
	}
	pool, err := db.Open(ctx, cfg.Env.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	var stops stopFuncs
	stops.add(pool.Close)
	fail := func(err error) (http.Handler, func(), error) {
		stops.runReversed()
		return nil, nil, err
	}
	queries := dbgen.New(pool)
	a, err := newAuth(ctx, cfg, queries)
	if err != nil {
		return fail(err)
	}
	box, err := secretbox.New(cfg.Env.EncryptionKey)
	if err != nil {
		return fail(err)
	}
	custom := cfg.CustomMappings
	if custom == nil {
		if custom, err = mappings.Custom(); err != nil {
			return fail(err)
		}
	}
	datasets := datasetSync{pool: pool, queries: queries, source: httpadapter.NewDatasets(cfg.ExternalURLs.Fribb, cfg.ExternalURLs.AnimeLists), custom: custom, logger: cfg.Logger}
	if err := datasets.loadAtStartup(ctx); err != nil {
		return fail(fmt.Errorf("load mapping dataset: %w", err))
	}
	refreshCtx, cancelRefresh := context.WithCancel(ctx)
	stops.add(cancelRefresh)
	stops.add(cfg.Clock.Every(cfg.DatasetRefreshInterval, func() { datasets.refreshOnTick(refreshCtx) }))
	stack := newAniListStack(ctx, cfg, queries, &stops)
	plexAccount, err := newPlexAccount(ctx, cfg, box, queries, pool)
	if err != nil {
		return fail(err)
	}
	caches := newCaches(cfg)
	trackers := &trackers{aniListClient: stack.client, box: box, queries: queries, logger: cfg.Logger, now: cfg.Clock.Now}
	if cfg.Env.AniListAuthorisationAvailable() {
		trackers.aniListOAuth = &anilist.OAuth{BaseURL: cfg.ExternalURLs.AniListOAuth, ClientID: cfg.Env.AniListClientID, RedirectURI: cfg.Env.AniListRedirectURI(), Exchanger: httpadapter.NewAniListOAuth(cfg.ExternalURLs.AniListOAuth, cfg.Env.AniListClientID, cfg.Env.AniListClientSecret, cfg.Env.AniListRedirectURI())}
		stateKey := hmac.New(sha256.New, cfg.Env.EncryptionKey)
		stateKey.Write([]byte("plex-ani-sync/anilist-oauth-state"))
		trackers.stateKey = stateKey.Sum(nil)
	}
	coordinator := newRunCoordinator()
	activity := newActivityPublisher(cfg.Clock.Now)
	runCtx, stopRuns := context.WithCancel(ctx)
	syncer := &syncer{pool: pool, plex: plexAccount, trackers: trackers, aniListMetadata: stack.metadata, aniListClient: stack.client, lists: caches.lists, shows: caches.shows, store: caches.store, datasets: datasets, coordinator: coordinator, activity: activity, runCtx: runCtx, queries: queries, logger: cfg.Logger, now: cfg.Clock.Now}
	schedule := &schedule{sync: syncer, trackers: trackers, scheduler: &scheduler{loc: scheduleLoc}, coordinator: coordinator, activity: activity, lists: caches.lists, queries: queries, logger: cfg.Logger, now: cfg.Clock.Now}
	startBackground(runCtx, stopRuns, cfg.Clock, schedule, &stops)
	mux := http.NewServeMux()
	a.register(mux)
	plexAccount.register(mux, a)
	trackers.register(mux, a)
	syncer.register(mux, a)
	schedule.register(mux, a)
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		if _, err := queries.Ping(r.Context()); err != nil {
			cfg.Logger.Error("health check failed", "error", err)
			writeError(w, http.StatusServiceUnavailable, codeDatabaseUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/", staticHandler(cfg.Assets))
	return logRequests(cfg.Logger, mux), stops.runReversed, nil
}

func startBackground(runCtx context.Context, stopRuns func(), clock Clock, schedule *schedule, stops *stopFuncs) {
	stops.add(schedule.scheduler.runs.Wait)
	stops.add(clock.Every(scheduleCheckInterval, func() { schedule.runDueSyncs(runCtx) }))
	stops.add(stopRuns)
	schedule.runDueSyncs(runCtx)
}

func newAuth(ctx context.Context, cfg Config, queries *dbgen.Queries) (*auth, error) {
	discoverCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(discoverCtx, cfg.Env.OIDCIssuerURL)
	if err != nil {
		return nil, fmt.Errorf("OIDC discovery failed for OIDC_ISSUER_URL %q: %w", cfg.Env.OIDCIssuerURL, err)
	}
	return &auth{
		oauth: &oauth2.Config{
			ClientID:     cfg.Env.OIDCClientID,
			ClientSecret: cfg.Env.OIDCClientSecret,
			Endpoint:     provider.Endpoint(),
			RedirectURL:  cfg.Env.RedirectURI(),
			Scopes:       []string{oidc.ScopeOpenID, "profile"},
		},
		issuer:   cfg.Env.OIDCIssuerURL,
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.Env.OIDCClientID}),
		queries:  queries,
		now:      cfg.Clock.Now,
		logger:   cfg.Logger,
	}, nil
}

type aniListStack struct {
	client   *anilist.Client
	metadata *aniListCache
}

func newAniListStack(ctx context.Context, cfg Config, queries *dbgen.Queries, stops *stopFuncs) aniListStack {
	clock := cfg.Clock
	client := anilist.New(anilist.Options{Transport: httpadapter.NewAniList(cfg.ExternalURLs.AniList, clock.Now), Now: clock.Now, Wait: clock.Wait, RequestsPerMinute: cfg.Env.AniListRequestsPerMinute, Logger: cfg.Logger})
	metadata := newAniListCache(client, queries, clock, defaultAniListMetadataTTL, cfg.AniListPollInterval, cfg.Logger)
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		metadata.run(workerCtx)
	}()
	stops.add(func() {
		stop()
		<-done
	})
	return aniListStack{client: client, metadata: metadata}
}

type caches struct {
	store cache.Cache
	lists *aniListListCache
	shows *showsCache
}

func newCaches(cfg Config) caches {
	store := cfg.Cache
	if store == nil {
		store = cache.NewMemory(cfg.Clock.Now)
	}
	return caches{
		store: store,
		lists: &aniListListCache{store: store, ttl: cfg.AniListListTTL, name: "anilist list", logger: cfg.Logger},
		shows: &showsCache{store: store, ttl: cfg.ShowsTTL, name: "shows", logger: cfg.Logger},
	}
}

func newPlexAccount(ctx context.Context, cfg Config, box *secretbox.Box, queries *dbgen.Queries, pool *pgxpool.Pool) (*plexAccount, error) {
	clientID, err := loadClientIdentifier(ctx, queries)
	if err != nil {
		return nil, fmt.Errorf("load plex client identifier: %w", err)
	}
	serverClient := httpadapter.NewPlexServer()
	return &plexAccount{
		version:   cfg.Version,
		usernames: newUsernameCache(cfg.Clock.Now, cfg.UsernameTTL),
		client:    httpadapter.NewPlexTV(cfg.ExternalURLs.PlexTV),
		server:    serverClient,
		sources:   map[mediaKind]media.Source{mediaKindPlex: serverClient.Source(clientID)},
		clientID:  clientID,
		box:       box,
		queries:   queries,
		pool:      pool,
		logger:    cfg.Logger,
	}, nil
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

func staticHandler(assets fs.FS) http.Handler {
	hashed := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isServerPath(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			hashed.ServeHTTP(w, r)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if info, err := fs.Stat(assets, name); err != nil || info.IsDir() {
			name = "index.html"
		}
		data, err := fs.ReadFile(assets, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256(data)
		w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:16])+`"`)
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
	})
}

func isServerPath(p string) bool {
	for _, prefix := range []string{"/api", "/auth"} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	return false
}
