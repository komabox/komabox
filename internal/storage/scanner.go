// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

// ScanResult summarizes a scan/adopt/prune pass over TorrentDir.
type ScanResult struct {
	ScannedTorrents int `json:"scannedTorrents"`
	AdoptedEntries  int `json:"adoptedEntries"`
	PrunedEntries   int `json:"prunedEntries"`
}

// PruneMissing removes tracking for records whose storage paths disappeared from disk.
// Pinned records that can be re-downloaded are kept; unpinned and synthetic records are pruned.
func (m *Manager) PruneMissing(ctx context.Context) (int, error) {
	if m == nil || m.store == nil {
		return 0, nil
	}
	recs, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return 0, err
	}
	pruned := 0
	for _, r := range recs {
		if m.ShouldPruneMissingRecord(ctx, &r) {
			m.PruneMissingRecord(ctx, r.InfoHash, &r)
			pruned++
		}
	}
	return pruned, nil
}

// ScanStorage scans TorrentDir for external .torrent files and folders/archives,
// adopting new entries (and verifying existing data when a controller is wired) while pruning deleted entries.
func (m *Manager) ScanStorage(ctx context.Context) (ScanResult, error) {
	var res ScanResult
	root := strings.TrimSpace(m.TorrentDir())
	if root == "" {
		return res, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return res, nil
		}
		return res, err
	}

	// Prune records whose files disappeared from disk before adopting new ones.
	pruned, pruneErr := m.PruneMissing(ctx)
	if pruneErr != nil {
		return res, pruneErr
	}
	res.PrunedEntries = pruned

	existingRecs, _ := m.store.ListP2PTorrents(ctx)
	trackedHashes := make(map[string]store.P2PTorrentRecord, len(existingRecs))
	trackedByPath := make(map[string]store.P2PTorrentRecord, len(existingRecs))
	cleanRoot := filepath.Clean(root)
	for _, r := range existingRecs {
		trackedHashes[r.InfoHash] = r
		if sp := strings.TrimSpace(r.StoragePath); sp != "" && filepath.Clean(sp) != cleanRoot {
			trackedByPath[filepath.Clean(sp)] = r
		}
	}

	now := time.Now().UTC().Unix()
	ctrl := m.controller()

	// First pass: adopt external .torrent files in TorrentDir so Komabox verifies, seeds, and tracks exact infohashes.
	for _, ent := range entries {
		if ent.IsDir() || strings.ToLower(filepath.Ext(ent.Name())) != ".torrent" {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(root, ent.Name()))
		if readErr != nil {
			continue
		}
		mi, decErr := nyaa.DecodeMetainfo(raw)
		if decErr != nil {
			continue
		}
		res.ScannedTorrents++

		if _, already := trackedHashes[mi.InfoHash]; already {
			if tRec, _ := m.store.GetTorrentByInfoHash(ctx, mi.InfoHash); tRec != nil && tRec.PublishedAt <= 0 {
				var pubAt int64
				if mi.Name != "" {
					if payloadPath, ok := ResolveContainedPath(root, filepath.Join(root, mi.Name), false); ok {
						if pInfo, statErr := os.Stat(payloadPath); statErr == nil {
							pubAt = pInfo.ModTime().Unix()
						}
					}
				}
				if pubAt == 0 {
					if tInfo, statErr := ent.Info(); statErr == nil {
						pubAt = tInfo.ModTime().Unix()
					}
				}
				if pubAt > 0 {
					tRec.PublishedAt = pubAt
					tRec.UpdatedAt = now
					_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{*tRec})
				}
			}
			continue
		}

		title := mi.Name
		if title == "" {
			title = strings.TrimSuffix(ent.Name(), filepath.Ext(ent.Name()))
		}
		var payloadPath string
		var payloadContained bool
		if mi.Name != "" {
			payloadPath, payloadContained = ResolveContainedPath(root, filepath.Join(root, mi.Name), false)
		}
		var pubAt int64
		if existing, _ := m.store.GetTorrentByInfoHash(ctx, mi.InfoHash); existing == nil || existing.PublishedAt <= 0 {
			if payloadContained {
				if pInfo, statErr := os.Stat(payloadPath); statErr == nil {
					pubAt = pInfo.ModTime().Unix()
				}
			}
			if pubAt == 0 {
				if tInfo, statErr := ent.Info(); statErr == nil {
					pubAt = tInfo.ModTime().Unix()
				}
			}
		}
		_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{{
			InfoHash:    mi.InfoHash,
			Title:       title,
			RawMetainfo: raw,
			Size:        mi.TotalSize,
			PublishedAt: pubAt,
			UpdatedAt:   now,
		}})
		var fileRecs []store.TorrentFileRecord
		for _, f := range mi.Files {
			fileRecs = append(fileRecs, store.TorrentFileRecord{
				InfoHash:         mi.InfoHash,
				FileIndex:        f.Index,
				Path:             f.Path,
				Size:             f.Size,
				ParsedVolume:     f.Meta.Volume,
				ParsedChapter:    f.Meta.Chapter,
				GroupName:        f.Meta.Group,
				NormalizedSeries: f.Meta.NormalizedTitle,
				IsArchive:        f.IsArchive,
			})
		}
		if len(fileRecs) > 0 {
			_ = m.store.ReplaceTorrentFiles(ctx, mi.InfoHash, fileRecs)
		}

		// Attach to BitTorrent client for verification & seeding if its payload exists under root.
		if payloadContained && TorrentRootExistsOnDisk(payloadPath) {
			allIndices := make([]int, len(mi.Files))
			for i := range mi.Files {
				allIndices[i] = i
			}
			rec := store.P2PTorrentRecord{
				InfoHash:      mi.InfoHash,
				State:         "downloading",
				StoragePath:   payloadPath,
				External:      true,
				Pinned:        true,
				SelectedFiles: allIndices,
				BytesDone:     0,
				LastAccessed:  now,
			}
			_ = m.store.UpsertP2PTorrent(ctx, rec)
			if ctrl != nil {
				if bytesDone, ok := ctrl.VerifyAdoptedTorrent(ctx, mi.InfoHash, raw); ok {
					state := "downloading"
					completedAt := int64(0)
					if mi.TotalSize > 0 && bytesDone >= mi.TotalSize {
						state = "seeding"
						completedAt = now
					}
					rec.State = state
					rec.BytesDone = bytesDone
					rec.CompletedAt = completedAt
					_ = m.store.UpsertP2PTorrent(ctx, rec)
				}
			}
			trackedHashes[mi.InfoHash] = rec
			trackedByPath[filepath.Clean(payloadPath)] = rec
			res.AdoptedEntries++
		}
	}

	// Second pass: match top-level folders or archive files against known SQLite torrents,
	// or register synthetic local-only records so external library folders are immediately browsable/streamable.
	knownTorrents, _ := m.store.ListRecentTorrents(ctx, 1000)
	byNormTitle := make(map[string]store.TorrentRecord, len(knownTorrents))
	for _, t := range knownTorrents {
		norm := nyaa.NormalizeTitle(t.Title)
		if norm != "" {
			if _, exists := byNormTitle[norm]; !exists {
				byNormTitle[norm] = t
			}
		}
		byNormTitle[strings.ToLower(strings.TrimSpace(t.Title))] = t
	}

	for _, ent := range entries {
		name := ent.Name()
		if isReservedStorageEntry(name) {
			continue
		}
		fullPath := filepath.Join(root, name)
		if !ent.IsDir() && !nyaa.IsArchiveFormat(filepath.Ext(name)) {
			continue
		}

		var modTime int64
		if info, statErr := ent.Info(); statErr == nil {
			modTime = info.ModTime().Unix()
		}

		if existingP2P, tracked := trackedByPath[filepath.Clean(fullPath)]; tracked {
			if existingP2P.External {
				if tRec, _ := m.store.GetTorrentByInfoHash(ctx, existingP2P.InfoHash); tRec != nil && tRec.PublishedAt <= 0 && modTime > 0 {
					tRec.PublishedAt = modTime
					tRec.UpdatedAt = now
					_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{*tRec})
				}
				if has, err := m.store.HasTorrentFiles(ctx, existingP2P.InfoHash); err == nil && !has {
					if files, _ := scanLocalEntryFiles(existingP2P.InfoHash, fullPath, ent.IsDir()); len(files) > 0 {
						_ = m.store.ReplaceTorrentFiles(ctx, existingP2P.InfoHash, files)
					}
				}
			}
			continue
		}

		if existing, ok := matchExistingTorrent(name, byNormTitle); ok {
			if existing.PublishedAt <= 0 && modTime > 0 {
				existing.PublishedAt = modTime
				existing.UpdatedAt = now
				_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{existing})
			}
			cur, _ := m.store.GetP2PTorrent(ctx, existing.InfoHash)
			if cur == nil {
				files, totalSize := scanLocalEntryFiles(existing.InfoHash, fullPath, ent.IsDir())
				if has, err := m.store.HasTorrentFiles(ctx, existing.InfoHash); err == nil && !has && len(files) > 0 {
					_ = m.store.ReplaceTorrentFiles(ctx, existing.InfoHash, files)
				}
				bytesDone := existing.Size
				if bytesDone <= 0 {
					bytesDone = totalSize
				}
				rec := store.P2PTorrentRecord{
					InfoHash:     existing.InfoHash,
					State:        "completed",
					StoragePath:  fullPath,
					External:     true,
					Pinned:       true,
					BytesDone:    bytesDone,
					LastAccessed: now,
					CompletedAt:  now,
				}
				_ = m.store.UpsertP2PTorrent(ctx, rec)
				trackedByPath[filepath.Clean(fullPath)] = rec
				res.AdoptedEntries++
			}
			continue
		}

		// No Nyaa record matched yet: adopt as a local external entry keyed deterministically by path.
		syntheticHash := SyntheticInfoHash(fullPath)
		if cur, _ := m.store.GetP2PTorrent(ctx, syntheticHash); cur != nil {
			if tRec, _ := m.store.GetTorrentByInfoHash(ctx, syntheticHash); tRec != nil && tRec.PublishedAt <= 0 && modTime > 0 {
				tRec.PublishedAt = modTime
				tRec.UpdatedAt = now
				_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{*tRec})
			}
			continue
		}
		files, totalSize := scanLocalEntryFiles(syntheticHash, fullPath, ent.IsDir())
		if len(files) == 0 {
			continue
		}
		_ = m.store.UpsertTorrents(ctx, []store.TorrentRecord{{
			InfoHash:    syntheticHash,
			Title:       strings.TrimSuffix(name, filepath.Ext(name)),
			Category:    "",
			Size:        totalSize,
			PublishedAt: modTime,
			UpdatedAt:   now,
		}})
		_ = m.store.ReplaceTorrentFiles(ctx, syntheticHash, files)
		rec := store.P2PTorrentRecord{
			InfoHash:     syntheticHash,
			State:        "completed",
			StoragePath:  fullPath,
			External:     true,
			Pinned:       true,
			BytesDone:    totalSize,
			LastAccessed: now,
			CompletedAt:  now,
		}
		_ = m.store.UpsertP2PTorrent(ctx, rec)
		trackedByPath[filepath.Clean(fullPath)] = rec
		res.AdoptedEntries++
	}

	m.InvalidateUsageCache()
	if res.AdoptedEntries > 0 && ctrl != nil {
		ctrl.NotifyMaintenance()
	}
	return res, nil
}

