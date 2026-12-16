// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/stream"
)

func TestAdminSettingsRejectInvalidPatchAtomically(t *testing.T) {
	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	rt := testRuntime(t, cfg)
	router := withTestAdmin(NewRouter(rt, nil, nil, nil))

	put := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/admin/api/settings", bytes.NewBufferString(body)))
		return rec
	}

	rec := put(`{"storageLimitBytes": 777, "nyaaUrl": "ftp://mirror.example.test"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid nyaaUrl, got %d body=%s", rec.Code, rec.Body.String())
	}
	rec = put(`{"cacheBypass": true, "storageLimitBytes": -5}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative limit, got %d body=%s", rec.Code, rec.Body.String())
	}
	if cur := rt.Current(); cur.StorageLimitBytes != 0 || cur.CacheBypass || cur.NyaaURL != "" {
		t.Fatalf("rejected patches must not apply any field: %+v", cur)
	}

	rec = put(`{"storageLimitBytes": 777, "nyaaUrl": "https://mirror.example.test/"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid patch, got %d body=%s", rec.Code, rec.Body.String())
	}
	var view map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatalf("decode settings view: %v", err)
	}
	if view["nyaaUrl"] != "https://mirror.example.test" || view["storageLimitBytes"] != float64(777) {
		t.Fatalf("unexpected settings view: %+v", view)
	}
	if _, ok := view["torboxEnabled"]; ok {
		t.Fatalf("legacy TorBox keys must not be exposed: %+v", view)
	}

	rec = put(`{"nyaaUrl": null}`)
	if rec.Code != http.StatusOK || rt.Current().NyaaURL != cfg.NyaaURL {
		t.Fatalf("expected null to reset nyaaUrl to the bootstrap value, code=%d nyaa=%q", rec.Code, rt.Current().NyaaURL)
	}
}

func TestAdminSettingsAndServicesShareRuntimeFanOut(t *testing.T) {
	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	rt := testRuntime(t, cfg)
	var notifications int
	rt.Subscribe(func(_, _ config.Config) { notifications++ })
	router := withTestAdmin(NewRouter(rt, nil, nil, nil))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/admin/api/settings", bytes.NewBufferString(`{"hideChapters": false}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("settings update failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/admin/api/services/torbox", bytes.NewBufferString(`{"enabled":true,"credentials":{"apiKey":"tb-1234567890"}}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("service update failed: %d %s", rec.Code, rec.Body.String())
	}
	if notifications != 2 {
		t.Fatalf("expected both admin paths to publish through the runtime, got %d notifications", notifications)
	}
	var foundTorbox bool
	for _, svc := range rt.Current().DebridServices {
		if svc.ID == "torbox" && svc.Enabled && svc.Credentials["apiKey"] == "tb-1234567890" {
			foundTorbox = true
			break
		}
	}
	if !foundTorbox {
		t.Fatalf("expected torbox saved via runtime, got %+v", rt.Current().DebridServices)
	}
}

func TestAdminConcurrentServiceUpdatesPreserveBothChanges(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "")
	t.Setenv("KOMABOX_REALDEBRID_API_KEY", "")
	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	rt := testRuntime(t, cfg)
	router := withTestAdmin(NewRouter(rt, nil, nil, nil))

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/admin/api/services/torbox",
			bytes.NewBufferString(`{"enabled":true,"credentials":{"apiKey":"tb-concurrent"}}`)))
		if rec.Code != http.StatusOK {
			t.Errorf("torbox update failed: %d %s", rec.Code, rec.Body.String())
		}
	}()
	go func() {
		defer wg.Done()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/admin/api/services/realdebrid",
			bytes.NewBufferString(`{"enabled":true,"credentials":{"apiKey":"rd-concurrent"}}`)))
		if rec.Code != http.StatusOK {
			t.Errorf("realdebrid update failed: %d %s", rec.Code, rec.Body.String())
		}
	}()
	wg.Wait()

	byID := make(map[string]config.DebridServiceConfig)
	for _, svc := range rt.Current().DebridServices {
		byID[svc.ID] = svc
	}
	if !byID["torbox"].Enabled || byID["torbox"].Credentials["apiKey"] != "tb-concurrent" {
		t.Fatalf("lost torbox update: %+v", byID)
	}
	if !byID["realdebrid"].Enabled || byID["realdebrid"].Credentials["apiKey"] != "rd-concurrent" {
		t.Fatalf("lost realdebrid update: %+v", byID)
	}
}

func TestAdminCachePurgeAllCachesPurgesDebridDiskCache(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "purge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.TorrentDir = filepath.Join(tmp, "torrents")

	eng := stream.NewEngine(cfg, st, nil, nil, nil, nil)
	defer eng.Close()

	rarFile := filepath.Join(cfg.DebridCacheDir(), "1111111111111111111111111111111111111111", "vol1.cbr")
	if err := os.MkdirAll(filepath.Dir(rarFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rarFile, []byte("cached-rar-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime: testRuntime(t, cfg),
		Store:   st,
		Stream:  eng,
	}))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/api/cache/purge",
		bytes.NewBufferString(`{"scope":"all_caches"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on all_caches purge, got %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(rarFile); !os.IsNotExist(err) {
		t.Fatalf("expected on-disk Debrid RAR cache file purged for all_caches, stat err=%v", err)
	}
}
