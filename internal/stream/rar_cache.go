// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/archive"
)

// startDebridRARDownload starts (or joins) a background RAR/CBR cache download.
// A nil progress result means the archive is already cached on disk.
func (e *Engine) startDebridRARDownload(providerName, infoHash, dst, cdnURL string, maxBytes int64) (*rarDownloadProgress, error) {
	now := time.Now()
	e.downloadsMu.Lock()
	if _, err := os.Stat(dst); err == nil {
		e.downloadsMu.Unlock()
		return nil, nil
	}
	if existing := e.rarDownloads[dst]; existing != nil {
		if !existing.finished {
			snap := rarProgressSnapshot(existing)
			e.downloadsMu.Unlock()
			return snap, nil
		}
		if existing.err != nil && now.Sub(existing.finishedAt) < rarDownloadRetryDelay {
			err := existing.err
			e.downloadsMu.Unlock()
			return nil, rarCacheError{err: err}
		}
		delete(e.rarDownloads, dst)
	}
	if e.rarDownloads == nil {
		e.rarDownloads = make(map[string]*rarCacheDownload)
	}
	entry := &rarCacheDownload{
		lastProgressAt: now,
		total:          -1,
	}
	e.rarDownloads[dst] = entry
	snap := rarProgressSnapshot(entry)
	e.downloadsMu.Unlock()

	go e.runRARDownload(providerName, infoHash, dst, cdnURL, maxBytes, entry)
	return snap, nil
}

func (e *Engine) runRARDownload(providerName, infoHash, dst, cdnURL string, maxBytes int64, entry *rarCacheDownload) {
	err := archive.DownloadToFileWithLimitProgress(context.Background(), e.downloadHTTP, cdnURL, dst, maxBytes, func(written, total int64) {
		e.updateRARProgress(entry, written, total)
	})
	if err == nil {
		e.invalidateDebridCacheBytes()
		_ = e.EnforceDebridCacheLimit(context.Background())
	}

	e.downloadsMu.Lock()
	entry.finished = true
	entry.finishedAt = time.Now()
	entry.err = err
	if err == nil {
		delete(e.rarDownloads, dst)
	}
	e.downloadsMu.Unlock()

	if err != nil {
		logger.Warn("debrid rar cache download failed", "infoHash", infoHash, "provider", providerName, "err", err)
	}
}

func (e *Engine) updateRARProgress(entry *rarCacheDownload, written, total int64) {
	now := time.Now()
	e.downloadsMu.Lock()
	entry.written = written
	entry.total = total
	if elapsed := now.Sub(entry.lastProgressAt); elapsed >= rarProgressMinInterval {
		delta := written - entry.lastProgressBytes
		if delta >= 0 {
			entry.speedBps = int64(float64(delta) / elapsed.Seconds())
		}
		entry.lastProgressAt = now
		entry.lastProgressBytes = written
	}
	e.downloadsMu.Unlock()
}

func rarProgressSnapshot(entry *rarCacheDownload) *rarDownloadProgress {
	progress := 0.0
	if entry.total > 0 {
		progress = min(0.99, float64(entry.written)/float64(entry.total))
	}
	return &rarDownloadProgress{Progress: progress, SpeedBps: entry.speedBps}
}

const debridCacheUsageTTL = 10 * time.Second

func (e *Engine) invalidateDebridCacheBytes() {
	if e == nil {
		return
	}
	e.rarUsageMu.Lock()
	e.rarUsageAt = time.Time{}
	e.rarUsageMu.Unlock()
}

// DebridCacheBytes returns the actual on-disk size of the internal Debrid RAR cache (DataDir/debrid),
// cached briefly to avoid repeated directory walks on dashboard refreshes.
func (e *Engine) DebridCacheBytes() int64 {
	if e == nil {
		return 0
	}
	e.rarUsageMu.Lock()
	if !e.rarUsageAt.IsZero() && time.Since(e.rarUsageAt) < debridCacheUsageTTL {
		n := e.rarUsageBytes
		e.rarUsageMu.Unlock()
		return n
	}
	e.rarUsageMu.Unlock()

	dir := strings.TrimSpace(e.getConfig().DebridCacheDir())
	var total int64
	if dir != "" {
		_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if info, statErr := d.Info(); statErr == nil {
				total += info.Size()
			}
			return nil
		})
	}
	e.rarUsageMu.Lock()
	e.rarUsageBytes = total
	e.rarUsageAt = time.Now()
	e.rarUsageMu.Unlock()
	return total
}

// EnforceDebridCacheLimit evicts the oldest internal Debrid RAR cache files when they exceed DebridCacheLimitBytes.
// The newest file and any file modified within the last ten minutes are kept.
func (e *Engine) EnforceDebridCacheLimit(_ context.Context) error {
	if e == nil {
		return nil
	}
	cfg := e.getConfig()
	limit := cfg.DebridCacheLimitBytes
	if limit <= 0 {
		return nil
	}
	type cacheFile struct {
		path string
		size int64
		mod  time.Time
	}
	var files []cacheFile
	var total int64
	_ = filepath.WalkDir(cfg.DebridCacheDir(), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		files = append(files, cacheFile{path: p, size: info.Size(), mod: info.ModTime()})
		total += info.Size()
		return nil
	})
	if total <= limit {
		return nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	now := time.Now()
	evicted := false
	for i := 0; i < len(files)-1 && total > limit; i++ {
		f := files[i]
		if now.Sub(f.mod) < 10*time.Minute {
			continue
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
			evicted = true
			logger.Info("debrid cache limit eviction", "path", f.path, "freedBytes", f.size, "limitBytes", limit)
		}
	}
	if evicted {
		e.invalidateDebridCacheBytes()
	}
	return nil
}

// PurgeDebridCache removes all internal Debrid RAR cache files under DataDir/debrid.
func (e *Engine) PurgeDebridCache() error {
	if e == nil {
		return nil
	}
	dir := strings.TrimSpace(e.getConfig().DebridCacheDir())
	if dir == "" {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	e.invalidateDebridCacheBytes()
	return nil
}
