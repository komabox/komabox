// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package p2p manages BitTorrent downloads, selective file/piece streaming, external library adoption, and storage-limit LRU eviction.
package p2p

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"

	"github.com/komabox/komabox/internal/archive"
	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

var logger = logging.Module("p2p")

// ErrTransferInProgress indicates the torrent is actively downloading and not yet readable within the grace window.
var ErrTransferInProgress = errors.New("p2p transfer still in progress")

// Options customizes P2P client initialization (primarily for testing or port overrides).
type Options struct {
	DisableNetwork bool
	ListenPort     int
}

// TransferStatus describes the live state of a P2P or Debrid-to-local torrent for placeholder rendering and dashboard views.
type TransferStatus struct {
	InfoHash           string  `json:"infoHash"`
	Name               string  `json:"name"`
	State              string  `json:"state"`
	Source             string  `json:"source,omitempty"`
	Provider           string  `json:"provider,omitempty"`
	StoragePath        string  `json:"storagePath"`
	External           bool    `json:"external"`
	Pinned             bool    `json:"pinned"`
	Missing            bool    `json:"missing"`
	SelectedFiles      []int   `json:"selectedFiles,omitempty"`
	Progress           float64 `json:"progress"`
	BytesDone          int64   `json:"bytesDone"`
	TotalBytes         int64   `json:"totalBytes"`
	SelectedProgress   float64 `json:"selectedProgress,omitempty"`
	SelectedBytesDone  int64   `json:"selectedBytesDone,omitempty"`
	SelectedTotalBytes int64   `json:"selectedTotalBytes,omitempty"`
	BytesUploaded      int64   `json:"bytesUploaded"`
	DownloadRateBps    int64   `json:"downloadRateBps"`
	UploadRateBps      int64   `json:"uploadRateBps"`
	Peers              int     `json:"peers"`
	Seeders            int     `json:"seeders"`
	LastAccessedAt     int64   `json:"lastAccessedAt"`
}

type rateSample struct {
	bytesDown int64
	bytesUp   int64
	at        time.Time
	downBps   int64
	upBps     int64
}

type pendingSelection struct {
	fileIndex int
	dirPrefix string
	allFiles  bool
	pinned    bool
}

// Manager wraps an anacrolix/torrent Client with unified storage, selective priorities, and quota enforcement.
type Manager struct {
	cfg             config.Config
	store           *store.Store
	client          *torrent.Client
	torrentStorage  storage.ClientImplCloser
	pieceCompletion storage.PieceCompletion
	upLimiter       *rate.Limiter
	downLimiter     *rate.Limiter

	mu          sync.Mutex
	samples     map[string]rateSample
	pending     map[string][]pendingSelection
	infoWaiters map[string]bool
	readers     map[string]int
	wakeCh      chan struct{}

	usageMu     sync.Mutex
	cachedUsage StorageUsage
	usageAt     time.Time
}

// UpdateConfig updates runtime quota, seeding, and bandwidth limit settings safely.
func (m *Manager) UpdateConfig(cfg config.Config) {
	m.mu.Lock()
	m.cfg = cfg
	up := m.upLimiter
	down := m.downLimiter
	m.mu.Unlock()

	if up != nil {
		if cfg.P2PMaxUploadBps > 0 {
			up.SetLimit(rate.Limit(cfg.P2PMaxUploadBps))
			up.SetBurst(max(64*1024, int(cfg.P2PMaxUploadBps)))
		} else {
			up.SetLimit(rate.Inf)
			up.SetBurst(256 * 1024)
		}
	}
	if down != nil {
		if cfg.P2PMaxDownloadBps > 0 {
			down.SetLimit(rate.Limit(cfg.P2PMaxDownloadBps))
			down.SetBurst(max(64*1024, int(cfg.P2PMaxDownloadBps)))
		} else {
			down.SetLimit(rate.Inf)
			down.SetBurst(256 * 1024)
		}
	}
	m.notifyMaintenance()
}

// SetSelectedFiles updates which files inside a multi-file torrent are actively downloaded.
func (m *Manager) SetSelectedFiles(ctx context.Context, infoHash string, selected []int) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		return fmt.Errorf("torrent %s not found", hash)
	}
	norm := normalizeSelectedFiles(selected)

	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), hash) {
			select {
			case <-t.GotInfo():
				applySelectedFiles(t, norm)
			default:
			}
			break
		}
	}
	rec.SelectedFiles = norm
	if err := m.store.UpsertP2PTorrent(ctx, *rec); err != nil {
		return err
	}
	m.invalidateUsageCache()
	m.notifyMaintenance()
	return nil
}

// PurgeCacheTorrents evicts all unpinned torrents and removes their files.
// Pinned torrents and torrents with active readers are never touched.
func (m *Manager) PurgeCacheTorrents(ctx context.Context) (int, error) {
	evictable, err := m.store.ListEvictableTorrents(ctx)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, r := range evictable {
		if m.readerCount(r.InfoHash) > 0 {
			continue
		}
		if err := m.RemoveTorrent(ctx, r.InfoHash, true); err == nil {
			removed++
		}
	}
	if removed > 0 {
		logger.InfoContext(ctx, "p2p torrents purged", "removed", removed)
	}
	return removed, nil
}

// NewManager initializes the embedded BitTorrent client and unified storage backend.
func NewManager(cfg config.Config, st *store.Store, opts Options) (*Manager, error) {
	if err := os.MkdirAll(cfg.TorrentDir, 0o755); err != nil {
		return nil, fmt.Errorf("create torrent dir: %w", err)
	}
	pcDir := strings.TrimSpace(cfg.DataDir)
	if pcDir == "" {
		pcDir = cfg.TorrentDir
	}
	var pc storage.PieceCompletion
	if err := os.MkdirAll(pcDir, 0o755); err == nil {
		if boltPC, boltErr := storage.NewBoltPieceCompletion(pcDir); boltErr == nil {
			pc = boltPC
		}
	}
	torrentStore := storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir:   cfg.TorrentDir,
		PieceCompletion: pc,
		DisableMmap:     true,
		UsePartFiles:    g.Some(true),
		KeepFileModes:   true,
	})

	tcfg := torrent.NewDefaultClientConfig()
	tcfg.DataDir = cfg.TorrentDir
	tcfg.DefaultStorage = torrentStore
	tcfg.Seed = true
	tcfg.NoDefaultPortForwarding = true
	tcfg.Slogger = logging.ModuleWithMinLevel("p2p.torrent", logging.LevelWarn)
	if opts.ListenPort > 0 {
		tcfg.ListenPort = opts.ListenPort
	}
	if opts.DisableNetwork {
		tcfg.NoDHT = true
		tcfg.DisableTrackers = true
		tcfg.DisablePEX = true
		tcfg.NoDefaultPortForwarding = true
		tcfg.ListenPort = 0
	}
	upLimiter := rate.NewLimiter(rate.Inf, 256*1024)
	if cfg.P2PMaxUploadBps > 0 {
		upLimiter = rate.NewLimiter(rate.Limit(cfg.P2PMaxUploadBps), max(64*1024, int(cfg.P2PMaxUploadBps)))
	}
	downLimiter := rate.NewLimiter(rate.Inf, 256*1024)
	if cfg.P2PMaxDownloadBps > 0 {
		downLimiter = rate.NewLimiter(rate.Limit(cfg.P2PMaxDownloadBps), max(64*1024, int(cfg.P2PMaxDownloadBps)))
	}
	tcfg.UploadRateLimiter = upLimiter
	tcfg.DownloadRateLimiter = downLimiter

	cl, err := torrent.NewClient(tcfg)
	if err != nil {
		_ = torrentStore.Close()
		if pc != nil {
			_ = pc.Close()
		}
		return nil, fmt.Errorf("start torrent client: %w", err)
	}

	return &Manager{
		cfg:             cfg,
		store:           st,
		client:          cl,
		torrentStorage:  torrentStore,
		pieceCompletion: pc,
		upLimiter:       upLimiter,
		downLimiter:     downLimiter,
		samples:         make(map[string]rateSample),
		readers:         make(map[string]int),
		wakeCh:          make(chan struct{}, 1),
	}, nil
}

