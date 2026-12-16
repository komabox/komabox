// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/store"
)

var logger = logging.Module("storage")

// TransferController is the narrow optional seam connecting Local Torrent Storage
// to active transfer writers (Debrid HTTPS and P2P swarm) without importing them.
type TransferController interface {
	HasActiveReaders(infoHash string) bool
	StopTransfer(infoHash string)
	LiveFileProgress(infoHash string, fileIndex int) (completed, total int64, ok bool)
	SyncSelectedFiles(infoHash string, selectedFiles []int)
	VerifyAdoptedTorrent(ctx context.Context, infoHash string, rawMetainfo []byte) (bytesDone int64, ok bool)
	NotifyMaintenance()
}

// StorageUsage reports actual on-disk usage for the managed torrent library (TorrentDir).
type StorageUsage struct {
	TotalBytes     int64 `json:"totalBytes"`
	UnpinnedBytes  int64 `json:"unpinnedBytes"`
	PinnedBytes    int64 `json:"pinnedBytes"`
	UntrackedBytes int64 `json:"untrackedBytes"`
}

// Manager owns disk inventory, usage accounting, retention/pinning, adoption, pruning,
// integrity analysis, and LRU eviction for TorrentDir.
type Manager struct {
	cfgMu sync.RWMutex
	cfg   config.Config

	store *store.Store

	ctrlMu sync.RWMutex
	ctrl   TransferController

	usageMu     sync.Mutex
	cachedUsage StorageUsage
	usageAt     time.Time

	evictMu sync.Mutex
}

// NewManager constructs a Local Torrent Storage manager.
func NewManager(cfg config.Config, st *store.Store) *Manager {
	return &Manager{
		cfg:   cfg,
		store: st,
	}
}

// SetController wires the optional live transfer controller (Debrid + P2P swarm).
func (m *Manager) SetController(ctrl TransferController) {
	if m == nil {
		return
	}
	m.ctrlMu.Lock()
	m.ctrl = ctrl
	m.ctrlMu.Unlock()
}

func (m *Manager) controller() TransferController {
	if m == nil {
		return nil
	}
	m.ctrlMu.RLock()
	defer m.ctrlMu.RUnlock()
	return m.ctrl
}

// UpdateConfig refreshes the storage manager's runtime config safely.
func (m *Manager) UpdateConfig(cfg config.Config) {
	if m == nil {
		return
	}
	m.cfgMu.Lock()
	m.cfg = cfg
	m.cfgMu.Unlock()
}

func (m *Manager) getConfig() config.Config {
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	return m.cfg
}

// TorrentDir returns the configured managed torrent directory path.
func (m *Manager) TorrentDir() string {
	if m == nil {
		return ""
	}
	return m.getConfig().TorrentDir
}

// InvalidateUsageCache forces the next StorageUsage call to re-measure disk usage.
func (m *Manager) InvalidateUsageCache() {
	if m == nil {
		return
	}
	m.usageMu.Lock()
	m.usageAt = time.Time{}
	m.usageMu.Unlock()
}

// StorageUsage measures tracked torrent roots and untracked space in TorrentDir, cached briefly.
func (m *Manager) StorageUsage(ctx context.Context) (StorageUsage, error) {
	if m == nil {
		return StorageUsage{}, nil
	}
	m.usageMu.Lock()
	cached, at := m.cachedUsage, m.usageAt
	m.usageMu.Unlock()
	if !at.IsZero() && time.Since(at) < 30*time.Second {
		return cached, nil
	}
	return m.computeStorageUsage(ctx)
}

func (m *Manager) computeStorageUsage(ctx context.Context) (StorageUsage, error) {
	var usage StorageUsage
	if m == nil || m.store == nil {
		return usage, nil
	}
	recs, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return usage, err
	}
	root := filepath.Clean(m.TorrentDir())
	tracked := make(map[string]bool, len(recs))
	for _, r := range recs {
		sp := strings.TrimSpace(r.StoragePath)
		if sp == "" || filepath.Clean(sp) == root {
			continue
		}
		clean := filepath.Clean(sp)
		tracked[clean] = true
		size := RecordStorageSize(sp)
		if size <= 0 {
			continue
		}
		usage.TotalBytes += size
		if r.Pinned {
			usage.PinnedBytes += size
		} else {
			usage.UnpinnedBytes += size
		}
	}
	usage.UntrackedBytes = untrackedUsage(root, tracked)
	m.usageMu.Lock()
	m.cachedUsage = usage
	m.usageAt = time.Now()
	m.usageMu.Unlock()
	return usage, nil
}

