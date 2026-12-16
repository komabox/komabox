// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/reload"
	"github.com/komabox/komabox/internal/store"
)

func TestAdminLogsEndpointsAndRuntimeSettings(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api-logs.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	prev := slog.Default()
	defer slog.SetDefault(prev)

	var console bytes.Buffer
	logMgr, err := logging.Setup(logging.Options{
		Writer:      &console,
		Level:       "info",
		Format:      "text",
		Color:       "false",
		LogsDir:     filepath.Join(t.TempDir(), "logs"),
		ViewerMaxMB: 2,
		Secrets:     []string{"top-secret-admin-key"},
	})
	if err != nil {
		t.Fatalf("logging.Setup: %v", err)
	}
	defer logMgr.Close()

	cfg := config.Load()
	cfg.AdminKey = "top-secret-admin-key"
	cfg.LogLevel = "info"
	cfg.LogFormat = "text"
	cfg.LogViewerMaxMB = 2

	rt := testRuntime(t, cfg)
	reload.Subscribe(rt, reload.Targets{Logs: logMgr})
	h := NewRouterWithDeps(Dependencies{
		Runtime: rt,
		Store:   st,
		Logs:    logMgr,
	})

	// Unauthorized access to logs must be rejected.
	req := httptest.NewRequest(http.MethodGet, "/admin/api/logs", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin key, got %d", rec.Code)
	}

	// Emit a couple of scoped logs and an authenticated request with custom X-Request-ID.
	req2 := httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil)
	req2.Header.Set("Authorization", "Bearer top-secret-admin-key")
	req2.Header.Set("X-Request-ID", "trace-42")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("overview expected 200, got %d", rec2.Code)
	}
	if gotID := rec2.Header().Get("X-Request-ID"); gotID != "trace-42" {
		t.Fatalf("expected X-Request-ID trace-42, got %q", gotID)
	}

	logging.Module("stream").WarnContext(logging.WithRequestID(context.Background(), "trace-42"),
		"debrid stream failed with top-secret-admin-key",
		"title", "Sample Series Vol. 1",
		"apiKey", "raw-provider-secret",
	)

	// Query logs filtered by requestId.
	req3 := httptest.NewRequest(http.MethodGet, "/admin/api/logs?requestId=trace-42", nil)
	req3.Header.Set("Authorization", "Bearer top-secret-admin-key")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("GET /admin/api/logs expected 200, got %d: %s", rec3.Code, rec3.Body.String())
	}
	var logsResp logging.QueryResult
	if err := json.Unmarshal(rec3.Body.Bytes(), &logsResp); err != nil {
		t.Fatalf("unmarshal logs response: %v", err)
	}
	if !logsResp.Enabled {
		t.Fatalf("expected logs enabled")
	}
	if len(logsResp.Entries) < 2 {
		t.Fatalf("expected at least 2 entries for trace-42, got %d", len(logsResp.Entries))
	}
	// Ensure redaction worked in API response.
	if strings.Contains(rec3.Body.String(), "top-secret-admin-key") || strings.Contains(rec3.Body.String(), "raw-provider-secret") {
		t.Fatalf("logs API response leaked secret: %s", rec3.Body.String())
	}

	// Test export endpoint (text and jsonl).
	reqExp := httptest.NewRequest(http.MethodGet, "/admin/api/logs/export?format=text&module=stream", nil)
	reqExp.Header.Set("Authorization", "Bearer top-secret-admin-key")
	recExp := httptest.NewRecorder()
	h.ServeHTTP(recExp, reqExp)
	if recExp.Code != http.StatusOK {
		t.Fatalf("export text expected 200, got %d", recExp.Code)
	}
	if !strings.Contains(recExp.Body.String(), "| WARN  | [stream] [req=trace-42]") {
		t.Fatalf("unexpected exported text: %s", recExp.Body.String())
	}

	// Test hot-reloading logLevel & logFormat via PUT /admin/api/settings.
	settingsBody := `{"logLevel":"debug","logFormat":"json"}`
	reqSet := httptest.NewRequest(http.MethodPut, "/admin/api/settings", strings.NewReader(settingsBody))
	reqSet.Header.Set("Authorization", "Bearer top-secret-admin-key")
	reqSet.Header.Set("Content-Type", "application/json")
	recSet := httptest.NewRecorder()
	h.ServeHTTP(recSet, reqSet)
	if recSet.Code != http.StatusOK {
		t.Fatalf("PUT settings expected 200, got %d: %s", recSet.Code, recSet.Body.String())
	}
	if logMgr.Level() != "debug" || logMgr.Format() != "json" {
		t.Fatalf("expected hot-reloaded debug/json, got level=%q format=%q", logMgr.Level(), logMgr.Format())
	}

	// Test SSE stream receives newly emitted log entries.
	streamCtx, cancel := context.WithCancel(context.Background())
	reqSSE := httptest.NewRequest(http.MethodGet, "/admin/api/logs/stream?module=catalog", nil).WithContext(streamCtx)
	reqSSE.Header.Set("Authorization", "Bearer top-secret-admin-key")
	recSSE := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		h.ServeHTTP(recSSE, reqSSE)
		close(done)
	}()

	time.Sleep(40 * time.Millisecond)
	logging.Module("catalog").Info("live sse catalog event", "seriesId", "al:100")
	time.Sleep(40 * time.Millisecond)
	cancel()
	<-done

	if recSSE.Code != http.StatusOK {
		t.Fatalf("SSE expected 200, got %d", recSSE.Code)
	}
	if !strings.Contains(recSSE.Body.String(), "event: log") || !strings.Contains(recSSE.Body.String(), "live sse catalog event") {
		t.Fatalf("expected SSE stream to contain live event, got:\n%s", recSSE.Body.String())
	}

	// Test DELETE /admin/api/logs clears previous entries.
	reqDel := httptest.NewRequest(http.MethodDelete, "/admin/api/logs", nil)
	reqDel.Header.Set("Authorization", "Bearer top-secret-admin-key")
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE /admin/api/logs expected 200, got %d", recDel.Code)
	}
	// After clear, only the audit entry (and the debug HTTP request entry since level=debug) should remain.
	after := logMgr.Store().Query(logging.Query{Modules: []string{"admin"}})
	if len(after.Entries) != 1 || !strings.Contains(after.Entries[0].Message, "cleared") {
		t.Fatalf("expected 1 admin audit entry after clear, got %d: %#v", len(after.Entries), after.Entries)
	}
	afterAll := logMgr.Store().Query(logging.Query{})
	if len(afterAll.Entries) > 2 {
		t.Fatalf("expected at most 2 entries after clear (audit + debug http), got %d: %#v", len(afterAll.Entries), afterAll.Entries)
	}
}

func TestExtractClientIPCloudflareAndProxyHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.RemoteAddr = "192.168.65.1:54321"
	req.Header.Set("X-Real-IP", "10.0.0.5")
	req.Header.Set("X-Forwarded-For", "198.51.100.20, 10.0.0.5")
	req.Header.Set("CF-Connecting-IP", "203.0.113.42")
	if got := extractClientIP(req); got != "203.0.113.42" {
		t.Fatalf("expected CF-Connecting-IP 203.0.113.42, got %q", got)
	}

	req.Header.Del("CF-Connecting-IP")
	req.Header.Set("True-Client-IP", "203.0.113.77")
	if got := extractClientIP(req); got != "203.0.113.77" {
		t.Fatalf("expected True-Client-IP 203.0.113.77, got %q", got)
	}

	req.Header.Del("True-Client-IP")
	if got := extractClientIP(req); got != "198.51.100.20" {
		t.Fatalf("expected first X-Forwarded-For 198.51.100.20, got %q", got)
	}
}