// RestoreTorrents re-attaches persisted P2P torrents to the BitTorrent client on startup,
// preserving selected file priorities and paused/completed states. Adopted records are restored
// as well when they have stored metainfo so they resume seeding.
func (m *Manager) RestoreTorrents(ctx context.Context) error {
	if m == nil || m.store == nil || m.client == nil {
		return nil
	}
	recs, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return err
	}
	for _, rec := range recs {
		var rawMetainfo []byte
		if meta, getErr := m.store.GetTorrentByInfoHash(ctx, rec.InfoHash); getErr == nil && meta != nil {
			rawMetainfo = meta.RawMetainfo
		}
		if len(rawMetainfo) == 0 && rec.External {
			// Folder-only adopted entries have no metainfo to attach; they remain browsable by path.
			continue
		}
		t, addErr := m.addOrGetTorrent(ctx, rec.InfoHash, nyaa.BuildMagnet(rec.InfoHash, rec.InfoHash), rawMetainfo)
		if addErr != nil {
			logger.WarnContext(ctx, "failed to restore p2p torrent", "infoHash", rec.InfoHash, "err", addErr)
			continue
		}
		if rec.State == "paused" {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
		} else if rec.State == "completed" {
			t.DisallowDataUpload()
		}
	}
	m.notifyMaintenance()
	return nil
}

