// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func newRuntime(t *testing.T, base config.Config, st *store.Store) *config.Runtime {
	t.Helper()
	rt, err := config.NewRuntime(context.Background(), base, st)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	return rt
}

func seed(t *testing.T, st *store.Store, settings map[string]any) {
	t.Helper()
	if err := st.SetSettings(context.Background(), settings, nil); err != nil {
		t.Fatalf("seed settings: %v", err)
	}
}

func patch(t *testing.T, body string) map[string]json.RawMessage {
	t.Helper()
	var p map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("bad patch %s: %v", body, err)
	}
	return p
}

func TestRuntimeOverlaysPersistedSettingsOnBootstrap(t *testing.T) {
	t.Setenv("KOMABOX_ACCESS_TOKEN", "secret-token")
	t.Setenv("KOMABOX_ADMIN_KEY", "admin-secret")
	st := openStore(t)
	seed(t, st, map[string]any{
		"nyaa_url":                  "https://mirror.example.net/",
		"api_token":                 "should-not-override",
		"default_uncached_policy":   "hide",
		"default_sort":              "latest",
		"default_category":          "3_3",
		"storage_limit_bytes":       1073741824,
		"debrid_cache_limit_bytes":  2147483648,
		"p2p_seed_ratio":            0.5,
		"p2p_seed_max_duration_sec": 3600,
		"p2p_max_upload_bps":        1048576,
		"cache_bypass":              true,
		"hide_uncached_torrents":    false,
		"dedup_releases":            false,
		"hide_chapters":             false,
		"series_admin_mode":         "admin",
		"log_level":                 "debug",
		"log_format":                "json",
	})

	merged := newRuntime(t, config.Load(), st).Current()
	if merged.APIToken != "secret-token" || merged.AdminKey != "admin-secret" {
		t.Fatalf("expected credentials to remain env-only, got token=%q admin=%q", merged.APIToken, merged.AdminKey)
	}
	if merged.NyaaURL != "https://mirror.example.net" {
		t.Fatalf("unexpected NyaaURL: %q", merged.NyaaURL)
	}
	if merged.DefaultUncachedPolicy != config.UncachedPolicyHide || merged.DefaultSort != config.SortLatest ||
		merged.DefaultCategory != config.CategoryRaw || merged.SeriesAdminMode != config.SeriesAdminModeAdmin {
		t.Fatalf("unexpected catalog settings: %+v", merged)
	}
	if merged.StorageLimitBytes != 1073741824 || merged.DebridCacheLimitBytes != 2147483648 {
		t.Fatalf("unexpected limits: storage=%d debrid=%d", merged.StorageLimitBytes, merged.DebridCacheLimitBytes)
	}
	if merged.P2PSeedRatio != 0.5 || merged.P2PSeedMaxDuration != time.Hour || merged.P2PMaxUploadBps != 1048576 {
		t.Fatalf("unexpected P2P settings: %+v", merged)
	}
	if !merged.CacheBypass || merged.HideUncachedTorrents || merged.DedupReleases || merged.HideChapters {
		t.Fatalf("unexpected boolean settings: %+v", merged)
	}
	if merged.LogLevel != "debug" || merged.LogFormat != "json" {
		t.Fatalf("unexpected log settings: level=%q format=%q", merged.LogLevel, merged.LogFormat)
	}
	if !merged.SetupCompleted {
		t.Fatalf("expected SetupCompleted auto-detected from nyaa_url")
	}
}

func TestRuntimeDashboardSettingsTakePrecedenceOverEnv(t *testing.T) {
	t.Setenv("KOMABOX_NYAA_URL", "https://env-mirror.example.test/")
	t.Setenv("KOMABOX_TORBOX_API_KEY", "env-tb-key")
	t.Setenv("KOMABOX_REALDEBRID_API_KEY", "env-rd-key")
	t.Setenv("KOMABOX_P2P_SEED_RATIO", "2.5")
	st := openStore(t)
	seed(t, st, map[string]any{
		"nyaa_url":                "https://dashboard-mirror.example.test",
		"default_uncached_policy": "hide",
		"storage_limit_bytes":     123456,
	})

	merged := newRuntime(t, config.Load(), st).Current()
	if merged.NyaaURL != "https://dashboard-mirror.example.test" ||
		merged.DefaultUncachedPolicy != config.UncachedPolicyHide ||
		merged.StorageLimitBytes != 123456 {
		t.Fatalf("expected dashboard overrides to win over env, got %+v", merged)
	}
	if len(merged.DebridServices) != 2 || merged.P2PSeedRatio != 2.5 {
		t.Fatalf("expected untouched env settings to persist: %+v", merged)
	}
}

