// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package config loads static environment configuration and merges runtime overrides from SQLite.
package config

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/logging"
)

const (
	UncachedPolicyP2P    = "p2p"
	UncachedPolicyDebrid = "debrid"
	UncachedPolicyHide   = "hide"

	SortSeeders   = "seeders"
	SortLatest    = "id"
	SortLeechers  = "leechers"
	SortDownloads = "downloads"

	SeriesAdminModeShow  = "show"
	SeriesAdminModeAdmin = "admin"
	SeriesAdminModeHide  = "hide"

	CategoryAllLiterature = "3_0"
	CategoryEnglish       = "3_1"
	CategoryNonEnglish    = "3_2"
	CategoryRaw           = "3_3"

	defaultDebridCacheLimitBytes = 5 * 1024 * 1024 * 1024 // 5 GiB
	defaultLogViewerMaxMB        = 20
	defaultLogBufferMaxEntries   = 5000
)

// DebridServiceConfig holds persisted runtime configuration for a single debrid provider.
type DebridServiceConfig struct {
	ID          string            `json:"id"`
	Enabled     bool              `json:"enabled"`
	Credentials map[string]string `json:"credentials,omitempty"`
}

// Config holds server, upstream provider, and P2P/Debrid runtime settings.
type Config struct {
	Addr                  string
	DataDir               string
	DBPath                string
	TorrentDir            string
	RepoDir               string
	ExtensionDefaultURL   string
	AdminKey              string
	APIToken              string
	AllowPrivateIndexer   bool
	P2PDisabled           bool
	NyaaURL               string
	AniListURL            string
	TorBoxURL             string
	TorBoxAPIKey          string
	TorBoxEnabled         bool
	DebridServices        []DebridServiceConfig
	UserAgent             string
	RequestTimeout        time.Duration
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
	LogColor              string
	LogSensitiveInfo      bool
	LogViewerMaxMB        int
	LogBufferMaxEntries   int
}

// RuntimeOverrides defines mutable configuration values stored in SQLite settings.
type RuntimeOverrides struct {
	NyaaURL               *string  `json:"nyaaUrl,omitempty"`
	TorBoxAPIKey          *string  `json:"torboxApiKey,omitempty"`
	TorBoxEnabled         *bool    `json:"torboxEnabled,omitempty"`
	DefaultUncachedPolicy *string  `json:"defaultUncachedPolicy,omitempty"`
	DefaultSort           *string  `json:"defaultSort,omitempty"`
	DefaultCategory       *string  `json:"defaultCategory,omitempty"`
	StorageLimitBytes     *int64   `json:"storageLimitBytes,omitempty"`
	DebridCacheLimitBytes *int64   `json:"debridCacheLimitBytes,omitempty"`
	P2PSeedRatio          *float64 `json:"p2pSeedRatio,omitempty"`
	P2PSeedMaxDurationSec *int64   `json:"p2pSeedMaxDurationSec,omitempty"`
	P2PMaxUploadBps       *int64   `json:"p2pMaxUploadBps,omitempty"`
	P2PMaxDownloadBps     *int64   `json:"p2pMaxDownloadBps,omitempty"`
	CacheBypass           *bool    `json:"cacheBypass,omitempty"`
	HideUncachedTorrents  *bool    `json:"hideUncachedTorrents,omitempty"`
	DedupReleases         *bool    `json:"dedupReleases,omitempty"`
	DedupVolumes          *bool    `json:"dedupVolumes,omitempty"`
	HideChapters          *bool    `json:"hideChapters,omitempty"`
	SeriesAdminMode       *string  `json:"seriesAdminMode,omitempty"`
	SetupCompleted        *bool    `json:"setupCompleted,omitempty"`
	DeleteUncachedProbe   *bool    `json:"deleteUncachedProbe,omitempty"`
	LogLevel              *string  `json:"logLevel,omitempty"`
	LogFormat             *string  `json:"logFormat,omitempty"`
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
// Dashboard settings persisted in SQLite are overlaid afterward via ApplySettings (taking precedence).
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
	debridServices, torboxKey := loadEnvDebridServices()

	return Config{
		Addr:                  addr,
		DataDir:               dataDir,
		DBPath:                envOrDefault("KOMABOX_DB_PATH", filepath.Join(dataDir, "komabox.db")),
		TorrentDir:            envOrDefault("KOMABOX_TORRENT_DIR", "./torrents"),
		RepoDir:               envOrDefault("KOMABOX_REPO_DIR", "./repo"),
		ExtensionDefaultURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("EXTENSION_DEFAULT_URL")), "/"),
		AdminKey:              strings.TrimSpace(os.Getenv("KOMABOX_ADMIN_KEY")),
		APIToken:              strings.TrimSpace(os.Getenv("KOMABOX_ACCESS_TOKEN")),
		AllowPrivateIndexer:   envBool("KOMABOX_ALLOW_PRIVATE_INDEXER", false),
		P2PDisabled:           envBool("KOMABOX_P2P_DISABLED", false),
		NyaaURL:               nyaaURL,
		AniListURL:            "https://graphql.anilist.co",
		TorBoxURL:             "https://api.torbox.app",
		TorBoxAPIKey:          torboxKey,
		TorBoxEnabled:         true,
		DebridServices:        debridServices,
		UserAgent:             "komabox/0.1",
		RequestTimeout:        30 * time.Second,
		DefaultUncachedPolicy: NormalizeUncachedPolicy(envOrDefault("KOMABOX_DEFAULT_UNCACHED_POLICY", UncachedPolicyP2P)),
		DefaultSort:           NormalizeSort(envOrDefault("KOMABOX_DEFAULT_SORT", SortSeeders)),
		DefaultCategory:       NormalizeCategory(envOrDefault("KOMABOX_DEFAULT_CATEGORY", CategoryEnglish)),
		StorageLimitBytes:     envByteSize("KOMABOX_STORAGE_LIMIT_BYTES", 0),
		DebridCacheLimitBytes: envByteSize("KOMABOX_DEBRID_CACHE_LIMIT_BYTES", defaultDebridCacheLimitBytes),
		P2PSeedRatio:          envNonNegativeFloat("KOMABOX_P2P_SEED_RATIO", 1.0),
		P2PSeedMaxDuration:    time.Duration(envNonNegativeInt64("KOMABOX_P2P_SEED_MAX_DURATION_SEC", int64((24*time.Hour).Seconds()))) * time.Second,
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
		LogColor:              envOrDefault("KOMABOX_LOG_COLOR", "auto"),
		LogSensitiveInfo:      envBool("KOMABOX_LOG_SENSITIVE_INFO", false),
		LogViewerMaxMB:        envNonNegativeInt("KOMABOX_LOG_VIEWER_MAX_MB", defaultLogViewerMaxMB),
		LogBufferMaxEntries:   envPositiveInt("KOMABOX_LOG_BUFFER_MAX_ENTRIES", defaultLogBufferMaxEntries),
	}
}

