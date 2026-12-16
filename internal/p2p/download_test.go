// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

func TestStartP2PDownloadPinsAndPersists(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p_dl.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")

	mgr, err := NewManager(cfg, st, storage.NewManager(cfg, st), Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	hash := "2222222222222222222222222222222222222222"
	stOut, err := mgr.StartP2PDownload(ctx, P2PDownloadRequest{
		InfoHash: hash,
		Magnet:   "magnet:?xt=urn:btih:" + hash,
		AllFiles: true,
		Pinned:   true,
	})
	if err != nil {
		t.Fatalf("StartP2PDownload: %v", err)
	}
	if !stOut.Pinned {
		t.Fatalf("expected pinned status, got %+v", stOut)
	}

	rec, err := st.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetP2PTorrent: %v rec=%v", err, rec)
	}
	if !rec.Pinned || rec.State != "downloading" {
		t.Fatalf("expected pinned downloading record, got %+v", rec)
	}
}

func TestStartP2PDownloadReplaceSelectionClearsPendingOnMagnet(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p_replace.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")

	mgr, err := NewManager(cfg, st, storage.NewManager(cfg, st), Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	hash := "3333333333333333333333333333333333333333"
	magnet := "magnet:?xt=urn:btih:" + hash

	// Queue initial file selections before metadata arrives.
	if _, err := mgr.StartP2PDownload(ctx, P2PDownloadRequest{
		InfoHash:    hash,
		Magnet:      magnet,
		FileIndices: []int{0, 1},
	}); err != nil {
		t.Fatalf("initial StartP2PDownload: %v", err)
	}

	mgr.mu.Lock()
	initialPending := len(mgr.pending[hash])
	mgr.mu.Unlock()
	if initialPending != 2 {
		t.Fatalf("expected 2 pending selections, got %d", initialPending)
	}

	// ReplaceSelection with a different file index must clear prior stale pending selections.
	if _, err := mgr.StartP2PDownload(ctx, P2PDownloadRequest{
		InfoHash:         hash,
		Magnet:           magnet,
		FileIndices:      []int{3},
		ReplaceSelection: true,
	}); err != nil {
		t.Fatalf("replace StartP2PDownload: %v", err)
	}

	mgr.mu.Lock()
	replaced := append([]pendingSelection(nil), mgr.pending[hash]...)
	mgr.mu.Unlock()
	if len(replaced) != 1 || replaced[0].fileIndex != 3 {
		t.Fatalf("expected pending selections replaced with [3], got %+v", replaced)
	}

	// ReplaceSelection with empty selection must clear pending selections and pause the torrent.
	if _, err := mgr.StartP2PDownload(ctx, P2PDownloadRequest{
		InfoHash:         hash,
		Magnet:           magnet,
		ReplaceSelection: true,
	}); err != nil {
		t.Fatalf("empty replace StartP2PDownload: %v", err)
	}

	mgr.mu.Lock()
	afterClear := len(mgr.pending[hash])
	mgr.mu.Unlock()
	if afterClear != 0 {
		t.Fatalf("expected 0 pending selections after empty replace, got %d", afterClear)
	}
	rec, err := st.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil || rec.State != "paused" || len(rec.SelectedFiles) != 0 {
		t.Fatalf("expected paused record with empty selection, got rec=%+v err=%v", rec, err)
	}
}
