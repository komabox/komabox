// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

func TestAnalyzeStorageAndCleanupWithTransferController(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "analyze.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	ctx := context.Background()

	// 1. Adopted torrent with an unreadable CBZ (protected unless includeProtected=true).
	extHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	extDir := filepath.Join(torrentDir, "External Series")
	_ = os.MkdirAll(extDir, 0o755)
	brokenData := []byte("corrupt-cbz-bytes")
	brokenPath := filepath.Join(extDir, "v01.cbz")
	_ = os.WriteFile(brokenPath, brokenData, 0o644)
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: extHash, Title: "External Series", Size: int64(len(brokenData))}})
	_ = st.ReplaceTorrentFiles(ctx, extHash, []store.TorrentFileRecord{
		{InfoHash: extHash, FileIndex: 0, Path: "External Series/v01.cbz", Size: int64(len(brokenData)), IsArchive: true},
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: extHash, State: "completed", StoragePath: extDir, External: true, Pinned: true, SelectedFiles: []int{0},
	})

	// 2. Unpinned P2P torrent with: file 0 valid CBZ but incomplete live pieces, file 1 missing, file 2 size mismatch.
	p2pHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	p2pDir := filepath.Join(torrentDir, "P2P Series")
	_ = os.MkdirAll(p2pDir, 0o755)
	v0Path := filepath.Join(p2pDir, "v01.cbz")
	writeSampleCBZ(t, v0Path)
	v0Info, _ := os.Stat(v0Path)
	v2Path := filepath.Join(p2pDir, "v03.cbz")
	_ = os.WriteFile(v2Path, []byte("short"), 0o644)

	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: p2pHash, Title: "P2P Series", Size: v0Info.Size() + 500 + 200}})
	_ = st.ReplaceTorrentFiles(ctx, p2pHash, []store.TorrentFileRecord{
		{InfoHash: p2pHash, FileIndex: 0, Path: "P2P Series/v01.cbz", Size: v0Info.Size(), IsArchive: true},
		{InfoHash: p2pHash, FileIndex: 1, Path: "P2P Series/v02.cbz", Size: 500, IsArchive: true},
		{InfoHash: p2pHash, FileIndex: 2, Path: "P2P Series/v03.cbz", Size: 200, IsArchive: true},
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: p2pHash, State: "downloading", StoragePath: p2pDir, SelectedFiles: []int{0, 1, 2},
	})

	ctrl := &fakeTransferController{
		liveProgress: map[string][2]int64{
			p2pHash: {10, v0Info.Size()},
		},
	}
	mgr := NewManager(cfg, st)
	mgr.SetController(ctrl)

	analysis, err := mgr.AnalyzeStorage(ctx)
	if err != nil {
		t.Fatalf("AnalyzeStorage: %v", err)
	}
	if analysis.UnreadableCount != 1 || analysis.IncompleteCount != 1 || analysis.MissingCount != 1 || analysis.SizeMismatchCount != 1 {
		t.Fatalf("unexpected analysis counts: %+v", analysis)
	}

	// Cleanup with includeProtected=false skips pinned/external but cleans all 3 P2P issues and syncs selection.
	res, err := mgr.CleanupStorageIssues(ctx, analysis.Issues, false)
	if err != nil {
		t.Fatalf("CleanupStorageIssues: %v", err)
	}
	if res.SkippedProtected != 1 || res.CleanedIssues != 3 || res.RemovedFiles != 2 {
		t.Fatalf("unexpected cleanup result: %+v", res)
	}
	if !slices.Equal(ctrl.syncedFiles[p2pHash], []int{}) {
		t.Fatalf("expected synced selected files empty after cleanup, got %v", ctrl.syncedFiles[p2pHash])
	}
	if _, err := os.Stat(brokenPath); err != nil {
		t.Fatalf("expected protected external file to remain, err=%v", err)
	}

	// Active readers are always skipped even when includeProtected=true.
	ctrl.activeReaders = map[string]bool{extHash: true}
	resActive, err := mgr.CleanupStorageIssues(ctx, analysis.Issues, true)
	if err != nil {
		t.Fatalf("CleanupStorageIssues(active): %v", err)
	}
	if resActive.SkippedProtected != 1 {
		t.Fatalf("expected active-reader torrent to be skipped, got %+v", resActive)
	}
	if _, err := os.Stat(brokenPath); err != nil {
		t.Fatalf("expected active-reader file to remain, err=%v", err)
	}
}
