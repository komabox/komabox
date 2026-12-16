// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transfer

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

type debridDownloadParams struct {
	InfoHash         string
	Title            string
	Magnet           string
	RawMetainfo      []byte
	Files            []store.TorrentFileRecord
	TargetIndices    []int
	DirPrefix        string
	AllFiles         bool
	ReplaceSelection bool
	AllowUncached    bool
	Pinned           bool
	Provider         string
}

type debridDownloadJob struct {
	mu              sync.Mutex
	hash            string
	name            string
	storagePath     string
	magnet          string
	allowUncached   bool
	pinned          bool
	provider        string
	filesByIndex    map[int]store.TorrentFileRecord
	totalTorrentB   int64
	queue           []int
	queuedSet       map[int]bool
	completedSet    map[int]bool
	fileBytesDone   map[int]int64
	fileBytesTotal  map[int]int64
	debridState     string
	debridProgress  float64
	lastRateBytes   int64
	lastRateAt      time.Time
	downBps         int64
	cancel          context.CancelFunc
	done            chan struct{}
	canceledByPause bool
	canceledByDrop  bool
	exiting         bool
}

func buildDebridRecord(
	hash, storagePath, state, provider string,
	pinned bool,
	selected []int,
	bytesDone int64,
	now int64,
	existing *store.P2PTorrentRecord,
) store.P2PTorrentRecord {
	rec := store.P2PTorrentRecord{
		InfoHash:      hash,
		StoragePath:   storagePath,
		State:         state,
		Source:        "debrid",
		Provider:      strings.TrimSpace(provider),
		Pinned:        pinned,
		SelectedFiles: selected,
		BytesDone:     bytesDone,
		LastAccessed:  now,
	}
	if existing != nil {
		rec.External = existing.External
		rec.BytesUploaded = existing.BytesUploaded
		if rec.BytesDone == 0 {
			rec.BytesDone = existing.BytesDone
		}
		if rec.Provider == "" {
			rec.Provider = existing.Provider
		}
	}
	return rec
}

func buildDebridStatus(rec store.P2PTorrentRecord, totalBytes int64, progress float64) p2p.TransferStatus {
	return p2p.TransferStatus{
		InfoHash:       rec.InfoHash,
		Name:           filepath.Base(rec.StoragePath),
		State:          rec.State,
		Source:         "debrid",
		Provider:       rec.Provider,
		StoragePath:    rec.StoragePath,
		Pinned:         rec.Pinned,
		SelectedFiles:  rec.SelectedFiles,
		Progress:       progress,
		BytesDone:      rec.BytesDone,
		TotalBytes:     totalBytes,
		LastAccessedAt: rec.LastAccessed,
	}
}

func (m *Manager) loadDebridFiles(ctx context.Context, hash string, req debridDownloadParams) (string, []store.TorrentFileRecord) {
	files := req.Files
	torrentName := strings.TrimSpace(req.Title)
	if len(files) == 0 && len(req.RawMetainfo) > 0 {
		if mi, err := nyaa.DecodeMetainfo(req.RawMetainfo); err == nil {
			if strings.TrimSpace(mi.Name) != "" {
				torrentName = strings.TrimSpace(mi.Name)
			}
			if len(mi.Files) > 0 {
				files = storage.TorrentFileRecordsFromMetainfo(hash, mi.Files)
				if m.store != nil {
					_ = m.store.ReplaceTorrentFiles(ctx, hash, files)
				}
			}
		}
	}
	if len(files) == 0 && m.store != nil {
		files, _ = m.store.GetTorrentFiles(ctx, hash)
	}
	return torrentName, files
}

