// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
)

type stubPageArchive struct{}

func (stubPageArchive) PageCount() int                  { return 1 }
func (stubPageArchive) PageName(int) (string, error)    { return "001.png", nil }
func (stubPageArchive) Close() error                    { return nil }
func (stubPageArchive) OpenPage(context.Context, int) (io.ReadCloser, string, string, error) {
	return io.NopCloser(bytes.NewReader(nil)), "001.png", "image/png", nil
}

func TestDebridRARCacheLimitUsageAndPurge(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Load()
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DebridCacheLimitBytes = 10

	eng := NewEngine(cfg, nil, nil, nil, nil, nil)
	defer eng.Close()

	cacheDir := cfg.DebridCacheDir()
	if err := os.MkdirAll(filepath.Join(cacheDir, "hash"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(cacheDir, "hash", "old.cbr")
	newPath := filepath.Join(cacheDir, "hash", "new.cbr")
	if err := os.WriteFile(oldPath, bytes.Repeat([]byte("x"), 20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, bytes.Repeat([]byte("y"), 20), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(oldPath, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	_ = os.Chtimes(newPath, now.Add(-time.Hour), now.Add(-time.Hour))

	if got := eng.DebridCacheBytes(); got != 40 {
		t.Fatalf("expected 40 bytes before eviction, got %d", got)
	}

	if err := eng.EnforceDebridCacheLimit(context.Background()); err != nil {
		t.Fatalf("EnforceDebridCacheLimit failed: %v", err)
	}
	if _, statErr := os.Stat(oldPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected oldest debrid cache file to be evicted, err=%v", statErr)
	}
	if _, statErr := os.Stat(newPath); statErr != nil {
		t.Fatalf("expected newest debrid cache file to remain, err=%v", statErr)
	}
	if got := eng.DebridCacheBytes(); got != 20 {
		t.Fatalf("expected 20 bytes after eviction, got %d", got)
	}

	if err := eng.PurgeDebridCache(); err != nil {
		t.Fatalf("PurgeDebridCache failed: %v", err)
	}
	if got := eng.DebridCacheBytes(); got != 0 {
		t.Fatalf("expected 0 bytes after purge, got %d", got)
	}
}

func TestDebridRARCacheEvictionAndPurgeDropArchiveHandlesAndActivityCheck(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Load()
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.TorrentDir = filepath.Join(tmp, "torrents")

	eng := NewEngine(cfg, nil, nil, nil, nil, nil)
	defer eng.Close()

	hash := "1111111111111111111111111111111111111111"
	dst, ok := eng.debridRARCachePath(hash, "Series/v02.cbr")
	if !ok {
		t.Fatalf("expected valid debrid RAR cache path")
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	if !eng.hasDebridRARActivity(hash, "Series/v02.cbr") {
		t.Fatalf("expected existing cached RAR file to report Debrid RAR activity")
	}
	if eng.hasDebridRARActivity(hash, "Series/v02.cbz") {
		t.Fatalf("non-RAR archive should not report Debrid RAR activity")
	}

	tok, err := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{InfoHash: hash, FileIndex: 1})
	if err != nil {
		t.Fatal(err)
	}
	eng.archives.Put(tok, stubPageArchive{})
	eng.EvictInfoHash(hash)
	if _, found := eng.archives.Get(tok); found {
		t.Fatalf("expected EvictInfoHash to evict cached archive handle for %s", hash)
	}
}
