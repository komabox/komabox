// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package reload

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/stream"
	"github.com/komabox/komabox/internal/transfer"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSubscribeReloadsLogsNyaaAndDebrid(t *testing.T) {
	t.Setenv("KOMABOX_TORBOX_API_KEY", "")
	t.Setenv("KOMABOX_REALDEBRID_API_KEY", "")
	t.Setenv("KOMABOX_PREMIUMIZE_API_KEY", "")
	t.Setenv("KOMABOX_ALLDEBRID_API_KEY", "")
	t.Setenv("KOMABOX_DEBRIDLINK_API_KEY", "")

	st, err := store.Open(filepath.Join(t.TempDir(), "reload.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rt, err := config.NewRuntime(context.Background(), config.Load(), st)
	if err != nil {
		t.Fatal(err)
	}

	logs, err := logging.NewManager(logging.Options{
		Writer:           io.Discard,
		LogsDir:          t.TempDir(),
		ViewerMaxMB:      0,
		BufferMaxEntries: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer logs.Close()

	var requestedURL string
	nyaaClient := nyaa.NewClient("", "test-agent", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requestedURL = r.URL.String()
			return nil, fmt.Errorf("stop request")
		}),
	})
	debMgr := debrid.NewManager(nil, st)

	Subscribe(rt, Targets{Logs: logs, Nyaa: nyaaClient, Debrid: debMgr})

	var patch map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{
		"logLevel": "debug",
		"logFormat": "json",
		"nyaaUrl": "https://mirror.example.test"
	}`), &patch); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Update(context.Background(), patch); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if logs.Level() != "debug" || logs.Format() != "json" {
		t.Fatalf("expected logs target reloaded, got level=%q format=%q", logs.Level(), logs.Format())
	}
	if _, _, err := nyaaClient.FetchMetainfo(context.Background(), "/download/1.torrent"); err == nil {
		t.Fatal("expected transport error")
	}
	if !strings.HasPrefix(requestedURL, "https://mirror.example.test/") {
		t.Fatalf("expected Nyaa base URL reloaded, requested %q", requestedURL)
	}

	if _, err := rt.UpdateDebridServices(context.Background(), []config.DebridServiceConfig{{
		ID:          "torbox",
		Enabled:     true,
		Credentials: map[string]string{"apiKey": "sample-key"},
	}}); err != nil {
		t.Fatalf("UpdateDebridServices: %v", err)
	}
	if got := debMgr.ProviderName(); got != "torbox" {
		t.Fatalf("expected debrid target reloaded with torbox, got %q", got)
	}
}

func TestSubscribeReloadsStorageTransferAndStreamLimits(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "reload-limits.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	baseCfg := config.Load()
	baseCfg.DataDir = filepath.Join(tmp, "data")
	baseCfg.TorrentDir = filepath.Join(tmp, "torrents")
	baseCfg.StorageLimitBytes = 0
	baseCfg.DebridCacheLimitBytes = 0
	if err := os.MkdirAll(baseCfg.TorrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(baseCfg.DebridCacheDir(), "hash"), 0o700); err != nil {
		t.Fatal(err)
	}

	rt, err := config.NewRuntime(context.Background(), baseCfg, st)
	if err != nil {
		t.Fatal(err)
	}
	storageMgr := storage.NewManager(rt.Current(), st)
	transferMgr := transfer.NewManager(rt.Current(), st, storageMgr, nil, nil, nil, nil)
	streamEng := stream.NewEngine(rt.Current(), st, storageMgr, nil, nil, nil)
	defer streamEng.Close()

	// Seed an unpinned torrent and two old Debrid RAR cache files.
	ctx := context.Background()
	hash := "1111111111111111111111111111111111111111"
	torFile := filepath.Join(baseCfg.TorrentDir, "sample.cbz")
	if err := os.WriteFile(torFile, bytes.Repeat([]byte("a"), 64), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: hash, State: "completed", StoragePath: torFile, Pinned: false, LastAccessed: 10,
	})

	oldRAR := filepath.Join(baseCfg.DebridCacheDir(), "hash", "old.cbr")
	newRAR := filepath.Join(baseCfg.DebridCacheDir(), "hash", "new.cbr")
	_ = os.WriteFile(oldRAR, bytes.Repeat([]byte("b"), 40), 0o644)
	_ = os.WriteFile(newRAR, bytes.Repeat([]byte("c"), 40), 0o644)
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(oldRAR, past, past)
	_ = os.Chtimes(newRAR, past.Add(time.Hour), past.Add(time.Hour))

	Subscribe(rt, Targets{
		Context:  ctx,
		Transfer: transferMgr,
		Storage:  storageMgr,
		Stream:   streamEng,
	})

	var patch map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"storageLimitBytes": 10, "debridCacheLimitBytes": 50}`), &patch); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Update(ctx, patch); err != nil {
		t.Fatalf("Update limits: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		_, errTor := os.Stat(torFile)
		_, errRAR := os.Stat(oldRAR)
		if os.IsNotExist(errTor) && os.IsNotExist(errRAR) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("expected async storage & debrid cache eviction after limit update")
}