func TestRuntimeSetupCompletedRules(t *testing.T) {
	t.Setenv("KOMABOX_NYAA_URL", "")
	base := config.Load()

	if newRuntime(t, base, openStore(t)).Current().SetupCompleted {
		t.Fatalf("expected SetupCompleted false on a fresh install")
	}

	st := openStore(t)
	seed(t, st, map[string]any{"nyaa_url": "https://mirror.example.test"})
	if !newRuntime(t, base, st).Current().SetupCompleted {
		t.Fatalf("expected SetupCompleted true when nyaa_url is already configured")
	}

	st = openStore(t)
	seed(t, st, map[string]any{"setup_completed": true})
	if !newRuntime(t, base, st).Current().SetupCompleted {
		t.Fatalf("expected explicit setup_completed=true to stick without nyaa_url")
	}

	st = openStore(t)
	seed(t, st, map[string]any{"nyaa_url": "https://mirror.example.test", "setup_completed": false})
	if newRuntime(t, base, st).Current().SetupCompleted {
		t.Fatalf("expected explicit setup_completed=false to override nyaa_url detection")
	}
}

func TestRuntimeUpdatePersistsNotifiesAndKeepsBootstrap(t *testing.T) {
	t.Setenv("KOMABOX_ADMIN_KEY", "admin-secret")
	t.Setenv("KOMABOX_TORRENT_DIR", "/tmp/komabox-torrents")
	st := openStore(t)
	rt := newRuntime(t, config.Load(), st)

	var calls []string
	var gotOld, gotNew config.Config
	rt.Subscribe(func(old, cur config.Config) { calls = append(calls, "first"); gotOld, gotNew = old, cur })
	rt.Subscribe(func(_, _ config.Config) { calls = append(calls, "second") })

	updated, err := rt.Update(context.Background(), patch(t, `{
		"nyaaUrl": "https://mirror.example.test/",
		"storageLimitBytes": 42,
		"p2pSeedMaxDurationSec": 90,
		"hideChapters": false,
		"defaultSort": "latest",
		"logLevel": "debug"
	}`))
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !reflect.DeepEqual(calls, []string{"first", "second"}) {
		t.Fatalf("expected subscribers in registration order, got %v", calls)
	}
	if gotOld.StorageLimitBytes != 0 || gotNew.StorageLimitBytes != 42 || gotNew.NyaaURL != "https://mirror.example.test" {
		t.Fatalf("unexpected old/new diff: old=%+v new=%+v", gotOld, gotNew)
	}
	if updated.P2PSeedMaxDuration != 90*time.Second || updated.HideChapters || updated.DefaultSort != config.SortLatest || updated.LogLevel != "debug" {
		t.Fatalf("unexpected updated config: %+v", updated)
	}
	if updated.AdminKey != "admin-secret" || updated.TorrentDir != "/tmp/komabox-torrents" {
		t.Fatalf("bootstrap fields must survive a settings update: %+v", updated.Bootstrap)
	}
	if !reflect.DeepEqual(rt.Current(), updated) {
		t.Fatalf("Current() should equal the update result")
	}

	reopened := newRuntime(t, config.Load(), st).Current()
	if reopened.StorageLimitBytes != 42 || reopened.NyaaURL != "https://mirror.example.test" || reopened.HideChapters {
		t.Fatalf("expected update to survive restart, got %+v", reopened)
	}
}