func (m *Manager) startDebridDownload(ctx context.Context, req debridDownloadParams) (p2p.TransferStatus, error) {
	if m.debrid == nil || !m.debrid.Enabled() {
		return p2p.TransferStatus{}, errors.New("debrid manager unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if !nyaa.IsValidInfoHash(hash) {
		return p2p.TransferStatus{}, errors.New("valid 40-char hex infoHash is required")
	}

	// Serialize per-infoHash lifecycle transitions without holding global m.mu across SQLite I/O.
	unlock := m.lockHash(hash)
	defer unlock()

	// Mutual exclusion: drop any active P2P handle for this infoHash before Debrid writes to disk.
	if m.p2p != nil {
		m.p2p.StopLiveTorrent(hash)
	}

	torrentName, files := m.loadDebridFiles(ctx, hash, req)
	if len(files) == 0 {
		return p2p.TransferStatus{}, errors.New("torrent file list is not available for debrid download")
	}

	filesByIndex := make(map[int]store.TorrentFileRecord, len(files))
	var totalTorrentBytes int64
	for _, f := range files {
		filesByIndex[f.FileIndex] = f
		totalTorrentBytes += f.Size
	}

	baseDir := m.torrentDir()
	if req.ReplaceSelection {
		// Replacing selection cancels any prior Debrid job before reading DB state so deselected
		// files stop downloading and existingRec reflects the post-cancel state.
		m.cancelDebridJobAndWait(hash, false, true)
	}

	for {
		// If a previous worker is already exiting or canceled, wait for it to flush its final DB
		// state before loading existingRec and checking on-disk completion.
		if job := m.getDebridJob(hash); job != nil {
			job.mu.Lock()
			stale := job.exiting || job.canceledByPause || job.canceledByDrop
			done := job.done
			job.mu.Unlock()
			if stale {
				if done != nil {
					<-done
				}
				continue
			}
		}

		var existingRec *store.P2PTorrentRecord
		if m.store != nil {
			existingRec, _ = m.store.GetP2PTorrent(ctx, hash)
		}

		rootName := storage.SanitizeEntryName(torrentName, hash)
		singleFile := isSingleFileLayout(files, rootName)
		storagePath := filepath.Join(baseDir, rootName)
		if singleFile {
			singleName := storage.SanitizeEntryName(filepath.Base(filepath.FromSlash(files[0].Path)), rootName)
			storagePath = filepath.Join(baseDir, singleName)
		}
		if existingRec != nil && strings.TrimSpace(existingRec.StoragePath) != "" &&
			filepath.Clean(existingRec.StoragePath) != filepath.Clean(baseDir) {
			storagePath = existingRec.StoragePath
			rootName = filepath.Base(filepath.Clean(storagePath))
			singleFile = isSingleFileLayout(files, rootName)
		}

		targetIndices := storage.ResolveTargetIndices(
			files, rootName, req.TargetIndices, req.DirPrefix,
			req.AllFiles && !req.ReplaceSelection, req.ReplaceSelection,
		)
		if !req.ReplaceSelection && len(targetIndices) == 0 {
			return p2p.TransferStatus{}, errors.New("no matching files to download")
		}

		now := time.Now().UTC().Unix()
		pinned := req.Pinned || (existingRec != nil && existingRec.Pinned)
		var mergedSelected []int
		if req.ReplaceSelection || existingRec == nil {
			mergedSelected = storage.NormalizeSelectedFiles(targetIndices)
		} else {
			mergedSelected = storage.MergeSelectedIndices(existingRec.SelectedFiles, targetIndices)
		}

		if req.ReplaceSelection && len(mergedSelected) == 0 {
			rec := buildDebridRecord(hash, storagePath, "paused", req.Provider, pinned, mergedSelected, 0, now, existingRec)
			if err := m.upsertDebridRecord(ctx, rec); err != nil {
				return p2p.TransferStatus{}, err
			}
			return buildDebridStatus(rec, totalTorrentBytes, 0), nil
		}

		// Shortcut when no active job exists and every requested file is already complete on disk.
		if m.getDebridJob(hash) == nil {
			allAlreadyLocal := true
			for _, idx := range targetIndices {
				f := filesByIndex[idx]
				dst, pathErr := resolveDebridDestPath(baseDir, storagePath, rootName, singleFile, f.Path)
				if pathErr != nil || !storage.FileMatchesSize(dst, f.Size) {
					allAlreadyLocal = false
					break
				}
			}
			if allAlreadyLocal {
				bytesDone := sumExistingBytes(baseDir, storagePath, rootName, singleFile, filesByIndex, mergedSelected)
				rec := buildDebridRecord(hash, storagePath, "completed", req.Provider, pinned, mergedSelected, bytesDone, now, existingRec)
				if err := m.upsertDebridRecord(ctx, rec); err != nil {
					return p2p.TransferStatus{}, err
				}
				m.storage.InvalidateUsageCache()
				return buildDebridStatus(rec, totalTorrentBytes, 1), nil
			}
		}

		rec := buildDebridRecord(hash, storagePath, "downloading", req.Provider, pinned, mergedSelected, 0, now, existingRec)
		if err := m.upsertDebridRecord(ctx, rec); err != nil {
			return p2p.TransferStatus{}, err
		}

		m.mu.Lock()
		if m.debridJobs == nil {
			m.debridJobs = make(map[string]*debridDownloadJob)
		}
		if existingJob := m.debridJobs[hash]; existingJob != nil {
			existingJob.mu.Lock()
			if existingJob.exiting || existingJob.canceledByPause || existingJob.canceledByDrop {
				done := existingJob.done
				existingJob.mu.Unlock()
				m.mu.Unlock()
				if done != nil {
					<-done
				}
				continue
			}
			for _, idx := range targetIndices {
				if !existingJob.queuedSet[idx] && !existingJob.completedSet[idx] {
					existingJob.queuedSet[idx] = true
					existingJob.queue = append(existingJob.queue, idx)
					if f, has := filesByIndex[idx]; has {
						existingJob.filesByIndex[idx] = f
						existingJob.fileBytesTotal[idx] = f.Size
					}
				}
			}
			if pinned {
				existingJob.pinned = true
			}
			existingJob.mu.Unlock()
			st := existingJob.snapshot(mergedSelected, now)
			m.mu.Unlock()
			return st, nil
		}

		jobCtx, cancel := context.WithCancel(context.Background())
		job := &debridDownloadJob{
			hash:           hash,
			name:           filepath.Base(storagePath),
			storagePath:    storagePath,
			magnet:         req.Magnet,
			allowUncached:  req.AllowUncached,
			pinned:         pinned,
			provider:       rec.Provider,
			filesByIndex:   filesByIndex,
			totalTorrentB:  totalTorrentBytes,
			queue:          append([]int(nil), targetIndices...),
			queuedSet:      make(map[int]bool, len(targetIndices)),
			completedSet:   make(map[int]bool),
			fileBytesDone:  make(map[int]int64, len(mergedSelected)),
			fileBytesTotal: make(map[int]int64, len(mergedSelected)),
			lastRateAt:     time.Now(),
			cancel:         cancel,
			done:           make(chan struct{}),
		}
		// Seed already-local selected files so additive downloads do not drop reported progress back to 0%.
		for _, idx := range mergedSelected {
			f, ok := filesByIndex[idx]
			if !ok {
				continue
			}
			job.fileBytesTotal[idx] = f.Size
			if dst, pathErr := resolveDebridDestPath(baseDir, storagePath, rootName, singleFile, f.Path); pathErr == nil && storage.FileMatchesSize(dst, f.Size) {
				job.completedSet[idx] = true
				job.fileBytesDone[idx] = f.Size
			}
		}
		for _, idx := range targetIndices {
			job.queuedSet[idx] = true
		}
		m.debridJobs[hash] = job
		st := job.snapshot(mergedSelected, now)
		m.mu.Unlock()

		go m.runDebridDownloadJob(jobCtx, job, baseDir, rootName, singleFile)
		return st, nil
	}
}

func (m *Manager) upsertDebridRecord(ctx context.Context, rec store.P2PTorrentRecord) error {
	if m.store == nil {
		return nil
	}
	return m.store.UpsertP2PTorrent(ctx, rec)
}

func (m *Manager) runDebridDownloadJob(ctx context.Context, job *debridDownloadJob, baseDir, rootName string, singleFile bool) {
	defer close(job.done)
	defer func() {
		m.mu.Lock()
		if cur, ok := m.debridJobs[job.hash]; ok && cur == job {
			delete(m.debridJobs, job.hash)
		}
		m.mu.Unlock()
	}()

	var failed bool
	for {
		job.mu.Lock()
		if len(job.queue) == 0 {
			job.exiting = true
			job.mu.Unlock()
			break
		}
		idx := job.queue[0]
		job.queue = job.queue[1:]
		f, ok := job.filesByIndex[idx]
		job.mu.Unlock()
		if !ok {
			continue
		}

		dst, err := resolveDebridDestPath(baseDir, job.storagePath, rootName, singleFile, f.Path)
		if err != nil {
			logger.Warn("debrid local download invalid destination path", "infoHash", job.hash, "file", f.Path, "err", err)
			failed = true
			continue
		}

		if storage.FileMatchesSize(dst, f.Size) {
			job.mu.Lock()
			job.completedSet[idx] = true
			job.fileBytesDone[idx] = f.Size
			job.mu.Unlock()
			continue
		}

		if err := m.downloadSingleDebridFile(ctx, job, idx, f, dst); err != nil {
			if ctx.Err() != nil {
				failed = true
				break
			}
			logger.Warn("debrid local file download failed", "infoHash", job.hash, "file", f.Path, "err", err)
			failed = true
			continue
		}

		job.mu.Lock()
		job.completedSet[idx] = true
		if f.Size > 0 {
			job.fileBytesDone[idx] = f.Size
		}
		job.mu.Unlock()
	}

	job.mu.Lock()
	job.exiting = true
	canceledByPause := job.canceledByPause
	canceledByDrop := job.canceledByDrop
	completedCount := len(job.completedSet)
	provider := job.provider
	job.mu.Unlock()

	if canceledByDrop {
		return
	}

	dbCtx := context.Background()
	finalState := "completed"
	var bytesDone int64
	if m.store != nil {
		rec, err := m.store.GetP2PTorrent(dbCtx, job.hash)
		if err == nil && rec != nil {
			rec.Source = "debrid"
			if provider != "" {
				rec.Provider = provider
			}
			rec.BytesDone = sumExistingBytes(baseDir, job.storagePath, rootName, singleFile, job.filesByIndex, rec.SelectedFiles)
			bytesDone = rec.BytesDone
			rec.LastAccessed = time.Now().UTC().Unix()
			switch {
			case canceledByPause:
				rec.State = "paused"
			case !failed:
				rec.State = "completed"
			default:
				rec.State = "paused"
			}
			finalState = rec.State
			_ = m.store.UpsertP2PTorrent(dbCtx, *rec)
		}
	}
	logger.Info("debrid local download finished",
		"infoHash", job.hash,
		"provider", provider,
		"state", finalState,
		"filesDone", completedCount,
		"bytesDone", bytesDone,
	)
	m.storage.InvalidateUsageCache()
}

func (j *debridDownloadJob) recordProgress(idx int, fileWritten int64) {
	now := time.Now()
	j.mu.Lock()
	j.fileBytesDone[idx] = fileWritten
	var totalDone int64
	for _, b := range j.fileBytesDone {
		totalDone += b
	}
	dt := now.Sub(j.lastRateAt).Seconds()
	if dt >= 0.5 {
		delta := totalDone - j.lastRateBytes
		if delta >= 0 {
			j.downBps = int64(float64(delta) / dt)
		}
		j.lastRateBytes = totalDone
		j.lastRateAt = now
	}
	j.mu.Unlock()
}

func (j *debridDownloadJob) snapshot(selectedFiles []int, lastAccessed int64) p2p.TransferStatus {
	j.mu.Lock()
	defer j.mu.Unlock()

	var selDone, selTotal int64
	for idx, total := range j.fileBytesTotal {
		selTotal += total
		done := j.fileBytesDone[idx]
		if total > 0 && done > total {
			done = total
		}
		selDone += done
	}
	var selProg float64
	if selTotal > 0 {
		selProg = min(1.0, float64(selDone)/float64(selTotal))
	} else if j.debridProgress > 0 {
		selProg = min(1.0, j.debridProgress)
	}
	totalBytes := j.totalTorrentB
	if totalBytes < selTotal {
		totalBytes = selTotal
	}
	var prog float64
	if totalBytes > 0 {
		prog = min(1.0, float64(selDone)/float64(totalBytes))
	} else {
		prog = selProg
	}
	return p2p.TransferStatus{
		InfoHash:           j.hash,
		Name:               j.name,
		State:              "downloading",
		Source:             "debrid",
		Provider:           j.provider,
		StoragePath:        j.storagePath,
		Pinned:             j.pinned,
		SelectedFiles:      selectedFiles,
		Progress:           prog,
		BytesDone:          selDone,
		TotalBytes:         totalBytes,
		SelectedProgress:   selProg,
		SelectedBytesDone:  selDone,
		SelectedTotalBytes: selTotal,
		DownloadRateBps:    j.downBps,
		LastAccessedAt:     lastAccessed,
	}
}

func (j *debridDownloadJob) fileAvailability(fileIndex int, dirPrefix, rootName string) (catalog.LocalReleaseState, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if dirPrefix != "" {
		normDir := storage.StripRootPrefix(dirPrefix, rootName)
		var matched int
		var doneB, totalB int64
		allDone := true
		for idx, f := range j.filesByIndex {
			rel := storage.StripRootPrefix(f.Path, rootName)
			if !nyaa.IsImagePath(rel) || !storage.PathWithinDir(rel, normDir) {
				continue
			}
			if !j.queuedSet[idx] && !j.completedSet[idx] {
				continue
			}
			matched++
			totalB += f.Size
			if j.completedSet[idx] {
				doneB += f.Size
			} else {
				allDone = false
				doneB += j.fileBytesDone[idx]
			}
		}
		if matched == 0 {
			return catalog.LocalReleaseState{}, false
		}
		if allDone {
			return catalog.LocalReleaseState{Availability: catalog.AvailLocal, Progress: 1}, true
		}
		var prog float64
		if totalB > 0 {
			prog = min(0.99, float64(doneB)/float64(totalB))
		}
		return catalog.LocalReleaseState{Availability: catalog.AvailDownloading, Progress: prog}, true
	}

	if j.completedSet[fileIndex] {
		return catalog.LocalReleaseState{Availability: catalog.AvailLocal, Progress: 1}, true
	}
	if !j.queuedSet[fileIndex] {
		return catalog.LocalReleaseState{}, false
	}
	var prog float64
	if total := j.fileBytesTotal[fileIndex]; total > 0 {
		prog = min(0.99, float64(j.fileBytesDone[fileIndex])/float64(total))
	} else if j.debridProgress > 0 {
		prog = min(0.99, j.debridProgress)
	}
	return catalog.LocalReleaseState{Availability: catalog.AvailDownloading, Progress: prog}, true
}

func (m *Manager) getDebridJob(hash string) *debridDownloadJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.debridJobs == nil {
		return nil
	}
	return m.debridJobs[hash]
}

func (m *Manager) cancelDebridJobAndWait(hash string, byPause, byDrop bool) bool {
	m.mu.Lock()
	job := m.debridJobs[hash]
	m.mu.Unlock()
	if job == nil {
		return false
	}
	job.mu.Lock()
	// Drop precedence is sticky so a racing Pause cannot resurrect a torrent being removed/replaced.
	job.canceledByDrop = job.canceledByDrop || byDrop
	job.canceledByPause = job.canceledByPause || (byPause && !job.canceledByDrop)
	cancel := job.cancel
	done := job.done
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	return true
}
