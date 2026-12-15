// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/anacrolix/torrent"

	"github.com/komabox/komabox/internal/archive"
	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/store"
)

const (
	StorageIssueIncomplete   = "incomplete"
	StorageIssueUnreadable   = "unreadable"
	StorageIssueMissing      = "missing"
	StorageIssueSizeMismatch = "size_mismatch"
)

// StorageIssue describes one storage problem found by AnalyzeStorage.
type StorageIssue struct {
	InfoHash       string `json:"infoHash"`
	Title          string `json:"title"`
	FileIndex      int    `json:"fileIndex"`
	Path           string `json:"path"`
	Kind           string `json:"kind"`
	SizeBytes      int64  `json:"sizeBytes"`
	CompletedBytes int64  `json:"completedBytes,omitempty"`
	Detail         string `json:"detail,omitempty"`
	Pinned         bool   `json:"pinned"`
	External       bool   `json:"external"`
}

// StorageAnalysis is the read-only result of scanning managed torrent storage for issues.
type StorageAnalysis struct {
	ScannedTorrents   int            `json:"scannedTorrents"`
	ScannedFiles      int            `json:"scannedFiles"`
	Issues            []StorageIssue `json:"issues"`
	IncompleteCount   int            `json:"incompleteCount"`
	UnreadableCount   int            `json:"unreadableCount"`
	MissingCount      int            `json:"missingCount"`
	SizeMismatchCount int            `json:"sizeMismatchCount"`
	ReclaimableBytes  int64          `json:"reclaimableBytes"`
}

// StorageCleanupResult summarizes files removed/deselected by CleanupStorageIssues.
type StorageCleanupResult struct {
	CleanedIssues    int   `json:"cleanedIssues"`
	RemovedFiles     int   `json:"removedFiles"`
	RemovedBytes     int64 `json:"removedBytes"`
	SkippedProtected int   `json:"skippedProtected"`
}

