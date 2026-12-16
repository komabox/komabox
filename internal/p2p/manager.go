// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package p2p manages the embedded BitTorrent swarm, selective per-file piece priorities,
// piece-prioritized streaming, and seeding policy enforcement.
package p2p

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	g "github.com/anacrolix/generics"
	"github.com/anacrolix/torrent"
	"github.com/anacrolix/torrent/metainfo"
	tstorage "github.com/anacrolix/torrent/storage"
	"golang.org/x/time/rate"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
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

type pendingSelection struct {
	fileIndex int
	dirPrefix string
	allFiles  bool
	pinned    bool
}

// Manager wraps an anacrolix/torrent Client with selective piece priorities, streaming readers,
// and seeding policy enforcement backed by Local Torrent Storage.
type Manager struct {
	cfg             config.Config
	store           *store.Store
	storage         *storage.Manager
	client          *torrent.Client
	torrentStorage  tstorage.ClientImplCloser
	pieceCompletion tstorage.PieceCompletion
	upLimiter       *rate.Limiter
	downLimiter     *rate.Limiter
	bgCtx           context.Context
	bgCancel        context.CancelFunc
	bgWG            sync.WaitGroup

	mu           sync.Mutex
	closed       bool
	samples      map[string]rateSample
	pending      map[string][]pendingSelection
	infoWaiters  map[string]bool
	verifying    map[string]bool
	baseUploaded map[string]int64
	readers      map[string]int
	wakeCh       chan struct{}
}

// NewManager initializes the embedded BitTorrent client backed by Local Torrent Storage.
func NewManager(cfg config.Config, st *store.Store, storageMgr *storage.Manager, opts Options) (*Manager, error) {
	if storageMgr == nil {
		storageMgr = storage.NewManager(cfg, st)
	}
	if err := os.MkdirAll(cfg.TorrentDir, 0o755); err != nil {
		return nil, fmt.Errorf("create torrent dir: %w", err)
	}
	pcDir := strings.TrimSpace(cfg.DataDir)
	if pcDir == "" {
		pcDir = cfg.TorrentDir
	}
	var pc tstorage.PieceCompletion
	if err := os.MkdirAll(pcDir, 0o755); err == nil {
		if boltPC, boltErr := tstorage.NewBoltPieceCompletion(pcDir); boltErr == nil {
			pc = boltPC
		}
	}
	torrentStore := tstorage.NewFileOpts(tstorage.NewFileClientOpts{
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

	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Manager{
		cfg:             cfg,
		store:           st,
		storage:         storageMgr,
		client:          cl,
		torrentStorage:  torrentStore,
		pieceCompletion: pc,
		upLimiter:       upLimiter,
		downLimiter:     downLimiter,
		bgCtx:           bgCtx,
		bgCancel:        bgCancel,
		samples:         make(map[string]rateSample),
		verifying:       make(map[string]bool),
		baseUploaded:    make(map[string]int64),
		readers:         make(map[string]int),
		wakeCh:          make(chan struct{}, 1),
	}, nil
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
	m.NotifyMaintenance()
}

// Close shuts down background workers, the BitTorrent client, and storage backends.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	m.closed = true
	cancel := m.bgCancel
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	m.bgWG.Wait()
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
	m.NotifyMaintenance()
	return nil
}

// findLiveTorrent looks up a live torrent handle in O(1) via Client.Torrent.
func (m *Manager) findLiveTorrent(hash string) *torrent.Torrent {
	if m == nil || m.client == nil {
		return nil
	}
	norm := strings.ToLower(strings.TrimSpace(hash))
	if !nyaa.IsValidInfoHash(norm) {
		return nil
	}
	t, ok := m.client.Torrent(metainfo.NewHashFromHex(norm))
	if !ok {
		return nil
	}
	return t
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

	if m.store != nil {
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
	}

	if isNew {
		select {
		case <-t.GotInfo():
			m.onTorrentGotInfo(ctx, t, hash, baseDir)
		default:
			m.startInfoWaiter(t, hash, baseDir)
		}
	}
	m.NotifyMaintenance()
	return t, nil
}

func (m *Manager) startInfoWaiter(t *torrent.Torrent, hash, baseDir string) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if m.infoWaiters == nil {
		m.infoWaiters = make(map[string]bool)
	}
	if m.infoWaiters[hash] {
		m.mu.Unlock()
		return
	}
	m.infoWaiters[hash] = true
	m.bgWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer m.bgWG.Done()
		m.waitForTorrentInfo(t, hash, baseDir)
	}()
}

