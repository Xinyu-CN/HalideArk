// Package config loads HalideArk runtime settings from environment variables.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime setting used by the backend.
type Config struct {
	HTTPAddr                string
	DatabaseURL             string
	DBMaxConns              int32
	AdminUsername           string
	AdminPassword           string
	JWTSecret               string
	JWTSecretGenerated      bool
	JWTAccessTTL            time.Duration
	JWTRefreshTTL           time.Duration
	LocalStorageRoot        string
	DerivativeCacheDir      string
	ShareLRUDir             string
	ShareLRUMaxBytes        int64
	SchemaSQLPath           string
	ScrubLightInterval      time.Duration
	PublicCORSOrigins       []string
	CookieSecure            bool
	AllowOriginalPresignTTL time.Duration
	UploadTmpDir            string
	ReplicationConcurrency  int
	ReplicationQueueSize    int
	TrustProxyHeaders       bool
	TrustedProxies          []string
	MaxUploadBytes          int64
	MaxSessionTotalBytes    int64
	ShareUnlockTTL          time.Duration
	LoginRateLimit          int
	LoginRateWindow         time.Duration
	ShareUnlockRateLimit    int
	ShareUnlockRateWindow   time.Duration
	AgentAPIToken           string
}

// Default values for optional settings.
const (
	DefaultHTTPAddr         = ":8080"
	DefaultDatabaseURL      = "postgres://postgres:postgres@localhost:5432/halideark?sslmode=disable"
	DefaultAdminUsername    = "admin"
	DefaultLocalRoot        = "./data/storage/local-primary"
	DefaultDerivativeDir    = "./data/cache/derivatives"
	DefaultShareLRUDir      = "./data/cache/share-lru"
	DefaultShareLRUMaxBytes = int64(2147483648)
	DefaultSchemaSQLPath    = "../contracts/schema.sql"
	DefaultUploadTmpDir     = "./data/tmp"
	DefaultMaxUploadBytes   = int64(512 << 20)
	DefaultMaxSessionBytes  = int64(32 << 30)
)

// Load reads configuration from the process environment.
func Load() (*Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom reads configuration through an arbitrary lookup function.
func LoadFrom(get func(string) string) (*Config, error) {
	str := func(key, def string) string {
		if v := strings.TrimSpace(get(key)); v != "" {
			return v
		}
		return def
	}
	var errs []error
	dur := func(key string, def time.Duration) time.Duration {
		raw := strings.TrimSpace(get(key))
		if raw == "" {
			return def
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive duration", key))
			return def
		}
		return d
	}
	integer := func(key string, def int64) int64 {
		raw := strings.TrimSpace(get(key))
		if raw == "" {
			return def
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("%s must be a positive integer", key))
			return def
		}
		return n
	}
	boolean := func(key string, def bool) bool {
		raw := strings.TrimSpace(get(key))
		if raw == "" {
			return def
		}
		b, err := strconv.ParseBool(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be a boolean", key))
			return def
		}
		return b
	}

	cfg := &Config{
		HTTPAddr:                str("HTTP_ADDR", DefaultHTTPAddr),
		DatabaseURL:             str("DATABASE_URL", DefaultDatabaseURL),
		DBMaxConns:              int32(integer("DB_MAX_CONNS", 20)),
		AdminUsername:           str("ADMIN_USERNAME", DefaultAdminUsername),
		AdminPassword:           get("ADMIN_PASSWORD"),
		JWTSecret:               get("JWT_SECRET"),
		JWTAccessTTL:            dur("JWT_ACCESS_TTL", 15*time.Minute),
		JWTRefreshTTL:           dur("JWT_REFRESH_TTL", 168*time.Hour),
		LocalStorageRoot:        str("LOCAL_STORAGE_ROOT", DefaultLocalRoot),
		DerivativeCacheDir:      str("DERIVATIVE_CACHE_DIR", DefaultDerivativeDir),
		ShareLRUDir:             str("SHARE_LRU_DIR", DefaultShareLRUDir),
		ShareLRUMaxBytes:        integer("SHARE_LRU_MAX_BYTES", DefaultShareLRUMaxBytes),
		SchemaSQLPath:           str("SCHEMA_SQL_PATH", DefaultSchemaSQLPath),
		ScrubLightInterval:      dur("SCRUB_LIGHT_INTERVAL", 6*time.Hour),
		CookieSecure:            boolean("COOKIE_SECURE", false),
		AllowOriginalPresignTTL: dur("ALLOW_ORIGINAL_PRESIGN_TTL", 10*time.Minute),
		UploadTmpDir:            str("UPLOAD_TMP_DIR", DefaultUploadTmpDir),
		ReplicationConcurrency:  int(integer("REPLICATION_CONCURRENCY", 4)),
		ReplicationQueueSize:    int(integer("REPLICATION_QUEUE_SIZE", 1024)),
		TrustProxyHeaders:       boolean("TRUST_PROXY_HEADERS", false),
		MaxUploadBytes:          integer("MAX_UPLOAD_BYTES", DefaultMaxUploadBytes),
		MaxSessionTotalBytes:    integer("MAX_SESSION_TOTAL_BYTES", DefaultMaxSessionBytes),
		ShareUnlockTTL:          dur("SHARE_UNLOCK_TTL", 12*time.Hour),
		LoginRateLimit:          int(integer("LOGIN_RATE_LIMIT", 10)),
		LoginRateWindow:         dur("LOGIN_RATE_WINDOW", 10*time.Minute),
		ShareUnlockRateLimit:    int(integer("SHARE_UNLOCK_RATE_LIMIT", 10)),
		ShareUnlockRateWindow:   dur("SHARE_UNLOCK_RATE_WINDOW", 10*time.Minute),
		AgentAPIToken:           strings.TrimSpace(get("AGENT_API_TOKEN")),
	}
	for _, origin := range strings.Split(get("PUBLIC_CORS_ORIGINS"), ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			cfg.PublicCORSOrigins = append(cfg.PublicCORSOrigins, origin)
		}
	}
	for _, proxy := range strings.Split(get("TRUSTED_PROXIES"), ",") {
		if proxy = strings.TrimSpace(proxy); proxy != "" {
			cfg.TrustedProxies = append(cfg.TrustedProxies, proxy)
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	if cfg.JWTSecret == "" {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return nil, fmt.Errorf("generate jwt secret: %w", err)
		}
		cfg.JWTSecret = hex.EncodeToString(buf)
		cfg.JWTSecretGenerated = true
	}
	return cfg, nil
}

// Validate checks settings that are required to start the server.
func (c *Config) Validate() error {
	var errs []error
	if len(c.JWTSecret) < 16 {
		errs = append(errs, errors.New("JWT_SECRET must be at least 16 characters"))
	}
	if strings.TrimSpace(c.DatabaseURL) == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	return errors.Join(errs...)
}
