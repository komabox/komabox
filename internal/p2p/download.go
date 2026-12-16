// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

// P2PDownloadRequest configures a server-side P2P download into TorrentDir.
type P2PDownloadRequest struct {
	InfoHash         string
	Magnet           string
	RawMetainfo      []byte
	FileIndices      []int
	DirPrefix        string
	AllFiles         bool
	ReplaceSelection bool
	Pinned           bool
}

// StartP2PDownload queues an entire torrent or specific files/directory for local P2P download into TorrentDir.
func (m *Manager) StartP2PDownload(ctx context.Context, req P2PDownloadRequest) (TransferStatus, error) {
	if m == nil || m.client == nil {
		return TransferStatus{}, errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if !nyaa.IsValidInfoHash(hash) {
		return TransferStatus{}, errors.New("valid 40-char hex infoHash is required")
	}

	var prevRec *store.P2PTorrentRecord
	if m.store != nil {
		prevRec, _ = m.store.GetP2PTorrent(ctx, hash)
	}
	needsVerify := prevRec != nil && (prevRec.Source == "debrid" || (prevRec.StoragePath != "" && storage.TorrentRootExistsOnDisk(prevRec.StoragePath)))

	t, err := m.addOrGetTorrent(ctx, hash, req.Magnet, req.RawMetainfo)
	if err != nil {
		return TransferStatus{}, err
	}

	baseDir := m.torrentDir()
	now := time.Now().UTC().Unix()
	selectAll := req.AllFiles || (!req.ReplaceSelection && len(req.FileIndices) == 0 && strings.TrimSpace(req.DirPrefix) == "")

	select {
	case <-t.GotInfo():
		files := t.Files()
		if len(files) == 0 {
			return TransferStatus{}, errors.New("torrent contains no files")
		}
		var indices []int
		switch {
		case selectAll:
			indices = make([]int, len(files))
			for i := range files {
				indices[i] = i
			}
		case strings.TrimSpace(req.DirPrefix) != "":
			_, indices = matchingLooseDirFiles(t, req.DirPrefix)
			if len(indices) == 0 {
				return TransferStatus{}, fmt.Errorf("no files matched directory %q", req.DirPrefix)
			}
		default:
			for _, idx := range req.FileIndices {
				if idx >= 0 && idx < len(files) {
					indices = append(indices, idx)
				}
			}
			if !req.ReplaceSelection && len(indices) == 0 {
				return TransferStatus{}, errors.New("no valid file indices specified")
			}
		}

		torrentRoot := filepath.Join(baseDir, t.Name())
		var rec *store.P2PTorrentRecord
		if req.ReplaceSelection {
			norm := normalizeSelectedFiles(indices)
			rec = m.recordSelectedFiles(ctx, t, hash, torrentRoot)
			if rec != nil {
				rec.SelectedFiles = norm
			}
			applySelectedFiles(t, norm)
		} else {
			rec = m.recordSelectedFiles(ctx, t, hash, torrentRoot, indices...)
			for _, idx := range indices {
				files[idx].SetPriority(torrent.PiecePriorityNormal)
			}
		}
		if rec != nil {
			if req.Pinned {
				rec.Pinned = true
			}
			rec.Source = "p2p"
			rec.Provider = ""
			if len(rec.SelectedFiles) == 0 {
				rec.State = "paused"
			} else if rec.State == "paused" || rec.State == "completed" {
				rec.State = "downloading"
			}
			rec.LastAccessed = now
			if m.store != nil {
				_ = m.store.UpsertP2PTorrent(ctx, *rec)
			}
		}

		if rec != nil && len(rec.SelectedFiles) == 0 {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
		} else {
			t.AllowDataDownload()
			t.AllowDataUpload()
		}
		if needsVerify {
			go func(tor *torrent.Torrent) {
				_ = tor.VerifyDataContext(context.Background())
			}(t)
		}
		m.invalidateUsageCache()
		m.notifyMaintenance()
		return m.snapshotForTorrentWithRecord(ctx, t, rec), nil
	default:
		// Metadata not yet available (magnet); persist intent and queue pending selections.
		var rec *store.P2PTorrentRecord
		if m.store != nil {
			existing, _ := m.store.GetP2PTorrent(ctx, hash)
			if existing != nil {
				rec = existing
			} else {
				rec = &store.P2PTorrentRecord{
					InfoHash:    hash,
					StoragePath: baseDir,
				}
			}
			if req.Pinned {
				rec.Pinned = true
			}
			rec.Source = "p2p"
			rec.Provider = ""
			if req.ReplaceSelection {
				rec.SelectedFiles = normalizeSelectedFiles(req.FileIndices)
			}
			rec.State = "downloading"
			if req.ReplaceSelection && len(rec.SelectedFiles) == 0 {
				rec.State = "paused"
			}
			rec.LastAccessed = now
			_ = m.store.UpsertP2PTorrent(ctx, *rec)
		}

		if selectAll {
			m.queuePendingSelectionEx(ctx, t, hash, pendingSelection{
				fileIndex: -1,
				allFiles:  true,
				pinned:    req.Pinned,
			})
		} else if strings.TrimSpace(req.DirPrefix) != "" {
			m.queuePendingSelectionEx(ctx, t, hash, pendingSelection{
				fileIndex: -1,
				dirPrefix: req.DirPrefix,
				pinned:    req.Pinned,
			})
		} else {
			for _, idx := range req.FileIndices {
				m.queuePendingSelectionEx(ctx, t, hash, pendingSelection{
					fileIndex: idx,
					pinned:    req.Pinned,
				})
			}
		}
		m.notifyMaintenance()
		return m.snapshotForTorrentWithRecord(ctx, t, rec), nil
	}
}

// StopLiveTorrent drops any active BitTorrent handle for hash without removing DB rows or disk files.
func (m *Manager) StopLiveTorrent(hash string) {
	if m == nil || m.client == nil {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(hash))
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), norm) {
			t.Drop()
			break
		}
	}
	m.mu.Lock()
	delete(m.samples, norm)
	delete(m.pending, norm)
	m.mu.Unlock()
}
