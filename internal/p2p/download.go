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
		fileRecs := make([]store.TorrentFileRecord, len(files))
		for i, f := range files {
			fileRecs[i] = store.TorrentFileRecord{
				FileIndex: i,
				Path:      filepath.ToSlash(f.DisplayPath()),
			}
		}
		indices := storage.ResolveTargetIndices(fileRecs, t.Name(), req.FileIndices, req.DirPrefix, req.AllFiles, req.ReplaceSelection)
		if strings.TrimSpace(req.DirPrefix) != "" && len(indices) == 0 {
			return TransferStatus{}, fmt.Errorf("no files matched directory %q", req.DirPrefix)
		}
		if !selectAll && strings.TrimSpace(req.DirPrefix) == "" && !req.ReplaceSelection && len(indices) == 0 {
			return TransferStatus{}, errors.New("no valid file indices specified")
		}

		torrentRoot := filepath.Join(baseDir, t.Name())
		var rec *store.P2PTorrentRecord
		if req.ReplaceSelection {
			norm := storage.NormalizeSelectedFiles(indices)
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
			m.triggerVerifyData(t, hash)
		}
		m.invalidateUsageCache()
		m.NotifyMaintenance()
		return m.snapshotForTorrentWithRecord(ctx, t, rec), nil
	default:
		// Metadata not yet available (magnet); persist intent and queue pending selections.
		emptyReplace := req.ReplaceSelection && len(req.FileIndices) == 0 && strings.TrimSpace(req.DirPrefix) == "" && !req.AllFiles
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
				rec.SelectedFiles = storage.NormalizeSelectedFiles(req.FileIndices)
			}
			rec.State = "downloading"
			if emptyReplace {
				rec.State = "paused"
			}
			rec.LastAccessed = now
			_ = m.store.UpsertP2PTorrent(ctx, *rec)
		}

		if req.ReplaceSelection {
			m.clearPendingSelections(hash)
		}
		if emptyReplace {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
		} else {
			t.AllowDataDownload()
			t.AllowDataUpload()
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
				for _, idx := range storage.NormalizeSelectedFiles(req.FileIndices) {
					m.queuePendingSelectionEx(ctx, t, hash, pendingSelection{
						fileIndex: idx,
						pinned:    req.Pinned,
					})
				}
			}
		}
		m.NotifyMaintenance()
		return m.snapshotForTorrentWithRecord(ctx, t, rec), nil
	}
}

// StopLiveTorrent drops any active BitTorrent handle for hash without removing DB rows or disk files.
func (m *Manager) StopLiveTorrent(hash string) {
	if m == nil || m.client == nil {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(hash))
	if t := m.findLiveTorrent(norm); t != nil {
		t.Drop()
	}
	m.mu.Lock()
	delete(m.samples, norm)
	delete(m.pending, norm)
	delete(m.baseUploaded, norm)
	m.mu.Unlock()
}

