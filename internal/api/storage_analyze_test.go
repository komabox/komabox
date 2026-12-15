// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/store"
)

func TestAdminStorageAnalyzeAndCleanup(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "api-storage-analyze.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.AdminKey = testAdminKey
	mgr, err := p2p.NewManager(cfg, st, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	externalDir := filepath.Join(cfg.TorrentDir, "Sample External")
	if err := os.MkdirAll(externalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	broken := []byte("not-a-valid-cbz")
	brokenPath := filepath.Join(externalDir, "Sample Broken.cbz")
	if err := os.WriteFile(brokenPath, broken, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	hash := "efefefefefefefefefefefefefefefefefefefef"
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: hash, Title: "Sample External", Size: int64(len(broken))}})
	_ = st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{{
		InfoHash: hash, FileIndex: 0, Path: "Sample External/Sample Broken.cbz", Size: int64(len(broken)), IsArchive: true,
	}})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: hash, State: "completed", StoragePath: externalDir, External: true, Pinned: true, SelectedFiles: []int{0},
	})

	router := withTestAdmin(NewRouterWithDeps(Dependencies{Config: cfg, Store: st, P2P: mgr}))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/api/storage/analyze", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 analyze, got %d: %s", rec.Code, rec.Body.String())
	}
	var analysis p2p.StorageAnalysis
	if err := json.Unmarshal(rec.Body.Bytes(), &analysis); err != nil {
		t.Fatalf("decode analysis: %v", err)
	}
	if analysis.UnreadableCount != 1 || len(analysis.Issues) != 1 {
		t.Fatalf("expected 1 unreadable issue, got %+v", analysis)
	}

	cleanupBody := bytes.NewBufferString(`{"infoHash":"` + hash + `","fileIndex":0,"includeProtected":true}`)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/api/storage/cleanup", cleanupBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 cleanup, got %d: %s", rec.Code, rec.Body.String())
	}
	var cleanup p2p.StorageCleanupResult
	if err := json.Unmarshal(rec.Body.Bytes(), &cleanup); err != nil {
		t.Fatalf("decode cleanup: %v", err)
	}
	if cleanup.CleanedIssues != 1 || cleanup.RemovedFiles != 1 {
		t.Fatalf("unexpected cleanup result: %+v", cleanup)
	}
	if _, err := os.Stat(brokenPath); !os.IsNotExist(err) {
		t.Fatalf("expected broken file removed, err=%v", err)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/api/storage/analyze", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 analyze after cleanup, got %d: %s", rec.Code, rec.Body.String())
	}
	analysis = p2p.StorageAnalysis{}
	if err := json.Unmarshal(rec.Body.Bytes(), &analysis); err != nil {
		t.Fatalf("decode analysis after cleanup: %v", err)
	}
	if analysis.UnreadableCount != 0 || len(analysis.Issues) != 0 {
		t.Fatalf("expected no issues after cleanup, got %+v", analysis)
	}
}
