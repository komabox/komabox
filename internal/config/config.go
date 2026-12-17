// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads static environment configuration and merges runtime overrides from SQLite.
package config

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
)

const (
	UncachedPolicyP2P    = "p2p"
	UncachedPolicyDebrid = "debrid"
	UncachedPolicyHide   = "hide"

	SortSeeders   = nyaa.SortSeeders
	SortLatest    = nyaa.SortLatest
	SortLeechers  = nyaa.SortLeechers
	SortDownloads = nyaa.SortCompleted

	SeriesAdminModeShow  = "show"
	SeriesAdminModeAdmin = "admin"
	SeriesAdminModeHide  = "hide"

	CategoryAllLiterature = nyaa.CategoryAllLiterature
	CategoryEnglish       = nyaa.CategoryEnglish
	CategoryNonEnglish    = nyaa.CategoryNonEnglish
	CategoryRaw           = nyaa.CategoryRaw

	defaultDebridCacheLimitBytes = 5 * 1024 * 1024 * 1024 // 5 GiB
	defaultLogViewerMaxMB        = 20
	defaultLogBufferMaxEntries   = 5000
	maxDurationSeconds           = math.MaxInt64 / int64(time.Second)
)

func secondsToDuration(sec int64) time.Duration {
	if sec <= 0 {
		return 0
	}
	if sec >= maxDurationSeconds {
		return time.Duration(maxDurationSeconds) * time.Second
	}
	return time.Duration(sec) * time.Second
}

// DebridServiceConfig holds persisted runtime configuration for a single debrid provider.
type DebridServiceConfig struct {
	ID          string            `json:"id"`
	Enabled     bool              `json:"enabled"`
	Credentials map[string]string `json:"credentials,omitempty"`
}

// Bootstrap holds environment-only configuration that is fixed for the lifetime of the process:
// listen address, storage paths, credentials, upstream endpoints, and logging sinks. Runtime
// settings saved from the dashboard never touch these fields.
type Bootstrap struct {
	Addr                  string
	DataDir               string
	DBPath                string
	TorrentDir            string
	RepoDir               string
	PublicURL             string
	AdminKey              string
	APIToken              string
	AllowPrivateIndexer   bool
	P2PDisabled           bool
	BrowserReaderDisabled bool
	AniListURL            string
	TorBoxURL             string
	UserAgent             string
	RequestTimeout        time.Duration
	LogColor              string
	LogSensitiveInfo      bool
	LogViewerMaxMB        int
	LogBufferMaxEntries   int
}

// Config is the effective server configuration: the immutable Bootstrap plus runtime settings
// that the dashboard can change and persist in SQLite (see Runtime).
type Config struct {
	Bootstrap

	NyaaURL               string
	DebridServices        []DebridServiceConfig
	DefaultUncachedPolicy string
	DefaultSort           string
	DefaultCategory       string
	StorageLimitBytes     int64
	DebridCacheLimitBytes int64
	P2PSeedRatio          float64
	P2PSeedMaxDuration    time.Duration
	P2PMaxUploadBps       int64
	P2PMaxDownloadBps     int64
	CacheBypass           bool
	HideUncachedTorrents  bool
	DedupReleases         bool
	HideChapters          bool
	SeriesAdminMode       string
	SetupCompleted        bool
	DeleteUncachedProbe   bool
	LogLevel              string
	LogFormat             string
}

type cacheBypassCtxKey struct{}

// WithCacheBypass returns a context flagged to bypass query, metadata, auto-mapping, and debrid caches.
func WithCacheBypass(ctx context.Context) context.Context {
	return context.WithValue(ctx, cacheBypassCtxKey{}, true)
}

// CacheBypassFromContext reports whether ctx requests bypassing read caches.
func CacheBypassFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(cacheBypassCtxKey{}).(bool)
	return v
}

