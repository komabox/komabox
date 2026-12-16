// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("KOMABOX_PORT", "")
	t.Setenv("KOMABOX_DATA_DIR", "")
	t.Setenv("KOMABOX_TORRENT_DIR", "")
	t.Setenv("KOMABOX_ADMIN_KEY", "")
	t.Setenv("KOMABOX_ACCESS_TOKEN", "")
	t.Setenv("KOMABOX_LOG_LEVEL", "")
	t.Setenv("KOMABOX_LOG_FORMAT", "")
	t.Setenv("KOMABOX_LOG_SENSITIVE_INFO", "")
	t.Setenv("KOMABOX_LOG_VIEWER_MAX_MB", "")
	t.Setenv("KOMABOX_LOG_BUFFER_MAX_ENTRIES", "")

	cfg := Load()
	if cfg.Addr != ":4511" {
		t.Fatalf("expected default Addr :4511, got %q", cfg.Addr)
	}
	if cfg.DBPath != filepath.Join("./data", "komabox.db") {
		t.Fatalf("expected default DBPath, got %q", cfg.DBPath)
	}
	if cfg.TorrentDir != "./torrents" {
		t.Fatalf("expected default TorrentDir ./torrents, got %q", cfg.TorrentDir)
	}
	if cfg.DebridCacheDir() != filepath.Join("./data", "debrid") {
		t.Fatalf("expected default DebridCacheDir, got %q", cfg.DebridCacheDir())
	}
	if cfg.NyaaURL != "" || cfg.AniListURL != "https://graphql.anilist.co" || cfg.TorBoxURL != "https://api.torbox.app" {
		t.Fatalf("unexpected default provider URLs: nyaa=%q anilist=%q torbox=%q", cfg.NyaaURL, cfg.AniListURL, cfg.TorBoxURL)
	}
	if cfg.DefaultUncachedPolicy != UncachedPolicyP2P {
		t.Fatalf("expected default uncached policy %q, got %q", UncachedPolicyP2P, cfg.DefaultUncachedPolicy)
	}
	if cfg.DefaultSort != SortSeeders {
		t.Fatalf("expected default sort %q, got %q", SortSeeders, cfg.DefaultSort)
	}
	if cfg.DefaultCategory != CategoryEnglish {
		t.Fatalf("expected default category %q, got %q", CategoryEnglish, cfg.DefaultCategory)
	}
	if cfg.StorageLimitBytes != 0 {
		t.Fatalf("expected unlimited default storage limit, got %d", cfg.StorageLimitBytes)
	}
	if cfg.DebridCacheLimitBytes != 5*1024*1024*1024 {
		t.Fatalf("unexpected default debrid cache limit: %d", cfg.DebridCacheLimitBytes)
	}
	if !cfg.TorBoxEnabled {
		t.Fatalf("expected TorBoxEnabled default true")
	}
	if !cfg.HideUncachedTorrents || !cfg.DedupReleases || !cfg.HideChapters {
		t.Fatalf("expected release filtering defaults enabled: hideUncached=%v dedupReleases=%v hideChapters=%v",
			cfg.HideUncachedTorrents, cfg.DedupReleases, cfg.HideChapters)
	}
	if cfg.LogLevel != "info" || cfg.LogFormat != "text" || cfg.LogSensitiveInfo || cfg.LogViewerMaxMB != 20 || cfg.LogBufferMaxEntries != 5000 {
		t.Fatalf("unexpected logging defaults: level=%q format=%q sensitive=%v viewerMaxMB=%d buf=%d",
			cfg.LogLevel, cfg.LogFormat, cfg.LogSensitiveInfo, cfg.LogViewerMaxMB, cfg.LogBufferMaxEntries)
	}
	if cfg.LogsDir() != filepath.Join("./data", "logs") {
		t.Fatalf("unexpected default LogsDir: %q", cfg.LogsDir())
	}
}

