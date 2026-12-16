// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/archive"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
)

func (e *Engine) debridRARCachePath(infoHash, filePath string) (string, bool) {
	normHash := strings.ToLower(strings.TrimSpace(infoHash))
	if !nyaa.IsValidInfoHash(normHash) {
		return "", false
	}
	baseName := storage.SanitizeEntryName(path.Base(strings.ReplaceAll(filePath, "\\", "/")), normHash+".cbr")
	cacheDir := strings.TrimSpace(e.getConfig().DebridCacheDir())
	if cacheDir == "" {
		return "", false
	}
	return storage.ResolveContainedNewPath(cacheDir, filepath.Join(cacheDir, normHash, baseName))
}

func (e *Engine) hasDebridRARActivity(infoHash, filePath string) bool {
	ext := strings.ToLower(path.Ext(filePath))
	if ext != ".cbr" && ext != ".rar" {
		return false
	}
	dst, ok := e.debridRARCachePath(infoHash, filePath)
	if !ok {
		return false
	}
	e.downloadsMu.Lock()
	_, active := e.rarDownloads[dst]
	e.downloadsMu.Unlock()
	if active {
		return true
	}
	_, err := os.Stat(dst)
	return err == nil
}

// startDebridRARDownload starts (or joins) a background RAR/CBR cache download.
// A nil progress result means the archive is already cached on disk.
func (e *Engine) startDebridRARDownload(providerName, infoHash, dst, cdnURL string, maxBytes int64) (*rarDownloadProgress, error) {
	now := time.Now()
	e.downloadsMu.Lock()
	// Prune expired failed download records so rarDownloads stays bounded.
	for k, v := range e.rarDownloads {
		if k != dst && v.finished && v.err != nil && now.Sub(v.finishedAt) >= rarDownloadRetryDelay {
			delete(e.rarDownloads, k)
		}
	}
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
	dlCtx := e.bgCtx
	if dlCtx == nil {
		dlCtx = context.Background()
	}
	err := archive.DownloadToFileWithLimitProgress(dlCtx, e.downloadHTTP, cdnURL, dst, maxBytes, func(written, total int64) {
		e.updateRARProgress(entry, written, total)
	})
	if err == nil {
		e.invalidateDebridCacheBytes()
		_ = e.EnforceDebridCacheLimit(dlCtx)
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
	e.rarUsageMu.Lock()
	e.rarUsageAt = time.Time{}
	e.rarUsageMu.Unlock()
}

func (e *Engine) evictCachedRARPath(targetPath string) {
	if e == nil || e.archives == nil {
		return
	}
	cleanTarget := filepath.Clean(targetPath)
	e.archives.DeleteFunc(func(_ string, arc archive.PageArchive) bool {
		rar, ok := arc.(*archive.RARArchive)
		return ok && filepath.Clean(rar.FilePath()) == cleanTarget
	})
}

func (e *Engine) evictCachedRARUnderDir(dir string) {
	if e == nil || e.archives == nil {
		return
	}
	cleanDir := filepath.Clean(dir)
	prefix := cleanDir + string(filepath.Separator)
	e.archives.DeleteFunc(func(_ string, arc archive.PageArchive) bool {
		rar, ok := arc.(*archive.RARArchive)
		if !ok {
			return false
		}
		p := filepath.Clean(rar.FilePath())
		return p == cleanDir || strings.HasPrefix(p, prefix)
	})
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
	e.rarEvictMu.Lock()
	defer e.rarEvictMu.Unlock()

	cfg := e.getConfig()
	limit := cfg.DebridCacheLimitBytes
	if limit <= 0 {
		return nil
	}
	cacheDir := filepath.Clean(cfg.DebridCacheDir())
	type cacheFile struct {
		path string
		size int64
		mod  time.Time
	}
	var files []cacheFile
	var total int64
	_ = filepath.WalkDir(cacheDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".part") {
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
		e.evictCachedRARPath(f.path)
		if err := os.Remove(f.path); err == nil {
			total -= f.size
			evicted = true
			if parent := filepath.Dir(f.path); filepath.Clean(parent) != cacheDir {
				_ = os.Remove(parent) // succeeds only if empty
			}
			logger.Info("debrid cache limit eviction", "path", f.path, "freedBytes", f.size, "limitBytes", limit)
		}
	}
	if evicted {
		e.invalidateDebridCacheBytes()
	}
	return nil
}

// PurgeDebridCache removes all internal Debrid RAR cache files under DataDir/debrid
// and evicts any cached RARArchive handles referencing them.
func (e *Engine) PurgeDebridCache() error {
	if e == nil {
		return nil
	}
	e.rarEvictMu.Lock()
	defer e.rarEvictMu.Unlock()

	dir := strings.TrimSpace(e.getConfig().DebridCacheDir())
	if dir == "" {
		return nil
	}
	e.evictCachedRARUnderDir(dir)
	e.downloadsMu.Lock()
	e.rarDownloads = nil
	e.downloadsMu.Unlock()

	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	e.invalidateDebridCacheBytes()
	return nil
}
