// Package config loads static environment configuration and merges runtime overrides from SQLite.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	UncachedPolicyP2P    = "p2p"
	UncachedPolicyDebrid = "debrid"
	UncachedPolicyHide   = "hide"

	BrowseOrderSeeders = "seeders"
	BrowseOrderLatest  = "latest"

	StorageTierCache     = "cache"
	StorageTierPermanent = "permanent"

	defaultP2PQuotaBytes = 20 * 1024 * 1024 * 1024 // 20 GiB
)

// Config holds server, upstream provider, and P2P/Debrid runtime settings.
type Config struct {
	Addr                     string
	PublicURL                string
	DataDir                  string
	DBPath                   string
	TorrentDir               string
	PermanentStorageDir      string
	RepoDir                  string
	APIToken                 string
	NyaaURL                  string
	AniListURL               string
	TorBoxURL                string
	TorBoxAPIKey             string
	UserAgent                string
	RequestTimeout           time.Duration
	DefaultUncachedPolicy    string
	DefaultBrowseOrder       string
	P2PDiskQuotaBytes        int64
	P2PSeedRatio             float64
	P2PSeedMaxDuration       time.Duration
	PermanentSeedRatio       float64
	PermanentSeedMaxDuration time.Duration
	P2PMaxUploadBps          int64
	P2PMaxDownloadBps        int64
}

// RuntimeOverrides defines mutable configuration values stored in SQLite settings.
type RuntimeOverrides struct {
	NyaaURL                     *string  `json:"nyaaUrl,omitempty"`
	TorBoxAPIKey                *string  `json:"torboxApiKey,omitempty"`
	APIToken                    *string  `json:"apiToken,omitempty"`
	DefaultUncachedPolicy       *string  `json:"defaultUncachedPolicy,omitempty"`
	DefaultBrowseOrder          *string  `json:"defaultBrowseOrder,omitempty"`
	PermanentStorageDir         *string  `json:"permanentStorageDir,omitempty"`
	P2PDiskQuotaBytes           *int64   `json:"p2pDiskQuotaBytes,omitempty"`
	P2PSeedRatio                *float64 `json:"p2pSeedRatio,omitempty"`
	P2PSeedMaxDurationSec       *int64   `json:"p2pSeedMaxDurationSec,omitempty"`
	PermanentSeedRatio          *float64 `json:"permanentSeedRatio,omitempty"`
	PermanentSeedMaxDurationSec *int64   `json:"permanentSeedMaxDurationSec,omitempty"`
	P2PMaxUploadBps             *int64   `json:"p2pMaxUploadBps,omitempty"`
	P2PMaxDownloadBps           *int64   `json:"p2pMaxDownloadBps,omitempty"`
}

// Load reads baseline configuration from environment variables with defaults.
func Load() Config {
	dataDir := envOrDefault("KOMABOX_DATA_DIR", "./data")
	return Config{
		Addr:                     envOrDefault("KOMABOX_ADDR", ":8080"),
		PublicURL:                strings.TrimRight(strings.TrimSpace(os.Getenv("KOMABOX_PUBLIC_URL")), "/"),
		DataDir:                  dataDir,
		DBPath:                   envOrDefault("KOMABOX_DB_PATH", filepath.Join(dataDir, "komabox.db")),
		TorrentDir:               envOrDefault("KOMABOX_TORRENT_DIR", filepath.Join(dataDir, "torrents")),
		PermanentStorageDir:      strings.TrimSpace(os.Getenv("KOMABOX_PERMANENT_DIR")),
		RepoDir:                  envOrDefault("KOMABOX_REPO_DIR", "./repo"),
		APIToken:                 strings.TrimSpace(os.Getenv("KOMABOX_API_TOKEN")),
		NyaaURL:                  strings.TrimRight(envOrDefault("KOMABOX_NYAA_URL", "https://nyaa.si"), "/"),
		AniListURL:               strings.TrimRight(envOrDefault("KOMABOX_ANILIST_URL", "https://graphql.anilist.co"), "/"),
		TorBoxURL:                strings.TrimRight(envOrDefault("KOMABOX_TORBOX_URL", "https://api.torbox.app"), "/"),
		TorBoxAPIKey:             strings.TrimSpace(os.Getenv("KOMABOX_TORBOX_API_KEY")),
		UserAgent:                envOrDefault("KOMABOX_USER_AGENT", "komabox/0.1"),
		RequestTimeout:           envDurationOrDefault("KOMABOX_REQUEST_TIMEOUT", 30*time.Second),
		DefaultUncachedPolicy:    NormalizeUncachedPolicy(envOrDefault("KOMABOX_UNCACHED_POLICY", UncachedPolicyP2P)),
		DefaultBrowseOrder:       NormalizeBrowseOrder(envOrDefault("KOMABOX_BROWSE_ORDER", BrowseOrderSeeders)),
		P2PDiskQuotaBytes:        envInt64OrDefault("KOMABOX_P2P_QUOTA_BYTES", defaultP2PQuotaBytes),
		P2PSeedRatio:             envFloat64OrDefault("KOMABOX_P2P_SEED_RATIO", 1.0),
		P2PSeedMaxDuration:       envDurationOrDefault("KOMABOX_P2P_SEED_MAX_DURATION", 24*time.Hour),
		PermanentSeedRatio:       envFloat64OrDefault("KOMABOX_PERMANENT_SEED_RATIO", 0),
		PermanentSeedMaxDuration: envDurationOrDefault("KOMABOX_PERMANENT_SEED_MAX_DURATION", 0),
		P2PMaxUploadBps:          envInt64OrDefault("KOMABOX_P2P_MAX_UPLOAD_BPS", 0),
		P2PMaxDownloadBps:        envInt64OrDefault("KOMABOX_P2P_MAX_DOWNLOAD_BPS", 0),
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
	if v, ok := decodeSetting[string](settings, "api_token"); ok {
		c.APIToken = strings.TrimSpace(v)
	}
	if v, ok := decodeSetting[string](settings, "default_uncached_policy"); ok && v != "" {
		c.DefaultUncachedPolicy = NormalizeUncachedPolicy(v)
	}
	if v, ok := decodeSetting[string](settings, "default_browse_order"); ok && v != "" {
		c.DefaultBrowseOrder = NormalizeBrowseOrder(v)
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

func envDurationOrDefault(key string, fallback time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			return d
		}
	}
	return fallback
}

func envInt64OrDefault(key string, fallback int64) int64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			return n
		}
	}
	return fallback
}

func envFloat64OrDefault(key string, fallback float64) float64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 {
			return f
		}
	}
	return fallback
}