func TestLoadFromEnvAndApplySettings(t *testing.T) {
	t.Setenv("KOMABOX_DATA_DIR", "/tmp/komabox-test")
	t.Setenv("KOMABOX_TORRENT_DIR", "/tmp/komabox-torrents")
	t.Setenv("KOMABOX_ADMIN_KEY", "admin-secret")
	t.Setenv("KOMABOX_ACCESS_TOKEN", "secret-token")

	cfg := Load()
	if cfg.DBPath != "/tmp/komabox-test/komabox.db" {
		t.Fatalf("unexpected DBPath: %q", cfg.DBPath)
	}
	if cfg.TorrentDir != "/tmp/komabox-torrents" {
		t.Fatalf("unexpected TorrentDir: %q", cfg.TorrentDir)
	}
	if cfg.AdminKey != "admin-secret" {
		t.Fatalf("expected AdminKey from env, got %q", cfg.AdminKey)
	}
	if cfg.APIToken != "secret-token" {
		t.Fatalf("expected access token from env, got %q", cfg.APIToken)
	}
	if cfg.P2PSeedMaxDuration != 24*time.Hour {
		t.Fatalf("expected 24h default seed duration, got %v", cfg.P2PSeedMaxDuration)
	}

	settings := map[string]json.RawMessage{
		"nyaa_url":                  json.RawMessage(`"https://mirror.example.net/"`),
		"api_token":                 json.RawMessage(`"should-not-override"`),
		"default_uncached_policy":   json.RawMessage(`"hide"`),
		"default_sort":              json.RawMessage(`"latest"`),
		"default_category":          json.RawMessage(`"3_3"`),
		"storage_limit_bytes":       json.RawMessage(`1073741824`),
		"debrid_cache_limit_bytes":  json.RawMessage(`2147483648`),
		"p2p_seed_ratio":            json.RawMessage(`0.5`),
		"p2p_seed_max_duration_sec": json.RawMessage(`3600`),
		"p2p_max_upload_bps":        json.RawMessage(`1048576`),
		"cache_bypass":              json.RawMessage(`true`),
		"hide_uncached_torrents":    json.RawMessage(`false`),
		"dedup_releases":            json.RawMessage(`false`),
		"hide_chapters":             json.RawMessage(`false`),
		"series_admin_mode":         json.RawMessage(`"admin"`),
		"torbox_api_key":            json.RawMessage(`"tb-secret-key"`),
		"torbox_enabled":            json.RawMessage(`false`),
		"log_level":                 json.RawMessage(`"debug"`),
		"log_format":                json.RawMessage(`"json"`),
	}
	merged := cfg.ApplySettings(settings)
	if merged.APIToken != "secret-token" {
		t.Fatalf("expected APIToken to remain env-only %q, got %q", "secret-token", merged.APIToken)
	}
	if merged.NyaaURL != "https://mirror.example.net" {
		t.Fatalf("unexpected merged NyaaURL: %q", merged.NyaaURL)
	}
	if merged.DefaultUncachedPolicy != UncachedPolicyHide {
		t.Fatalf("expected hide policy, got %q", merged.DefaultUncachedPolicy)
	}
	if merged.DefaultSort != SortLatest {
		t.Fatalf("expected latest default sort %q, got %q", SortLatest, merged.DefaultSort)
	}
	if merged.DefaultCategory != CategoryRaw {
		t.Fatalf("expected raw default category, got %q", merged.DefaultCategory)
	}
	if got := NormalizeCategory("invalid"); got != CategoryEnglish {
		t.Fatalf("expected invalid category to fall back to %q, got %q", CategoryEnglish, got)
	}
	if merged.StorageLimitBytes != 1073741824 {
		t.Fatalf("unexpected storage limit: %d", merged.StorageLimitBytes)
	}
	if merged.DebridCacheLimitBytes != 2147483648 {
		t.Fatalf("unexpected debrid cache limit: %d", merged.DebridCacheLimitBytes)
	}
	if merged.P2PSeedRatio != 0.5 || merged.P2PSeedMaxDuration != time.Hour || merged.P2PMaxUploadBps != 1048576 {
		t.Fatalf("unexpected P2P settings: %+v", merged)
	}
	if !merged.CacheBypass {
		t.Fatalf("expected CacheBypass true after ApplySettings")
	}
	if merged.SeriesAdminMode != SeriesAdminModeAdmin {
		t.Fatalf("expected SeriesAdminMode %q after ApplySettings, got %q", SeriesAdminModeAdmin, merged.SeriesAdminMode)
	}
	if merged.HideUncachedTorrents || merged.DedupReleases || merged.HideChapters {
		t.Fatalf("expected release filtering settings disabled after ApplySettings: hideUncached=%v dedupReleases=%v hideChapters=%v",
			merged.HideUncachedTorrents, merged.DedupReleases, merged.HideChapters)
	}
	if merged.TorBoxEnabled || merged.TorBoxAPIKey != "tb-secret-key" || merged.ActiveTorBoxAPIKey() != "" {
		t.Fatalf("expected disabled TorBox to preserve key while returning empty active key: enabled=%v key=%q active=%q",
			merged.TorBoxEnabled, merged.TorBoxAPIKey, merged.ActiveTorBoxAPIKey())
	}
	if merged.LogLevel != "debug" || merged.LogFormat != "json" {
		t.Fatalf("expected runtime log overrides debug/json, got level=%q format=%q", merged.LogLevel, merged.LogFormat)
	}
	if secrets := merged.SensitiveSecrets(); len(secrets) < 3 {
		t.Fatalf("expected at least 3 sensitive secrets, got %v", secrets)
	}
	zeroQuota := merged.ApplySettings(map[string]json.RawMessage{
		"storage_limit_bytes": json.RawMessage(`0`),
	})
	if zeroQuota.StorageLimitBytes != 0 {
		t.Fatalf("expected zero storage limit to disable auto-eviction, got %d", zeroQuota.StorageLimitBytes)
	}
}