// PauseTorrent halts data transfers for infoHash in the active BitTorrent client.
func (m *Manager) PauseTorrent(ctx context.Context, infoHash string) error {
	if m == nil || m.client == nil || m.store == nil {
		return errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	live := m.findLiveTorrent(hash)
	if live != nil {
		live.DisallowDataDownload()
		live.DisallowDataUpload()
	}
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil {
		return err
	}
	if rec == nil {
		if live == nil {
			return fmt.Errorf("torrent %s not found", hash)
		}
		return nil
	}
	rec.State = "paused"
	return m.store.UpsertP2PTorrent(ctx, *rec)
}

// ResumeTorrent resumes data transfers for infoHash in the active BitTorrent client.
func (m *Manager) ResumeTorrent(ctx context.Context, infoHash string) error {
	if m == nil || m.client == nil || m.store == nil {
		return errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil {
		return err
	}

	liveTorrent := m.findLiveTorrent(hash)
	if liveTorrent != nil {
		if rec != nil {
			select {
			case <-liveTorrent.GotInfo():
				applySelectedFiles(liveTorrent, rec.SelectedFiles)
			default:
			}
		}
		liveTorrent.AllowDataDownload()
		liveTorrent.AllowDataUpload()
		if rec != nil && rec.StoragePath != "" && !storage.TorrentRootExistsOnDisk(rec.StoragePath) {
			// Re-verify pieces so a missing pinned/downloaded root is re-downloaded on resume.
			m.triggerVerifyData(liveTorrent, hash)
		}
	}
	if rec == nil {
		if liveTorrent == nil {
			return fmt.Errorf("torrent %s not found", hash)
		}
		return nil
	}
	if liveTorrent == nil {
		var rawMetainfo []byte
		if meta, metaErr := m.store.GetTorrentByInfoHash(ctx, hash); metaErr == nil && meta != nil {
			rawMetainfo = meta.RawMetainfo
		}
		t, addErr := m.addOrGetTorrent(ctx, hash, nyaa.BuildMagnet(hash, hash), rawMetainfo)
		if addErr != nil {
			return addErr
		}
		liveTorrent = t
		t.AllowDataDownload()
		t.AllowDataUpload()
		if rec.StoragePath != "" && !storage.TorrentRootExistsOnDisk(rec.StoragePath) {
			m.triggerVerifyData(t, hash)
		}
	}
	rec.State = "downloading"
	rec.LastAccessed = time.Now().UTC().Unix()
	if liveTorrent != nil && storage.TorrentRootExistsOnDisk(rec.StoragePath) && selectedFilesComplete(liveTorrent, rec.SelectedFiles) {
		rec.State = "seeding"
	}
	err = m.store.UpsertP2PTorrent(ctx, *rec)
	if err == nil {
		m.NotifyMaintenance()
	}
	return err
}

// SetSelectedFiles updates which files inside a multi-file torrent are actively downloaded.
func (m *Manager) SetSelectedFiles(ctx context.Context, infoHash string, selected []int) error {
	if m == nil || m.client == nil || m.store == nil {
		return errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		return fmt.Errorf("torrent %s not found", hash)
	}
	norm := storage.NormalizeSelectedFiles(selected)

	if t := m.findLiveTorrent(hash); t != nil {
		select {
		case <-t.GotInfo():
			applySelectedFiles(t, norm)
		default:
		}
	}
	rec.SelectedFiles = norm
	if err := m.store.UpsertP2PTorrent(ctx, *rec); err != nil {
		return err
	}
	m.invalidateUsageCache()
	m.NotifyMaintenance()
	return nil
}

// SyncSelectedFiles updates piece priorities on a live torrent handle if metadata is loaded.
func (m *Manager) SyncSelectedFiles(infoHash string, selectedFiles []int) {
	if t := m.findLiveTorrent(infoHash); t != nil {
		select {
		case <-t.GotInfo():
			applySelectedFiles(t, selectedFiles)
		default:
		}
	}
}

func (m *Manager) recordSelectedFiles(ctx context.Context, t *torrent.Torrent, hash, storagePath string, indices ...int) *store.P2PTorrentRecord {
	var rec *store.P2PTorrentRecord
	if m.store != nil {
		rec, _ = m.store.GetP2PTorrent(ctx, hash)
	}
	var existingSelected []int
	pinned := false
	external := false
	source := ""
	provider := ""
	bytesUp := int64(0)
	completedAt := int64(0)
	prevState := ""
	if rec != nil {
		existingSelected = rec.SelectedFiles
		pinned = rec.Pinned
		external = rec.External
		source = rec.Source
		provider = rec.Provider
		bytesUp = rec.BytesUploaded
		completedAt = rec.CompletedAt
		prevState = rec.State
		if storagePath == "" {
			storagePath = rec.StoragePath
		}
	}
	selected := storage.MergeSelectedIndices(existingSelected, indices)

	state := prevState
	if state != "paused" {
		state = "downloading"
		if selectedFilesComplete(t, selected) {
			if prevState == "completed" {
				state = "completed"
			} else {
				state = "seeding"
			}
		}
	}

	stats := t.Stats()
	next := store.P2PTorrentRecord{
		InfoHash:      hash,
		State:         state,
		Source:        source,
		Provider:      provider,
		StoragePath:   storagePath,
		External:      external,
		SelectedFiles: selected,
		BytesDone:     t.BytesCompleted(),
		BytesUploaded: m.totalBytesUploaded(hash, bytesUp, stats.BytesWrittenData.Int64()),
		Pinned:        pinned,
		LastAccessed:  time.Now().UTC().Unix(),
		CompletedAt:   completedAt,
	}
	if m.store != nil {
		_ = m.store.UpsertP2PTorrent(ctx, next)
	}
	return &next
}

func applySelectedFiles(t *torrent.Torrent, selected []int) {
	if t == nil || t.Info() == nil {
		return
	}
	want := make(map[int]bool, len(selected))
	for _, idx := range selected {
		want[idx] = true
	}
	for i := 0; i < t.NumPieces(); i++ {
		t.Piece(i).SetPriority(torrent.PiecePriorityNone)
	}
	for i, f := range t.Files() {
		if want[i] {
			f.SetPriority(torrent.PiecePriorityNormal)
		} else {
			f.SetPriority(torrent.PiecePriorityNone)
		}
	}
}
