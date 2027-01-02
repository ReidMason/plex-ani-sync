package config

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	_ "time/tzdata" // zones must resolve in minimal container images

	"github.com/ReidMason/plex-ani-sync/internal/secretbox"
)

type Config struct {
	DatabaseURL      string
	PublicBaseURL    string
	OIDCIssuerURL    string
	OIDCClientID     string
	OIDCClientSecret string
	EncryptionKey    []byte
	// AniListClientID and AniListClientSecret are either both set, enabling AniList authorisation, or both empty.
	AniListClientID     string
	AniListClientSecret string
	// AniListRequestsPerMinute caps requests to AniList; it defaults to 30, well below AniList's documented limit.
	AniListRequestsPerMinute int
	// ScheduleTimezone is the IANA zone whose midnight starts each Scheduled Sync day; it defaults to UTC.
	ScheduleTimezone string
}

const (
	DefaultAniListRequestsPerMinute = 30
	DefaultScheduleTimezone         = "UTC"
)

// Load reads configuration through getenv and names every missing variable, or the first invalid one.
func Load(getenv func(string) string) (Config, error) {
	var cfg Config
	fields := []struct {
		name string
		dst  *string
	}{
		{"DATABASE_URL", &cfg.DatabaseURL},
		{"PUBLIC_BASE_URL", &cfg.PublicBaseURL},
		{"OIDC_ISSUER_URL", &cfg.OIDCIssuerURL},
		{"OIDC_CLIENT_ID", &cfg.OIDCClientID},
		{"OIDC_CLIENT_SECRET", &cfg.OIDCClientSecret},
	}
	encodedKey := getenv("APP_ENCRYPTION_KEY")
	var missing []string
	for _, f := range fields {
		v := getenv(f.name)
		if v == "" {
			missing = append(missing, f.name)
		}
		*f.dst = v
	}
	if encodedKey == "" {
		missing = append(missing, "APP_ENCRYPTION_KEY")
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing required environment variables: %s (see README)", strings.Join(missing, ", "))
	}
	u, err := url.Parse(cfg.PublicBaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return Config{}, fmt.Errorf("PUBLIC_BASE_URL must be an absolute URL (see README)")
	}
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(key) != secretbox.KeySize {
		return Config{}, fmt.Errorf("APP_ENCRYPTION_KEY must be %d random bytes encoded as base64, e.g. from `openssl rand -base64 32` (see README)", secretbox.KeySize)
	}
	cfg.EncryptionKey = key
	cfg.AniListClientID = getenv("ANILIST_CLIENT_ID")
	cfg.AniListClientSecret = getenv("ANILIST_CLIENT_SECRET")
	if (cfg.AniListClientID == "") != (cfg.AniListClientSecret == "") {
		missing := "ANILIST_CLIENT_SECRET"
		if cfg.AniListClientID == "" {
			missing = "ANILIST_CLIENT_ID"
		}
		return Config{}, fmt.Errorf("%s is missing: ANILIST_CLIENT_ID and ANILIST_CLIENT_SECRET must be set together (see README)", missing)
	}
	cfg.AniListRequestsPerMinute = DefaultAniListRequestsPerMinute
	if v := getenv("ANILIST_REQUESTS_PER_MINUTE"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return Config{}, fmt.Errorf("ANILIST_REQUESTS_PER_MINUTE must be a positive whole number (see README)")
		}
		cfg.AniListRequestsPerMinute = n
	}
	cfg.ScheduleTimezone = DefaultScheduleTimezone
	if v := getenv("SCHEDULE_TIMEZONE"); v != "" {
		if _, err := time.LoadLocation(v); err != nil {
			return Config{}, fmt.Errorf("SCHEDULE_TIMEZONE must be an IANA timezone such as Europe/London (see README)")
		}
		cfg.ScheduleTimezone = v
	}
	return cfg, nil
}

func (c Config) AniListAuthorisationAvailable() bool {
	return c.AniListClientID != ""
}

func (c Config) RedirectURI() string {
	return c.PublicURL("/auth/callback")
}

func (c Config) AniListRedirectURI() string {
	return c.PublicURL("/auth/anilist/callback")
}

// PublicURL is where a path of this app is reached from outside.
func (c Config) PublicURL(path string) string {
	return strings.TrimRight(c.PublicBaseURL, "/") + path
}
