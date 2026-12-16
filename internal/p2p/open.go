// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/komabox/komabox/internal/archive"
	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

// OpenRelease ensures the requested file or loose-image folder is prioritized and opens a PageArchive within ctx.
// If the transfer cannot resolve within ctx, it returns ErrTransferInProgress along with a live TransferStatus snapshot.
func (m *Manager) OpenRelease(
	ctx context.Context,
	infoHash, magnet string,
	rawMetainfo []byte,
	fileIndex int,
	dirPrefix string,
) (archive.PageArchive, TransferStatus, error) {
	arc, st, err := m.openRelease(ctx, infoHash, magnet, rawMetainfo, fileIndex, dirPrefix, true)
	return m.trackArchive(infoHash, arc), st, err
}

// TryOpenLocalRelease opens a release directly from local storage only if it is already
// complete on disk, without adding torrents, modifying selected_files, or starting P2P downloads.
func (m *Manager) TryOpenLocalRelease(
	ctx context.Context,
	infoHash string,
	fileIndex int,
	dirPrefix string,
) (archive.PageArchive, bool) {
	if m == nil || m.store == nil {
		return nil, false
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if !nyaa.IsValidInfoHash(hash) {
		return nil, false
	}
	dbCtx := context.WithoutCancel(ctx)
	if m.CheckReleaseAvailability(dbCtx, hash, fileIndex, dirPrefix).Availability != catalog.AvailLocal {
		return nil, false
	}
	rec, err := m.store.GetP2PTorrent(dbCtx, hash)
	if err != nil || rec == nil || rec.StoragePath == "" {
		return nil, false
	}
	arc, ok := storage.OpenFromKnownPath(m.torrentDir(), rec.StoragePath, fileIndex, dirPrefix, m.store, dbCtx, hash)
	if !ok || arc == nil {
		return nil, false
	}
	_ = m.touchAccess(dbCtx, rec)
	return m.trackArchive(hash, arc), true
}

// TryOpenRelease starts and prioritizes the transfer without waiting for network metadata or missing pieces.
// If the archive is not already locally readable/streamable, it returns ErrTransferInProgress immediately.
func (m *Manager) TryOpenRelease(
	ctx context.Context,
	infoHash, magnet string,
	rawMetainfo []byte,
	fileIndex int,
	dirPrefix string,
) (archive.PageArchive, TransferStatus, error) {
	arc, st, err := m.openRelease(ctx, infoHash, magnet, rawMetainfo, fileIndex, dirPrefix, false)
	return m.trackArchive(infoHash, arc), st, err
}

func (m *Manager) openRelease(
	ctx context.Context,
	infoHash, magnet string,
	rawMetainfo []byte,
	fileIndex int,
	dirPrefix string,
	waitIfNotReady bool,
) (archive.PageArchive, TransferStatus, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if !nyaa.IsValidInfoHash(hash) {
		return nil, TransferStatus{InfoHash: hash, State: "error"}, errors.New("invalid infoHash")
	}
	if m == nil || m.client == nil || m.store == nil {
		return nil, TransferStatus{InfoHash: hash, State: "error"}, errors.New("p2p engine unavailable")
	}

	dbCtx := context.WithoutCancel(ctx)

	// Fast path: check if an already-adopted or complete local path exists on disk, or prune if it disappeared.
	if rec, err := m.store.GetP2PTorrent(dbCtx, hash); err == nil && rec != nil && rec.StoragePath != "" {
		if m.knownPathComplete(dbCtx, rec, fileIndex, dirPrefix) {
			if arc, ok := storage.OpenFromKnownPath(m.torrentDir(), rec.StoragePath, fileIndex, dirPrefix, m.store, dbCtx, hash); ok {
				_ = m.touchAccess(dbCtx, rec)
				return arc, TransferStatus{
					InfoHash:      hash,
					Name:          filepath.Base(rec.StoragePath),
					State:         rec.State,
					Source:        rec.Source,
					Provider:      rec.Provider,
					StoragePath:   rec.StoragePath,
					External:      rec.External,
					Pinned:        rec.Pinned,
					SelectedFiles: rec.SelectedFiles,
					Progress:      1,
				}, nil
			}
		}
		if m.storage != nil && m.storage.ShouldPruneMissingRecord(dbCtx, rec) {
			synthetic := storage.IsSyntheticExternalHash(dbCtx, m.store, hash)
			m.storage.PruneMissingRecord(dbCtx, hash, rec)
			if synthetic {
				return nil, TransferStatus{InfoHash: hash, State: "missing"}, os.ErrNotExist
			}
		}
	}

	t, err := m.addOrGetTorrent(dbCtx, hash, magnet, rawMetainfo)
	if err != nil {
		logger.WarnContext(ctx, "p2p failed to add torrent", "infoHash", hash, "err", err)
		return nil, TransferStatus{InfoHash: hash, State: "error"}, err
	}

	if waitIfNotReady {
		select {
		case <-t.GotInfo():
		case <-ctx.Done():
			m.queuePendingSelection(dbCtx, t, hash, fileIndex, dirPrefix)
			st := m.snapshotForTorrent(dbCtx, t)
			return nil, st, fmt.Errorf("%w: awaiting torrent metadata", ErrTransferInProgress)
		}
	} else {
		select {
		case <-t.GotInfo():
		default:
			m.queuePendingSelection(dbCtx, t, hash, fileIndex, dirPrefix)
			st := m.snapshotForTorrent(dbCtx, t)
			return nil, st, fmt.Errorf("%w: awaiting torrent metadata", ErrTransferInProgress)
		}
	}

	baseDir := m.torrentDir()
	torrentRoot := filepath.Join(baseDir, t.Name())

	if dirPrefix != "" {
		return m.openLooseDirFromTorrent(ctx, dbCtx, t, hash, torrentRoot, dirPrefix, waitIfNotReady)
	}

	files := t.Files()
	if fileIndex < 0 || fileIndex >= len(files) {
		return nil, m.snapshotForTorrent(dbCtx, t), fmt.Errorf("file index %d out of range [0, %d)", fileIndex, len(files))
	}
	targetFile := files[fileIndex]
	rec := m.recordSelectedFiles(dbCtx, t, hash, torrentRoot, fileIndex)

	fullPath := filepath.Join(baseDir, filepath.FromSlash(targetFile.Path()))
	safeFullPath, fullPathContained := storage.ResolveContainedPath(baseDir, fullPath, false)
	ext := strings.ToLower(filepath.Ext(targetFile.Path()))

	// If file is already completely on disk, open directly with os.File / rardecode.
	if targetFile.BytesCompleted() >= targetFile.Length() && fullPathContained && storage.FileExists(safeFullPath) {
		switch ext {
		case ".cbz", ".zip":
			arc, openErr := archive.OpenLocalZIP(safeFullPath)
			if openErr == nil {
				return arc, m.snapshotForFiles(dbCtx, t, targetFile), nil
			}
		case ".cbr", ".rar":
			arc, openErr := archive.OpenRAR(safeFullPath)
			if openErr == nil {
				return arc, m.snapshotForFiles(dbCtx, t, targetFile), nil
			}
		}
	} else if targetFile.BytesCompleted() >= targetFile.Length() && (!fullPathContained || !storage.FileExists(safeFullPath)) {
		// Piece DB thinks file is complete, but it was deleted from disk: re-verify pieces.
		_ = t.VerifyDataContext(dbCtx)
	}

	// Respect user-initiated pause for files not yet on disk.
	if rec != nil && rec.State == "paused" {
		return nil, m.snapshotForFiles(dbCtx, t, targetFile), fmt.Errorf("%w: torrent paused", ErrTransferInProgress)
	}

	t.AllowDataDownload()
	t.AllowDataUpload()

	if ext == ".cbr" || ext == ".rar" {
		targetFile.SetPriority(torrent.PiecePriorityHigh)
		if !waitIfNotReady {
			return nil, m.snapshotForFiles(dbCtx, t, targetFile), ErrTransferInProgress
		}
		if err := waitForFileComplete(ctx, targetFile); err != nil {
			return nil, m.snapshotForFiles(dbCtx, t, targetFile), ErrTransferInProgress
		}
		resolved, ok := storage.ResolveContainedPath(baseDir, fullPath, false)
		if !ok {
			return nil, m.snapshotForFiles(dbCtx, t, targetFile), errors.New("archive path escapes torrent directory")
		}
		arc, err := archive.OpenRAR(resolved)
		if err != nil {
			return nil, m.snapshotForFiles(dbCtx, t, targetFile), err
		}
		return arc, m.snapshotForFiles(dbCtx, t, targetFile), nil
	}

	// Default streaming path for .cbz/.zip: prioritize tail pieces (ZIP CD) + head pieces.
	if !waitIfNotReady && !zipTailPiecesComplete(t, targetFile) {
		prioritizeZIPTailAndHead(t, targetFile)
		return nil, m.snapshotForFiles(dbCtx, t, targetFile), ErrTransferInProgress
	}

	openCtx := ctx
	var cancelOpen context.CancelFunc
	if !waitIfNotReady {
		openCtx, cancelOpen = context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancelOpen()
	}
	ra := newTorrentFileReaderAt(openCtx, t, targetFile)
	arc, err := archive.OpenZIPReaderAt(ra, targetFile.Length(), ra)
	if err != nil {
		_ = ra.Close()
		return nil, m.snapshotForFiles(dbCtx, t, targetFile), ErrTransferInProgress
	}
	// Detach from the short grace-window context so subsequent page reads use live stream.
	ra.SetContext(context.Background())
	return arc, m.snapshotForFiles(dbCtx, t, targetFile), nil
}

func (m *Manager) openLooseDirFromTorrent(
	ctx, dbCtx context.Context,
	t *torrent.Torrent,
	hash, torrentRoot, dirPrefix string,
	waitIfNotReady bool,
) (archive.PageArchive, TransferStatus, error) {
	selected, indices := matchingLooseDirFiles(t, dirPrefix)
	if len(selected) == 0 {
		return nil, m.snapshotForTorrent(dbCtx, t), fmt.Errorf("no image files found under %q", dirPrefix)
	}
	allDone := true
	for _, f := range selected {
		if f.BytesCompleted() < f.Length() {
			allDone = false
			break
		}
	}
	rec := m.recordSelectedFiles(dbCtx, t, hash, torrentRoot, indices...)

	if allDone {
		baseDir := m.torrentDir()
		dirOnDisk := filepath.Join(baseDir, filepath.FromSlash(selected[0].Path()))
		dirOnDisk = filepath.Dir(dirOnDisk)
		if safeDir, ok := storage.ResolveContainedPath(baseDir, dirOnDisk, false); ok && targetFilesExistOnDisk(baseDir, selected) {
			if arc, err := archive.OpenDir(safeDir); err == nil {
				return arc, m.snapshotForFiles(dbCtx, t, selected...), nil
			}
		}
		_ = t.VerifyDataContext(dbCtx)
	}

	if rec != nil && rec.State == "paused" {
		return nil, m.snapshotForFiles(dbCtx, t, selected...), fmt.Errorf("%w: torrent paused", ErrTransferInProgress)
	}

	t.AllowDataDownload()
	t.AllowDataUpload()
	for i, f := range selected {
		f.SetPriority(torrent.PiecePriorityNormal)
		if i < 2 {
			f.SetPriority(torrent.PiecePriorityHigh)
		}
	}

	if !waitIfNotReady && selected[0].BytesCompleted() < selected[0].Length() {
		return nil, m.snapshotForFiles(dbCtx, t, selected...), ErrTransferInProgress
	}
	// Ensure at least the first image is ready within the grace window, otherwise return status placeholder.
	if err := waitForFileComplete(ctx, selected[0]); err != nil {
		return nil, m.snapshotForFiles(dbCtx, t, selected...), ErrTransferInProgress
	}
	arc, err := newTorrentDirArchive(selected)
	if err != nil {
		return nil, m.snapshotForFiles(dbCtx, t, selected...), err
	}
	return arc, m.snapshotForFiles(dbCtx, t, selected...), nil
}

func waitForFileComplete(ctx context.Context, f *torrent.File) error {
	if f.BytesCompleted() >= f.Length() {
		return nil
	}
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if f.BytesCompleted() >= f.Length() {
				return nil
			}
		}
	}
}

