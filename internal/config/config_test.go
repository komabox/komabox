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
	t.Setenv("KOMABOX_NYAA_URL", "")
	t.Setenv("KOMABOX_UNCACHED_POLICY", "")
	t.Setenv("KOMABOX_BROWSE_ORDER", "")

	cfg := Load()
	if cfg.Addr != ":8080" {
		t.Fatalf("expected default Addr :8080, got %q", cfg.Addr)
	}
	if cfg.DBPath != filepath.Join("./data", "komabox.db") {
		t.Fatalf("expected default DBPath, got %q", cfg.DBPath)
	}
	if cfg.NyaaURL != "https://nyaa.si" {
		t.Fatalf("expected default NyaaURL, got %q", cfg.NyaaURL)
	}
	if cfg.DefaultUncachedPolicy != UncachedPolicyP2P {
		t.Fatalf("expected default uncached policy %q, got %q", UncachedPolicyP2P, cfg.DefaultUncachedPolicy)
	}
	if cfg.DefaultBrowseOrder != BrowseOrderSeeders {
		t.Fatalf("expected default browse order %q, got %q", BrowseOrderSeeders, cfg.DefaultBrowseOrder)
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
	t.Setenv("KOMABOX_NYAA_URL", "https://nyaa.example.org/")
	t.Setenv("KOMABOX_UNCACHED_POLICY", "debrid")
	t.Setenv("KOMABOX_BROWSE_ORDER", "latest")
	t.Setenv("KOMABOX_P2P_SEED_MAX_DURATION", "12h")
	t.Setenv("KOMABOX_PERMANENT_DIR", "")

	cfg := Load()
	if cfg.DBPath != "/tmp/komabox-test/komabox.db" {
		t.Fatalf("unexpected DBPath: %q", cfg.DBPath)
	}
	if cfg.NyaaURL != "https://nyaa.example.org" {
		t.Fatalf("expected trailing slash trimmed, got %q", cfg.NyaaURL)
	}
	if cfg.DefaultUncachedPolicy != UncachedPolicyDebrid {
		t.Fatalf("expected debrid policy, got %q", cfg.DefaultUncachedPolicy)
	}
	if cfg.DefaultBrowseOrder != BrowseOrderLatest {
		t.Fatalf("expected latest browse order, got %q", cfg.DefaultBrowseOrder)
	}
	if cfg.P2PSeedMaxDuration != 12*time.Hour {
		t.Fatalf("expected 12h seed duration, got %v", cfg.P2PSeedMaxDuration)
	}

	settings := map[string]json.RawMessage{
		"nyaa_url":                        json.RawMessage(`"https://mirror.example.net/"`),
		"default_uncached_policy":         json.RawMessage(`"hide"`),
		"default_browse_order":            json.RawMessage(`"seeders"`),
		"permanent_storage_dir":           json.RawMessage(`"/tmp/komabox-library"`),
		"p2p_disk_quota_bytes":            json.RawMessage(`1073741824`),
		"p2p_seed_ratio":                  json.RawMessage(`0.5`),
		"p2p_seed_max_duration_sec":       json.RawMessage(`3600`),
		"permanent_seed_ratio":            json.RawMessage(`2.5`),
		"permanent_seed_max_duration_sec": json.RawMessage(`86400`),
		"p2p_max_upload_bps":              json.RawMessage(`1048576`),
	}
	merged := cfg.ApplySettings(settings)
	if merged.NyaaURL != "https://mirror.example.net" {
		t.Fatalf("unexpected merged NyaaURL: %q", merged.NyaaURL)
	}
	if merged.DefaultUncachedPolicy != UncachedPolicyHide {
		t.Fatalf("expected hide policy, got %q", merged.DefaultUncachedPolicy)
	}
	if merged.DefaultBrowseOrder != BrowseOrderSeeders {
		t.Fatalf("expected seeders browse order, got %q", merged.DefaultBrowseOrder)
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
	if merged.PermanentSeedRatio != 2.5 || merged.PermanentSeedMaxDuration != 24*time.Hour {
		t.Fatalf("unexpected permanent seed settings: ratio=%v dur=%v", merged.PermanentSeedRatio, merged.PermanentSeedMaxDuration)
	}
}