// AnalyzeStorage inspects tracked torrent records and existing files on disk, reporting
// incomplete P2P downloads, unreadable archives, selected-file gaps, and size mismatches.
func (m *Manager) AnalyzeStorage(ctx context.Context) (StorageAnalysis, error) {
	analysis := StorageAnalysis{Issues: []StorageIssue{}}
	if m == nil || m.store == nil {
		return analysis, nil
	}
	recs, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return analysis, err
	}
	baseDir := m.torrentDir()

	for _, rec := range recs {
		analysis.ScannedTorrents++
		files, err := m.store.GetTorrentFiles(ctx, rec.InfoHash)
		if err != nil || len(files) == 0 {
			continue
		}
		title := filepath.Base(rec.StoragePath)
		if torrentRec, getErr := m.store.GetTorrentByInfoHash(ctx, rec.InfoHash); getErr == nil && torrentRec != nil && strings.TrimSpace(torrentRec.Title) != "" {
			title = torrentRec.Title
		}
		selected := make(map[int]bool, len(rec.SelectedFiles))
		for _, idx := range rec.SelectedFiles {
			selected[idx] = true
		}
		live, liveReady := m.liveTorrentForHash(rec.InfoHash)

		for _, f := range files {
			target, ok := recordFileCandidate(baseDir, &rec, files, f.FileIndex, f.Path)
			if !ok {
				continue
			}
			info, statErr := os.Stat(target)
			if statErr != nil {
				if os.IsNotExist(statErr) && selected[f.FileIndex] {
					partInfo, partErr := os.Stat(target + ".part")
					if partErr != nil || partInfo.IsDir() {
						analysis.addIssue(StorageIssue{
							InfoHash:  rec.InfoHash,
							Title:     title,
							FileIndex: f.FileIndex,
							Path:      f.Path,
							Kind:      StorageIssueMissing,
							SizeBytes: f.Size,
							Detail:    "Selected file is missing from disk",
							Pinned:    rec.Pinned,
							External:  rec.External,
						}, 0)
					}
				}
				continue
			}
			if info.IsDir() {
				continue
			}
			analysis.ScannedFiles++

			if f.Size > 0 && info.Size() != f.Size {
				analysis.addIssue(StorageIssue{
					InfoHash:  rec.InfoHash,
					Title:     title,
					FileIndex: f.FileIndex,
					Path:      f.Path,
					Kind:      StorageIssueSizeMismatch,
					SizeBytes: info.Size(),
					Detail:    fmt.Sprintf("Expected %d bytes, found %d", f.Size, info.Size()),
					Pinned:    rec.Pinned,
					External:  rec.External,
				}, info.Size())
				continue
			}

			if err := archive.ValidateLocalArchive(target); err != nil {
				issue := StorageIssue{
					InfoHash:  rec.InfoHash,
					Title:     title,
					FileIndex: f.FileIndex,
					Path:      f.Path,
					SizeBytes: info.Size(),
					Detail:    err.Error(),
					Pinned:    rec.Pinned,
					External:  rec.External,
				}
				if recordTrustsDiskCompletion(&rec) {
					issue.Kind = StorageIssueUnreadable
				} else {
					// P2P-managed files are recoverable: an unreadable local cache
					// (including preallocated files whose .part could not be promoted)
					// stays in the incomplete category so it can be re-downloaded.
					issue.Kind = StorageIssueIncomplete
					issue.Detail = formatArchiveValidationDetail(err)
				}
				analysis.addIssue(issue, info.Size())
				continue
			}

			if !recordTrustsDiskCompletion(&rec) && liveReady && live != nil {
				if liveFiles := live.Files(); f.FileIndex >= 0 && f.FileIndex < len(liveFiles) {
					tf := liveFiles[f.FileIndex]
					done := tf.BytesCompleted()
					if done < tf.Length() {
						analysis.addIssue(StorageIssue{
							InfoHash:       rec.InfoHash,
							Title:          title,
							FileIndex:      f.FileIndex,
							Path:           f.Path,
							Kind:           StorageIssueIncomplete,
							SizeBytes:      info.Size(),
							CompletedBytes: done,
							Detail:         fmt.Sprintf("P2P pieces incomplete (%d/%d bytes)", done, tf.Length()),
							Pinned:         rec.Pinned,
							External:       rec.External,
						}, info.Size())
					}
				}
			}
		}
	}
	return analysis, nil
}

func formatArchiveValidationDetail(err error) string {
	msg := err.Error()
	if strings.Contains(msg, "zip: not a valid zip file") {
		return "ZIP headers are missing or corrupt"
	}
	if strings.Contains(msg, "archive contains no readable image pages") {
		return "Archive contains no readable image pages"
	}
	return msg
}

func (a *StorageAnalysis) addIssue(issue StorageIssue, reclaimable int64) {
	a.Issues = append(a.Issues, issue)
	a.ReclaimableBytes += reclaimable
	switch issue.Kind {
	case StorageIssueIncomplete:
		a.IncompleteCount++
	case StorageIssueUnreadable:
		a.UnreadableCount++
	case StorageIssueMissing:
		a.MissingCount++
	case StorageIssueSizeMismatch:
		a.SizeMismatchCount++
	}
}

func (m *Manager) liveTorrentForHash(hash string) (*torrent.Torrent, bool) {
	if m == nil || m.client == nil {
		return nil, false
	}
	for _, t := range m.client.Torrents() {
		if !strings.EqualFold(t.InfoHash().HexString(), hash) {
			continue
		}
		select {
		case <-t.GotInfo():
			return t, true
		default:
			return t, false
		}
	}
	return nil, false
}