// Close shuts down the BitTorrent client and storage backend.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	if m.client != nil {
		m.client.Close()
	}
	if m.torrentStorage != nil {
		_ = m.torrentStorage.Close()
	}
	if m.pieceCompletion != nil {
		_ = m.pieceCompletion.Close()
	}
	return nil
}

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
	if m == nil {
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
	arc, ok := openFromKnownPath(m.torrentDir(), rec.StoragePath, fileIndex, dirPrefix, m.store, dbCtx, hash)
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

	dbCtx := context.WithoutCancel(ctx)

	// Fast path: check if an already-adopted local path exists on disk, or prune if it disappeared.
	if rec, err := m.store.GetP2PTorrent(dbCtx, hash); err == nil && rec != nil && rec.StoragePath != "" {
		if m.knownPathComplete(rec, fileIndex, dirPrefix) {
			if arc, ok := openFromKnownPath(m.torrentDir(), rec.StoragePath, fileIndex, dirPrefix, m.store, dbCtx, hash); ok {
				_ = m.touchAccess(dbCtx, rec)
				return arc, TransferStatus{
					InfoHash:      hash,
					Name:          filepath.Base(rec.StoragePath),
					State:         rec.State,
					StoragePath:   rec.StoragePath,
					External:      rec.External,
					Pinned:        rec.Pinned,
					SelectedFiles: rec.SelectedFiles,
					Progress:      1,
				}, nil
			}
		}
		if m.shouldPruneMissingRecord(dbCtx, rec) {
			synthetic := isSyntheticExternalHash(dbCtx, m.store, hash)
			m.pruneMissingTorrent(dbCtx, hash, rec)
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
	safeFullPath, fullPathContained := resolveContainedPath(baseDir, fullPath, false)
	ext := strings.ToLower(filepath.Ext(targetFile.Path()))

	// If file is already completely on disk, open directly with os.File / rardecode.
	if targetFile.BytesCompleted() >= targetFile.Length() && fullPathContained && fileExists(safeFullPath) {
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
	} else if targetFile.BytesCompleted() >= targetFile.Length() && (!fullPathContained || !fileExists(safeFullPath)) {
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
		arc, err := archive.OpenRAR(fullPath)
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
		if safeDir, ok := resolveContainedPath(baseDir, dirOnDisk, false); ok && targetFilesExistOnDisk(baseDir, selected) {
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

func (m *Manager) addOrGetTorrent(ctx context.Context, infoHash, magnet string, rawMetainfo []byte) (*torrent.Torrent, error) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	baseDir := m.torrentDir()

	var spec *torrent.TorrentSpec
	if len(rawMetainfo) > 0 {
		mi, err := metainfo.Load(bytes.NewReader(rawMetainfo))
		if err == nil {
			spec, err = torrent.TorrentSpecFromMetaInfoErr(mi)
			if err != nil {
				spec = nil
			}
		}
	}
	if spec == nil {
		if strings.TrimSpace(magnet) == "" {
			magnet = nyaa.BuildMagnet(hash, hash)
		}
		var err error
		spec, err = torrent.TorrentSpecFromMagnetUri(magnet)
		if err != nil {
			return nil, fmt.Errorf("parse magnet: %w", err)
		}
	}
	spec.Storage = m.torrentStorage

	t, isNew, err := m.client.AddTorrentSpec(spec)
	if err != nil {
		return nil, fmt.Errorf("add torrent to client: %w", err)
	}

	existing, _ := m.store.GetP2PTorrent(ctx, hash)
	storagePath := ""
	if existing != nil {
		storagePath = existing.StoragePath
	}
	if name := t.Name(); name != "" && (storagePath == "" || filepath.Clean(storagePath) == filepath.Clean(baseDir)) {
		storagePath = filepath.Join(baseDir, name)
	}

	if existing == nil {
		_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
			InfoHash:      hash,
			State:         "downloading",
			StoragePath:   storagePath,
			SelectedFiles: []int{},
			LastAccessed:  time.Now().UTC().Unix(),
		})
	} else {
		existing.StoragePath = storagePath
		_ = m.store.UpsertP2PTorrent(ctx, *existing)
	}

	if isNew {
		select {
		case <-t.GotInfo():
			m.onTorrentGotInfo(ctx, t, hash, baseDir)
		default:
			m.mu.Lock()
			if m.infoWaiters == nil {
				m.infoWaiters = make(map[string]bool)
			}
			needWaiter := !m.infoWaiters[hash]
			m.infoWaiters[hash] = true
			m.mu.Unlock()
			if needWaiter {
				go m.waitForTorrentInfo(t, hash, baseDir)
			}
		}
	}
	m.notifyMaintenance()
	return t, nil
}

func (m *Manager) waitForTorrentInfo(t *torrent.Torrent, hash, baseDir string) {
	closed := false
	select {
	case <-t.GotInfo():
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		m.onTorrentGotInfo(bgCtx, t, hash, baseDir)
		cancel()
	case <-t.Closed():
		closed = true
	}

	m.mu.Lock()
	if m.infoWaiters != nil {
		delete(m.infoWaiters, hash)
	}
	if closed && m.pending != nil {
		delete(m.pending, hash)
	}
	hasMore := !closed && m.pending != nil && len(m.pending[hash]) > 0
	m.mu.Unlock()

	if hasMore {
		bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		m.applyPendingSelections(bgCtx, t, hash)
		cancel()
	}
}

func (m *Manager) queuePendingSelection(ctx context.Context, t *torrent.Torrent, hash string, fileIndex int, dirPrefix string) {
	m.queuePendingSelectionEx(ctx, t, hash, pendingSelection{
		fileIndex: fileIndex,
		dirPrefix: dirPrefix,
	})
}

func (m *Manager) queuePendingSelectionEx(ctx context.Context, t *torrent.Torrent, hash string, sel pendingSelection) {
	m.mu.Lock()
	if m.pending == nil {
		m.pending = make(map[string][]pendingSelection)
	}
	dup := false
	for _, s := range m.pending[hash] {
		if s.fileIndex == sel.fileIndex && s.dirPrefix == sel.dirPrefix && s.allFiles == sel.allFiles {
			dup = true
			break
		}
	}
	if !dup {
		m.pending[hash] = append(m.pending[hash], sel)
	}
	waiterActive := m.infoWaiters != nil && m.infoWaiters[hash]
	m.mu.Unlock()

	select {
	case <-t.GotInfo():
		if !waiterActive {
			m.applyPendingSelections(ctx, t, hash)
		}
	default:
		if !waiterActive {
			m.mu.Lock()
			if m.infoWaiters == nil {
				m.infoWaiters = make(map[string]bool)
			}
			needWaiter := !m.infoWaiters[hash]
			m.infoWaiters[hash] = true
			m.mu.Unlock()
			if needWaiter {
				go m.waitForTorrentInfo(t, hash, m.torrentDir())
			}
		}
	}
}

func (m *Manager) applyPendingSelections(ctx context.Context, t *torrent.Torrent, hash string) {
	m.mu.Lock()
	sels := m.pending[hash]
	if len(sels) > 0 {
		delete(m.pending, hash)
	}
	m.mu.Unlock()
	if len(sels) == 0 || t == nil || t.Info() == nil {
		return
	}

	baseDir := m.torrentDir()
	torrentRoot := filepath.Join(baseDir, t.Name())
	files := t.Files()

	for _, sel := range sels {
		if sel.allFiles {
			indices := make([]int, len(files))
			for i := range files {
				indices[i] = i
			}
			rec := m.recordSelectedFiles(ctx, t, hash, torrentRoot, indices...)
			if rec != nil && sel.pinned && !rec.Pinned {
				rec.Pinned = true
				if m.store != nil {
					_ = m.store.UpsertP2PTorrent(ctx, *rec)
				}
			}
			if rec != nil && rec.State == "paused" {
				continue
			}
			t.AllowDataDownload()
			t.AllowDataUpload()
			for _, f := range files {
				f.SetPriority(torrent.PiecePriorityNormal)
			}
			continue
		}
		if sel.dirPrefix != "" {
			selected, indices := matchingLooseDirFiles(t, sel.dirPrefix)
			if len(selected) == 0 {
				continue
			}
			rec := m.recordSelectedFiles(ctx, t, hash, torrentRoot, indices...)
			if rec != nil && sel.pinned && !rec.Pinned {
				rec.Pinned = true
				if m.store != nil {
					_ = m.store.UpsertP2PTorrent(ctx, *rec)
				}
			}
			if rec != nil && rec.State == "paused" {
				continue
			}
			t.AllowDataDownload()
			t.AllowDataUpload()
			for i, f := range selected {
				f.SetPriority(torrent.PiecePriorityNormal)
				if i < 2 {
					f.SetPriority(torrent.PiecePriorityHigh)
				}
			}
			continue
		}

		if sel.fileIndex < 0 || sel.fileIndex >= len(files) {
			continue
		}
		targetFile := files[sel.fileIndex]
		rec := m.recordSelectedFiles(ctx, t, hash, torrentRoot, sel.fileIndex)
		if rec != nil && sel.pinned && !rec.Pinned {
			rec.Pinned = true
			if m.store != nil {
				_ = m.store.UpsertP2PTorrent(ctx, *rec)
			}
		}
		if rec != nil && rec.State == "paused" {
			continue
		}
		t.AllowDataDownload()
		t.AllowDataUpload()
		ext := strings.ToLower(filepath.Ext(targetFile.Path()))
		if ext == ".cbr" || ext == ".rar" {
			targetFile.SetPriority(torrent.PiecePriorityHigh)
		} else {
			prioritizeZIPTailAndHead(t, targetFile)
		}
	}
}

// onTorrentGotInfo enforces persisted file selection (zeroing unselected files), updates StoragePath,
// verifies any pre-existing files on disk, and caches file metadata once torrent info becomes available.
func (m *Manager) onTorrentGotInfo(ctx context.Context, t *torrent.Torrent, hash, baseDir string) {
	rec, _ := m.store.GetP2PTorrent(ctx, hash)
	var selected []int
	if rec != nil {
		selected = rec.SelectedFiles
		if name := t.Name(); name != "" && (rec.StoragePath == "" || filepath.Clean(rec.StoragePath) == filepath.Clean(baseDir)) {
			rec.StoragePath = filepath.Join(baseDir, name)
			_ = m.store.UpsertP2PTorrent(ctx, *rec)
		}
		if rec.State == "paused" {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
		} else if rec.State == "completed" {
			t.DisallowDataUpload()
		}
	}

	// If matching data already exists in TorrentDir (e.g. shared/resumed from an external client),
	// verify pieces against disk so Komabox recognizes partial or completed files without re-downloading.
	if (rec == nil || rec.BytesDone == 0) && t.Name() != "" {
		targetRoot := filepath.Join(baseDir, t.Name())
		if _, err := os.Stat(targetRoot); err == nil {
			_ = t.VerifyDataContext(ctx)
		}
	}

	applySelectedFiles(t, selected)

	if m.store != nil {
		if has, err := m.store.HasTorrentFiles(ctx, hash); err == nil && !has {
			if recs := torrentFilesFromLive(hash, t); len(recs) > 0 {
				_ = m.store.ReplaceTorrentFiles(ctx, hash, recs)
			}
		}
	}
	m.applyPendingSelections(ctx, t, hash)
}

// TorrentDir returns the configured managed torrent directory path.
func (m *Manager) TorrentDir() string {
	return m.torrentDir()
}

// InvalidateUsageCache forces the next StorageUsage call to re-measure disk usage.
func (m *Manager) InvalidateUsageCache() {
	m.invalidateUsageCache()
}

// HasActiveReaders reports whether any streaming reader holds a lease for infoHash.
func (m *Manager) HasActiveReaders(infoHash string) bool {
	if m == nil {
		return false
	}
	return m.readerCount(strings.ToLower(strings.TrimSpace(infoHash))) > 0
}

func (m *Manager) torrentDir() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg.TorrentDir
}

func (m *Manager) recordSelectedFiles(ctx context.Context, t *torrent.Torrent, hash, storagePath string, indices ...int) *store.P2PTorrentRecord {
	rec, _ := m.store.GetP2PTorrent(ctx, hash)
	var selected []int
	pinned := false
	external := false
	bytesUp := int64(0)
	completedAt := int64(0)
	prevState := ""
	if rec != nil {
		selected = append([]int(nil), rec.SelectedFiles...)
		pinned = rec.Pinned
		external = rec.External
		bytesUp = rec.BytesUploaded
		completedAt = rec.CompletedAt
		prevState = rec.State
		if storagePath == "" {
			storagePath = rec.StoragePath
		}
	}
	seen := make(map[int]bool, len(selected)+len(indices))
	for _, idx := range selected {
		seen[idx] = true
	}
	for _, idx := range indices {
		if !seen[idx] {
			selected = append(selected, idx)
			seen[idx] = true
		}
	}
	sort.Ints(selected)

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
		StoragePath:   storagePath,
		External:      external,
		SelectedFiles: selected,
		BytesDone:     t.BytesCompleted(),
		BytesUploaded: max(bytesUp, stats.BytesWrittenData.Int64()),
		Pinned:        pinned,
		LastAccessed:  time.Now().UTC().Unix(),
		CompletedAt:   completedAt,
	}
	_ = m.store.UpsertP2PTorrent(ctx, next)
	return &next
}

