// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

type rateSample struct {
	bytesDown int64
	bytesUp   int64
	at        time.Time
	downBps   int64
	upBps     int64
}

// CheckReleaseAvailability inspects live P2P and stored state on disk for an individual file or loose-image folder.
// If the tracked folder/file has been deleted from disk, stale DB/client entries are pruned dynamically.
func (m *Manager) CheckReleaseAvailability(ctx context.Context, infoHash string, fileIndex int, dirPrefix string) catalog.LocalReleaseState {
	if m == nil {
		return catalog.LocalReleaseState{}
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return catalog.LocalReleaseState{}
	}

	var rec *store.P2PTorrentRecord
	if m.store != nil {
		rec, _ = m.store.GetP2PTorrent(ctx, hash)
	}
	if rec != nil && m.storage != nil && m.storage.ShouldPruneMissingRecord(ctx, rec) {
		m.storage.PruneMissingRecord(ctx, hash, rec)
		return catalog.LocalReleaseState{}
	}

	baseDir := m.torrentDir()
	if t := m.findLiveTorrent(hash); t != nil {
		select {
		case <-t.GotInfo():
			var targetFiles []*torrent.File
			if dirPrefix != "" {
				targetFiles, _ = matchingLooseDirFiles(t, dirPrefix)
			} else if files := t.Files(); fileIndex >= 0 && fileIndex < len(files) {
				targetFiles = []*torrent.File{files[fileIndex]}
			}
			if len(targetFiles) > 0 {
				done, total, prog, ok := selectedFilesProgress(targetFiles...)
				if ok && done >= total {
					if targetFilesExistOnDisk(baseDir, targetFiles) {
						return catalog.LocalReleaseState{
							Availability: catalog.AvailLocal,
							Progress:     1,
						}
					}
					// Files were removed from disk while piece DB still claims completion: re-verify asynchronously.
					m.triggerVerifyData(t, hash)
					if rec != nil && rec.State == "paused" {
						return catalog.LocalReleaseState{}
					}
					return catalog.LocalReleaseState{
						Availability: catalog.AvailDownloading,
					}
				}
				if (rec == nil || rec.State != "paused") && isReleaseActive(targetFiles, fileIndex, rec) {
					return catalog.LocalReleaseState{
						Availability: catalog.AvailDownloading,
						Progress:     prog,
					}
				}
				// Adopted and debrid-managed files are written atomically and can be trusted
				// by size, unlike P2P files whose storage preallocates full-length zeroes.
				if rec != nil && storage.RecordTrustsDiskCompletion(rec) && storage.IsStoredReleaseLocal(ctx, m.store, baseDir, rec, fileIndex, dirPrefix) {
					return catalog.LocalReleaseState{
						Availability: catalog.AvailLocal,
						Progress:     1,
					}
				}
				return catalog.LocalReleaseState{}
			}
		default:
			if rec != nil && storage.RecordTrustsDiskCompletion(rec) && storage.IsStoredReleaseLocal(ctx, m.store, baseDir, rec, fileIndex, dirPrefix) {
				return catalog.LocalReleaseState{
					Availability: catalog.AvailLocal,
					Progress:     1,
				}
			}
			if rec != nil && rec.State != "paused" {
				return catalog.LocalReleaseState{
					Availability: catalog.AvailDownloading,
				}
			}
			return catalog.LocalReleaseState{}
		}
	}

	if rec != nil && rec.StoragePath != "" && m.storedRecordAllowsDiskCompletion(ctx, rec, fileIndex, dirPrefix) {
		if storage.IsStoredReleaseLocal(ctx, m.store, baseDir, rec, fileIndex, dirPrefix) {
			return catalog.LocalReleaseState{
				Availability: catalog.AvailLocal,
				Progress:     1,
			}
		}
	}
	return catalog.LocalReleaseState{}
}

// storedRecordAllowsDiskCompletion reports whether a non-live record can be trusted as complete
// from disk verification alone. Adopted and debrid-managed records are always written atomically;
// completed/seeding P2P records without a live handle are trusted only for their completed selection.
func (m *Manager) storedRecordAllowsDiskCompletion(ctx context.Context, rec *store.P2PTorrentRecord, fileIndex int, dirPrefix string) bool {
	if rec == nil || rec.StoragePath == "" {
		return false
	}
	if storage.RecordTrustsDiskCompletion(rec) {
		return true
	}
	if rec.State != "completed" && rec.State != "seeding" {
		return false
	}
	if len(rec.SelectedFiles) == 0 {
		return true
	}
	if dirPrefix == "" {
		for _, idx := range rec.SelectedFiles {
			if idx == fileIndex {
				return true
			}
		}
		return false
	}
	if m.store == nil {
		return false
	}
	files, err := m.store.GetTorrentFiles(ctx, rec.InfoHash)
	if err != nil || len(files) == 0 {
		return false
	}
	selectedSet := make(map[int]struct{}, len(rec.SelectedFiles))
	for _, idx := range rec.SelectedFiles {
		selectedSet[idx] = struct{}{}
	}
	rootName := filepath.Base(filepath.Clean(rec.StoragePath))
	normDir := storage.StripRootPrefix(dirPrefix, rootName)
	matched := 0
	for _, f := range files {
		if !storage.IsSafeRelSubpath(f.Path) {
			continue
		}
		rel := storage.StripRootPrefix(f.Path, rootName)
		if !nyaa.IsImagePath(rel) || !storage.PathWithinDir(rel, normDir) {
			continue
		}
		matched++
		if _, ok := selectedSet[f.FileIndex]; !ok {
			return false
		}
	}
	return matched > 0
}