func TestLoadPort(t *testing.T) {
	t.Run("port number", func(t *testing.T) {
		t.Setenv("KOMABOX_PORT", "9090")
		if got := Load().Addr; got != ":9090" {
			t.Fatalf("expected :9090, got %q", got)
		}
	})

	t.Run("port with leading colon", func(t *testing.T) {
		t.Setenv("KOMABOX_PORT", ":9090")
		if got := Load().Addr; got != ":9090" {
			t.Fatalf("expected :9090, got %q", got)
		}
	})

	t.Run("port with host bind address", func(t *testing.T) {
		t.Setenv("KOMABOX_PORT", "127.0.0.1:7070")
		if got := Load().Addr; got != "127.0.0.1:7070" {
			t.Fatalf("expected 127.0.0.1:7070, got %q", got)
		}
	})

	t.Run("public url trimmed", func(t *testing.T) {
		t.Setenv("KOMABOX_PUBLIC_URL", "https://komabox.example.test/")
		if got := Load().PublicURL; got != "https://komabox.example.test" {
			t.Fatalf("expected https://komabox.example.test, got %q", got)
		}
	})

	t.Run("legacy extension default url ignored", func(t *testing.T) {
		t.Setenv("EXTENSION_DEFAULT_URL", "https://legacy.example.test")
		if got := Load().PublicURL; got != "" {
			t.Fatalf("expected legacy EXTENSION_DEFAULT_URL to be ignored, got %q", got)
		}
	})
}

func TestSetupCompletedDefaultsAndMigration(t *testing.T) {
	base := Load()
	if base.SetupCompleted {
		t.Fatalf("expected SetupCompleted false on fresh Load")
	}
	if got := base.ApplySettings(map[string]json.RawMessage{}); got.SetupCompleted {
		t.Fatalf("expected SetupCompleted false with empty settings")
	}

	// Existing install with nyaa_url configured should auto-mark setup completed.
	existing := base.ApplySettings(map[string]json.RawMessage{
		"nyaa_url": json.RawMessage(`"https://mirror.example.test"`),
	})
	if !existing.SetupCompleted {
		t.Fatalf("expected SetupCompleted true when nyaa_url is already configured")
	}

	// Explicit setup_completed=true without nyaa_url (e.g. skipped setup).
	skipped := base.ApplySettings(map[string]json.RawMessage{
		"setup_completed": json.RawMessage(`true`),
	})
	if !skipped.SetupCompleted {
		t.Fatalf("expected SetupCompleted true when explicitly saved")
	}

	// Explicit setup_completed=false overrides auto-detection.
	reset := base.ApplySettings(map[string]json.RawMessage{
		"nyaa_url":        json.RawMessage(`"https://mirror.example.test"`),
		"setup_completed": json.RawMessage(`false`),
	})
	if reset.SetupCompleted {
		t.Fatalf("expected explicit setup_completed=false to override nyaa_url detection")
	}
}