func (m *Manager) touchAccess(ctx context.Context, rec *store.P2PTorrentRecord) error {
	rec.LastAccessed = time.Now().UTC().Unix()
	return m.store.UpsertP2PTorrent(ctx, *rec)
}

// TouchRelease records a real access so LRU eviction prefers idle torrents.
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
	_ = m.touchAccess(ctx, rec)
}

// StorageRootMissing reports whether a tracked torrent's storage path no longer exists.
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
	return !torrentRootExistsOnDisk(rec.StoragePath)
}

type trackedArchive struct {
	archive.PageArchive
	once    sync.Once
	release func()
}

func (a *trackedArchive) Close() error {
	a.once.Do(a.release)
	return a.PageArchive.Close()
}

func (m *Manager) trackArchive(infoHash string, arc archive.PageArchive) archive.PageArchive {
	if m == nil || arc == nil {
		return arc
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return arc
	}
	m.mu.Lock()
	if m.readers == nil {
		m.readers = make(map[string]int)
	}
	m.readers[hash]++
	m.mu.Unlock()
	return &trackedArchive{
		PageArchive: arc,
		release: func() {
			m.mu.Lock()
			if m.readers[hash] > 1 {
				m.readers[hash]--
			} else {
				delete(m.readers, hash)
			}
			m.mu.Unlock()
		},
	}
}

func (m *Manager) readerCount(infoHash string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readers[strings.ToLower(strings.TrimSpace(infoHash))]
}

const activeMaintenanceInterval = 30 * time.Second

func (m *Manager) notifyMaintenance() {
	if m == nil || m.wakeCh == nil {
		return
	}
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

// NotifyDebridCacheWrite invalidates the usage cache and enforces DebridCacheLimitBytes
// immediately after a new internal Debrid cache file is written.
func (m *Manager) NotifyDebridCacheWrite() {
	if m == nil {
		return
	}
	m.invalidateUsageCache()
	_ = m.EnforceDebridCacheLimit(context.Background())
}

// RunMaintenance reacts to active P2P transfers and policy changes, scheduling
// checks only while torrents are downloading or subject to seeding limits.
// When idle (no active downloads or pending seeding limits), no timer runs.
func (m *Manager) RunMaintenance(ctx context.Context) {
	if m == nil {
		return
	}
	var timer *time.Timer
	stopTimer := func() {
		if timer == nil {
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer = nil
	}
	defer stopTimer()

	runOnce := func() {
		stopTimer()
		if delay, ok := m.syncActiveTorrents(ctx); ok {
			timer = time.NewTimer(delay)
		}
	}

	runOnce()
	for {
		var timerC <-chan time.Time
		if timer != nil {
			timerC = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wakeCh:
			runOnce()
		case <-timerC:
			timer = nil
			runOnce()
		}
	}
}

// SyncAndEnforcePolicies updates active P2P metrics in SQLite, enforces seeding limits, and enforces storage/debrid quotas.
func (m *Manager) SyncAndEnforcePolicies(ctx context.Context) {
	_, _ = m.syncActiveTorrents(ctx)
	_ = m.EnforceStorageLimit(ctx)
	_ = m.EnforceDebridCacheLimit(ctx)
}

// syncActiveTorrents reconciles loaded torrents with SQLite and seeding policies,
// writing only changed rows and returning the next scheduled check delay (if any).
func (m *Manager) syncActiveTorrents(ctx context.Context) (time.Duration, bool) {
	if m == nil || m.client == nil || m.store == nil {
		return 0, false
	}
	m.mu.Lock()
	maxRatio := m.cfg.P2PSeedRatio
	maxDur := m.cfg.P2PSeedMaxDuration
	m.mu.Unlock()

	now := time.Now().UTC()
	baseDir := m.torrentDir()

	var (
		nextDelay   time.Duration
		hasNext     bool
		storageGrew bool
	)
	scheduleAfter := func(d time.Duration) {
		if d < 100*time.Millisecond {
			d = 100 * time.Millisecond
		}
		if !hasNext || d < nextDelay {
			nextDelay = d
			hasNext = true
		}
	}

	for _, t := range m.client.Torrents() {
		hash := t.InfoHash().HexString()
		rec, _ := m.store.GetP2PTorrent(ctx, hash)
		pinned := false
		external := false
		var selected []int
		var completedAt int64
		var storagePath string
		prevState := ""
		if rec != nil {
			pinned = rec.Pinned
			external = rec.External
			selected = rec.SelectedFiles
			completedAt = rec.CompletedAt
			storagePath = rec.StoragePath
			prevState = rec.State
		}
		if name := t.Name(); name != "" && (storagePath == "" || filepath.Clean(storagePath) == filepath.Clean(baseDir)) {
			storagePath = filepath.Join(baseDir, name)
		}

		stats := t.Stats()
		bytesDone := t.BytesCompleted()
		bytesUp := stats.BytesWrittenData.Int64()

		state := prevState
		if prevState == "paused" {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
		} else {
			state = "downloading"
			if selectedFilesComplete(t, selected) {
				if prevState == "completed" {
					t.DisallowDataUpload()
					state = "completed"
				} else {
					state = "seeding"
				}
				if completedAt == 0 {
					completedAt = now.Unix()
				}
			}
		}

		// Enforce unified seeding limits.
		if state == "seeding" {
			ratioExceeded := maxRatio > 0 && bytesDone > 0 && float64(bytesUp)/float64(bytesDone) >= maxRatio
			durExceeded := maxDur > 0 && completedAt > 0 && now.Unix()-completedAt >= int64(maxDur.Seconds())
			if ratioExceeded || durExceeded {
				t.DisallowDataUpload()
				if rec == nil || rec.State != "completed" {
					logger.InfoContext(ctx, "p2p seeding limit reached, upload paused", "infoHash", hash, "ratioExceeded", ratioExceeded, "durExceeded", durExceeded)
				}
				state = "completed"
			}
		}

		if (rec == nil && bytesDone > 0) ||
			(rec != nil && bytesDone > rec.BytesDone) ||
			(prevState == "downloading" && (state == "seeding" || state == "completed")) {
			storageGrew = true
		}

		changed := rec == nil ||
			rec.State != state ||
			rec.StoragePath != storagePath ||
			rec.BytesDone != bytesDone ||
			rec.BytesUploaded != bytesUp ||
			rec.CompletedAt != completedAt
		if changed {
			_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
				InfoHash:      hash,
				State:         state,
				StoragePath:   storagePath,
				External:      external,
				SelectedFiles: selected,
				BytesDone:     bytesDone,
				BytesUploaded: bytesUp,
				Pinned:        pinned,
				LastAccessed:  lastAccessedOrZero(rec),
				CompletedAt:   completedAt,
			})
		}

		switch state {
		case "downloading":
			scheduleAfter(activeMaintenanceInterval)
		case "seeding":
			if maxRatio > 0 {
				scheduleAfter(activeMaintenanceInterval)
			}
			if maxDur > 0 && completedAt > 0 {
				deadline := time.Unix(completedAt, 0).Add(maxDur)
				scheduleAfter(deadline.Sub(now))
			}
		}
	}

	if storageGrew {
		m.invalidateUsageCache()
		_ = m.EnforceStorageLimit(ctx)
	}
	return nextDelay, hasNext
}

