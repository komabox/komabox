// Package config loads static environment configuration and merges runtime overrides from SQLite.
package config

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	UncachedPolicyP2P    = "p2p"
	UncachedPolicyDebrid = "debrid"
	UncachedPolicyHide   = "hide"

	BrowseOrderSeeders = "seeders"
	BrowseOrderLatest  = "latest"

	CategoryAllLiterature = "3_0"
	CategoryEnglish       = "3_1"
	CategoryNonEnglish    = "3_2"
	CategoryRaw           = "3_3"

	StorageTierCache     = "cache"
	StorageTierPermanent = "permanent"

	defaultP2PQuotaBytes = 20 * 1024 * 1024 * 1024 // 20 GiB
)

// Config holds server, upstream provider, and P2P/Debrid runtime settings.
type Config struct {
	Addr                     string
	DataDir                  string
	DBPath                   string
	TorrentDir               string
	PermanentStorageDir      string
	RepoDir                  string
	AdminKey                 string
	APIToken                 string
	NyaaURL                  string
	AniListURL               string
	TorBoxURL                string
	TorBoxAPIKey             string
	UserAgent                string
	RequestTimeout           time.Duration
	DefaultUncachedPolicy    string
	DefaultBrowseOrder       string
	DefaultCategory          string
	P2PDiskQuotaBytes        int64
	P2PSeedRatio             float64
	P2PSeedMaxDuration       time.Duration
	PermanentSeedRatio       float64
	PermanentSeedMaxDuration time.Duration
	P2PMaxUploadBps          int64
	P2PMaxDownloadBps        int64
	CacheBypass              bool
}

// RuntimeOverrides defines mutable configuration values stored in SQLite settings.
type RuntimeOverrides struct {
	NyaaURL                     *string  `json:"nyaaUrl,omitempty"`
	TorBoxAPIKey                *string  `json:"torboxApiKey,omitempty"`
	DefaultUncachedPolicy       *string  `json:"defaultUncachedPolicy,omitempty"`
	DefaultBrowseOrder          *string  `json:"defaultBrowseOrder,omitempty"`
	DefaultCategory             *string  `json:"defaultCategory,omitempty"`
	PermanentStorageDir         *string  `json:"permanentStorageDir,omitempty"`
	P2PDiskQuotaBytes           *int64   `json:"p2pDiskQuotaBytes,omitempty"`
	P2PSeedRatio                *float64 `json:"p2pSeedRatio,omitempty"`
	P2PSeedMaxDurationSec       *int64   `json:"p2pSeedMaxDurationSec,omitempty"`
	PermanentSeedRatio          *float64 `json:"permanentSeedRatio,omitempty"`
	PermanentSeedMaxDurationSec *int64   `json:"permanentSeedMaxDurationSec,omitempty"`
	P2PMaxUploadBps             *int64   `json:"p2pMaxUploadBps,omitempty"`
	P2PMaxDownloadBps           *int64   `json:"p2pMaxDownloadBps,omitempty"`
	CacheBypass                 *bool    `json:"cacheBypass,omitempty"`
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

// Load reads bootstrap configuration from environment variables and applies hardcoded defaults for admin-managed settings.
func Load() Config {
	dataDir := envOrDefault("KOMABOX_DATA_DIR", "./data")
	return Config{
		Addr:                  envOrDefault("KOMABOX_ADDR", ":8080"),
		DataDir:               dataDir,
		DBPath:                envOrDefault("KOMABOX_DB_PATH", filepath.Join(dataDir, "komabox.db")),
		TorrentDir:            envOrDefault("KOMABOX_TORRENT_DIR", filepath.Join(dataDir, "torrents")),
		PermanentStorageDir:   strings.TrimSpace(os.Getenv("KOMABOX_PERMANENT_DIR")),
		RepoDir:               envOrDefault("KOMABOX_REPO_DIR", "./repo"),
		AdminKey:              strings.TrimSpace(os.Getenv("KOMABOX_ADMIN_KEY")),
		APIToken:              strings.TrimSpace(os.Getenv("KOMABOX_API_TOKEN")),
		NyaaURL:               "https://nyaa.si",
		AniListURL:            "https://graphql.anilist.co",
		TorBoxURL:             "https://api.torbox.app",
		UserAgent:             "komabox/0.1",
		RequestTimeout:        30 * time.Second,
		DefaultUncachedPolicy: UncachedPolicyP2P,
		DefaultBrowseOrder:    BrowseOrderSeeders,
		DefaultCategory:       CategoryEnglish,
		P2PDiskQuotaBytes:     defaultP2PQuotaBytes,
		P2PSeedRatio:          1.0,
		P2PSeedMaxDuration:    24 * time.Hour,
	}
}

// HasPermanentStorage reports whether a non-evictable permanent torrent storage directory is configured.
func (c Config) HasPermanentStorage() bool {
	return strings.TrimSpace(c.PermanentStorageDir) != ""
}

// ActiveStorageTier returns "permanent" when PermanentStorageDir is configured, otherwise "cache".
func (c Config) ActiveStorageTier() string {
	if c.HasPermanentStorage() {
		return StorageTierPermanent
	}
	return StorageTierCache
}

// ActiveTorrentDir returns the target directory for new P2P downloads (PermanentStorageDir if configured, else TorrentDir).
func (c Config) ActiveTorrentDir() string {
	if c.HasPermanentStorage() {
		return c.PermanentStorageDir
	}
	return c.TorrentDir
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
	if v, ok := decodeSetting[string](settings, "default_uncached_policy"); ok && v != "" {
		c.DefaultUncachedPolicy = NormalizeUncachedPolicy(v)
	}
	if v, ok := decodeSetting[string](settings, "default_browse_order"); ok && v != "" {
		c.DefaultBrowseOrder = NormalizeBrowseOrder(v)
	}
	if v, ok := decodeSetting[string](settings, "default_category"); ok && v != "" {
		c.DefaultCategory = NormalizeCategory(v)
	}
	if v, ok := decodeSetting[string](settings, "permanent_storage_dir"); ok {
		c.PermanentStorageDir = strings.TrimSpace(v)
	}
	if v, ok := decodeSetting[int64](settings, "p2p_disk_quota_bytes"); ok && v > 0 {
		c.P2PDiskQuotaBytes = v
	}
	if v, ok := decodeSetting[float64](settings, "p2p_seed_ratio"); ok && v >= 0 {
		c.P2PSeedRatio = v
	}
	if v, ok := decodeSetting[int64](settings, "p2p_seed_max_duration_sec"); ok && v >= 0 {
		c.P2PSeedMaxDuration = time.Duration(v) * time.Second
	}
	if v, ok := decodeSetting[float64](settings, "permanent_seed_ratio"); ok && v >= 0 {
		c.PermanentSeedRatio = v
	}
	if v, ok := decodeSetting[int64](settings, "permanent_seed_max_duration_sec"); ok && v >= 0 {
		c.PermanentSeedMaxDuration = time.Duration(v) * time.Second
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

// NormalizeBrowseOrder canonicalizes the default Home browse sort order, defaulting invalid values to "seeders".
func NormalizeBrowseOrder(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case BrowseOrderLatest, "id", "date":
		return BrowseOrderLatest
	default:
		return BrowseOrderSeeders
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