// knownPathComplete reports whether a stored release path may be opened through the
// local fast path. For live P2P torrents, piece completion state is authoritative;
// non-live records fall back to storedRecordAllowsDiskCompletion.
func (m *Manager) knownPathComplete(ctx context.Context, rec *store.P2PTorrentRecord, fileIndex int, dirPrefix string) bool {
	if storage.RecordTrustsDiskCompletion(rec) {
		return true
	}
	complete, known := m.liveTorrentFileComplete(rec.InfoHash, fileIndex, dirPrefix)
	if !known {
		return m.storedRecordAllowsDiskCompletion(ctx, rec, fileIndex, dirPrefix)
	}
	return complete
}

// liveTorrentFileComplete checks live piece completion for a file or loose-image folder.
// known is false when no matching torrent with metadata is loaded.
func (m *Manager) liveTorrentFileComplete(hash string, fileIndex int, dirPrefix string) (complete, known bool) {
	t := m.findLiveTorrent(hash)
	if t == nil {
		return false, false
	}
	select {
	case <-t.GotInfo():
	default:
		return false, false
	}
	var targetFiles []*torrent.File
	if dirPrefix != "" {
		targetFiles, _ = matchingLooseDirFiles(t, dirPrefix)
	} else if files := t.Files(); fileIndex >= 0 && fileIndex < len(files) {
		targetFiles = []*torrent.File{files[fileIndex]}
	}
	if len(targetFiles) == 0 {
		return false, true
	}
	for _, f := range targetFiles {
		if f == nil || f.BytesCompleted() < f.Length() {
			return false, true
		}
	}
	return true, true
}

// ListStatus returns TransferStatus for all tracked torrents.
func (m *Manager) ListStatus(ctx context.Context) ([]TransferStatus, error) {
	if m == nil || m.client == nil || m.store == nil {
		return nil, errors.New("p2p engine unavailable")
	}
	recs, err := m.store.ListP2PTorrentsWithMeta(ctx)
	if err != nil {
		return nil, err
	}
	live := make(map[string]*torrent.Torrent)
	for _, t := range m.client.Torrents() {
		live[strings.ToLower(t.InfoHash().HexString())] = t
	}

	out := make([]TransferStatus, 0, len(recs))
	for _, item := range recs {
		r := item.P2PTorrentRecord
		if t, ok := live[r.InfoHash]; ok {
			st := m.snapshotForTorrentWithRecord(ctx, t, &r)
			out = append(out, st)
			continue
		}
		totalBytes := item.TotalSize
		var prog float64
		if r.State == "completed" || r.State == "seeding" {
			prog = 1
		} else if totalBytes > 0 && r.BytesDone > 0 {
			prog = min(1.0, float64(r.BytesDone)/float64(totalBytes))
		}
		name := filepath.Base(r.StoragePath)
		if name == "" || name == "." {
			name = r.InfoHash
		}
		source := strings.TrimSpace(r.Source)
		if source == "" && !r.External {
			source = "p2p"
		}
		out = append(out, TransferStatus{
			InfoHash:       r.InfoHash,
			Name:           name,
			State:          r.State,
			Source:         source,
			Provider:       r.Provider,
			StoragePath:    r.StoragePath,
			External:       r.External,
			Pinned:         r.Pinned,
			Missing:        storage.StorageMissing(r.StoragePath, r.State, r.Pinned),
			SelectedFiles:  r.SelectedFiles,
			Progress:       prog,
			BytesDone:      r.BytesDone,
			TotalBytes:     totalBytes,
			BytesUploaded:  r.BytesUploaded,
			LastAccessedAt: r.LastAccessed,
		})
	}
	return out, nil
}