func TestRuntimeUpdateRejectsInvalidPatchAtomically(t *testing.T) {
	t.Setenv("KOMABOX_P2P_DISABLED", "false")
	st := openStore(t)
	rt := newRuntime(t, config.Load(), st)
	notified := false
	rt.Subscribe(func(_, _ config.Config) { notified = true })

	for name, body := range map[string]string{
		"bad indexer url":  `{"storageLimitBytes": 99, "nyaaUrl": "ftp://mirror.example.test"}`,
		"negative limit":   `{"cacheBypass": true, "storageLimitBytes": -1}`,
		"negative ratio":   `{"p2pSeedRatio": -0.5}`,
		"wrong value type": `{"hideChapters": "yes"}`,
	} {
		_, err := rt.Update(context.Background(), patch(t, body))
		var perr *config.PatchError
		if !errors.As(err, &perr) {
			t.Fatalf("%s: expected PatchError, got %v", name, err)
		}
	}
	if notified {
		t.Fatalf("rejected patches must not notify subscribers")
	}
	if cur := rt.Current(); cur.StorageLimitBytes != 0 || cur.CacheBypass {
		t.Fatalf("rejected patches must not change config: %+v", cur)
	}
	settings, err := st.GetAllSettings(context.Background())
	if err != nil || len(settings) != 0 {
		t.Fatalf("rejected patches must persist nothing, got %v err=%v", settings, err)
	}
}

func TestRuntimeRejectsP2PPolicyWhenP2PDisabled(t *testing.T) {
	t.Setenv("KOMABOX_P2P_DISABLED", "true")
	rt := newRuntime(t, config.Load(), openStore(t))

	_, err := rt.Update(context.Background(), patch(t, `{"defaultUncachedPolicy": "p2p"}`))
	var perr *config.PatchError
	if !errors.As(err, &perr) {
		t.Fatalf("expected PatchError, got %v", err)
	}
	if _, err := rt.Update(context.Background(), patch(t, `{"defaultUncachedPolicy": "debrid"}`)); err != nil {
		t.Fatalf("debrid policy should be accepted: %v", err)
	}
}

func TestRuntimeNullAndEmptyResetToBootstrapDefaults(t *testing.T) {
	t.Setenv("KOMABOX_NYAA_URL", "https://env-mirror.example.test")
	t.Setenv("KOMABOX_STORAGE_LIMIT_BYTES", "1000")
	st := openStore(t)
	rt := newRuntime(t, config.Load(), st)

	updated, err := rt.Update(context.Background(), patch(t, `{"nyaaUrl": "https://dashboard.example.test", "storageLimitBytes": 5}`))
	if err != nil || updated.NyaaURL != "https://dashboard.example.test" || updated.StorageLimitBytes != 5 {
		t.Fatalf("setup update failed: %+v err=%v", updated, err)
	}

	updated, err = rt.Update(context.Background(), patch(t, `{"nyaaUrl": "", "storageLimitBytes": null}`))
	if err != nil {
		t.Fatalf("reset update: %v", err)
	}
	if updated.NyaaURL != "https://env-mirror.example.test" || updated.StorageLimitBytes != 1000 {
		t.Fatalf("expected env defaults after reset, got nyaa=%q storage=%d", updated.NyaaURL, updated.StorageLimitBytes)
	}
	settings, _ := st.GetAllSettings(context.Background())
	if _, ok := settings["nyaa_url"]; ok {
		t.Fatalf("expected nyaa_url row deleted, got %v", settings)
	}
}

func TestRuntimeMigratesLegacyKeys(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "")
	t.Setenv("KOMABOX_REALDEBRID_API_KEY", "")
	st := openStore(t)
	seed(t, st, map[string]any{
		"torbox_api_key": "tb-secret-key",
		"torbox_enabled": false,
		"dedup_volumes":  false,
	})

	cur := newRuntime(t, config.Load(), st).Current()
	if len(cur.DebridServices) != 1 || cur.DebridServices[0].ID != "torbox" || cur.DebridServices[0].Enabled ||
		cur.DebridServices[0].Credentials["apiKey"] != "tb-secret-key" {
		t.Fatalf("expected legacy TorBox migrated into a disabled debrid service, got %+v", cur.DebridServices)
	}
	if cur.DedupReleases {
		t.Fatalf("expected dedup_volumes migrated to dedup_releases=false")
	}
	settings, _ := st.GetAllSettings(context.Background())
	for _, legacy := range []string{"torbox_api_key", "torbox_enabled", "dedup_volumes"} {
		if _, ok := settings[legacy]; ok {
			t.Fatalf("legacy key %q should be removed, settings=%v", legacy, settings)
		}
	}
	if _, ok := settings["debrid_services"]; !ok {
		t.Fatalf("expected debrid_services persisted by migration")
	}
}