var defaultDebridOrder = []string{"torbox", "premiumize", "realdebrid", "alldebrid", "debridlink"}

func loadEnvDebridServices() ([]DebridServiceConfig, string) {
	keys := map[string]string{
		"torbox":     strings.TrimSpace(os.Getenv("KOMABOX_TORBOX_API_KEY")),
		"premiumize": strings.TrimSpace(os.Getenv("KOMABOX_PREMIUMIZE_API_KEY")),
		"realdebrid": strings.TrimSpace(os.Getenv("KOMABOX_REALDEBRID_API_KEY")),
		"alldebrid":  strings.TrimSpace(os.Getenv("KOMABOX_ALLDEBRID_API_KEY")),
		"debridlink": strings.TrimSpace(os.Getenv("KOMABOX_DEBRIDLINK_API_KEY")),
	}

	var order []string
	seen := make(map[string]struct{}, len(defaultDebridOrder))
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
	for _, id := range defaultDebridOrder {
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			order = append(order, id)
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
	return services, keys["torbox"]
}

// ActiveTorBoxAPIKey returns the TorBox API key only when TorBox is enabled.
func (c Config) ActiveTorBoxAPIKey() string {
	if svc, ok := c.DebridService("torbox"); ok {
		if !svc.Enabled {
			return ""
		}
		return strings.TrimSpace(svc.Credentials["apiKey"])
	}
	if !c.TorBoxEnabled {
		return ""
	}
	return c.TorBoxAPIKey
}

// DebridService looks up a configured debrid service by provider ID (case-insensitive).
func (c Config) DebridService(id string) (DebridServiceConfig, bool) {
	target := strings.ToLower(strings.TrimSpace(id))
	for _, svc := range c.DebridServices {
		if strings.ToLower(strings.TrimSpace(svc.ID)) == target {
			return svc, true
		}
	}
	return DebridServiceConfig{}, false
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
	if s := strings.TrimSpace(c.TorBoxAPIKey); s != "" {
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

// ApplySettings overlays JSON values loaded from the SQLite settings table onto Config.
func (c Config) ApplySettings(settings map[string]json.RawMessage) Config {
	if len(settings) == 0 {
		return c
	}
	if v, ok := decodeSetting[string](settings, "nyaa_url"); ok && strings.TrimSpace(v) != "" {
		c.NyaaURL = strings.TrimRight(strings.TrimSpace(v), "/")
	}
	if v, ok := decodeSetting[string](settings, "torbox_api_key"); ok {
		c.TorBoxAPIKey = strings.TrimSpace(v)
	}
	if v, ok := decodeSetting[bool](settings, "torbox_enabled"); ok {
		c.TorBoxEnabled = v
	}
	if v, ok := decodeSetting[[]DebridServiceConfig](settings, "debrid_services"); ok {
		normalized := make([]DebridServiceConfig, 0, len(v))
		seen := make(map[string]struct{}, len(v))
		for _, svc := range v {
			id := strings.ToLower(strings.TrimSpace(svc.ID))
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			creds := make(map[string]string, len(svc.Credentials))
			for ck, cv := range svc.Credentials {
				if trimmed := strings.TrimSpace(cv); trimmed != "" {
					creds[ck] = trimmed
				}
			}
			normalized = append(normalized, DebridServiceConfig{
				ID:          id,
				Enabled:     svc.Enabled,
				Credentials: creds,
			})
		}
		c.DebridServices = normalized
		if tb, exists := c.DebridService("torbox"); exists {
			c.TorBoxAPIKey = strings.TrimSpace(tb.Credentials["apiKey"])
			c.TorBoxEnabled = tb.Enabled
		}
	} else if len(c.DebridServices) == 0 && (c.TorBoxAPIKey != "" || !c.TorBoxEnabled) {
		creds := map[string]string{}
		if c.TorBoxAPIKey != "" {
			creds["apiKey"] = c.TorBoxAPIKey
		}
		c.DebridServices = []DebridServiceConfig{{
			ID:          "torbox",
			Enabled:     c.TorBoxEnabled,
			Credentials: creds,
		}}
	}
	if v, ok := decodeSetting[string](settings, "default_uncached_policy"); ok && v != "" {
		c.DefaultUncachedPolicy = NormalizeUncachedPolicy(v)
	}
	if v, ok := decodeSetting[string](settings, "default_sort"); ok && v != "" {
		c.DefaultSort = NormalizeSort(v)
	}
	if v, ok := decodeSetting[string](settings, "default_category"); ok && v != "" {
		c.DefaultCategory = NormalizeCategory(v)
	}
	if v, ok := decodeSetting[int64](settings, "storage_limit_bytes"); ok && v >= 0 {
		c.StorageLimitBytes = v
	}
	if v, ok := decodeSetting[int64](settings, "debrid_cache_limit_bytes"); ok && v >= 0 {
		c.DebridCacheLimitBytes = v
	}
	if v, ok := decodeSetting[float64](settings, "p2p_seed_ratio"); ok && v >= 0 {
		c.P2PSeedRatio = v
	}
	if v, ok := decodeSetting[int64](settings, "p2p_seed_max_duration_sec"); ok && v >= 0 {
		c.P2PSeedMaxDuration = time.Duration(v) * time.Second
	}
	if v, ok := decodeSetting[int64](settings, "p2p_max_upload_bps"); ok && v >= 0 {
		c.P2PMaxUploadBps = v
	}
	if v, ok := decodeSetting[int64](settings, "p2p_max_download_bps"); ok && v >= 0 {
		c.P2PMaxDownloadBps = v
	}
	if v, ok := decodeSetting[bool](settings, "cache_bypass"); ok {
		c.CacheBypass = v
	}
	if v, ok := decodeSetting[bool](settings, "hide_uncached_torrents"); ok {
		c.HideUncachedTorrents = v
	}
	if v, ok := decodeSetting[bool](settings, "dedup_volumes"); ok {
		c.DedupReleases = v
	}
	if v, ok := decodeSetting[bool](settings, "dedup_releases"); ok {
		c.DedupReleases = v
	}
	if v, ok := decodeSetting[bool](settings, "hide_chapters"); ok {
		c.HideChapters = v
	}
	if v, ok := decodeSetting[string](settings, "series_admin_mode"); ok && v != "" {
		c.SeriesAdminMode = NormalizeSeriesAdminMode(v)
	}
	if v, ok := decodeSetting[bool](settings, "setup_completed"); ok {
		c.SetupCompleted = v
	} else if c.NyaaURL != "" {
		// Existing installations with a configured indexer URL are treated as already set up.
		c.SetupCompleted = true
	}
	if v, ok := decodeSetting[bool](settings, "delete_uncached_probe"); ok {
		c.DeleteUncachedProbe = v
	}
	if v, ok := decodeSetting[string](settings, "log_level"); ok && strings.TrimSpace(v) != "" {
		c.LogLevel = logging.NormalizeLevel(v)
	}
	if v, ok := decodeSetting[string](settings, "log_format"); ok && strings.TrimSpace(v) != "" {
		c.LogFormat = logging.NormalizeFormat(v)
	}
	return c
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

// NormalizeSort canonicalizes the default browse/search sort order, defaulting invalid values to "seeders".
func NormalizeSort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SortLatest, "latest", "date":
		return SortLatest
	case SortLeechers:
		return SortLeechers
	case SortDownloads, "completed":
		return SortDownloads
	default:
		return SortSeeders
	}
}

// NormalizeCategory canonicalizes the default Nyaa literature category, defaulting invalid values to "3_1" (English).
func NormalizeCategory(raw string) string {
	switch strings.TrimSpace(raw) {
	case CategoryAllLiterature, CategoryEnglish, CategoryNonEnglish, CategoryRaw:
		return strings.TrimSpace(raw)
	default:
		return CategoryEnglish
	}
}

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

func decodeSetting[T any](settings map[string]json.RawMessage, key string) (T, bool) {
	var zero T
	raw, exists := settings[key]
	if !exists || len(raw) == 0 {
		return zero, false
	}
	var val T
	if err := json.Unmarshal(raw, &val); err != nil {
		return zero, false
	}
	return val, true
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
