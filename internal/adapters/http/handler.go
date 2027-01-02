package httpadapter

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/ReidMason/plex-ani-sync/internal/auth"
	"github.com/ReidMason/plex-ani-sync/internal/mediasource"
	"github.com/ReidMason/plex-ani-sync/internal/plexaccount"
	"github.com/ReidMason/plex-ani-sync/internal/store"
	"github.com/ReidMason/plex-ani-sync/internal/syncing"
	"github.com/ReidMason/plex-ani-sync/internal/trackers"
	"github.com/ReidMason/plex-ani-sync/internal/webhooks"
)

// Pinger reports whether the database is reachable.
type Pinger interface {
	Ping(ctx context.Context) error
}

type Deps struct {
	Auth         *auth.Service
	Plex         *plexaccount.Service
	MediaSources *mediasource.Service
	Trackers     *trackers.Service
	Sync         *syncing.Service
	Webhooks     *webhooks.Service
	Database     Pinger
	Assets       fs.FS
	Logger       *slog.Logger
}

type handlers struct {
	Deps
}

type authedHandler func(http.ResponseWriter, *http.Request, store.SessionUser)

// NewHandler serves the JSON API, the sign-in routes and the embedded SPA over the core services.
func NewHandler(d Deps) http.Handler {
	h := &handlers{Deps: d}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/login", h.login)
	mux.HandleFunc("GET /auth/callback", h.callback)
	mux.HandleFunc("POST /auth/logout", h.logout)

	mux.HandleFunc("GET /api/me", h.authenticated(h.me))
	mux.HandleFunc("POST /api/plex/pins", h.authenticated(h.createPIN))
	mux.HandleFunc("POST /api/plex/pins/{id}/poll", h.authenticated(h.pollPIN))
	mux.HandleFunc("GET /api/media-sources", h.authenticated(h.listMediaSources))
	mux.HandleFunc("POST /api/media-sources", h.authenticated(h.addMediaSource))
	mux.HandleFunc("POST /api/media-sources/jellyfin", h.authenticated(h.addJellyfin))
	mux.HandleFunc("POST /api/media-sources/jellyfin/check", h.authenticated(h.checkJellyfin))
	mux.HandleFunc("POST /api/media-sources/jellyfin/quick-connect", h.authenticated(h.startJellyfinQuickConnect))
	mux.HandleFunc("POST /api/media-sources/jellyfin/quick-connect/poll", h.authenticated(h.pollJellyfinQuickConnect))
	mux.HandleFunc("POST /api/media-sources/jellyfin/{id}/check", h.authenticated(withSourceID(h.checkJellyfinSource)))
	mux.HandleFunc("POST /api/media-sources/jellyfin/{id}/sign-in", h.authenticated(withSourceID(h.signInToJellyfinAgain)))
	mux.HandleFunc("POST /api/media-sources/jellyfin/{id}/quick-connect", h.authenticated(withSourceID(h.startJellyfinQuickConnectAgain)))
	mux.HandleFunc("POST /api/media-sources/jellyfin/{id}/quick-connect/poll", h.authenticated(withSourceID(h.pollJellyfinQuickConnectAgain)))
	mux.HandleFunc("GET /api/media-sources/{id}/libraries", h.authenticated(h.listLibraries))
	mux.HandleFunc("PUT /api/media-sources/{id}/anime-libraries", h.authenticated(h.selectAnimeLibraries))
	mux.HandleFunc("PUT /api/media-sources/{id}/mirror-libraries", h.authenticated(h.selectMirrorLibraries))
	mux.HandleFunc("PUT /api/media-sources/{id}/mirror", h.authenticated(h.setMirrorDirection))
	mux.HandleFunc("GET /api/media-sources/{id}/webhook", h.authenticated(withSourceID(h.webhookAddress)))
	mux.HandleFunc("POST /api/media-sources/{id}/webhook", h.authenticated(withSourceID(h.replaceWebhookAddress)))
	mux.HandleFunc("DELETE /api/media-sources/{id}", h.authenticated(h.removeMediaSource))
	mux.HandleFunc("GET /api/plex/servers", h.authenticated(h.listDiscoveredServers))

	mux.HandleFunc("GET /auth/anilist/start", h.authenticated(h.startAniListAuthorisation))
	mux.HandleFunc("GET /auth/anilist/callback", h.authenticated(h.finishAniListAuthorisation))
	mux.HandleFunc("GET /api/trackers/anilist", h.authenticated(h.getAniListTracker))
	mux.HandleFunc("PUT /api/trackers/anilist", h.authenticated(h.linkAniListTracker))
	mux.HandleFunc("DELETE /api/trackers/anilist", h.authenticated(h.unlinkAniListTracker))

	mux.HandleFunc("GET /api/anime", h.authenticated(h.anime))
	mux.HandleFunc("POST /api/sync/apply", h.authenticated(h.applySync))
	mux.HandleFunc("GET /api/sync/activity", h.authenticated(h.streamActivity))
	mux.HandleFunc("GET /api/audit-records", h.authenticated(h.listAuditRecords))
	mux.HandleFunc("DELETE /api/maintenance/anilist-metadata", h.authenticated(h.clearAniListMetadata))
	mux.HandleFunc("DELETE /api/maintenance/sync-caches", h.authenticated(h.clearSyncCaches))
	mux.HandleFunc("POST /api/maintenance/mapping-dataset/refresh", h.authenticated(h.refreshMappingDataset))
	mux.HandleFunc("DELETE /api/sync/plan", h.authenticated(h.clearSyncPlan))
	mux.HandleFunc("POST /api/sync", h.authenticated(h.syncNow))
	mux.HandleFunc("GET /api/sync/plan", h.authenticated(h.storedPlan))

	mux.HandleFunc("GET /api/mirror/plan", h.authenticated(h.storedMirrorPlan))
	mux.HandleFunc("POST /api/mirror/plan", h.authenticated(h.makeMirrorPlan))
	mux.HandleFunc("GET /api/mirror/run", h.authenticated(h.activeMirror))
	mux.HandleFunc("POST /api/mirror/run", h.authenticated(h.mirrorNow))
	mux.HandleFunc("GET /api/mirror/last-run", h.authenticated(h.lastMirrorRun))
	mux.HandleFunc("GET /api/mirror/schedule", h.authenticated(h.scheduledMirror))
	mux.HandleFunc("PUT /api/mirror/schedule", h.authenticated(h.setScheduledMirror))
	mux.HandleFunc("GET /api/mirror/webhooks", h.authenticated(h.webhookMirror))
	mux.HandleFunc("PUT /api/mirror/webhooks", h.authenticated(h.setWebhookMirror))
	mux.HandleFunc("GET /api/mirror/webhooks/last-failure", h.authenticated(h.lastWebhookFailure))
	mux.HandleFunc("GET /api/mirror/records", h.authenticated(h.listMirrorRecords))

	mux.HandleFunc("GET /api/backups", h.authenticated(h.listBackups))
	mux.HandleFunc("POST /api/backups", h.authenticated(h.makeBackups))
	mux.HandleFunc("GET /api/backups/status", h.authenticated(h.backupStatus))
	mux.HandleFunc("GET /api/backups/daily", h.authenticated(h.dailyBackups))
	mux.HandleFunc("PUT /api/backups/daily", h.authenticated(h.setDailyBackups))
	mux.HandleFunc("GET /api/backups/{id}/file", h.authenticated(h.downloadBackup))
	mux.HandleFunc("POST /api/backups/file", h.authenticated(h.uploadBackup))
	mux.HandleFunc("DELETE /api/backups/{id}", h.authenticated(h.deleteBackup))

	mux.HandleFunc("GET /api/restore/plan", h.authenticated(h.storedRestorePlan))
	mux.HandleFunc("POST /api/restore/plan", h.authenticated(h.makeRestorePlan))
	mux.HandleFunc("POST /api/restore/plan/apply", h.authenticated(h.applyRestorePlan))
	mux.HandleFunc("GET /api/restore/run", h.authenticated(h.restoreRun))

	mux.HandleFunc("POST "+WebhookPath+"{secret}", h.receiveWebhook)

	mux.HandleFunc("GET /api/schedule", h.authenticated(h.getSchedule))
	mux.HandleFunc("PUT /api/schedule", h.authenticated(h.putSchedule))

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		if err := d.Database.Ping(r.Context()); err != nil {
			d.Logger.Error("health check failed", "error", err)
			writeError(w, http.StatusServiceUnavailable, codeDatabaseUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/", staticHandler(d.Assets))
	return logRequests(d.Logger, mux)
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