// ListTorrentFiles returns stored file metadata, or live torrent files when metadata was fetched via magnet.
// When local storage exists on disk, ModTime is populated from the filesystem.
func (m *Manager) ListTorrentFiles(ctx context.Context, infoHash string) []store.TorrentFileRecord {
	if m == nil {
		return nil
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	var files []store.TorrentFileRecord
	if m.store != nil {
		if stored, err := m.store.GetTorrentFiles(ctx, hash); err == nil && len(stored) > 0 {
			files = stored
		}
	}
	if len(files) == 0 {
		if t := m.findLiveTorrent(hash); t != nil {
			select {
			case <-t.GotInfo():
				recs := torrentFilesFromLive(hash, t)
				if len(recs) > 0 && m.store != nil {
					_ = m.store.ReplaceTorrentFiles(ctx, hash, recs)
				}
				files = recs
			default:
				return nil
			}
		}
	}
	if len(files) > 0 && m.store != nil {
		if rec, err := m.store.GetP2PTorrent(ctx, hash); err == nil && rec != nil && rec.StoragePath != "" {
			storage.PopulateLocalModTimes(m.torrentDir(), rec.StoragePath, files)
		}
	}
	return files
}

// LiveTorrentName returns the live BitTorrent torrent name if currently loaded in the client.
func (m *Manager) LiveTorrentName(infoHash string) string {
	if t := m.findLiveTorrent(infoHash); t != nil {
		return t.Name()
	}
	return ""
}

// LiveFileProgress reports live BitTorrent piece completion bytes for fileIndex if metadata is loaded.
func (m *Manager) LiveFileProgress(infoHash string, fileIndex int) (completed, total int64, ok bool) {
	t := m.findLiveTorrent(infoHash)
	if t == nil {
		return 0, 0, false
	}
	select {
	case <-t.GotInfo():
		files := t.Files()
		if fileIndex < 0 || fileIndex >= len(files) {
			return 0, 0, false
		}
		tf := files[fileIndex]
		return tf.BytesCompleted(), tf.Length(), true
	default:
		return 0, 0, false
	}
}

func (m *Manager) snapshotForFiles(ctx context.Context, t *torrent.Torrent, files ...*torrent.File) TransferStatus {
	st := m.snapshotForTorrent(ctx, t)
	done, total, prog, ok := selectedFilesProgress(files...)
	if ok {
		st.Progress = prog
		st.BytesDone = done
		st.TotalBytes = total
	}
	return st
}

func (m *Manager) snapshotForTorrent(ctx context.Context, t *torrent.Torrent) TransferStatus {
	hash := strings.ToLower(t.InfoHash().HexString())
	var rec *store.P2PTorrentRecord
	if m.store != nil {
		rec, _ = m.store.GetP2PTorrent(ctx, hash)
	}
	return m.snapshotForTorrentWithRecord(ctx, t, rec)
}

func (m *Manager) snapshotForTorrentWithRecord(_ context.Context, t *torrent.Torrent, rec *store.P2PTorrentRecord) TransferStatus {
	hash := strings.ToLower(t.InfoHash().HexString())
	stats := t.Stats()
	done := t.BytesCompleted()
	total := t.Length()
	sessionUp := stats.BytesWrittenData.Int64()

	var prog float64
	if total > 0 {
		prog = float64(done) / float64(total)
	}

	var selected []int
	persistedUp := int64(0)
	source := "p2p"
	provider := ""
	if rec != nil {
		selected = rec.SelectedFiles
		persistedUp = rec.BytesUploaded
		if strings.TrimSpace(rec.Source) != "" {
			source = strings.TrimSpace(rec.Source)
		}
		provider = rec.Provider
	}
	totalUp := m.totalBytesUploaded(hash, persistedUp, sessionUp)
	selDone, selTotal, selProg, hasSel := selectedTorrentFilesProgress(t, selected)

	state := "downloading"
	if rec != nil && rec.State == "paused" {
		state = "paused"
	} else if selectedFilesComplete(t, selected) {
		if rec != nil && rec.State == "completed" {
			state = "completed"
		} else {
			state = "seeding"
		}
	}

	downBps, upBps := m.sampleTransferRates(hash, state, done, sessionUp, time.Now())

	baseDir := m.torrentDir()
	storagePath := ""
	if rec != nil {
		storagePath = rec.StoragePath
	}
	if name := t.Name(); name != "" && (storagePath == "" || filepath.Clean(storagePath) == filepath.Clean(baseDir)) {
		storagePath = filepath.Join(baseDir, name)
	}

	st := TransferStatus{
		InfoHash:        hash,
		Name:            t.Name(),
		State:           state,
		Source:          source,
		Provider:        provider,
		StoragePath:     storagePath,
		Missing:         storage.StorageMissing(storagePath, state, rec != nil && rec.Pinned),
		SelectedFiles:   selected,
		Progress:        prog,
		BytesDone:       done,
		TotalBytes:      total,
		BytesUploaded:   totalUp,
		DownloadRateBps: downBps,
		UploadRateBps:   upBps,
		Peers:           stats.ActivePeers,
		Seeders:         stats.ConnectedSeeders,
	}
	if hasSel {
		st.SelectedBytesDone = selDone
		st.SelectedTotalBytes = selTotal
		st.SelectedProgress = selProg
	}
	if rec != nil {
		st.External = rec.External
		st.Pinned = rec.Pinned
		st.LastAccessedAt = rec.LastAccessed
	}
	return st
}

func (m *Manager) sampleTransferRates(hash, state string, done, up int64, now time.Time) (downBps, upBps int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.samples == nil {
		m.samples = make(map[string]rateSample)
	}
	prev, ok := m.samples[hash]
	downBps = prev.downBps
	upBps = prev.upBps
	if state == "paused" {
		downBps = 0
		upBps = 0
		m.samples[hash] = rateSample{bytesDown: done, bytesUp: up, at: now}
	} else if !ok {
		m.samples[hash] = rateSample{bytesDown: done, bytesUp: up, at: now}
	} else if elapsed := now.Sub(prev.at).Seconds(); elapsed >= 1.0 {
		if done >= prev.bytesDown {
			downBps = int64(float64(done-prev.bytesDown) / elapsed)
		}
		if up >= prev.bytesUp {
			upBps = int64(float64(up-prev.bytesUp) / elapsed)
		}
		m.samples[hash] = rateSample{bytesDown: done, bytesUp: up, at: now, downBps: downBps, upBps: upBps}
	}
	return downBps, upBps
}

func targetFilesExistOnDisk(baseDir string, files []*torrent.File) bool {
	if len(files) == 0 {
		return false
	}
	for _, f := range files {
		if f == nil {
			continue
		}
		fullPath := filepath.Join(baseDir, filepath.FromSlash(f.Path()))
		if !storage.FileMatchesSize(fullPath, f.Length()) {
			return false
		}
	}
	return true
}

func matchingLooseDirFiles(t *torrent.Torrent, dirPrefix string) ([]*torrent.File, []int) {
	normPrefix := storage.StripRootPrefix(dirPrefix, t.Name())
	var selected []*torrent.File
	var indices []int
	for idx, f := range t.Files() {
		rel := storage.StripRootPrefix(f.DisplayPath(), t.Name())
		if !nyaa.IsImagePath(rel) {
			continue
		}
		if storage.PathWithinDir(rel, normPrefix) {
			selected = append(selected, f)
			indices = append(indices, idx)
		}
	}
	return selected, indices
}

func isReleaseActive(files []*torrent.File, fileIndex int, rec *store.P2PTorrentRecord) bool {
	for _, f := range files {
		if f != nil && f.Priority() != torrent.PiecePriorityNone {
			return true
		}
	}
	if rec != nil {
		for _, idx := range rec.SelectedFiles {
			if idx == fileIndex {
				return true
			}
		}
	}
	return false
}

func selectedFilesProgress(files ...*torrent.File) (done, total int64, progress float64, ok bool) {
	for _, f := range files {
		if f == nil {
			continue
		}
		done += f.BytesCompleted()
		total += f.Length()
	}
	if total <= 0 {
		return 0, 0, 0, false
	}
	progress = float64(done) / float64(total)
	if progress < 0 {
		progress = 0
	} else if progress > 1 {
		progress = 1
	}
	return done, total, progress, true
}

func selectedTorrentFilesProgress(t *torrent.Torrent, selected []int) (done, total int64, progress float64, ok bool) {
	if t == nil || len(selected) == 0 {
		return 0, 0, 0, false
	}
	select {
	case <-t.GotInfo():
	default:
		return 0, 0, 0, false
	}
	files := t.Files()
	picked := make([]*torrent.File, 0, len(selected))
	for _, idx := range selected {
		if idx >= 0 && idx < len(files) {
			picked = append(picked, files[idx])
		}
	}
	return selectedFilesProgress(picked...)
}

func selectedFilesComplete(t *torrent.Torrent, selected []int) bool {
	if t == nil || t.Length() <= 0 {
		return false
	}
	if len(selected) > 0 {
		if done, total, _, ok := selectedTorrentFilesProgress(t, selected); ok {
			return done >= total
		}
	}
	return t.BytesMissing() == 0
}

func torrentFilesFromLive(hash string, t *torrent.Torrent) []store.TorrentFileRecord {
	if t == nil || t.Info() == nil {
		return nil
	}
	torrentName := t.Name()
	files := t.Files()
	recs := make([]store.TorrentFileRecord, 0, len(files))
	for idx, f := range files {
		rel := filepath.ToSlash(f.DisplayPath())
		tf := nyaa.BuildTorrentFile(idx, rel, torrentName, f.Length())
		recs = append(recs, storage.TorrentFileRecordFromParsed(hash, tf))
	}
	return recs
}