// Load reads configuration from environment variables and applies defaults for any unset values.
// Dashboard settings persisted in SQLite are overlaid afterward by Runtime (taking precedence).
func Load() Config {
	dataDir := envOrDefault("KOMABOX_DATA_DIR", "./data")
	addr := ":4511"
	if port := strings.TrimSpace(os.Getenv("KOMABOX_PORT")); port != "" {
		if strings.Contains(port, ":") {
			addr = port
		} else {
			addr = ":" + port
		}
	}

	nyaaURL := strings.TrimRight(strings.TrimSpace(os.Getenv("KOMABOX_NYAA_URL")), "/")

	return Config{
		Bootstrap: Bootstrap{
			Addr:                  addr,
			DataDir:               dataDir,
			DBPath:                envOrDefault("KOMABOX_DB_PATH", filepath.Join(dataDir, "komabox.db")),
			TorrentDir:            envOrDefault("KOMABOX_TORRENT_DIR", "./torrents"),
			RepoDir:               envOrDefault("KOMABOX_REPO_DIR", "./repo"),
			PublicURL:             strings.TrimRight(strings.TrimSpace(os.Getenv("KOMABOX_PUBLIC_URL")), "/"),
			AdminKey:              strings.TrimSpace(os.Getenv("KOMABOX_ADMIN_KEY")),
			APIToken:              strings.TrimSpace(os.Getenv("KOMABOX_ACCESS_TOKEN")),
			AllowPrivateIndexer:   envBool("KOMABOX_ALLOW_PRIVATE_INDEXER", false),
			P2PDisabled:           envBool("KOMABOX_P2P_DISABLED", false),
			BrowserReaderDisabled: envBool("KOMABOX_BROWSER_READER_DISABLED", false),
			AniListURL:            "https://graphql.anilist.co",
			TorBoxURL:             "https://api.torbox.app",
			UserAgent:             "komabox/0.1",
			RequestTimeout:        30 * time.Second,
			LogColor:              envOrDefault("KOMABOX_LOG_COLOR", "auto"),
			LogSensitiveInfo:      envBool("KOMABOX_LOG_SENSITIVE_INFO", false),
			LogViewerMaxMB:        envNonNegativeInt("KOMABOX_LOG_VIEWER_MAX_MB", defaultLogViewerMaxMB),
			LogBufferMaxEntries:   envPositiveInt("KOMABOX_LOG_BUFFER_MAX_ENTRIES", defaultLogBufferMaxEntries),
		},
		NyaaURL:               nyaaURL,
		DebridServices:        loadEnvDebridServices(),
		DefaultUncachedPolicy: NormalizeUncachedPolicy(envOrDefault("KOMABOX_DEFAULT_UNCACHED_POLICY", UncachedPolicyP2P)),
		DefaultSort:           NormalizeSort(envOrDefault("KOMABOX_DEFAULT_SORT", SortSeeders)),
		DefaultCategory:       NormalizeCategory(envOrDefault("KOMABOX_DEFAULT_CATEGORY", CategoryEnglish)),
		StorageLimitBytes:     envByteSize("KOMABOX_STORAGE_LIMIT_BYTES", 0),
		DebridCacheLimitBytes: envByteSize("KOMABOX_DEBRID_CACHE_LIMIT_BYTES", defaultDebridCacheLimitBytes),
		P2PSeedRatio:          envNonNegativeFloat("KOMABOX_P2P_SEED_RATIO", 1.0),
		P2PSeedMaxDuration:    secondsToDuration(envNonNegativeInt64("KOMABOX_P2P_SEED_MAX_DURATION_SEC", int64((24 * time.Hour).Seconds()))),
		P2PMaxUploadBps:       envByteSize("KOMABOX_P2P_MAX_UPLOAD_BPS", 0),
		P2PMaxDownloadBps:     envByteSize("KOMABOX_P2P_MAX_DOWNLOAD_BPS", 0),
		CacheBypass:           envBool("KOMABOX_CACHE_BYPASS", false),
		HideUncachedTorrents:  envBool("KOMABOX_HIDE_UNCACHED_TORRENTS", true),
		DedupReleases:         envBool("KOMABOX_DEDUP_RELEASES", envBool("KOMABOX_DEDUP_VOLUMES", true)),
		HideChapters:          envBool("KOMABOX_HIDE_CHAPTERS", true),
		SeriesAdminMode:       NormalizeSeriesAdminMode(envOrDefault("KOMABOX_SERIES_ADMIN_MODE", SeriesAdminModeShow)),
		SetupCompleted:        nyaaURL != "",
		DeleteUncachedProbe:   envBool("KOMABOX_DELETE_UNCACHED_PROBE", true),
		LogLevel:              logging.NormalizeLevel(os.Getenv("KOMABOX_LOG_LEVEL")),
		LogFormat:             logging.NormalizeFormat(os.Getenv("KOMABOX_LOG_FORMAT")),
	}
}

