// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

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

	defaultDebridCacheLimitBytes = 5 * 1024 * 1024 * 1024 // 5 GiB
)

// Config holds server, upstream provider, and P2P/Debrid runtime settings.
type Config struct {
	Addr                  string
	DataDir               string
	DBPath                string
	TorrentDir            string
	RepoDir               string
	AdminKey              string
	APIToken              string
	NyaaURL               string
	AniListURL            string
	TorBoxURL             string
	TorBoxAPIKey          string
	TorBoxEnabled         bool
	UserAgent             string
	RequestTimeout        time.Duration
	DefaultUncachedPolicy string
	DefaultBrowseOrder    string
	DefaultCategory       string
	StorageLimitBytes     int64
	DebridCacheLimitBytes int64
	P2PSeedRatio          float64
	P2PSeedMaxDuration    time.Duration
	P2PMaxUploadBps       int64
	P2PMaxDownloadBps     int64
	CacheBypass           bool
	HideUncachedTorrents  bool
	DedupVolumes          bool
	HideChapters          bool
}

// RuntimeOverrides defines mutable configuration values stored in SQLite settings.
type RuntimeOverrides struct {
	NyaaURL               *string  `json:"nyaaUrl,omitempty"`
	TorBoxAPIKey          *string  `json:"torboxApiKey,omitempty"`
	TorBoxEnabled         *bool    `json:"torboxEnabled,omitempty"`
	DefaultUncachedPolicy *string  `json:"defaultUncachedPolicy,omitempty"`
	DefaultBrowseOrder    *string  `json:"defaultBrowseOrder,omitempty"`
	DefaultCategory       *string  `json:"defaultCategory,omitempty"`
	StorageLimitBytes     *int64   `json:"storageLimitBytes,omitempty"`
	DebridCacheLimitBytes *int64   `json:"debridCacheLimitBytes,omitempty"`
	P2PSeedRatio          *float64 `json:"p2pSeedRatio,omitempty"`
	P2PSeedMaxDurationSec *int64   `json:"p2pSeedMaxDurationSec,omitempty"`
	P2PMaxUploadBps       *int64   `json:"p2pMaxUploadBps,omitempty"`
	P2PMaxDownloadBps     *int64   `json:"p2pMaxDownloadBps,omitempty"`
	CacheBypass           *bool    `json:"cacheBypass,omitempty"`
	HideUncachedTorrents  *bool    `json:"hideUncachedTorrents,omitempty"`
	DedupVolumes          *bool    `json:"dedupVolumes,omitempty"`
	HideChapters          *bool    `json:"hideChapters,omitempty"`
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
		TorrentDir:            envOrDefault("KOMABOX_TORRENT_DIR", "./torrents"),
		RepoDir:               envOrDefault("KOMABOX_REPO_DIR", "./repo"),
		AdminKey:              strings.TrimSpace(os.Getenv("KOMABOX_ADMIN_KEY")),
		APIToken:              strings.TrimSpace(os.Getenv("KOMABOX_ACCESS_TOKEN")),
		NyaaURL:               "",
		AniListURL:            "https://graphql.anilist.co",
		TorBoxURL:             "https://api.torbox.app",
		TorBoxEnabled:         true,
		UserAgent:             "komabox/0.1",
		RequestTimeout:        30 * time.Second,
		DefaultUncachedPolicy: UncachedPolicyP2P,
		DefaultBrowseOrder:    BrowseOrderSeeders,
		DefaultCategory:       CategoryEnglish,
		StorageLimitBytes:     0,
		DebridCacheLimitBytes: defaultDebridCacheLimitBytes,
		P2PSeedRatio:          1.0,
		P2PSeedMaxDuration:    24 * time.Hour,
		HideUncachedTorrents:  true,
		DedupVolumes:          true,
		HideChapters:          true,
	}
}

// ActiveTorBoxAPIKey returns the TorBox API key only when TorBox is enabled.
func (c Config) ActiveTorBoxAPIKey() string {
	if !c.TorBoxEnabled {
		return ""
	}
	return c.TorBoxAPIKey
}

// DebridCacheDir returns the internal directory under DataDir used for temporary Debrid archive caching.
func (c Config) DebridCacheDir() string {
	base := strings.TrimSpace(c.DataDir)
	if base == "" {
		base = "./data"
	}
	return filepath.Join(base, "debrid")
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
	if v, ok := decodeSetting[string](settings, "default_uncached_policy"); ok && v != "" {
		c.DefaultUncachedPolicy = NormalizeUncachedPolicy(v)
	}
	if v, ok := decodeSetting[string](settings, "default_browse_order"); ok && v != "" {
		c.DefaultBrowseOrder = NormalizeBrowseOrder(v)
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
		c.DedupVolumes = v
	}
	if v, ok := decodeSetting[bool](settings, "hide_chapters"); ok {
		c.HideChapters = v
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