// trackedArchive leases an active-reader count only while individual pages are being streamed,
// rather than for the lifetime of the cached PageArchive handle.
type trackedArchive struct {
	archive.PageArchive
	mgr  *Manager
	hash string
}

type trackedReadCloser struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (r *trackedReadCloser) Close() error {
	err := r.ReadCloser.Close()
	r.once.Do(r.release)
	return err
}

func (a *trackedArchive) OpenPage(ctx context.Context, index int) (io.ReadCloser, string, string, error) {
	a.mgr.acquireReader(a.hash)
	rc, name, ct, err := a.PageArchive.OpenPage(ctx, index)
	if err != nil || rc == nil {
		a.mgr.releaseReader(a.hash)
		return rc, name, ct, err
	}
	wrapped := &trackedReadCloser{
		ReadCloser: rc,
		release: func() {
			a.mgr.releaseReader(a.hash)
		},
	}
	if sized, ok := rc.(interface{ Size() int64 }); ok && sized.Size() > 0 {
		return archive.WrapSized(wrapped, sized.Size()), name, ct, nil
	}
	return wrapped, name, ct, nil
}

func (m *Manager) trackArchive(infoHash string, arc archive.PageArchive) archive.PageArchive {
	if m == nil || arc == nil {
		return arc
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return arc
	}
	return &trackedArchive{
		PageArchive: arc,
		mgr:         m,
		hash:        hash,
	}
}

func (m *Manager) acquireReader(hash string) {
	m.mu.Lock()
	if m.readers == nil {
		m.readers = make(map[string]int)
	}
	m.readers[hash]++
	m.mu.Unlock()
}

func (m *Manager) releaseReader(hash string) {
	m.mu.Lock()
	if m.readers[hash] > 1 {
		m.readers[hash]--
	} else {
		delete(m.readers, hash)
	}
	m.mu.Unlock()
}

// HasActiveReaders reports whether any streaming page reader holds an active lease for infoHash.
func (m *Manager) HasActiveReaders(infoHash string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readers[strings.ToLower(strings.TrimSpace(infoHash))] > 0
}

func (m *Manager) touchAccess(ctx context.Context, rec *store.P2PTorrentRecord) error {
	if m.store == nil || rec == nil {
		return nil
	}
	rec.LastAccessed = time.Now().UTC().Unix()
	return m.store.UpsertP2PTorrent(ctx, *rec)
}