// EnforceStorageLimit evicts least-recently-accessed unpinned torrents when actual on-disk
// usage exceeds StorageLimitBytes. Pinned torrents and torrents with active readers are never touched.
func (m *Manager) EnforceStorageLimit(ctx context.Context) error {
	if m == nil || m.store == nil {
		return nil
	}
	m.evictMu.Lock()
	defer m.evictMu.Unlock()

	limit := m.getConfig().StorageLimitBytes
	if limit <= 0 {
		return nil
	}
	all, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return err
	}
	usage := make(map[string]int64, len(all))
	var used int64
	for _, r := range all {
		if r.Pinned {
			continue
		}
		size := RecordStorageSize(r.StoragePath)
		usage[r.InfoHash] = size
		used += size
	}
	if used <= limit {
		return nil
	}

	evictable, err := m.store.ListEvictableTorrents(ctx)
	if err != nil {
		return err
	}
	ctrl := m.controller()
	evicted := false
	for _, r := range evictable {
		if used <= limit {
			break
		}
		if ctrl != nil && ctrl.HasActiveReaders(r.InfoHash) {
			continue
		}
		if err := m.RemoveTorrent(ctx, r.InfoHash, true); err == nil {
			freed := usage[r.InfoHash]
			used -= freed
			evicted = true
			logger.InfoContext(ctx, "storage limit eviction", "infoHash", r.InfoHash, "freedBytes", freed, "limitBytes", limit)
		}
	}
	if evicted {
		_, _ = m.computeStorageUsage(ctx)
	}
	return nil
}

// PurgeCacheTorrents evicts all unpinned torrents and removes their files.
// Pinned torrents and torrents with active readers are never touched.
func (m *Manager) PurgeCacheTorrents(ctx context.Context) (int, error) {
	if m == nil || m.store == nil {
		return 0, nil
	}
	m.evictMu.Lock()
	defer m.evictMu.Unlock()

	evictable, err := m.store.ListEvictableTorrents(ctx)
	if err != nil {
		return 0, err
	}
	ctrl := m.controller()
	removed := 0
	for _, r := range evictable {
		if ctrl != nil && ctrl.HasActiveReaders(r.InfoHash) {
			continue
		}
		if err := m.RemoveTorrent(ctx, r.InfoHash, true); err == nil {
			removed++
		}
	}
	if removed > 0 {
		logger.InfoContext(ctx, "unpinned cache torrents purged", "removed", removed)
	}
	return removed, nil
}

// SetPinned marks or unmarks a torrent as pinned (exempt from LRU auto-eviction).
func (m *Manager) SetPinned(ctx context.Context, infoHash string, pinned bool) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("storage manager unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil {
		return err
	}
	if rec == nil {
		return fmt.Errorf("torrent %s not found", hash)
	}
	rec.Pinned = pinned
	if err := m.store.UpsertP2PTorrent(ctx, *rec); err != nil {
		return err
	}
	m.InvalidateUsageCache()
	if ctrl := m.controller(); ctrl != nil {
		ctrl.NotifyMaintenance()
	}
	return nil
}

// RemoveTorrent stops any active transfer via TransferController, removes files inside
// TorrentDir when deleteFiles is set, and deletes the tracking row from SQLite.
func (m *Manager) RemoveTorrent(ctx context.Context, infoHash string, deleteFiles bool) error {
	return m.RemoveTorrentWithFallbackName(ctx, infoHash, deleteFiles, "")
}