func matchExistingTorrent(entryName string, byNorm map[string]store.TorrentRecord) (store.TorrentRecord, bool) {
	if rec, ok := byNorm[strings.ToLower(strings.TrimSpace(entryName))]; ok {
		return rec, true
	}
	base := strings.TrimSuffix(entryName, filepath.Ext(entryName))
	if rec, ok := byNorm[strings.ToLower(strings.TrimSpace(base))]; ok {
		return rec, true
	}
	if rec, ok := byNorm[nyaa.NormalizeTitle(base)]; ok {
		return rec, true
	}
	return store.TorrentRecord{}, false
}

// SyntheticInfoHash computes the deterministic 40-char hex hash used for adopted local entries.
func SyntheticInfoHash(fullPath string) string {
	sum := sha1.Sum([]byte("komabox-external:" + filepath.Clean(fullPath)))
	return hex.EncodeToString(sum[:])
}

func scanLocalEntryFiles(infoHash, fullPath string, isDir bool) ([]store.TorrentFileRecord, int64) {
	if !isDir {
		st, err := os.Stat(fullPath)
		if err != nil {
			return nil, 0
		}
		f := nyaa.BuildTorrentFile(0, filepath.Base(fullPath), filepath.Base(fullPath), st.Size())
		return []store.TorrentFileRecord{{
			InfoHash:         infoHash,
			FileIndex:        0,
			Path:             f.Path,
			Size:             f.Size,
			ParsedVolume:     f.Meta.Volume,
			ParsedChapter:    f.Meta.Chapter,
			GroupName:        f.Meta.Group,
			NormalizedSeries: f.Meta.NormalizedTitle,
			IsArchive:        f.IsArchive,
		}}, st.Size()
	}

	rootName := filepath.Base(fullPath)
	var recs []store.TorrentFileRecord
	var total int64
	idx := 0
	_ = filepath.WalkDir(fullPath, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, relErr := filepath.Rel(fullPath, p)
		if relErr != nil {
			return nil
		}
		slashRel := filepath.ToSlash(rel)
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		f := nyaa.BuildTorrentFile(idx, slashRel, rootName, info.Size())
		if !f.IsArchive && !f.IsImage {
			return nil
		}
		total += f.Size
		recs = append(recs, store.TorrentFileRecord{
			InfoHash:         infoHash,
			FileIndex:        idx,
			Path:             slashRel,
			Size:             f.Size,
			ParsedVolume:     f.Meta.Volume,
			ParsedChapter:    f.Meta.Chapter,
			GroupName:        f.Meta.Group,
			NormalizedSeries: f.Meta.NormalizedTitle,
			IsArchive:        f.IsArchive,
		})
		idx++
		return nil
	})
	return recs, total
}

func isReservedStorageEntry(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(name, ".") {
		return true
	}
	if strings.HasSuffix(lower, ".torrent") || strings.HasSuffix(lower, ".part") {
		return true
	}
	switch lower {
	case "debrid", "lost+found", "komabox.db", "komabox.db-wal", "komabox.db-shm":
		return true
	}
	return false
}
