// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/komabox/komabox/internal/config"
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
	if svc, ok := rt.Current().DebridService("torbox"); !ok || !svc.Enabled || svc.Credentials["apiKey"] != "tb-1234567890" {
		t.Fatalf("expected torbox saved via runtime, got %+v ok=%v", svc, ok)
	}
}