func recordFileCandidate(baseDir string, rec *store.P2PTorrentRecord, files []store.TorrentFileRecord, fileIndex int, filePath string) (string, bool) {
	if rec == nil || strings.TrimSpace(rec.StoragePath) == "" {
		return "", false
	}
	resolvedStorage, ok := resolveContainedPath(baseDir, rec.StoragePath, false)
	if !ok {
		return "", false
	}
	info, err := os.Stat(resolvedStorage)
	if err != nil {
		return "", false
	}
	if !info.IsDir() {
		for _, f := range files {
			if f.FileIndex == fileIndex && catalog.IsSafeRelSubpath(f.Path) {
				return filepath.Clean(resolvedStorage), true
			}
		}
		if len(files) == 0 && fileIndex == 0 {
			return filepath.Clean(resolvedStorage), true
		}
		return "", false
	}
	if !catalog.IsSafeRelSubpath(filePath) {
		return "", false
	}
	rootName := filepath.Base(filepath.Clean(resolvedStorage))
	rel := stripRootPrefix(filePath, rootName)
	if rel == "" || !catalog.IsSafeRelSubpath(rel) {
		return "", false
	}
	candidate := filepath.Clean(filepath.Join(resolvedStorage, filepath.FromSlash(rel)))
	cleanStorage := filepath.Clean(resolvedStorage)
	if candidate != cleanStorage && !strings.HasPrefix(candidate, cleanStorage+string(filepath.Separator)) {
		return "", false
	}
	return candidate, true
}

// CleanupStorageIssues deletes issue files (or deselects missing selected files).
// Pinned and adopted issues are skipped unless includeProtected is true.
func (m *Manager) CleanupStorageIssues(ctx context.Context, issues []StorageIssue, includeProtected bool) (StorageCleanupResult, error) {
	var result StorageCleanupResult
	if m == nil || m.store == nil {
		return result, nil
	}
	baseDir := m.torrentDir()
	seen := make(map[string]bool)
	touched := make(map[string]map[int]bool)

	for _, issue := range issues {
		hash := strings.ToLower(strings.TrimSpace(issue.InfoHash))
		if hash == "" {
			continue
		}
		key := fmt.Sprintf("%s:%d", hash, issue.FileIndex)
		if seen[key] {
			continue
		}
		seen[key] = true

		rec, err := m.store.GetP2PTorrent(ctx, hash)
		if err != nil || rec == nil {
			continue
		}
		if (rec.Pinned || rec.External) && !includeProtected {
			result.SkippedProtected++
			continue
		}
		files, _ := m.store.GetTorrentFiles(ctx, hash)
		target, ok := recordFileCandidate(baseDir, rec, files, issue.FileIndex, issue.Path)
		if !ok {
			continue
		}
		if info, statErr := os.Stat(target); statErr == nil {
			if info.IsDir() {
				continue
			}
			resolvedTarget, contained := resolveContainedPath(baseDir, target, false)
			if !contained {
				return result, errors.New("storage issue path is outside torrent directory")
			}
			if err := os.Remove(resolvedTarget); err != nil && !os.IsNotExist(err) {
				return result, err
			}
			_ = os.Remove(resolvedTarget + ".part")
			result.RemovedFiles++
			result.RemovedBytes += info.Size()
		} else if !os.IsNotExist(statErr) {
			return result, statErr
		}
		result.CleanedIssues++
		if touched[hash] == nil {
			touched[hash] = make(map[int]bool)
		}
		touched[hash][issue.FileIndex] = true
	}

	for hash, indices := range touched {
		rec, err := m.store.GetP2PTorrent(ctx, hash)
		if err != nil || rec == nil {
			continue
		}
		filtered := make([]int, 0, len(rec.SelectedFiles))
		changed := false
		for _, idx := range rec.SelectedFiles {
			if indices[idx] {
				changed = true
				continue
			}
			filtered = append(filtered, idx)
		}
		if changed {
			rec.SelectedFiles = filtered
			_ = m.store.UpsertP2PTorrent(ctx, *rec)
		}
		if live, ready := m.liveTorrentForHash(hash); live != nil && ready {
			applySelectedFiles(live, rec.SelectedFiles)
		}
	}
	if result.CleanedIssues > 0 {
		m.invalidateUsageCache()
		m.notifyMaintenance()
	}
	return result, nil
}
