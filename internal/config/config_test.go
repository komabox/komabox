// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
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
	t.Setenv("KOMABOX_BROWSER_READER_DISABLED", "")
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
	if !cfg.HideUncachedTorrents || !cfg.DedupReleases || !cfg.HideChapters {
		t.Fatalf("expected release filtering defaults enabled: hideUncached=%v dedupReleases=%v hideChapters=%v",
			cfg.HideUncachedTorrents, cfg.DedupReleases, cfg.HideChapters)
	}
	if cfg.BrowserReaderDisabled {
		t.Fatalf("expected browser reader enabled by default")
	}
	if cfg.LogLevel != "info" || cfg.LogFormat != "text" || cfg.LogSensitiveInfo || cfg.LogViewerMaxMB != 20 || cfg.LogBufferMaxEntries != 5000 {
		t.Fatalf("unexpected logging defaults: level=%q format=%q sensitive=%v viewerMaxMB=%d buf=%d",
			cfg.LogLevel, cfg.LogFormat, cfg.LogSensitiveInfo, cfg.LogViewerMaxMB, cfg.LogBufferMaxEntries)
	}
	if cfg.LogsDir() != filepath.Join("./data", "logs") {
		t.Fatalf("unexpected default LogsDir: %q", cfg.LogsDir())
	}
}

func TestLoadFromEnv(t *testing.T) {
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
	if got := NormalizeCategory("invalid"); got != CategoryEnglish {
		t.Fatalf("expected invalid category to fall back to %q, got %q", CategoryEnglish, got)
	}
	if got := NormalizeSort("active"); got != SortLeechers {
		t.Fatalf("expected active sort alias to map to %q, got %q", SortLeechers, got)
	}
	if secrets := cfg.SensitiveSecrets(); len(secrets) != 2 {
		t.Fatalf("expected admin key and access token as secrets, got %v", secrets)
	}
}

func TestLoadBrowserReaderDisabled(t *testing.T) {
	t.Setenv("KOMABOX_BROWSER_READER_DISABLED", "true")
	if !Load().BrowserReaderDisabled {
		t.Fatalf("expected BrowserReaderDisabled true")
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

func TestLoadHeadlessEnvSettings(t *testing.T) {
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
	if cfg.DebridServices[0].Credentials["apiKey"] != "env-rd-key" || cfg.DebridServices[1].Credentials["apiKey"] != "env-tb-key" {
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
}