// StorageUsage reports actual on-disk usage for the managed torrent library and Debrid cache.
type StorageUsage struct {
	TotalBytes     int64 `json:"totalBytes"`
	UnpinnedBytes  int64 `json:"unpinnedBytes"`
	PinnedBytes    int64 `json:"pinnedBytes"`
	UntrackedBytes int64 `json:"untrackedBytes"`
	DebridBytes    int64 `json:"debridBytes"`
}

// StorageUsage measures tracked torrent roots and the internal Debrid cache, cached briefly.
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

func (m *Manager) invalidateUsageCache() {
	if m == nil {
		return
	}
	m.usageMu.Lock()
	m.usageAt = time.Time{}
	m.usageMu.Unlock()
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
	root := filepath.Clean(m.torrentDir())
	tracked := make(map[string]bool, len(recs))
	for _, r := range recs {
		sp := strings.TrimSpace(r.StoragePath)
		if sp == "" {
			continue
		}
		clean := filepath.Clean(sp)
		tracked[clean] = true
		var size int64
		if clean != root {
			size = recordStorageSize(sp)
		}
		usage.TotalBytes += size
		if r.Pinned {
			usage.PinnedBytes += size
		} else {
			usage.UnpinnedBytes += size
		}
	}
	usage.UntrackedBytes = untrackedUsage(root, tracked)
	usage.DebridBytes = pathSize(m.cfg.DebridCacheDir())
	m.usageMu.Lock()
	m.cachedUsage = usage
	m.usageAt = time.Now()
	m.usageMu.Unlock()
	return usage, nil
}

// EnforceStorageLimit evicts least-recently-accessed unpinned torrents when actual on-disk
// usage exceeds StorageLimitBytes. Pinned torrents and torrents with active readers are never touched.
func (m *Manager) EnforceStorageLimit(ctx context.Context) error {
	limit := m.cfg.StorageLimitBytes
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
		size := recordStorageSize(r.StoragePath)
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
	evicted := false
	for _, r := range evictable {
		if used <= limit {
			break
		}
		if m.readerCount(r.InfoHash) > 0 {
			continue
		}
		if err := m.RemoveTorrent(ctx, r.InfoHash, true); err == nil {
			freed := usage[r.InfoHash]
			used -= freed
			evicted = true
			logger.InfoContext(ctx, "p2p storage limit eviction", "infoHash", r.InfoHash, "freedBytes", freed, "limitBytes", limit)
		}
	}
	if evicted {
		_, _ = m.computeStorageUsage(ctx)
	}
	return nil
}