func TestRuntimeLegacyMigrationDoesNotOverrideExistingServices(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "")
	st := openStore(t)
	seed(t, st, map[string]any{
		"debrid_services": []config.DebridServiceConfig{{ID: "alldebrid", Enabled: true, Credentials: map[string]string{"apiKey": "ad-key"}}},
		"torbox_api_key":  "stale-key",
		"dedup_releases":  true,
		"dedup_volumes":   false,
	})

	cur := newRuntime(t, config.Load(), st).Current()
	if len(cur.DebridServices) != 1 || cur.DebridServices[0].ID != "alldebrid" {
		t.Fatalf("existing debrid_services must win over legacy keys, got %+v", cur.DebridServices)
	}
	if !cur.DedupReleases {
		t.Fatalf("existing dedup_releases must win over dedup_volumes")
	}
}

func TestRuntimeUpdateDebridServicesNormalizesAndNotifies(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "")
	st := openStore(t)
	rt := newRuntime(t, config.Load(), st)
	var notified int
	rt.Subscribe(func(old, cur config.Config) {
		notified++
		if len(old.DebridServices) != 0 || len(cur.DebridServices) != 2 {
			t.Errorf("unexpected service diff: old=%v new=%v", old.DebridServices, cur.DebridServices)
		}
	})

	updated, err := rt.UpdateDebridServices(context.Background(), []config.DebridServiceConfig{
		{ID: " RealDebrid ", Enabled: true, Credentials: map[string]string{"apiKey": " rd-key ", "blank": "  "}},
		{ID: "realdebrid", Enabled: false},
		{ID: "", Enabled: true},
		{ID: "torbox", Enabled: false, Credentials: map[string]string{"apiKey": "tb-key"}},
	})
	if err != nil {
		t.Fatalf("update services: %v", err)
	}
	if notified != 1 {
		t.Fatalf("expected one notification, got %d", notified)
	}
	want := []config.DebridServiceConfig{
		{ID: "realdebrid", Enabled: true, Credentials: map[string]string{"apiKey": "rd-key"}},
		{ID: "torbox", Enabled: false, Credentials: map[string]string{"apiKey": "tb-key"}},
	}
	if !reflect.DeepEqual(updated.DebridServices, want) {
		t.Fatalf("unexpected normalized services: %+v", updated.DebridServices)
	}
	if secrets := updated.SensitiveSecrets(); len(secrets) != 2 {
		t.Fatalf("expected provider credentials registered as secrets, got %v", secrets)
	}
}

func TestSettingsViewShape(t *testing.T) {
	t.Setenv("KOMABOX_ADMIN_KEY", "admin-secret")
	t.Setenv("KOMABOX_ACCESS_TOKEN", "")
	t.Setenv("KOMABOX_P2P_DISABLED", "true")
	t.Setenv("KOMABOX_DEFAULT_UNCACHED_POLICY", "p2p")
	view := config.Load().SettingsView()

	for _, key := range []string{
		"nyaaUrl", "defaultUncachedPolicy", "defaultSort", "defaultCategory", "storageLimitBytes",
		"debridCacheLimitBytes", "p2pDisabled", "p2pSeedRatio", "p2pSeedMaxDurationSec", "p2pMaxUploadBps",
		"p2pMaxDownloadBps", "cacheBypass", "hideUncachedTorrents", "dedupReleases", "hideChapters",
		"seriesAdminMode", "setupCompleted", "deleteUncachedProbe", "hasAdminKey", "hasApiToken",
		"logLevel", "logFormat", "logSensitiveInfo", "logViewerMaxMb",
	} {
		if _, ok := view[key]; !ok {
			t.Errorf("settings view missing %q", key)
		}
	}
	for _, legacy := range []string{"torboxEnabled", "hasTorboxApiKey", "torboxApiKeyMasked"} {
		if _, ok := view[legacy]; ok {
			t.Errorf("settings view must not expose legacy key %q", legacy)
		}
	}
	if view["defaultUncachedPolicy"] != config.UncachedPolicyDebrid {
		t.Errorf("expected p2p policy clamped to debrid when P2P is disabled, got %v", view["defaultUncachedPolicy"])
	}
	if view["hasAdminKey"] != true || view["hasApiToken"] != false {
		t.Errorf("unexpected credential flags: admin=%v token=%v", view["hasAdminKey"], view["hasApiToken"])
	}
}