func (m *Manager) waitForTorrentInfo(t *torrent.Torrent, hash, baseDir string) {
	bgCtx := m.bgCtx
	if bgCtx == nil {
		bgCtx = context.Background()
	}
	closed := false
	select {
	case <-t.GotInfo():
		dbCtx, cancel := context.WithTimeout(bgCtx, 5*time.Second)
		m.onTorrentGotInfo(dbCtx, t, hash, baseDir)
		cancel()
	case <-t.Closed():
		closed = true
	case <-bgCtx.Done():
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
		dbCtx, cancel := context.WithTimeout(bgCtx, 5*time.Second)
		m.applyPendingSelections(dbCtx, t, hash)
		cancel()
	}
}

// onTorrentGotInfo enforces persisted file selection (zeroing unselected files), updates StoragePath,
// schedules verification for pre-existing files on disk, and caches file metadata once torrent info becomes available.
func (m *Manager) onTorrentGotInfo(ctx context.Context, t *torrent.Torrent, hash, baseDir string) {
	var rec *store.P2PTorrentRecord
	if m.store != nil {
		rec, _ = m.store.GetP2PTorrent(ctx, hash)
	}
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
	// verify pieces against disk asynchronously with manager-scoped context so large torrents are not aborted.
	if (rec == nil || rec.BytesDone == 0) && t.Name() != "" {
		targetRoot := filepath.Join(baseDir, t.Name())
		if _, err := os.Stat(targetRoot); err == nil {
			m.triggerVerifyData(t, hash)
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

func (m *Manager) clearPendingSelections(hash string) {
	m.mu.Lock()
	delete(m.pending, hash)
	m.mu.Unlock()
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
			m.startInfoWaiter(t, hash, m.torrentDir())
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
		var (
			indices    []int
			prioritize func()
		)
		switch {
		case sel.allFiles:
			indices = make([]int, len(files))
			for i := range files {
				indices[i] = i
			}
			prioritize = func() {
				for _, f := range files {
					f.SetPriority(torrent.PiecePriorityNormal)
				}
			}
		case sel.dirPrefix != "":
			selected, matchedIndices := matchingLooseDirFiles(t, sel.dirPrefix)
			if len(selected) == 0 {
				continue
			}
			indices = matchedIndices
			prioritize = func() {
				for i, f := range selected {
					f.SetPriority(torrent.PiecePriorityNormal)
					if i < 2 {
						f.SetPriority(torrent.PiecePriorityHigh)
					}
				}
			}
		default:
			if sel.fileIndex < 0 || sel.fileIndex >= len(files) {
				continue
			}
			targetFile := files[sel.fileIndex]
			indices = []int{sel.fileIndex}
			prioritize = func() {
				ext := strings.ToLower(filepath.Ext(targetFile.Path()))
				if ext == ".cbr" || ext == ".rar" {
					targetFile.SetPriority(torrent.PiecePriorityHigh)
				} else {
					prioritizeZIPTailAndHead(t, targetFile)
				}
			}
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
		prioritize()
	}
}

// VerifyAdoptedTorrent attaches an adopted .torrent to the live BitTorrent client and verifies
// existing bytes on disk.
func (m *Manager) VerifyAdoptedTorrent(ctx context.Context, infoHash string, rawMetainfo []byte) (int64, bool) {
	if m == nil || m.client == nil {
		return 0, false
	}
	t, err := m.addOrGetTorrent(ctx, infoHash, "", rawMetainfo)
	if err != nil || t == nil {
		return 0, false
	}
	select {
	case <-t.GotInfo():
		_ = t.VerifyDataContext(ctx)
		return t.BytesCompleted(), true
	default:
		return 0, false
	}
}

func (m *Manager) invalidateUsageCache() {
	if m != nil && m.storage != nil {
		m.storage.InvalidateUsageCache()
	}
}

func (m *Manager) getConfig() config.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

func (m *Manager) torrentDir() string {
	return m.getConfig().TorrentDir
}