// EnforceDebridCacheLimit evicts the oldest internal Debrid cache files when they exceed DebridCacheLimitBytes.
// The newest file and any file modified within the last ten minutes are kept.
func (m *Manager) EnforceDebridCacheLimit(_ context.Context) error {
	limit := m.cfg.DebridCacheLimitBytes
	if limit <= 0 {
		return nil
	}
	type cacheFile struct {
		path string
		size int64
		mod  time.Time
	}
	var files []cacheFile
	var total int64
	_ = filepath.WalkDir(m.cfg.DebridCacheDir(), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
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
	for i := 0; i < len(files)-1 && total > limit; i++ {
		f := files[i]
		if now.Sub(f.mod) < 10*time.Minute {
			continue
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
			logger.Info("debrid cache limit eviction", "path", f.path, "freedBytes", f.size, "limitBytes", limit)
		}
	}
	return nil
}

// PurgeDebridCache removes all internal Debrid RAR cache files.
func (m *Manager) PurgeDebridCache() error {
	if m == nil {
		return nil
	}
	dir := m.cfg.DebridCacheDir()
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	m.invalidateUsageCache()
	return nil
}

func pathSize(p string) int64 {
	p = strings.TrimSpace(p)
	if p == "" {
		return 0
	}
	info, err := os.Stat(p)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// recordStorageSize measures a tracked torrent root, falling back to its .part sidecar
// when a single-file torrent is still downloading.
func recordStorageSize(storagePath string) int64 {
	if strings.TrimSpace(storagePath) == "" {
		return 0
	}
	if _, err := os.Stat(storagePath); err == nil {
		return pathSize(storagePath)
	}
	return pathSize(storagePath + ".part")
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
		total += pathSize(full)
	}
	return total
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
	if rec != nil && m.shouldPruneMissingRecord(ctx, rec) {
		m.pruneMissingTorrent(ctx, hash, rec)
		return catalog.LocalReleaseState{}
	}

	baseDir := m.torrentDir()
	if m.client != nil {
		for _, t := range m.client.Torrents() {
			if !strings.EqualFold(t.InfoHash().HexString(), hash) {
				continue
			}
			select {
			case <-t.GotInfo():
			default:
				if rec != nil && recordTrustsDiskCompletion(rec) && isStoredReleaseLocal(ctx, m.store, baseDir, rec, fileIndex, dirPrefix) {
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

			var targetFiles []*torrent.File
			if dirPrefix != "" {
				targetFiles, _ = matchingLooseDirFiles(t, dirPrefix)
			} else if files := t.Files(); fileIndex >= 0 && fileIndex < len(files) {
				targetFiles = []*torrent.File{files[fileIndex]}
			}
			if len(targetFiles) == 0 {
				break
			}

			done, total, prog, ok := selectedFilesProgress(targetFiles...)
			if ok && done >= total {
				if targetFilesExistOnDisk(baseDir, targetFiles) {
					return catalog.LocalReleaseState{
						Availability: catalog.AvailLocal,
						Progress:     1,
					}
				}
				// Files were removed from disk while piece DB still claims completion: re-verify asynchronously.
				go func(tor *torrent.Torrent) {
					_ = tor.VerifyDataContext(context.Background())
				}(t)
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
			if rec != nil && recordTrustsDiskCompletion(rec) && isStoredReleaseLocal(ctx, m.store, baseDir, rec, fileIndex, dirPrefix) {
				return catalog.LocalReleaseState{
					Availability: catalog.AvailLocal,
					Progress:     1,
				}
			}
			return catalog.LocalReleaseState{}
		}
	}

	if rec != nil && rec.StoragePath != "" {
		if isStoredReleaseLocal(ctx, m.store, baseDir, rec, fileIndex, dirPrefix) {
			return catalog.LocalReleaseState{
				Availability: catalog.AvailLocal,
				Progress:     1,
			}
		}
	}
	return catalog.LocalReleaseState{}
}

// recordTrustsDiskCompletion reports whether a record's on-disk files can be trusted
// based on size alone. Adopted libraries and debrid downloads are written in full,
// while P2P storage preallocates full-length files before pieces are downloaded.
func recordTrustsDiskCompletion(rec *store.P2PTorrentRecord) bool {
	if rec == nil {
		return false
	}
	return rec.External || strings.EqualFold(strings.TrimSpace(rec.Source), "debrid")
}

// knownPathComplete reports whether a stored release path may be opened through the
// local fast path. For live P2P torrents, piece completion state is authoritative.
func (m *Manager) knownPathComplete(rec *store.P2PTorrentRecord, fileIndex int, dirPrefix string) bool {
	if recordTrustsDiskCompletion(rec) {
		return true
	}
	complete, known := m.liveTorrentFileComplete(rec.InfoHash, fileIndex, dirPrefix)
	if !known {
		return true
	}
	return complete
}

// liveTorrentFileComplete checks live piece completion for a file or loose-image folder.
// known is false when no matching torrent with metadata is loaded.
func (m *Manager) liveTorrentFileComplete(hash string, fileIndex int, dirPrefix string) (complete, known bool) {
	if m == nil || m.client == nil {
		return false, false
	}
	for _, t := range m.client.Torrents() {
		if !strings.EqualFold(t.InfoHash().HexString(), hash) {
			continue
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
	return false, false
}

func isStoredReleaseLocal(ctx context.Context, st *store.Store, baseDir string, rec *store.P2PTorrentRecord, fileIndex int, dirPrefix string) bool {
	if rec == nil || strings.TrimSpace(rec.StoragePath) == "" {
		return false
	}
	if _, err := os.Stat(rec.StoragePath); err != nil {
		return false
	}
	// Promote completed ".part" leftovers unless this process is still writing them.
	recoverPartials := !strings.EqualFold(strings.TrimSpace(rec.State), "downloading")
	return localKnownPathExists(baseDir, rec.StoragePath, fileIndex, dirPrefix, st, ctx, rec.InfoHash, recoverPartials)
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
		if !fileMatchesSize(fullPath, f.Length()) {
			return false
		}
	}
	return true
}

func (m *Manager) shouldPruneMissingRecord(ctx context.Context, rec *store.P2PTorrentRecord) bool {
	if rec == nil {
		return false
	}
	baseDir := m.torrentDir()
	if baseDir == "" || !dirExists(baseDir) {
		return false
	}
	sp := strings.TrimSpace(rec.StoragePath)
	if sp == "" || filepath.Clean(sp) == filepath.Clean(baseDir) {
		return false
	}
	if !rec.External && rec.State != "seeding" && rec.State != "completed" && rec.BytesDone <= 0 {
		return false
	}
	if torrentRootExistsOnDisk(sp) {
		return false
	}
	// Keep pinned records that can be re-downloaded; prune unrecoverable synthetic entries.
	if rec.Pinned && !isSyntheticExternalHash(ctx, m.store, rec.InfoHash) {
		return false
	}
	return true
}

func (m *Manager) pruneMissingTorrent(ctx context.Context, hash string, rec *store.P2PTorrentRecord) {
	if m.client != nil {
		for _, t := range m.client.Torrents() {
			if strings.EqualFold(t.InfoHash().HexString(), hash) {
				t.Drop()
				break
			}
		}
	}
	m.mu.Lock()
	if m.samples != nil {
		delete(m.samples, hash)
	}
	m.mu.Unlock()

	if m.store != nil {
		_ = m.store.DeleteP2PTorrent(ctx, hash)
		if rec != nil && rec.External && isSyntheticExternalHash(ctx, m.store, hash) {
			_ = m.store.DeleteTorrent(ctx, hash)
		}
	}
	logger.InfoContext(ctx, "pruned missing p2p torrent from tracking", "infoHash", hash)
}

func isSyntheticExternalHash(ctx context.Context, st *store.Store, hash string) bool {
	if st == nil {
		return false
	}
	meta, err := st.GetTorrentByInfoHash(ctx, hash)
	if err != nil || meta == nil {
		return false
	}
	return meta.NyaaID == 0 && len(meta.RawMetainfo) == 0
}

func torrentRootExistsOnDisk(storagePath string) bool {
	if _, err := os.Stat(storagePath); err == nil {
		return true
	}
	if _, err := os.Stat(storagePath + ".part"); err == nil {
		return true
	}
	return false
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func resolveContainedPath(baseDir, target string, allowEqual bool) (string, bool) {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(target) == "" {
		return "", false
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", false
	}
	if evalBase, evalErr := filepath.EvalSymlinks(absBase); evalErr == nil {
		absBase = evalBase
	}
	evalTarget, err := filepath.EvalSymlinks(absTarget)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(absBase, evalTarget)
	if err != nil {
		return "", false
	}
	if rel == "." {
		return evalTarget, allowEqual
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return evalTarget, true
}

func localKnownPathExists(baseDir, storagePath string, fileIndex int, dirPrefix string, st *store.Store, ctx context.Context, hash string, recoverPartials bool) bool {
	resolvedStorage, ok := resolveContainedPath(baseDir, storagePath, false)
	if !ok {
		return false
	}
	info, err := os.Stat(resolvedStorage)
	if err != nil {
		return false
	}
	var files []store.TorrentFileRecord
	if st != nil {
		files, _ = st.GetTorrentFiles(ctx, hash)
	}
	if !info.IsDir() {
		if len(files) > 0 && fileIndex >= 0 {
			for _, f := range files {
				if f.FileIndex == fileIndex {
					return fileMatchesSize(resolvedStorage, f.Size)
				}
			}
		}
		return info.Size() > 0 && fileIndex <= 0
	}
	rootName := filepath.Base(filepath.Clean(resolvedStorage))
	if dirPrefix != "" {
		candidate, dirOK := localDirPath(baseDir, resolvedStorage, dirPrefix)
		if !dirOK || !dirExists(candidate) {
			return false
		}
		normDir := stripRootPrefix(dirPrefix, rootName)
		if len(files) == 0 {
			return true
		}
		matched := 0
		for _, f := range files {
			if !catalog.IsSafeRelSubpath(f.Path) {
				continue
			}
			rel := stripRootPrefix(f.Path, rootName)
			if !nyaa.IsImagePath(rel) || !pathWithinDir(rel, normDir) {
				continue
			}
			matched++
			if recoverPartials {
				recoverCompletedPartialInRoot(resolvedStorage, rel, f.Size)
			}
			targetFile, fileOK := resolveContainedPath(resolvedStorage, filepath.Join(resolvedStorage, filepath.FromSlash(rel)), false)
			if !fileOK {
				return false
			}
			if !fileMatchesSize(targetFile, f.Size) {
				return false
			}
		}
		return matched > 0 || dirExists(candidate)
	}
	if st == nil || fileIndex < 0 {
		return true
	}
	if len(files) == 0 {
		return true
	}
	var target *store.TorrentFileRecord
	for i := range files {
		if files[i].FileIndex == fileIndex {
			target = &files[i]
			break
		}
	}
	if target == nil || !catalog.IsSafeRelSubpath(target.Path) {
		return false
	}
	rel := stripRootPrefix(target.Path, rootName)
	if recoverPartials {
		recoverCompletedPartialInRoot(resolvedStorage, rel, target.Size)
	}
	targetPath, fileOK := resolveContainedPath(resolvedStorage, filepath.Join(resolvedStorage, filepath.FromSlash(rel)), false)
	if !fileOK {
		return false
	}
	return fileMatchesSize(targetPath, target.Size)
}

func stripRootPrefix(rel, rootName string) string {
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	rootName = strings.Trim(filepath.ToSlash(rootName), "/")
	if rootName == "" || rootName == "." {
		return rel
	}
	if rel == rootName {
		return ""
	}
	if strings.HasPrefix(rel, rootName+"/") {
		return strings.TrimPrefix(rel, rootName+"/")
	}
	return rel
}

func localDirPath(baseDir, storagePath, dirPrefix string) (string, bool) {
	resolvedStorage, ok := resolveContainedPath(baseDir, storagePath, false)
	if !ok {
		return "", false
	}
	if dirPrefix == "" || dirPrefix == "." {
		return resolvedStorage, true
	}
	if !catalog.IsSafeRelSubpath(dirPrefix) {
		return "", false
	}
	rootName := filepath.Base(filepath.Clean(resolvedStorage))
	normDir := stripRootPrefix(dirPrefix, rootName)
	if normDir == "" || normDir == "." {
		return resolvedStorage, true
	}
	if !catalog.IsSafeRelSubpath(normDir) {
		return "", false
	}
	candidate := filepath.Join(resolvedStorage, filepath.FromSlash(normDir))
	return resolveContainedPath(resolvedStorage, candidate, true)
}

func pathWithinDir(rel, dirPrefix string) bool {
	prefix := strings.Trim(filepath.ToSlash(dirPrefix), "/")
	if prefix == "" || prefix == "." {
		return true
	}
	rel = strings.Trim(filepath.ToSlash(rel), "/")
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

func fileMatchesSize(p string, expected int64) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if expected <= 0 {
		return st.Size() > 0
	}
	return st.Size() == expected
}

// recoverCompletedPartialInRoot promotes a leftover "<root>/<rel>.part" to
// "<root>/<rel>" when the partial already holds the complete file. Interrupted
// debrid downloads leave these behind: every byte was written, but the process
// exited before the final rename.
func recoverCompletedPartialInRoot(root, rel string, expected int64) {
	if root == "" || rel == "" || rel == "." || expected <= 0 {
		return
	}
	final := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Stat(final); err == nil {
		return
	}
	parent, ok := resolveContainedPath(root, filepath.Dir(final), true)
	if !ok {
		return
	}
	final = filepath.Join(parent, filepath.Base(final))
	part := final + ".part"
	st, err := os.Stat(part)
	if err != nil || st.IsDir() || st.Size() != expected {
		return
	}
	_ = os.Rename(part, final)
}

func storageMissing(storagePath, state string, pinned bool) bool {
	if !pinned || strings.TrimSpace(storagePath) == "" {
		return false
	}
	switch state {
	case "completed", "seeding", "missing":
	default:
		return false
	}
	return !torrentRootExistsOnDisk(storagePath)
}

func matchingLooseDirFiles(t *torrent.Torrent, dirPrefix string) ([]*torrent.File, []int) {
	normPrefix := strings.Trim(filepath.ToSlash(dirPrefix), "/")
	var selected []*torrent.File
	var indices []int
	for idx, f := range t.Files() {
		rel := strings.Trim(filepath.ToSlash(f.DisplayPath()), "/")
		if !nyaa.IsImagePath(rel) {
			continue
		}
		if normPrefix == "" || normPrefix == "." || strings.HasPrefix(rel, normPrefix+"/") || filepath.ToSlash(filepath.Dir(rel)) == normPrefix {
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

// ListStatus returns TransferStatus for all tracked torrents.
func (m *Manager) ListStatus(ctx context.Context) ([]TransferStatus, error) {
	recs, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return nil, err
	}
	live := make(map[string]*torrent.Torrent)
	for _, t := range m.client.Torrents() {
		live[strings.ToLower(t.InfoHash().HexString())] = t
	}

	out := make([]TransferStatus, 0, len(recs))
	for _, r := range recs {
		if t, ok := live[r.InfoHash]; ok {
			st := m.snapshotForTorrentWithRecord(ctx, t, &r)
			out = append(out, st)
			continue
		}
		var totalBytes int64
		if meta, getErr := m.store.GetTorrentByInfoHash(ctx, r.InfoHash); getErr == nil && meta != nil {
			totalBytes = meta.Size
		}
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
			Missing:        storageMissing(r.StoragePath, r.State, r.Pinned),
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
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	var files []store.TorrentFileRecord
	if m.store != nil {
		if stored, err := m.store.GetTorrentFiles(ctx, hash); err == nil && len(stored) > 0 {
			files = stored
		}
	}
	if len(files) == 0 && m.client != nil {
		for _, t := range m.client.Torrents() {
			if !strings.EqualFold(t.InfoHash().HexString(), hash) {
				continue
			}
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
			break
		}
	}
	if len(files) > 0 && m.store != nil {
		if rec, err := m.store.GetP2PTorrent(ctx, hash); err == nil && rec != nil && rec.StoragePath != "" {
			populateLocalModTimes(m.torrentDir(), rec.StoragePath, files)
		}
	}
	return files
}

func populateLocalModTimes(baseDir, storagePath string, files []store.TorrentFileRecord) {
	resolvedStorage, ok := resolveContainedPath(baseDir, storagePath, false)
	if !ok {
		return
	}
	info, err := os.Stat(resolvedStorage)
	if err != nil {
		return
	}
	if !info.IsDir() {
		mt := info.ModTime().Unix()
		for i := range files {
			files[i].ModTime = mt
		}
		return
	}
	rootName := filepath.Base(filepath.Clean(resolvedStorage))
	for i := range files {
		if !catalog.IsSafeRelSubpath(files[i].Path) {
			continue
		}
		rel := stripRootPrefix(files[i].Path, rootName)
		if target, contained := resolveContainedPath(resolvedStorage, filepath.Join(resolvedStorage, filepath.FromSlash(rel)), false); contained {
			if fi, statErr := os.Stat(target); statErr == nil {
				files[i].ModTime = fi.ModTime().Unix()
			}
		}
	}
}

// SetPinned toggles the retention flag that exempts a torrent from storage-limit eviction.
func (m *Manager) SetPinned(ctx context.Context, infoHash string, pinned bool) error {
	rec, err := m.store.GetP2PTorrent(ctx, infoHash)
	if err != nil || rec == nil {
		return fmt.Errorf("torrent %s not found", infoHash)
	}
	rec.Pinned = pinned
	if err := m.store.UpsertP2PTorrent(ctx, *rec); err != nil {
		return err
	}
	m.invalidateUsageCache()
	m.notifyMaintenance()
	return nil
}

// PauseTorrent halts data transfers for infoHash in the active BitTorrent client.
func (m *Manager) PauseTorrent(ctx context.Context, infoHash string) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	foundLive := false
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), hash) {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
			foundLive = true
			break
		}
	}
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil {
		return err
	}
	if rec == nil {
		if !foundLive {
			return fmt.Errorf("torrent %s not found", hash)
		}
		return nil
	}
	rec.State = "paused"
	return m.store.UpsertP2PTorrent(ctx, *rec)
}

// ResumeTorrent resumes data transfers for infoHash in the active BitTorrent client.
func (m *Manager) ResumeTorrent(ctx context.Context, infoHash string) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil {
		return err
	}

	var liveTorrent *torrent.Torrent
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), hash) {
			liveTorrent = t
			if rec != nil {
				select {
				case <-t.GotInfo():
					applySelectedFiles(t, rec.SelectedFiles)
				default:
				}
			}
			t.AllowDataDownload()
			t.AllowDataUpload()
			if rec != nil && rec.StoragePath != "" && !torrentRootExistsOnDisk(rec.StoragePath) {
				// Re-verify pieces so a missing pinned/downloaded root is re-downloaded on resume.
				go func(tor *torrent.Torrent) {
					_ = tor.VerifyDataContext(context.Background())
				}(t)
			}
			break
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
		if rec.StoragePath != "" && !torrentRootExistsOnDisk(rec.StoragePath) {
			go func(tor *torrent.Torrent) {
				select {
				case <-tor.GotInfo():
					_ = tor.VerifyDataContext(context.Background())
				case <-tor.Closed():
				}
			}(t)
		}
	}
	rec.State = "downloading"
	rec.LastAccessed = time.Now().UTC().Unix()
	if liveTorrent != nil && torrentRootExistsOnDisk(rec.StoragePath) && selectedFilesComplete(liveTorrent, rec.SelectedFiles) {
		rec.State = "seeding"
	}
	err = m.store.UpsertP2PTorrent(ctx, *rec)
	if err == nil {
		m.notifyMaintenance()
	}
	return err
}

// RemoveTorrent drops a torrent from the BitTorrent client and store. When deleteFiles is set,
// the tracked files are deleted as long as they live inside TorrentDir, regardless of pin status.
func (m *Manager) RemoveTorrent(ctx context.Context, infoHash string, deleteFiles bool) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	var liveName string
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), hash) {
			liveName = t.Name()
			t.Drop()
			break
		}
	}
	m.mu.Lock()
	delete(m.samples, hash)
	delete(m.readers, hash)
	m.mu.Unlock()

	rec, _ := m.store.GetP2PTorrent(ctx, hash)
	if deleteFiles && rec != nil {
		targetPath := rec.StoragePath
		if (targetPath == "" || filepath.Clean(targetPath) == filepath.Clean(m.cfg.TorrentDir)) && liveName != "" {
			targetPath = filepath.Join(m.cfg.TorrentDir, liveName)
		}
		if targetPath != "" {
			// Guard against deleting anything outside the managed torrent directory.
			cleanPath := filepath.Clean(targetPath)
			cleanRoot := filepath.Clean(m.cfg.TorrentDir)
			if cleanPath != cleanRoot && strings.HasPrefix(cleanPath, cleanRoot+string(filepath.Separator)) {
				_ = os.RemoveAll(cleanPath)
				_ = os.Remove(cleanPath + ".part")
			}
		}
	}
	m.invalidateUsageCache()
	return m.store.DeleteP2PTorrent(ctx, hash)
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

