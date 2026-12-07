package config

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("KOMABOX_ADDR", "")
	t.Setenv("KOMABOX_DATA_DIR", "")
	t.Setenv("KOMABOX_PERMANENT_DIR", "")
	t.Setenv("KOMABOX_ADMIN_KEY", "")
	t.Setenv("KOMABOX_API_TOKEN", "")

	cfg := Load()
	if cfg.Addr != ":8080" {
		t.Fatalf("expected default Addr :8080, got %q", cfg.Addr)
	}
	if cfg.DBPath != filepath.Join("./data", "komabox.db") {
		t.Fatalf("expected default DBPath, got %q", cfg.DBPath)
	}
	if cfg.NyaaURL != "https://nyaa.si" || cfg.AniListURL != "https://graphql.anilist.co" || cfg.TorBoxURL != "https://api.torbox.app" {
		t.Fatalf("unexpected default provider URLs: nyaa=%q anilist=%q torbox=%q", cfg.NyaaURL, cfg.AniListURL, cfg.TorBoxURL)
	}
	if cfg.DefaultUncachedPolicy != UncachedPolicyP2P {
		t.Fatalf("expected default uncached policy %q, got %q", UncachedPolicyP2P, cfg.DefaultUncachedPolicy)
	}
	if cfg.DefaultBrowseOrder != BrowseOrderSeeders {
		t.Fatalf("expected default browse order %q, got %q", BrowseOrderSeeders, cfg.DefaultBrowseOrder)
	}
	if cfg.DefaultCategory != CategoryEnglish {
		t.Fatalf("expected default category %q, got %q", CategoryEnglish, cfg.DefaultCategory)
	}
	if cfg.P2PDiskQuotaBytes != 20*1024*1024*1024 {
		t.Fatalf("unexpected default quota: %d", cfg.P2PDiskQuotaBytes)
	}
	if cfg.HasPermanentStorage() || cfg.ActiveStorageTier() != StorageTierCache || cfg.ActiveTorrentDir() != cfg.TorrentDir {
		t.Fatalf("expected cache tier by default, got tier=%q dir=%q", cfg.ActiveStorageTier(), cfg.ActiveTorrentDir())
	}
}

func TestLoadFromEnvAndApplySettings(t *testing.T) {
	t.Setenv("KOMABOX_DATA_DIR", "/tmp/komabox-test")
	t.Setenv("KOMABOX_ADMIN_KEY", "admin-secret")
	t.Setenv("KOMABOX_API_TOKEN", "secret-token")
	t.Setenv("KOMABOX_PERMANENT_DIR", "")

	cfg := Load()
	if cfg.DBPath != "/tmp/komabox-test/komabox.db" {
		t.Fatalf("unexpected DBPath: %q", cfg.DBPath)
	}
	if cfg.AdminKey != "admin-secret" {
		t.Fatalf("expected AdminKey from env, got %q", cfg.AdminKey)
	}
	if cfg.APIToken != "secret-token" {
		t.Fatalf("expected API token from env, got %q", cfg.APIToken)
	}
	if cfg.P2PSeedMaxDuration != 24*time.Hour {
		t.Fatalf("expected 24h default seed duration, got %v", cfg.P2PSeedMaxDuration)
	}

	settings := map[string]json.RawMessage{
		"nyaa_url":                        json.RawMessage(`"https://mirror.example.net/"`),
		"api_token":                       json.RawMessage(`"should-not-override"`),
		"default_uncached_policy":         json.RawMessage(`"hide"`),
		"default_browse_order":            json.RawMessage(`"latest"`),
		"default_category":                json.RawMessage(`"3_3"`),
		"permanent_storage_dir":           json.RawMessage(`"/tmp/komabox-library"`),
		"p2p_disk_quota_bytes":            json.RawMessage(`1073741824`),
		"p2p_seed_ratio":                  json.RawMessage(`0.5`),
		"p2p_seed_max_duration_sec":       json.RawMessage(`3600`),
		"permanent_seed_ratio":            json.RawMessage(`2.5`),
		"permanent_seed_max_duration_sec": json.RawMessage(`86400`),
		"p2p_max_upload_bps":              json.RawMessage(`1048576`),
		"cache_bypass":                    json.RawMessage(`true`),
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
	if merged.DefaultBrowseOrder != BrowseOrderLatest {
		t.Fatalf("expected latest browse order, got %q", merged.DefaultBrowseOrder)
	}
	if merged.DefaultCategory != CategoryRaw {
		t.Fatalf("expected raw default category, got %q", merged.DefaultCategory)
	}
	if got := NormalizeCategory("invalid"); got != CategoryEnglish {
		t.Fatalf("expected invalid category to fall back to %q, got %q", CategoryEnglish, got)
	}
	if !merged.HasPermanentStorage() || merged.ActiveStorageTier() != StorageTierPermanent || merged.ActiveTorrentDir() != "/tmp/komabox-library" {
		t.Fatalf("expected permanent storage active, got tier=%q dir=%q", merged.ActiveStorageTier(), merged.ActiveTorrentDir())
	}
	if merged.P2PDiskQuotaBytes != 1073741824 {
		t.Fatalf("unexpected quota: %d", merged.P2PDiskQuotaBytes)
	}
	if merged.P2PSeedRatio != 0.5 || merged.P2PSeedMaxDuration != time.Hour || merged.P2PMaxUploadBps != 1048576 {
		t.Fatalf("unexpected P2P settings: %+v", merged)
	}
	if !merged.CacheBypass {
		t.Fatalf("expected CacheBypass true after ApplySettings")
	}
	if merged.PermanentSeedRatio != 2.5 || merged.PermanentSeedMaxDuration != 24*time.Hour {
		t.Fatalf("unexpected permanent seed settings: ratio=%v dur=%v", merged.PermanentSeedRatio, merged.PermanentSeedMaxDuration)
	}
}