func TestLoadHeadlessEnvSettingsAndDashboardPrecedence(t *testing.T) {
	t.Setenv("KOMABOX_NYAA_URL", "https://env-mirror.example.test/")
	t.Setenv("KOMABOX_TORBOX_API_KEY", "env-tb-key")
	t.Setenv("KOMABOX_REALDEBRID_API_KEY", "env-rd-key")
	t.Setenv("KOMABOX_DEBRID_ORDER", "realdebrid,torbox")
	t.Setenv("KOMABOX_DEFAULT_UNCACHED_POLICY", "debrid")
	t.Setenv("KOMABOX_DEFAULT_SORT", "latest")
	t.Setenv("KOMABOX_DEFAULT_CATEGORY", "3_3")
	t.Setenv("KOMABOX_HIDE_UNCACHED_TORRENTS", "false")
	t.Setenv("KOMABOX_DEDUP_RELEASES", "false")
	t.Setenv("KOMABOX_HIDE_CHAPTERS", "false")
	t.Setenv("KOMABOX_DELETE_UNCACHED_PROBE", "false")
	t.Setenv("KOMABOX_SERIES_ADMIN_MODE", "hide")
	t.Setenv("KOMABOX_STORAGE_LIMIT_BYTES", "10GiB")
	t.Setenv("KOMABOX_DEBRID_CACHE_LIMIT_BYTES", "2GB")
	t.Setenv("KOMABOX_P2P_SEED_RATIO", "2.5")
	t.Setenv("KOMABOX_P2P_SEED_MAX_DURATION_SEC", "7200")
	t.Setenv("KOMABOX_P2P_MAX_UPLOAD_BPS", "5MB")
	t.Setenv("KOMABOX_P2P_MAX_DOWNLOAD_BPS", "20MiB")

	cfg := Load()
	if cfg.NyaaURL != "https://env-mirror.example.test" || !cfg.SetupCompleted {
		t.Fatalf("expected env NyaaURL & SetupCompleted=true, got nyaa=%q setup=%v", cfg.NyaaURL, cfg.SetupCompleted)
	}
	if len(cfg.DebridServices) != 2 || cfg.DebridServices[0].ID != "realdebrid" || cfg.DebridServices[1].ID != "torbox" {
		t.Fatalf("unexpected env DebridServices order: %+v", cfg.DebridServices)
	}
	if cfg.DebridServices[0].Credentials["apiKey"] != "env-rd-key" || cfg.ActiveTorBoxAPIKey() != "env-tb-key" {
		t.Fatalf("unexpected env debrid credentials: %+v", cfg.DebridServices)
	}
	if cfg.DefaultUncachedPolicy != UncachedPolicyDebrid || cfg.DefaultSort != SortLatest || cfg.DefaultCategory != CategoryRaw {
		t.Fatalf("unexpected catalog defaults: %+v", cfg)
	}
	if cfg.HideUncachedTorrents || cfg.DedupReleases || cfg.HideChapters || cfg.DeleteUncachedProbe {
		t.Fatalf("expected bool env overrides to be false: %+v", cfg)
	}
	if cfg.SeriesAdminMode != SeriesAdminModeHide {
		t.Fatalf("expected SeriesAdminMode hide, got %q", cfg.SeriesAdminMode)
	}
	if cfg.StorageLimitBytes != 10*1024*1024*1024 || cfg.DebridCacheLimitBytes != 2*1000*1000*1000 {
		t.Fatalf("unexpected parsed byte sizes: storage=%d debrid=%d", cfg.StorageLimitBytes, cfg.DebridCacheLimitBytes)
	}
	if cfg.P2PSeedRatio != 2.5 || cfg.P2PSeedMaxDuration != 2*time.Hour ||
		cfg.P2PMaxUploadBps != 5*1000*1000 || cfg.P2PMaxDownloadBps != 20*1024*1024 {
		t.Fatalf("unexpected P2P env limits: %+v", cfg)
	}

	// Dashboard SQLite settings take precedence over .env values.
	merged := cfg.ApplySettings(map[string]json.RawMessage{
		"nyaa_url":                json.RawMessage(`"https://dashboard-mirror.example.test"`),
		"default_uncached_policy": json.RawMessage(`"hide"`),
		"storage_limit_bytes":     json.RawMessage(`123456`),
	})
	if merged.NyaaURL != "https://dashboard-mirror.example.test" ||
		merged.DefaultUncachedPolicy != UncachedPolicyHide ||
		merged.StorageLimitBytes != 123456 {
		t.Fatalf("expected dashboard overrides to take precedence over .env, got %+v", merged)
	}
	// Unchanged .env settings remain intact.
	if len(merged.DebridServices) != 2 || merged.P2PSeedRatio != 2.5 {
		t.Fatalf("expected untouched .env settings to persist after partial ApplySettings: %+v", merged)
	}
}