var envDebridProviders = []struct {
	id     string
	envKey string
}{
	{id: "torbox", envKey: "KOMABOX_TORBOX_API_KEY"},
	{id: "premiumize", envKey: "KOMABOX_PREMIUMIZE_API_KEY"},
	{id: "realdebrid", envKey: "KOMABOX_REALDEBRID_API_KEY"},
	{id: "alldebrid", envKey: "KOMABOX_ALLDEBRID_API_KEY"},
	{id: "debridlink", envKey: "KOMABOX_DEBRIDLINK_API_KEY"},
}

// DefaultDebridProviderOrder returns the default provider priority order.
func DefaultDebridProviderOrder() []string {
	out := make([]string, 0, len(envDebridProviders))
	for _, provider := range envDebridProviders {
		out = append(out, provider.id)
	}
	return out
}

func loadEnvDebridServices() []DebridServiceConfig {
	keys := make(map[string]string, len(envDebridProviders))
	for _, provider := range envDebridProviders {
		keys[provider.id] = strings.TrimSpace(os.Getenv(provider.envKey))
	}

	var order []string
	seen := make(map[string]struct{}, len(envDebridProviders))
	if rawOrder := strings.TrimSpace(os.Getenv("KOMABOX_DEBRID_ORDER")); rawOrder != "" {
		for _, part := range strings.Split(rawOrder, ",") {
			id := strings.ToLower(strings.TrimSpace(part))
			if _, known := keys[id]; !known {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			order = append(order, id)
		}
	}
	for _, provider := range envDebridProviders {
		if _, dup := seen[provider.id]; !dup {
			seen[provider.id] = struct{}{}
			order = append(order, provider.id)
		}
	}

	var services []DebridServiceConfig
	for _, id := range order {
		if key := keys[id]; key != "" {
			services = append(services, DebridServiceConfig{
				ID:          id,
				Enabled:     true,
				Credentials: map[string]string{"apiKey": key},
			})
		}
	}
	return services
}

// EffectiveUncachedPolicy returns the active uncached policy, automatically clamping away
// from "p2p" to "debrid" when KOMABOX_P2P_DISABLED=true.
func (c Config) EffectiveUncachedPolicy() string {
	policy := NormalizeUncachedPolicy(c.DefaultUncachedPolicy)
	if c.P2PDisabled && policy == UncachedPolicyP2P {
		return UncachedPolicyDebrid
	}
	return policy
}

// DebridCacheDir returns the internal directory under DataDir used for temporary Debrid archive caching.
func (c Config) DebridCacheDir() string {
	base := strings.TrimSpace(c.DataDir)
	if base == "" {
		base = "./data"
	}
	return filepath.Join(base, "debrid")
}

// LogsDir returns the internal directory under DataDir used for rolling structured viewer logs.
func (c Config) LogsDir() string {
	base := strings.TrimSpace(c.DataDir)
	if base == "" {
		base = "./data"
	}
	return filepath.Join(base, "logs")
}

// SensitiveSecrets returns configured tokens and provider credentials that should be redacted from logs.
func (c Config) SensitiveSecrets() []string {
	var out []string
	if s := strings.TrimSpace(c.AdminKey); s != "" {
		out = append(out, s)
	}
	if s := strings.TrimSpace(c.APIToken); s != "" {
		out = append(out, s)
	}
	for _, svc := range c.DebridServices {
		for _, v := range svc.Credentials {
			if s := strings.TrimSpace(v); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// NormalizeUncachedPolicy canonicalizes uncached torrent policies, defaulting invalid values to "p2p".
func NormalizeUncachedPolicy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case UncachedPolicyDebrid:
		return UncachedPolicyDebrid
	case UncachedPolicyHide:
		return UncachedPolicyHide
	default:
		return UncachedPolicyP2P
	}
}

// ClampUncachedPolicy ensures a client-supplied policy override can only make the server's
// effective policy stricter (p2p -> debrid -> hide), never more permissive.
func ClampUncachedPolicy(serverPolicy, requested string) string {
	srv := NormalizeUncachedPolicy(serverPolicy)
	trimmed := strings.TrimSpace(requested)
	if trimmed == "" || strings.EqualFold(trimmed, "default") {
		return srv
	}
	req := NormalizeUncachedPolicy(trimmed)
	if uncachedPolicyRank(req) > uncachedPolicyRank(srv) {
		return req
	}
	return srv
}

func uncachedPolicyRank(policy string) int {
	switch policy {
	case UncachedPolicyHide:
		return 2
	case UncachedPolicyDebrid:
		return 1
	default:
		return 0
	}
}

// NormalizeSort canonicalizes the default browse/search sort order (see nyaa.NormalizeSort).
func NormalizeSort(raw string) string { return nyaa.NormalizeSort(raw) }

// NormalizeCategory canonicalizes the default Nyaa literature category (see nyaa.NormalizeCategory).
func NormalizeCategory(raw string) string { return nyaa.NormalizeCategory(raw) }

// NormalizeSeriesAdminMode canonicalizes the user series page admin link mode, defaulting invalid values to "show".
func NormalizeSeriesAdminMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SeriesAdminModeAdmin:
		return SeriesAdminModeAdmin
	case SeriesAdminModeHide:
		return SeriesAdminModeHide
	default:
		return SeriesAdminModeShow
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch raw {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envNonNegativeInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return fallback
	}
	return v
}

func envPositiveInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		return fallback
	}
	return v
}

