// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/nyaa"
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

// DebridFileResult mirrors debrid.ResolveResult so internal/p2p stays decoupled from internal/debrid.
type DebridFileResult struct {
	Provider string
	Ready    bool
	URL      string
	Progress float64
	State    string
}

// DebridResolveFunc resolves (or queues, when allowUncached is true) a direct HTTPS URL for a torrent file.
type DebridResolveFunc func(ctx context.Context, magnet, infoHash, filePath string, allowUncached bool) (DebridFileResult, error)

// DebridDownloadRequest configures a direct Debrid-to-local HTTPS download into TorrentDir.
type DebridDownloadRequest struct {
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
	Resolver         DebridResolveFunc
	HTTPClient       *http.Client
	PollInterval     time.Duration
	OnDebridQueued   func(ctx context.Context, infoHash string)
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
	resolver        DebridResolveFunc
	httpClient      *http.Client
	pollInterval    time.Duration
	onDebridQueued  func(ctx context.Context, infoHash string)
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
}

// StartP2PDownload queues an entire torrent or specific files/directory for local P2P download into TorrentDir.
// Cancels any active Debrid-to-local job for the same infoHash to guarantee single-writer exclusivity.
func (m *Manager) StartP2PDownload(ctx context.Context, req P2PDownloadRequest) (TransferStatus, error) {
	if m == nil || m.client == nil {
		return TransferStatus{}, errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if !nyaa.IsValidInfoHash(hash) {
		return TransferStatus{}, errors.New("valid 40-char hex infoHash is required")
	}

	// Mutual exclusion: ensure no Debrid HTTPS job is writing to this torrent concurrently.
	m.cancelDebridJobAndWait(hash, false, true)

	var prevRec *store.P2PTorrentRecord
	if m.store != nil {
		prevRec, _ = m.store.GetP2PTorrent(ctx, hash)
	}
	needsVerify := prevRec != nil && (prevRec.Source == "debrid" || (prevRec.StoragePath != "" && torrentRootExistsOnDisk(prevRec.StoragePath)))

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

// StartDebridDownload downloads the requested files (or entire torrent) directly from Debrid over HTTPS
// into TorrentDir using the exact torrent path layout, without joining the P2P swarm.
// Drops any live P2P torrent handle for the same infoHash first to prevent concurrent writes.
func (m *Manager) StartDebridDownload(ctx context.Context, req DebridDownloadRequest) (TransferStatus, error) {
	if m == nil {
		return TransferStatus{}, errors.New("p2p manager unavailable")
	}
	if req.Resolver == nil {
		return TransferStatus{}, errors.New("debrid resolver unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if !nyaa.IsValidInfoHash(hash) {
		return TransferStatus{}, errors.New("valid 40-char hex infoHash is required")
	}

	// Mutual exclusion: drop any active P2P handle for this infoHash before Debrid writes to disk.
	m.stopLiveP2PTorrent(hash)

	files := req.Files
	torrentName := strings.TrimSpace(req.Title)
	if len(req.RawMetainfo) > 0 {
		if mi, err := nyaa.DecodeMetainfo(req.RawMetainfo); err == nil {
			if strings.TrimSpace(mi.Name) != "" {
				torrentName = strings.TrimSpace(mi.Name)
			}
			if len(files) == 0 && len(mi.Files) > 0 {
				files = make([]store.TorrentFileRecord, 0, len(mi.Files))
				for i, f := range mi.Files {
					files = append(files, store.TorrentFileRecord{
						InfoHash:  hash,
						FileIndex: i,
						Path:      f.Path,
						Size:      f.Size,
					})
				}
			}
		}
	}
	if len(files) == 0 && m.store != nil {
		files, _ = m.store.GetTorrentFiles(ctx, hash)
	}
	if len(files) == 0 {
		return TransferStatus{}, errors.New("torrent file list is not available for debrid download")
	}

	filesByIndex := make(map[int]store.TorrentFileRecord, len(files))
	var totalTorrentBytes int64
	for _, f := range files {
		filesByIndex[f.FileIndex] = f
		totalTorrentBytes += f.Size
	}

	rootName := sanitizeStorageName(torrentName, hash)
	singleFile := isSingleFileLayout(files, rootName)
	baseDir := m.torrentDir()
	storagePath := filepath.Join(baseDir, rootName)
	if singleFile {
		singleName := sanitizeStorageName(filepath.Base(filepath.FromSlash(files[0].Path)), rootName)
		storagePath = filepath.Join(baseDir, singleName)
	}
	// Preserve existing StoragePath if this torrent already has a valid path inside TorrentDir.
	var existingRec *store.P2PTorrentRecord
	if m.store != nil {
		existingRec, _ = m.store.GetP2PTorrent(ctx, hash)
		if existingRec != nil && strings.TrimSpace(existingRec.StoragePath) != "" &&
			filepath.Clean(existingRec.StoragePath) != filepath.Clean(baseDir) {
			storagePath = existingRec.StoragePath
			rootName = filepath.Base(filepath.Clean(storagePath))
		}
	}

	targetIndices := resolveTargetIndices(files, rootName, req.TargetIndices, req.DirPrefix, req.AllFiles && !req.ReplaceSelection, req.ReplaceSelection)
	if !req.ReplaceSelection && len(targetIndices) == 0 {
		return TransferStatus{}, errors.New("no matching files to download")
	}

	now := time.Now().UTC().Unix()
	var mergedSelected []int
	pinned := req.Pinned
	if req.ReplaceSelection {
		mergedSelected = normalizeSelectedFiles(targetIndices)
		if existingRec != nil && existingRec.Pinned {
			pinned = true
		}
		// Replacing selection cancels any prior Debrid job so deselected files stop downloading.
		m.cancelDebridJobAndWait(hash, false, true)
	} else if existingRec != nil {
		mergedSelected = mergeSelectedIndices(existingRec.SelectedFiles, targetIndices)
		if existingRec.Pinned {
			pinned = true
		}
	} else {
		mergedSelected = normalizeSelectedFiles(targetIndices)
	}

	if req.ReplaceSelection && len(mergedSelected) == 0 {
		rec := store.P2PTorrentRecord{
			InfoHash:      hash,
			StoragePath:   storagePath,
			State:         "paused",
			Source:        "debrid",
			Provider:      strings.TrimSpace(req.Provider),
			Pinned:        pinned,
			SelectedFiles: mergedSelected,
			LastAccessed:  now,
		}
		if existingRec != nil {
			rec.External = existingRec.External
			rec.BytesDone = existingRec.BytesDone
			rec.BytesUploaded = existingRec.BytesUploaded
		}
		if m.store != nil {
			_ = m.store.UpsertP2PTorrent(ctx, rec)
		}
		return TransferStatus{
			InfoHash:       hash,
			Name:           filepath.Base(storagePath),
			State:          "paused",
			Source:         "debrid",
			Provider:       rec.Provider,
			StoragePath:    storagePath,
			Pinned:         pinned,
			SelectedFiles:  mergedSelected,
			TotalBytes:     totalTorrentBytes,
			LastAccessedAt: now,
		}, nil
	}

	// Check if every requested file is already complete on disk.
	allAlreadyLocal := true
	for _, idx := range targetIndices {
		f := filesByIndex[idx]
		dst, pathErr := resolveDebridDestPath(baseDir, storagePath, rootName, singleFile, f.Path)
		if pathErr != nil || !fileMatchesSize(dst, f.Size) {
			allAlreadyLocal = false
			break
		}
	}
	if allAlreadyLocal {
		rec := store.P2PTorrentRecord{
			InfoHash:      hash,
			StoragePath:   storagePath,
			State:         "completed",
			Source:        "debrid",
			Provider:      strings.TrimSpace(req.Provider),
			Pinned:        pinned,
			SelectedFiles: mergedSelected,
			BytesDone:     sumExistingBytes(baseDir, storagePath, rootName, singleFile, filesByIndex, mergedSelected),
			LastAccessed:  now,
		}
		if existingRec != nil {
			rec.External = existingRec.External
			rec.BytesUploaded = existingRec.BytesUploaded
		}
		if m.store != nil {
			_ = m.store.UpsertP2PTorrent(ctx, rec)
		}
		m.invalidateUsageCache()
		return TransferStatus{
			InfoHash:       hash,
			Name:           filepath.Base(storagePath),
			State:          "completed",
			Source:         "debrid",
			Provider:       req.Provider,
			StoragePath:    storagePath,
			Pinned:         pinned,
			SelectedFiles:  mergedSelected,
			Progress:       1,
			BytesDone:      rec.BytesDone,
			TotalBytes:     totalTorrentBytes,
			LastAccessedAt: now,
		}, nil
	}

	rec := store.P2PTorrentRecord{
		InfoHash:      hash,
		StoragePath:   storagePath,
		State:         "downloading",
		Source:        "debrid",
		Provider:      strings.TrimSpace(req.Provider),
		Pinned:        pinned,
		SelectedFiles: mergedSelected,
		LastAccessed:  now,
	}
	if existingRec != nil {
		rec.External = existingRec.External
		rec.BytesDone = existingRec.BytesDone
		rec.BytesUploaded = existingRec.BytesUploaded
	}
	if m.store != nil {
		if err := m.store.UpsertP2PTorrent(ctx, rec); err != nil {
			return TransferStatus{}, err
		}
	}

	httpClient := req.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 0}
	}
	pollInterval := req.PollInterval
	if pollInterval <= 0 {
		pollInterval = 5 * time.Second
	}

	m.mu.Lock()
	if m.debridJobs == nil {
		m.debridJobs = make(map[string]*debridDownloadJob)
	}
	if existingJob, ok := m.debridJobs[hash]; ok {
		existingJob.mu.Lock()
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
		provider:       strings.TrimSpace(req.Provider),
		resolver:       req.Resolver,
		httpClient:     httpClient,
		pollInterval:   pollInterval,
		onDebridQueued: req.OnDebridQueued,
		filesByIndex:   filesByIndex,
		totalTorrentB:  totalTorrentBytes,
		queue:          append([]int(nil), targetIndices...),
		queuedSet:      make(map[int]bool, len(targetIndices)),
		completedSet:   make(map[int]bool),
		fileBytesDone:  make(map[int]int64, len(targetIndices)),
		fileBytesTotal: make(map[int]int64, len(targetIndices)),
		lastRateAt:     time.Now(),
		cancel:         cancel,
		done:           make(chan struct{}),
	}
	for _, idx := range targetIndices {
		job.queuedSet[idx] = true
		if f, ok := filesByIndex[idx]; ok {
			job.fileBytesTotal[idx] = f.Size
		}
	}
	m.debridJobs[hash] = job
	st := job.snapshot(mergedSelected, now)
	m.mu.Unlock()

	go m.runDebridDownloadJob(jobCtx, job, baseDir, rootName, singleFile)
	return st, nil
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

		if fileMatchesSize(dst, f.Size) {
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
			case completedCount > 0:
				rec.State = "paused"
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
	m.invalidateUsageCache()
}

func (m *Manager) downloadSingleDebridFile(ctx context.Context, job *debridDownloadJob, idx int, f store.TorrentFileRecord, dst string) error {
	var cdnURL string
	queuedNotified := false
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res, err := job.resolver(ctx, job.magnet, job.hash, f.Path, job.allowUncached)
		if err != nil {
			return err
		}
		if !queuedNotified && job.onDebridQueued != nil {
			queuedNotified = true
			job.onDebridQueued(ctx, job.hash)
		}
		if res.Provider != "" {
			job.mu.Lock()
			job.provider = res.Provider
			job.mu.Unlock()
		}
		if res.Ready && strings.TrimSpace(res.URL) != "" {
			cdnURL = res.URL
			job.mu.Lock()
			job.debridState = "downloading"
			job.debridProgress = 1
			job.mu.Unlock()
			break
		}
		if !job.allowUncached {
			return fmt.Errorf("debrid file not ready (%s)", res.State)
		}
		job.mu.Lock()
		job.debridState = res.State
		job.debridProgress = res.Progress
		job.mu.Unlock()

		timer := time.NewTimer(job.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cdnURL, nil)
	if err != nil {
		return err
	}
	resp, err := job.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("debrid download HTTP %d", resp.StatusCode)
	}

	if resp.ContentLength > 0 {
		job.mu.Lock()
		if job.fileBytesTotal[idx] <= 0 {
			job.fileBytesTotal[idx] = resp.ContentLength
		}
		job.mu.Unlock()
	}

	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	buf := make([]byte, 64*1024)
	var written int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			nw, writeErr := out.Write(buf[:n])
			if writeErr != nil {
				_ = out.Close()
				_ = os.Remove(tmp)
				return writeErr
			}
			written += int64(nw)
			job.recordProgress(idx, written)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(tmp)
			return readErr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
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

func (j *debridDownloadJob) snapshot(selectedFiles []int, lastAccessed int64) TransferStatus {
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
	return TransferStatus{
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
		normDir := stripRootPrefix(dirPrefix, rootName)
		var matched int
		var doneB, totalB int64
		allDone := true
		for idx, f := range j.filesByIndex {
			rel := stripRootPrefix(f.Path, rootName)
			if !nyaa.IsImagePath(rel) || !pathWithinDir(rel, normDir) {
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

func (m *Manager) cancelDebridJob(hash string, byPause, byDrop bool) bool {
	m.mu.Lock()
	job := m.debridJobs[hash]
	m.mu.Unlock()
	if job == nil {
		return false
	}
	job.mu.Lock()
	job.canceledByPause = byPause
	job.canceledByDrop = byDrop
	cancel := job.cancel
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return true
}

func (m *Manager) cancelDebridJobAndWait(hash string, byPause, byDrop bool) bool {
	m.mu.Lock()
	job := m.debridJobs[hash]
	m.mu.Unlock()
	if job == nil {
		return false
	}
	job.mu.Lock()
	job.canceledByPause = byPause
	job.canceledByDrop = byDrop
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

func (m *Manager) stopLiveP2PTorrent(hash string) {
	if m == nil || m.client == nil {
		return
	}
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), hash) {
			t.Drop()
			break
		}
	}
	m.mu.Lock()
	delete(m.samples, hash)
	delete(m.pending, hash)
	m.mu.Unlock()
}

func (m *Manager) cancelAllDebridJobs() {
	m.mu.Lock()
	jobs := make([]*debridDownloadJob, 0, len(m.debridJobs))
	for _, job := range m.debridJobs {
		jobs = append(jobs, job)
	}
	m.mu.Unlock()
	for _, job := range jobs {
		job.mu.Lock()
		job.canceledByPause = true
		cancel := job.cancel
		job.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}

func resolveTargetIndices(files []store.TorrentFileRecord, rootName string, explicit []int, dirPrefix string, allFiles, replaceSelection bool) []int {
	selectAll := allFiles || (!replaceSelection && len(explicit) == 0 && strings.TrimSpace(dirPrefix) == "")
	if selectAll {
		out := make([]int, 0, len(files))
		for _, f := range files {
			out = append(out, f.FileIndex)
		}
		sort.Ints(out)
		return out
	}
	if strings.TrimSpace(dirPrefix) != "" {
		normDir := stripRootPrefix(dirPrefix, rootName)
		var out []int
		for _, f := range files {
			rel := stripRootPrefix(f.Path, rootName)
			if nyaa.IsImagePath(rel) && pathWithinDir(rel, normDir) {
				out = append(out, f.FileIndex)
			}
		}
		sort.Ints(out)
		return out
	}
	valid := make(map[int]bool, len(files))
	for _, f := range files {
		valid[f.FileIndex] = true
	}
	var out []int
	seen := make(map[int]bool, len(explicit))
	for _, idx := range explicit {
		if valid[idx] && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

func mergeSelectedIndices(existing, added []int) []int {
	seen := make(map[int]bool, len(existing)+len(added))
	out := make([]int, 0, len(existing)+len(added))
	for _, idx := range existing {
		if idx >= 0 && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	for _, idx := range added {
		if idx >= 0 && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

func sanitizeStorageName(name, fallback string) string {
	clean := strings.TrimSpace(name)
	clean = strings.ReplaceAll(clean, "\\", "/")
	if idx := strings.LastIndex(clean, "/"); idx >= 0 {
		clean = clean[idx+1:]
	}
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		return fallback
	}
	return clean
}

func isSingleFileLayout(files []store.TorrentFileRecord, rootName string) bool {
	if len(files) != 1 {
		return false
	}
	p := strings.Trim(strings.ReplaceAll(files[0].Path, "\\", "/"), "/")
	if !strings.Contains(p, "/") {
		return true
	}
	return stripRootPrefix(p, rootName) == ""
}

func resolveDebridDestPath(baseDir, storagePath, rootName string, singleFile bool, filePath string) (string, error) {
	cleanBase := filepath.Clean(baseDir)
	var dst string
	if singleFile {
		dst = filepath.Clean(storagePath)
	} else {
		rel := stripRootPrefix(filePath, rootName)
		if rel == "" {
			rel = filepath.Base(filepath.FromSlash(filePath))
		}
		dst = filepath.Clean(filepath.Join(storagePath, filepath.FromSlash(rel)))
	}
	if dst == cleanBase || !strings.HasPrefix(dst, cleanBase+string(filepath.Separator)) {
		return "", fmt.Errorf("destination %q escapes torrent dir", dst)
	}
	return dst, nil
}

func sumExistingBytes(baseDir, storagePath, rootName string, singleFile bool, filesByIndex map[int]store.TorrentFileRecord, indices []int) int64 {
	var total int64
	for _, idx := range indices {
		f, ok := filesByIndex[idx]
		if !ok {
			continue
		}
		dst, err := resolveDebridDestPath(baseDir, storagePath, rootName, singleFile, f.Path)
		if err != nil {
			continue
		}
		if st, err := os.Stat(dst); err == nil && !st.IsDir() {
			total += st.Size()
		}
	}
	return total
}