func (m *Manager) snapshotForTorrent(ctx context.Context, t *torrent.Torrent) TransferStatus {
	hash := strings.ToLower(t.InfoHash().HexString())
	var rec *store.P2PTorrentRecord
	if m.store != nil {
		rec, _ = m.store.GetP2PTorrent(ctx, hash)
	}
	return m.snapshotForTorrentWithRecord(ctx, t, rec)
}

func (m *Manager) snapshotForTorrentWithRecord(ctx context.Context, t *torrent.Torrent, rec *store.P2PTorrentRecord) TransferStatus {
	hash := strings.ToLower(t.InfoHash().HexString())
	stats := t.Stats()
	done := t.BytesCompleted()
	total := t.Length()
	up := stats.BytesWrittenData.Int64()

	var prog float64
	if total > 0 {
		prog = float64(done) / float64(total)
	}

	var selected []int
	if rec != nil {
		selected = rec.SelectedFiles
	}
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

	now := time.Now()
	m.mu.Lock()
	prev, ok := m.samples[hash]
	downBps := prev.downBps
	upBps := prev.upBps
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
	m.mu.Unlock()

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
		Source:          "p2p",
		StoragePath:     storagePath,
		Missing:         storageMissing(storagePath, state, rec != nil && rec.Pinned),
		SelectedFiles:   selected,
		Progress:        prog,
		BytesDone:       done,
		TotalBytes:      total,
		BytesUploaded:   up,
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

func normalizeSelectedFiles(selected []int) []int {
	if len(selected) == 0 {
		return []int{}
	}
	seen := make(map[int]bool, len(selected))
	out := make([]int, 0, len(selected))
	for _, idx := range selected {
		if idx >= 0 && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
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
		recs = append(recs, store.TorrentFileRecord{
			InfoHash:         hash,
			FileIndex:        idx,
			Path:             rel,
			Size:             f.Length(),
			ParsedVolume:     tf.Meta.Volume,
			ParsedChapter:    tf.Meta.Chapter,
			GroupName:        tf.Meta.Group,
			NormalizedSeries: tf.Meta.NormalizedTitle,
			IsArchive:        tf.IsArchive,
		})
	}
	return recs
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

func openFromKnownPath(baseDir, storagePath string, fileIndex int, dirPrefix string, st *store.Store, ctx context.Context, hash string) (archive.PageArchive, bool) {
	if !localKnownPathExists(baseDir, storagePath, fileIndex, dirPrefix, st, ctx, hash, false) {
		return nil, false
	}
	resolvedStorage, ok := resolveContainedPath(baseDir, storagePath, false)
	if !ok {
		return nil, false
	}
	info, err := os.Stat(resolvedStorage)
	if err != nil {
		return nil, false
	}
	if !info.IsDir() {
		arc, ok := openArchiveByExt(resolvedStorage)
		return arc, ok
	}
	if dirPrefix != "" {
		candidate, dirOK := localDirPath(baseDir, resolvedStorage, dirPrefix)
		if !dirOK {
			return nil, false
		}
		if arc, err := archive.OpenDir(candidate); err == nil {
			return arc, true
		}
		return nil, false
	}
	if st == nil {
		return nil, false
	}
	files, err := st.GetTorrentFiles(ctx, hash)
	if err == nil && fileIndex >= 0 && fileIndex < len(files) {
		if !catalog.IsSafeRelSubpath(files[fileIndex].Path) {
			return nil, false
		}
		rootName := filepath.Base(filepath.Clean(resolvedStorage))
		rel := stripRootPrefix(files[fileIndex].Path, rootName)
		target, fileOK := resolveContainedPath(resolvedStorage, filepath.Join(resolvedStorage, filepath.FromSlash(rel)), false)
		if fileOK {
			if arc, ok := openArchiveByExt(target); ok {
				return arc, true
			}
		}
	}
	if dirPrefix == "" && len(files) > 0 && fileIndex >= 0 {
		return nil, false
	}
	if arc, err := archive.OpenDir(resolvedStorage); err == nil {
		return arc, true
	}
	return nil, false
}

func openArchiveByExt(p string) (archive.PageArchive, bool) {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".cbz", ".zip":
		arc, err := archive.OpenLocalZIP(p)
		return arc, err == nil
	case ".cbr", ".rar":
		arc, err := archive.OpenRAR(p)
		return arc, err == nil
	default:
		return nil, false
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func lastAccessedOrZero(rec *store.P2PTorrentRecord) int64 {
	if rec == nil {
		return 0
	}
	return rec.LastAccessed
}
