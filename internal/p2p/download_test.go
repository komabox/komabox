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
