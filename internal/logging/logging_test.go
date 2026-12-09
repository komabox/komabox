// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseAndNormalizeLevels(t *testing.T) {
	cases := []struct {
		in   string
		want slog.Level
		name string
	}{
		{"trace", LevelTrace, "trace"},
		{"silly", LevelTrace, "trace"},
		{"debug", LevelDebug, "debug"},
		{"verbose", LevelDebug, "debug"},
		{"info", LevelInfo, "info"},
		{"http", LevelInfo, "info"},
		{"warn", LevelWarn, "warn"},
		{"warning", LevelWarn, "warn"},
		{"error", LevelError, "error"},
		{"fatal", LevelFatal, "fatal"},
		{"silent", LevelSilent, "silent"},
		{"off", LevelSilent, "silent"},
		{"", LevelInfo, "info"},
		{"unknown", LevelInfo, "info"},
	}
	for _, tc := range cases {
		if got := ParseLevel(tc.in); got != tc.want {
			t.Errorf("ParseLevel(%q) = %v, want %v", tc.in, got, tc.want)
		}
		if got := NormalizeLevel(tc.in); got != tc.name {
			t.Errorf("NormalizeLevel(%q) = %q, want %q", tc.in, got, tc.name)
		}
	}
}

func TestRedactionDefaultAndBypass(t *testing.T) {
	var buf bytes.Buffer
	mgr, err := NewManager(Options{
		Writer:      &buf,
		Level:       "debug",
		Format:      FormatText,
		Color:       "false",
		ViewerMaxMB: 1,
		Secrets:     []string{"super-secret-debrid-key-12345"},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	ctx := WithRequestID(context.Background(), "req12345")
	mgr.Logger().With("module", "debrid").InfoContext(ctx,
		"fetched url https://api.example.test/v1?token=abc987&foo=bar with super-secret-debrid-key-12345",
		"apiKey", "raw-api-key-value",
		"authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.payload",
		"hasApiToken", true,
		"apiAuthEnabled", true,
		"releaseToken", "eyJoIjoiMTIzNCJ9",
		"note", "Bearer topsecret9999",
	)

	out := buf.String()
	for _, leaked := range []string{
		"super-secret-debrid-key-12345",
		"raw-api-key-value",
		"eyJhbGciOiJIUzI1NiJ9.payload",
		"abc987",
		"topsecret9999",
	} {
		if strings.Contains(out, leaked) {
			t.Errorf("console output leaked sensitive string %q:\n%s", leaked, out)
		}
	}
	if !strings.Contains(out, "hasApiToken=true") {
		t.Errorf("expected boolean flag hasApiToken=true to remain intact:\n%s", out)
	}
	if !strings.Contains(out, "apiAuthEnabled=true") {
		t.Errorf("expected boolean flag apiAuthEnabled=true to remain intact:\n%s", out)
	}
	if !strings.Contains(out, "releaseToken=eyJoIjoiMTIzNCJ9") {
		t.Errorf("expected releaseToken to remain intact:\n%s", out)
	}
	if !strings.Contains(out, "[req=req12345]") {
		t.Errorf("expected requestId in text output:\n%s", out)
	}

	// Verify stored entry is also redacted.
	res := mgr.Store().Query(Query{})
	if len(res.Entries) != 1 {
		t.Fatalf("expected 1 stored entry, got %d", len(res.Entries))
	}
	entry := res.Entries[0]
	if entry.Attrs["apiKey"] != redactedPlaceholder {
		t.Errorf("stored apiKey = %v, want %q", entry.Attrs["apiKey"], redactedPlaceholder)
	}
	if strings.Contains(entry.Message, "super-secret-debrid-key-12345") {
		t.Errorf("stored message leaked secret: %s", entry.Message)
	}

	// Verify SensitiveInfo=true bypasses redaction.
	var sensitiveBuf bytes.Buffer
	mgr2, err := NewManager(Options{
		Writer:        &sensitiveBuf,
		Level:         "info",
		Format:        FormatText,
		Color:         "false",
		SensitiveInfo: true,
		ViewerMaxMB:   0,
		Secrets:       []string{"visible-secret-9999"},
	})
	if err != nil {
		t.Fatalf("NewManager sensitive: %v", err)
	}
	defer mgr2.Close()

	mgr2.Logger().Info("debug secret visible-secret-9999", "apiKey", "plain-key")
	if !strings.Contains(sensitiveBuf.String(), "visible-secret-9999") || !strings.Contains(sensitiveBuf.String(), "apiKey=plain-key") {
		t.Errorf("expected SensitiveInfo=true to preserve values, got:\n%s", sensitiveBuf.String())
	}
}

func TestJSONFormatAndRuntimeReload(t *testing.T) {
	var buf bytes.Buffer
	mgr, err := NewManager(Options{
		Writer:      &buf,
		Level:       "info",
		Format:      FormatJSON,
		Color:       "false",
		ViewerMaxMB: 1,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	ctx := WithRequestID(context.Background(), "deadbeef")
	mgr.Logger().DebugContext(ctx, "hidden debug")
	mgr.Logger().With("module", "catalog").InfoContext(ctx, "browse done", "items", 12)

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 json line, got %d: %q", len(lines), buf.String())
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &payload); err != nil {
		t.Fatalf("unmarshal json log line: %v", err)
	}
	if payload["service"] != "komabox" || payload["module"] != "catalog" || payload["level"] != "info" || payload["requestId"] != "deadbeef" {
		t.Errorf("unexpected json fields: %#v", payload)
	}
	if payload["items"] != float64(12) {
		t.Errorf("expected items=12, got %#v", payload["items"])
	}

	// Switch level to debug and format to text at runtime.
	mgr.SetLevel("debug")
	mgr.SetFormat("text")
	buf.Reset()
	mgr.Logger().With("module", "nyaa").DebugContext(ctx, "rss fallback")
	if !strings.Contains(buf.String(), "| DEBUG | [nyaa] [req=deadbeef] rss fallback") {
		t.Errorf("unexpected text line after runtime reload: %q", buf.String())
	}
}

func TestDynamicModuleAndMinLevelClamp(t *testing.T) {
	// Capture module loggers BEFORE Setup (just like package-level vars).
	catLog := Module("catalog")
	btLog := ModuleWithMinLevel("p2p.torrent", LevelWarn)

	var buf bytes.Buffer
	prev := slog.Default()
	defer slog.SetDefault(prev)

	mgr, err := Setup(Options{
		Writer:      &buf,
		Level:       "trace",
		Format:      FormatText,
		Color:       "false",
		ViewerMaxMB: 1,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	defer mgr.Close()

	Trace(context.Background(), catLog, "trace catalog event", "page", 1)
	btLog.Debug("noisy bt debug")
	btLog.Info("noisy bt info")
	btLog.Warn("real bt warning", "peer", "1.2.3.4")

	out := buf.String()
	if !strings.Contains(out, "| TRACE | [catalog] trace catalog event page=1") {
		t.Errorf("expected trace log from dynamic module:\n%s", out)
	}
	if strings.Contains(out, "noisy bt") {
		t.Errorf("expected ModuleWithMinLevel to suppress debug/info:\n%s", out)
	}
	if !strings.Contains(out, "| WARN  | [p2p.torrent] real bt warning peer=1.2.3.4") {
		t.Errorf("expected warn log from clamped module:\n%s", out)
	}
}

func TestStorePersistenceFilteringAndSubscribe(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(StoreOptions{
		Enabled:          true,
		LogsDir:          dir,
		MaxDiskBytes:     2 * 1024 * 1024,
		BufferMaxEntries: 100,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	ch, unsub := st.Subscribe(8)
	defer unsub()

	now := time.Now().UTC()
	st.Append(Entry{Time: now.Add(-2 * time.Minute), Level: "info", Module: "http", RequestID: "aaa11111", Message: "GET /api/v1/browse", Attrs: map[string]any{"status": 200}})
	st.Append(Entry{Time: now.Add(-1 * time.Minute), Level: "warn", Module: "debrid", RequestID: "aaa11111", Message: "cache miss", Attrs: map[string]any{"title": "Sample Series Vol. 1"}})
	st.Append(Entry{Time: now, Level: "error", Module: "nyaa", RequestID: "bbb22222", Message: "indexer timeout"})

	// Verify live subscription received all 3 entries.
	for i := 0; i < 3; i++ {
		select {
		case got := <-ch:
			if got.ID != uint64(i+1) {
				t.Errorf("subscriber entry %d got id %d", i, got.ID)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for subscriber entry %d", i)
		}
	}

	// Filter by module + search + requestId.
	q1 := st.Query(Query{RequestID: "aaa11111"})
	if q1.TotalMatched != 2 || len(q1.Entries) != 2 {
		t.Fatalf("expected 2 entries for requestId aaa11111, got %d", q1.TotalMatched)
	}
	q2 := st.Query(Query{Search: "sample series", Levels: []string{"warn"}})
	if q2.TotalMatched != 1 || q2.Entries[0].Module != "debrid" {
		t.Fatalf("expected 1 warn entry matching 'sample series', got %#v", q2.Entries)
	}
	if q2.Counts["error"] != 1 || q2.Counts["warn"] != 1 || q2.Counts["info"] != 1 {
		t.Errorf("unexpected counts: %#v", q2.Counts)
	}

	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Re-open store from disk and verify entries survived restart.
	st2, err := NewStore(StoreOptions{
		Enabled:          true,
		LogsDir:          dir,
		MaxDiskBytes:     2 * 1024 * 1024,
		BufferMaxEntries: 100,
	})
	if err != nil {
		t.Fatalf("NewStore reopen: %v", err)
	}
	defer st2.Close()

	reopened := st2.Query(Query{Order: "asc"})
	if len(reopened.Entries) != 3 {
		t.Fatalf("expected 3 entries restored from disk, got %d", len(reopened.Entries))
	}
	if reopened.Entries[2].Message != "indexer timeout" {
		t.Errorf("unexpected last entry after reopen: %#v", reopened.Entries[2])
	}

	cleared, err := st2.Clear()
	if err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if cleared != 3 {
		t.Errorf("Clear returned %d, want 3", cleared)
	}
	if after := st2.Query(Query{}); len(after.Entries) != 0 {
		t.Errorf("expected 0 entries after clear, got %d", len(after.Entries))
	}
}

func TestStoreDiskRotationAndDisabledMode(t *testing.T) {
	dir := t.TempDir()
	// Use small disk cap (128 KiB -> 64 KiB per rolling file) to exercise rotation.
	st, err := NewStore(StoreOptions{
		Enabled:          true,
		LogsDir:          dir,
		MaxDiskBytes:     128 * 1024,
		BufferMaxEntries: 500,
	})
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	payload := strings.Repeat("x", 1024)
	for i := 0; i < 90; i++ {
		st.Append(Entry{Level: "info", Module: "test", Message: payload})
	}
	_ = st.Close()

	if _, err := os.Stat(filepath.Join(dir, rotatedLogFileName)); err != nil {
		t.Errorf("expected rotated log file to exist: %v", err)
	}

	// Disabled store when ViewerMaxMB == 0.
	mgr, err := NewManager(Options{
		Writer:      &bytes.Buffer{},
		Level:       "info",
		ViewerMaxMB: 0,
	})
	if err != nil {
		t.Fatalf("NewManager disabled: %v", err)
	}
	defer mgr.Close()

	mgr.Logger().Info("hello stdout only")
	res := mgr.Store().Query(Query{})
	if res.Enabled {
		t.Errorf("expected store disabled when ViewerMaxMB == 0")
	}
	if len(res.Entries) != 0 {
		t.Errorf("expected 0 entries when disabled, got %d", len(res.Entries))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHTTPTransportLogging(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	defer slog.SetDefault(prev)

	mgr, err := Setup(Options{
		Writer:      &buf,
		Level:       "debug",
		Format:      FormatText,
		Color:       "false",
		ViewerMaxMB: 1,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	defer mgr.Close()

	client := &http.Client{
		Transport: NewHTTPTransport(roundTripFunc(func(r *http.Request) (*http.Response, error) {
			status := http.StatusOK
			if r.Header.Get("Range") != "" {
				status = http.StatusPartialContent
			}
			return &http.Response{
				StatusCode:    status,
				ContentLength: 128,
				Body:          io.NopCloser(strings.NewReader("ok")),
				Header:        make(http.Header),
			}, nil
		})),
	}

	ctx := WithRequestID(context.Background(), "out99999")

	// Regular GET logs at DEBUG.
	req1, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.example.test/v1/items?api_key=secret123", nil)
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatalf("req1: %v", err)
	}
	_ = resp1.Body.Close()

	// Successful Range GET is suppressed at DEBUG (emitted at TRACE only).
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://cdn.example.test/archive.cbz", nil)
	req2.Header.Set("Range", "bytes=0-127")
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("req2: %v", err)
	}
	_ = resp2.Body.Close()

	out := buf.String()
	if !strings.Contains(out, "| DEBUG | [http.client] [req=out99999] outgoing http request") || !strings.Contains(out, "host=api.example.test") {
		t.Errorf("expected DEBUG outgoing request log:\n%s", out)
	}
	if strings.Contains(out, "secret123") {
		t.Errorf("query secret leaked in outgoing request log:\n%s", out)
	}
	if strings.Contains(out, "cdn.example.test") {
		t.Errorf("expected Range request to be suppressed at DEBUG:\n%s", out)
	}

	// Switch to TRACE and confirm Range GET is now logged.
	mgr.SetLevel("trace")
	buf.Reset()
	req3, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://cdn.example.test/archive.cbz", nil)
	req3.Header.Set("Range", "bytes=0-127")
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatalf("req3: %v", err)
	}
	_ = resp3.Body.Close()

	if !strings.Contains(buf.String(), "| TRACE | [http.client] [req=out99999] outgoing http request") || !strings.Contains(buf.String(), `range="bytes=0-127"`) {
		t.Errorf("expected TRACE Range request log:\n%s", buf.String())
	}
}