func TestRuntimeLegacyMigrationPreservesSQLiteOverridesWhenEnvKeySet(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "env-torbox-key")
	t.Setenv("KOMABOX_REALDEBRID_API_KEY", "")
	st := openStore(t)
	seed(t, st, map[string]any{
		"torbox_api_key": "dashboard-override-key",
		"torbox_enabled": false,
	})

	cur := newRuntime(t, config.Load(), st).Current()
	if len(cur.DebridServices) != 1 || cur.DebridServices[0].ID != "torbox" {
		t.Fatalf("expected single torbox entry, got %+v", cur.DebridServices)
	}
	if cur.DebridServices[0].Enabled {
		t.Fatalf("expected legacy torbox_enabled=false to override env default")
	}
	if got := cur.DebridServices[0].Credentials["apiKey"]; got != "dashboard-override-key" {
		t.Fatalf("expected legacy torbox_api_key to override env key, got %q", got)
	}
	settings, _ := st.GetAllSettings(context.Background())
	if _, ok := settings["torbox_api_key"]; ok {
		t.Fatalf("expected legacy torbox_api_key deleted")
	}
	if _, ok := settings["debrid_services"]; !ok {
		t.Fatalf("expected migrated debrid_services persisted")
	}
}

func TestRuntimeRejectsSeedDurationOverflow(t *testing.T) {
	st := openStore(t)
	rt := newRuntime(t, config.Load(), st)
	overflow := math.MaxInt64/int64(time.Second) + 1
	raw, _ := json.Marshal(overflow)
	_, err := rt.Update(context.Background(), map[string]json.RawMessage{
		"p2pSeedMaxDurationSec": raw,
	})
	var patchErr *config.PatchError
	if !errors.As(err, &patchErr) {
		t.Fatalf("expected *PatchError on duration overflow, got %v", err)
	}
}

func TestRuntimeCurrentClonesAndUpdateDebridServicesFuncIsAtomic(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "")
	st := openStore(t)
	rt := newRuntime(t, config.Load(), st)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := rt.UpdateDebridServicesFunc(context.Background(), func(cur []config.DebridServiceConfig) []config.DebridServiceConfig {
			return append(cur, config.DebridServiceConfig{ID: "torbox", Enabled: true, Credentials: map[string]string{"apiKey": "tb"}})
		})
		if err != nil {
			t.Errorf("torbox update failed: %v", err)
		}
	}()
	go func() {
		defer wg.Done()
		_, err := rt.UpdateDebridServicesFunc(context.Background(), func(cur []config.DebridServiceConfig) []config.DebridServiceConfig {
			return append(cur, config.DebridServiceConfig{ID: "realdebrid", Enabled: true, Credentials: map[string]string{"apiKey": "rd"}})
		})
		if err != nil {
			t.Errorf("realdebrid update failed: %v", err)
		}
	}()
	wg.Wait()

	snap := rt.Current()
	if len(snap.DebridServices) != 2 {
		t.Fatalf("expected both concurrent service updates preserved, got %+v", snap.DebridServices)
	}
	// Mutating snapshot must not mutate Runtime's internal state.
	snap.DebridServices[0].Credentials["apiKey"] = "mutated"
	snap.DebridServices[0].Enabled = false
	fresh := rt.Current()
	if !fresh.DebridServices[0].Enabled || fresh.DebridServices[0].Credentials["apiKey"] == "mutated" {
		t.Fatalf("Current() must return isolated DebridServices clone, got %+v", fresh.DebridServices)
	}
}