func envNonNegativeInt64(key string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return fallback
	}
	return v
}

func envNonNegativeFloat(key string, fallback float64) float64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 {
		return fallback
	}
	return v
}

// envByteSize parses a non-negative byte count from an environment variable, supporting both raw
// integer bytes (e.g. "5368709120") and human-readable units (e.g. "5GiB", "10GB", "500MiB", "2MB").
func envByteSize(key string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if n < 0 {
			return fallback
		}
		return n
	}
	lower := strings.ToLower(strings.ReplaceAll(raw, " ", ""))
	suffixes := []struct {
		unit string
		mult float64
	}{
		{"tib", 1024 * 1024 * 1024 * 1024},
		{"gib", 1024 * 1024 * 1024},
		{"mib", 1024 * 1024},
		{"kib", 1024},
		{"tb", 1000 * 1000 * 1000 * 1000},
		{"gb", 1000 * 1000 * 1000},
		{"mb", 1000 * 1000},
		{"kb", 1000},
		{"b", 1},
	}
	for _, s := range suffixes {
		if strings.HasSuffix(lower, s.unit) {
			numStr := strings.TrimSpace(strings.TrimSuffix(lower, s.unit))
			val, err := strconv.ParseFloat(numStr, 64)
			if err != nil || val < 0 {
				return fallback
			}
			return int64(val * s.mult)
		}
	}
	return fallback
}