// RemoveTorrentWithFallbackName removes a torrent, falling back to fallbackName under TorrentDir
// if the stored StoragePath was still pointing at the TorrentDir root.
func (m *Manager) RemoveTorrentWithFallbackName(ctx context.Context, infoHash string, deleteFiles bool, fallbackName string) error {
	if m == nil || m.store == nil {
		return nil
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if ctrl := m.controller(); ctrl != nil {
		ctrl.StopTransfer(hash)
	}
	rec, _ := m.store.GetP2PTorrent(ctx, hash)
	if deleteFiles && rec != nil {
		torrentDir := m.TorrentDir()
		targetPath := rec.StoragePath
		sameAsRoot := false
		if targetPath != "" && torrentDir != "" {
			absTarget, errT := filepath.Abs(targetPath)
			absRoot, errR := filepath.Abs(torrentDir)
			sameAsRoot = errT == nil && errR == nil && filepath.Clean(absTarget) == filepath.Clean(absRoot)
		}
		if (targetPath == "" || sameAsRoot) && strings.TrimSpace(fallbackName) != "" {
			if safeName := SanitizeEntryName(fallbackName, ""); safeName != "" {
				targetPath = filepath.Join(torrentDir, safeName)
			}
		}
		if targetPath != "" {
			// Guard against deleting anything outside the managed torrent directory, including symlink escapes.
			if resolvedTarget, contained := ResolveContainedNewPath(torrentDir, targetPath); contained {
				if err := os.RemoveAll(resolvedTarget); err != nil && !os.IsNotExist(err) {
					return fmt.Errorf("remove torrent files: %w", err)
				}
				_ = os.Remove(resolvedTarget + ".part")
			}
		}
	}
	m.InvalidateUsageCache()
	return m.store.DeleteP2PTorrent(ctx, hash)
}

// TouchRelease updates LastAccessed so LRU eviction prefers idle torrents.
func (m *Manager) TouchRelease(ctx context.Context, infoHash string) {
	if m == nil || m.store == nil {
		return
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return
	}
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		return
	}
	rec.LastAccessed = time.Now().UTC().Unix()
	_ = m.store.UpsertP2PTorrent(ctx, *rec)
}

// StorageRootMissing reports whether a tracked torrent's storage path no longer exists on disk.
func (m *Manager) StorageRootMissing(ctx context.Context, infoHash string) bool {
	if m == nil || m.store == nil {
		return false
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return false
	}
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil || strings.TrimSpace(rec.StoragePath) == "" {
		return false
	}
	return !TorrentRootExistsOnDisk(rec.StoragePath)
}

// ShouldPruneMissingRecord reports whether rec's files vanished and should be pruned from SQLite.
func (m *Manager) ShouldPruneMissingRecord(ctx context.Context, rec *store.P2PTorrentRecord) bool {
	if m == nil || rec == nil {
		return false
	}
	baseDir := m.TorrentDir()
	if baseDir == "" || !DirExists(baseDir) {
		return false
	}
	sp := strings.TrimSpace(rec.StoragePath)
	if sp == "" || filepath.Clean(sp) == filepath.Clean(baseDir) {
		return false
	}
	if !rec.External && rec.State != "seeding" && rec.State != "completed" && rec.BytesDone <= 0 {
		return false
	}
	if TorrentRootExistsOnDisk(sp) {
		return false
	}
	// Keep pinned records that can be re-downloaded; prune unrecoverable synthetic entries.
	if rec.Pinned && !IsSyntheticExternalHash(ctx, m.store, rec.InfoHash) {
		return false
	}
	return true
}

// PruneMissingRecord stops any active transfer and removes a missing torrent's tracking row
// (and its synthetic catalog row if unrecoverable).
func (m *Manager) PruneMissingRecord(ctx context.Context, hash string, rec *store.P2PTorrentRecord) {
	if m == nil {
		return
	}
	if ctrl := m.controller(); ctrl != nil {
		ctrl.StopTransfer(hash)
	}
	if m.store != nil {
		_ = m.store.DeleteP2PTorrent(ctx, hash)
		if rec != nil && rec.External && IsSyntheticExternalHash(ctx, m.store, hash) {
			_ = m.store.DeleteTorrent(ctx, hash)
		}
	}
	logger.InfoContext(ctx, "pruned missing torrent from tracking", "infoHash", hash)
}

func untrackedUsage(root string, tracked map[string]bool) int64 {
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	cleanRoot := filepath.Clean(root)
	var total int64
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasPrefix(name, ".") || name == "debrid" {
			continue
		}
		full := filepath.Join(root, name)
		clean := filepath.Clean(full)
		claimed := tracked[clean]
		if !claimed && strings.HasSuffix(name, ".part") {
			claimed = tracked[filepath.Clean(filepath.Join(root, strings.TrimSuffix(name, ".part")))]
		}
		if !claimed {
			for t := range tracked {
				if t == cleanRoot {
					continue
				}
				if strings.HasPrefix(t, clean+string(filepath.Separator)) {
					claimed = true
					break
				}
			}
		}
		if claimed {
			continue
		}
		total += PathSize(full)
	}
	return total
}
