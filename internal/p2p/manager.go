// Package p2p manages BitTorrent downloads, selective file/piece streaming, permanent storage, and cache LRU eviction.
package p2p

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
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

	"github.com/eridil3/komabox/internal/archive"
	"github.com/eridil3/komabox/internal/catalog"
	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/store"
)

// ErrTransferInProgress indicates the torrent is actively downloading and not yet readable within the grace window.
var ErrTransferInProgress = errors.New("p2p transfer still in progress")

// Options customizes P2P client initialization (primarily for testing or port overrides).
type Options struct {
	DisableNetwork bool
	ListenPort     int
}

// TransferStatus describes the live state of a P2P torrent for placeholder rendering and dashboard views.
type TransferStatus struct {
	InfoHash           string  `json:"infoHash"`
	Name               string  `json:"name"`
	State              string  `json:"state"`
	StorageTier        string  `json:"storageTier"`
	StoragePath        string  `json:"storagePath"`
	External           bool    `json:"external"`
	Pinned             bool    `json:"pinned"`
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
}

// Manager wraps an anacrolix/torrent Client with dual storage tiers, selective priorities, and quota enforcement.
type Manager struct {
	cfg          config.Config
	store        *store.Store
	client       *torrent.Client
	cacheStorage storage.ClientImplCloser
	permStorage  storage.ClientImplCloser
	upLimiter    *rate.Limiter
	downLimiter  *rate.Limiter

	mu          sync.Mutex
	samples     map[string]rateSample
	pending     map[string][]pendingSelection
	infoWaiters map[string]bool
}

// UpdateConfig updates runtime quota, seeding, bandwidth limits, and permanent storage settings safely.
func (m *Manager) UpdateConfig(cfg config.Config) {
	m.mu.Lock()
	if cfg.HasPermanentStorage() && (m.permStorage == nil || m.cfg.PermanentStorageDir != cfg.PermanentStorageDir) {
		if err := os.MkdirAll(cfg.PermanentStorageDir, 0o755); err == nil {
			newPerm := storage.NewFileOpts(storage.NewFileClientOpts{
				ClientBaseDir: cfg.PermanentStorageDir,
				DisableMmap:   true,
				UsePartFiles:  g.Some(true),
			})
			if m.permStorage != nil {
				_ = m.permStorage.Close()
			}
			m.permStorage = newPerm
		}
	}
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
	return m.store.UpsertP2PTorrent(ctx, *rec)
}

// PurgeCacheTorrents evicts all unpinned cache-tier torrents and removes their cached files.
// Permanent-tier and pinned torrents are never touched.
func (m *Manager) PurgeCacheTorrents(ctx context.Context) (int, error) {
	evictable, err := m.store.ListEvictableCacheTorrents(ctx)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, r := range evictable {
		if err := m.RemoveTorrent(ctx, r.InfoHash, true); err == nil {
			removed++
		}
	}
	if removed > 0 {
		slog.Info("p2p cache torrents purged", "removed", removed)
	}
	return removed, nil
}

// NewManager initializes the embedded BitTorrent client and storage backends.
func NewManager(cfg config.Config, st *store.Store, opts Options) (*Manager, error) {
	if err := os.MkdirAll(cfg.TorrentDir, 0o755); err != nil {
		return nil, fmt.Errorf("create cache torrent dir: %w", err)
	}
	cacheStore := storage.NewFileOpts(storage.NewFileClientOpts{
		ClientBaseDir: cfg.TorrentDir,
		DisableMmap:   true,
		UsePartFiles:  g.Some(true),
	})

	var permStore storage.ClientImplCloser
	defaultStore := storage.ClientImpl(cacheStore)
	if cfg.HasPermanentStorage() {
		if err := os.MkdirAll(cfg.PermanentStorageDir, 0o755); err != nil {
			_ = cacheStore.Close()
			return nil, fmt.Errorf("create permanent storage dir: %w", err)
		}
		permStore = storage.NewFileOpts(storage.NewFileClientOpts{
			ClientBaseDir: cfg.PermanentStorageDir,
			DisableMmap:   true,
			UsePartFiles:  g.Some(true),
		})
		defaultStore = permStore
	}

	tcfg := torrent.NewDefaultClientConfig()
	tcfg.DataDir = cfg.ActiveTorrentDir()
	tcfg.DefaultStorage = defaultStore
	tcfg.Seed = true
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
		_ = cacheStore.Close()
		if permStore != nil {
			_ = permStore.Close()
		}
		return nil, fmt.Errorf("start torrent client: %w", err)
	}

	return &Manager{
		cfg:          cfg,
		store:        st,
		client:       cl,
		cacheStorage: cacheStore,
		permStorage:  permStore,
		upLimiter:    upLimiter,
		downLimiter:  downLimiter,
		samples:      make(map[string]rateSample),
	}, nil
}

// RestoreTorrents re-attaches persisted non-external P2P torrents to the BitTorrent client on startup,
// preserving selected file priorities and paused/completed states.
func (m *Manager) RestoreTorrents(ctx context.Context) error {
	if m == nil || m.store == nil || m.client == nil {
		return nil
	}
	recs, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if rec.External {
			continue
		}
		var rawMetainfo []byte
		if meta, getErr := m.store.GetTorrentByInfoHash(ctx, rec.InfoHash); getErr == nil && meta != nil {
			rawMetainfo = meta.RawMetainfo
		}
		t, addErr := m.addOrGetTorrent(ctx, rec.InfoHash, "", rawMetainfo)
		if addErr != nil {
			slog.Warn("failed to restore p2p torrent", "infoHash", rec.InfoHash, "err", addErr)
			continue
		}
		if rec.State == "paused" {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
		} else if rec.State == "completed" {
			t.DisallowDataUpload()
		}
	}
	return nil
}

// Close shuts down the BitTorrent client and storage backends.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	if m.client != nil {
		m.client.Close()
	}
	if m.cacheStorage != nil {
		_ = m.cacheStorage.Close()
	}
	if m.permStorage != nil {
		_ = m.permStorage.Close()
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
	return m.openRelease(ctx, infoHash, magnet, rawMetainfo, fileIndex, dirPrefix, true)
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
	return m.openRelease(ctx, infoHash, magnet, rawMetainfo, fileIndex, dirPrefix, false)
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

	dbCtx := context.WithoutCancel(ctx)

	// Fast path: check if an already-adopted local path exists on disk (e.g. external permanent storage).
	if rec, err := m.store.GetP2PTorrent(dbCtx, hash); err == nil && rec != nil && rec.StoragePath != "" {
		if arc, ok := openFromKnownPath(rec.StoragePath, fileIndex, dirPrefix, m.store, dbCtx, hash); ok {
			_ = m.touchAccess(dbCtx, rec)
			return arc, TransferStatus{
				InfoHash:      hash,
				Name:          filepath.Base(rec.StoragePath),
				State:         rec.State,
				StorageTier:   rec.StorageTier,
				StoragePath:   rec.StoragePath,
				External:      rec.External,
				Pinned:        rec.Pinned,
				SelectedFiles: rec.SelectedFiles,
				Progress:      1,
			}, nil
		}
	}

	t, err := m.addOrGetTorrent(dbCtx, hash, magnet, rawMetainfo)
	if err != nil {
		slog.Warn("p2p failed to add torrent", "infoHash", hash, "err", err)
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

	tier, baseDir := m.resolveTorrentStorage(dbCtx, hash)
	torrentRoot := filepath.Join(baseDir, t.Name())

	if dirPrefix != "" {
		return m.openLooseDirFromTorrent(ctx, dbCtx, t, hash, tier, torrentRoot, dirPrefix, waitIfNotReady)
	}

	files := t.Files()
	if fileIndex < 0 || fileIndex >= len(files) {
		return nil, m.snapshotForTorrent(dbCtx, t), fmt.Errorf("file index %d out of range [0, %d)", fileIndex, len(files))
	}
	targetFile := files[fileIndex]
	rec := m.recordSelectedFiles(dbCtx, t, hash, tier, torrentRoot, fileIndex)

	fullPath := filepath.Join(baseDir, filepath.FromSlash(targetFile.Path()))
	ext := strings.ToLower(filepath.Ext(targetFile.Path()))

	// If file is already completely on disk, open directly with os.File / rardecode.
	if targetFile.BytesCompleted() >= targetFile.Length() && fileExists(fullPath) {
		switch ext {
		case ".cbz", ".zip":
			arc, openErr := archive.OpenLocalZIP(fullPath)
			if openErr == nil {
				return arc, m.snapshotForFiles(dbCtx, t, targetFile), nil
			}
		case ".cbr", ".rar":
			arc, openErr := archive.OpenRAR(fullPath)
			if openErr == nil {
				return arc, m.snapshotForFiles(dbCtx, t, targetFile), nil
			}
		}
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
	hash, tier, torrentRoot, dirPrefix string,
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
	rec := m.recordSelectedFiles(dbCtx, t, hash, tier, torrentRoot, indices...)

	if allDone {
		_, baseDir := m.resolveTorrentStorage(dbCtx, hash)
		dirOnDisk := filepath.Join(baseDir, filepath.FromSlash(selected[0].Path()))
		dirOnDisk = filepath.Dir(dirOnDisk)
		if arc, err := archive.OpenDir(dirOnDisk); err == nil {
			return arc, m.snapshotForFiles(dbCtx, t, selected...), nil
		}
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
	tier, baseDir := m.resolveTorrentStorage(ctx, hash)
	stor := m.cacheStorage
	if tier == config.StorageTierPermanent && m.permStorage != nil {
		stor = m.permStorage
	}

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
	spec.Storage = stor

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
			StorageTier:   tier,
			StoragePath:   storagePath,
			SelectedFiles: []int{},
			LastAccessed:  time.Now().UTC().Unix(),
		})
	} else {
		existing.StoragePath = storagePath
		existing.LastAccessed = time.Now().UTC().Unix()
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
	m.mu.Lock()
	if m.pending == nil {
		m.pending = make(map[string][]pendingSelection)
	}
	dup := false
	for _, s := range m.pending[hash] {
		if s.fileIndex == fileIndex && s.dirPrefix == dirPrefix {
			dup = true
			break
		}
	}
	if !dup {
		m.pending[hash] = append(m.pending[hash], pendingSelection{
			fileIndex: fileIndex,
			dirPrefix: dirPrefix,
		})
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
				_, baseDir := m.resolveTorrentStorage(ctx, hash)
				go m.waitForTorrentInfo(t, hash, baseDir)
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

	tier, baseDir := m.resolveTorrentStorage(ctx, hash)
	torrentRoot := filepath.Join(baseDir, t.Name())
	files := t.Files()

	for _, sel := range sels {
		if sel.dirPrefix != "" {
			selected, indices := matchingLooseDirFiles(t, sel.dirPrefix)
			if len(selected) == 0 {
				continue
			}
			rec := m.recordSelectedFiles(ctx, t, hash, tier, torrentRoot, indices...)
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
		rec := m.recordSelectedFiles(ctx, t, hash, tier, torrentRoot, sel.fileIndex)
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
// and caches file metadata once torrent info becomes available.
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

func (m *Manager) resolveTorrentStorage(ctx context.Context, infoHash string) (tier, baseDir string) {
	if existing, err := m.store.GetP2PTorrent(ctx, infoHash); err == nil && existing != nil {
		if existing.StorageTier == config.StorageTierPermanent && m.cfg.HasPermanentStorage() {
			return config.StorageTierPermanent, m.cfg.PermanentStorageDir
		}
	}
	if m.cfg.HasPermanentStorage() {
		return config.StorageTierPermanent, m.cfg.PermanentStorageDir
	}
	return config.StorageTierCache, m.cfg.TorrentDir
}

func (m *Manager) recordSelectedFiles(ctx context.Context, t *torrent.Torrent, hash, tier, storagePath string, indices ...int) *store.P2PTorrentRecord {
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
		StorageTier:   tier,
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

// RunMaintenance periodically syncs P2P progress, enforces seeding limits, and enforces cache disk quota LRU.
func (m *Manager) RunMaintenance(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.SyncAndEnforcePolicies(ctx)
		}
	}
}

// SyncAndEnforcePolicies updates P2P metrics in SQLite, enforces seeding limits, and evicts LRU cache entries.
func (m *Manager) SyncAndEnforcePolicies(ctx context.Context) {
	now := time.Now().UTC()
	for _, t := range m.client.Torrents() {
		hash := t.InfoHash().HexString()
		rec, _ := m.store.GetP2PTorrent(ctx, hash)
		tier := m.cfg.ActiveStorageTier()
		baseDir := m.cfg.ActiveTorrentDir()
		pinned := false
		external := false
		var selected []int
		var completedAt int64
		var storagePath string
		prevState := ""
		if rec != nil {
			tier = rec.StorageTier
			if tier == config.StorageTierPermanent && m.cfg.HasPermanentStorage() {
				baseDir = m.cfg.PermanentStorageDir
			} else {
				baseDir = m.cfg.TorrentDir
			}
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

		// Enforce seeding limits per tier.
		if state == "seeding" {
			var maxRatio float64
			var maxDur time.Duration
			if tier == config.StorageTierPermanent {
				maxRatio = m.cfg.PermanentSeedRatio
				maxDur = m.cfg.PermanentSeedMaxDuration
			} else {
				maxRatio = m.cfg.P2PSeedRatio
				maxDur = m.cfg.P2PSeedMaxDuration
			}

			ratioExceeded := maxRatio > 0 && bytesDone > 0 && float64(bytesUp)/float64(bytesDone) >= maxRatio
			durExceeded := maxDur > 0 && completedAt > 0 && now.Unix()-completedAt >= int64(maxDur.Seconds())
			if ratioExceeded || durExceeded {
				t.DisallowDataUpload()
				if rec == nil || rec.State != "completed" {
					slog.Info("p2p seeding limit reached, upload paused", "infoHash", hash, "tier", tier, "ratioExceeded", ratioExceeded, "durExceeded", durExceeded)
				}
				state = "completed"
			}
		}

		_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
			InfoHash:      hash,
			State:         state,
			StorageTier:   tier,
			StoragePath:   storagePath,
			External:      external,
			SelectedFiles: selected,
			BytesDone:     bytesDone,
			BytesUploaded: bytesUp,
			Pinned:        pinned,
			LastAccessed:  max(now.Unix(), lastAccessedOrZero(rec)),
			CompletedAt:   completedAt,
		})
	}

	_ = m.EnforceCacheQuota(ctx)
}

// EnforceCacheQuota evicts least-recently-accessed unpinned cache-tier torrents when usage exceeds P2PDiskQuotaBytes.
// Permanent-tier torrents and pinned cache torrents are never touched.
func (m *Manager) EnforceCacheQuota(ctx context.Context) error {
	if m.cfg.P2PDiskQuotaBytes <= 0 {
		return nil
	}
	all, err := m.store.ListP2PTorrents(ctx)
	if err != nil {
		return err
	}
	var cacheUsed int64
	for _, r := range all {
		if r.StorageTier == config.StorageTierCache {
			cacheUsed += r.BytesDone
		}
	}
	if cacheUsed <= m.cfg.P2PDiskQuotaBytes {
		return nil
	}

	evictable, err := m.store.ListEvictableCacheTorrents(ctx)
	if err != nil {
		return err
	}
	for _, r := range evictable {
		if cacheUsed <= m.cfg.P2PDiskQuotaBytes {
			break
		}
		if err := m.RemoveTorrent(ctx, r.InfoHash, true); err == nil {
			slog.Info("p2p cache quota eviction", "infoHash", r.InfoHash, "freedBytes", r.BytesDone)
			cacheUsed -= r.BytesDone
		}
	}
	return nil
}

// CheckReleaseAvailability inspects live P2P and stored state for an individual file or loose-image folder.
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
	tier, _ := m.resolveTorrentStorage(ctx, hash)
	if rec != nil && rec.StorageTier != "" {
		tier = rec.StorageTier
	}

	if m.client != nil {
		for _, t := range m.client.Torrents() {
			if !strings.EqualFold(t.InfoHash().HexString(), hash) {
				continue
			}
			select {
			case <-t.GotInfo():
			default:
				if rec != nil && rec.External && isStoredReleaseLocal(ctx, m.store, rec, fileIndex, dirPrefix) {
					return catalog.LocalReleaseState{
						Availability: catalog.AvailLocal,
						StorageTier:  tier,
						Progress:     1,
					}
				}
				if rec != nil && rec.State != "paused" {
					return catalog.LocalReleaseState{
						Availability: catalog.AvailDownloading,
						StorageTier:  tier,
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
				return catalog.LocalReleaseState{
					Availability: catalog.AvailLocal,
					StorageTier:  tier,
					Progress:     1,
				}
			}
			if (rec == nil || rec.State != "paused") && isReleaseActive(targetFiles, fileIndex, rec) {
				return catalog.LocalReleaseState{
					Availability: catalog.AvailDownloading,
					StorageTier:  tier,
					Progress:     prog,
				}
			}
			return catalog.LocalReleaseState{}
		}
	}

	if rec != nil && (rec.External || rec.State == "seeding" || rec.State == "completed") {
		if isStoredReleaseLocal(ctx, m.store, rec, fileIndex, dirPrefix) {
			return catalog.LocalReleaseState{
				Availability: catalog.AvailLocal,
				StorageTier:  tier,
				Progress:     1,
			}
		}
	}
	return catalog.LocalReleaseState{}
}

func isStoredReleaseLocal(ctx context.Context, st *store.Store, rec *store.P2PTorrentRecord, fileIndex int, dirPrefix string) bool {
	if rec == nil {
		return false
	}
	if len(rec.SelectedFiles) > 0 && dirPrefix == "" && fileIndex >= 0 {
		selected := false
		for _, idx := range rec.SelectedFiles {
			if idx == fileIndex {
				selected = true
				break
			}
		}
		if !selected {
			return false
		}
	}
	if rec.StoragePath != "" {
		if _, err := os.Stat(rec.StoragePath); err == nil {
			return localKnownPathExists(rec.StoragePath, fileIndex, dirPrefix, st, ctx, rec.InfoHash)
		}
	}
	return true
}

func localKnownPathExists(storagePath string, fileIndex int, dirPrefix string, st *store.Store, ctx context.Context, hash string) bool {
	info, err := os.Stat(storagePath)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return info.Size() > 0 && fileIndex <= 0
	}
	if dirPrefix != "" {
		candidate := filepath.Join(storagePath, filepath.FromSlash(dirPrefix))
		if dirPrefix == "." {
			candidate = storagePath
		}
		dirInfo, dirErr := os.Stat(candidate)
		return dirErr == nil && dirInfo.IsDir()
	}
	if st == nil || fileIndex < 0 {
		return true
	}
	files, err := st.GetTorrentFiles(ctx, hash)
	if err != nil || len(files) == 0 {
		return true
	}
	var targetRel string
	for _, f := range files {
		if f.FileIndex == fileIndex {
			targetRel = f.Path
			break
		}
	}
	if targetRel == "" {
		return false
	}
	target := filepath.Join(storagePath, filepath.FromSlash(targetRel))
	if fileExistsNonEmpty(target) {
		return true
	}
	alt := filepath.Join(filepath.Dir(storagePath), filepath.FromSlash(targetRel))
	return fileExistsNonEmpty(alt)
}

func fileExistsNonEmpty(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Size() > 0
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
		out = append(out, TransferStatus{
			InfoHash:       r.InfoHash,
			Name:           name,
			State:          r.State,
			StorageTier:    r.StorageTier,
			StoragePath:    r.StoragePath,
			External:       r.External,
			Pinned:         r.Pinned,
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
func (m *Manager) ListTorrentFiles(ctx context.Context, infoHash string) []store.TorrentFileRecord {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if m.store != nil {
		if files, err := m.store.GetTorrentFiles(ctx, hash); err == nil && len(files) > 0 {
			return files
		}
	}
	if m.client == nil {
		return nil
	}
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
			return recs
		default:
			return nil
		}
	}
	return nil
}

// SetPinned toggles eviction exemption for a cache-tier torrent.
func (m *Manager) SetPinned(ctx context.Context, infoHash string, pinned bool) error {
	rec, err := m.store.GetP2PTorrent(ctx, infoHash)
	if err != nil || rec == nil {
		return fmt.Errorf("torrent %s not found", infoHash)
	}
	rec.Pinned = pinned
	return m.store.UpsertP2PTorrent(ctx, *rec)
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
			break
		}
	}
	if rec == nil {
		if liveTorrent == nil {
			return fmt.Errorf("torrent %s not found", hash)
		}
		return nil
	}
	rec.State = "downloading"
	if liveTorrent != nil && selectedFilesComplete(liveTorrent, rec.SelectedFiles) {
		rec.State = "seeding"
	}
	return m.store.UpsertP2PTorrent(ctx, *rec)
}

// RemoveTorrent drops a torrent from the BitTorrent client and store; permanent/external files are never deleted automatically.
func (m *Manager) RemoveTorrent(ctx context.Context, infoHash string, deleteCacheFiles bool) error {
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
	m.mu.Unlock()

	rec, _ := m.store.GetP2PTorrent(ctx, hash)
	if deleteCacheFiles && rec != nil && rec.StorageTier == config.StorageTierCache {
		targetPath := rec.StoragePath
		if (targetPath == "" || filepath.Clean(targetPath) == filepath.Clean(m.cfg.TorrentDir)) && liveName != "" {
			targetPath = filepath.Join(m.cfg.TorrentDir, liveName)
		}
		if targetPath != "" {
			// Guard against deleting the base cache root itself.
			cleanPath := filepath.Clean(targetPath)
			cleanRoot := filepath.Clean(m.cfg.TorrentDir)
			if cleanPath != cleanRoot && strings.HasPrefix(cleanPath, cleanRoot+string(filepath.Separator)) {
				_ = os.RemoveAll(cleanPath)
			}
		}
	}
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

	tier, baseDir := m.resolveTorrentStorage(ctx, hash)
	storagePath := ""
	if rec != nil {
		if rec.StorageTier != "" {
			tier = rec.StorageTier
		}
		storagePath = rec.StoragePath
	}
	if name := t.Name(); name != "" && (storagePath == "" || filepath.Clean(storagePath) == filepath.Clean(baseDir)) {
		storagePath = filepath.Join(baseDir, name)
	}

	st := TransferStatus{
		InfoHash:        hash,
		Name:            t.Name(),
		State:           state,
		StorageTier:     tier,
		StoragePath:     storagePath,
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

func openFromKnownPath(storagePath string, fileIndex int, dirPrefix string, st *store.Store, ctx context.Context, hash string) (archive.PageArchive, bool) {
	info, err := os.Stat(storagePath)
	if err != nil {
		return nil, false
	}
	if !info.IsDir() {
		arc, ok := openArchiveByExt(storagePath)
		return arc, ok
	}
	if dirPrefix != "" {
		candidate := filepath.Join(storagePath, filepath.FromSlash(dirPrefix))
		if dirPrefix == "." {
			candidate = storagePath
		}
		if arc, err := archive.OpenDir(candidate); err == nil {
			return arc, true
		}
	}
	files, err := st.GetTorrentFiles(ctx, hash)
	if err == nil && fileIndex >= 0 && fileIndex < len(files) {
		rel := files[fileIndex].Path
		target := filepath.Join(storagePath, filepath.FromSlash(rel))
		if !fileExists(target) {
			// Handle single-directory layout where storagePath already includes the torrent root folder.
			target = filepath.Join(filepath.Dir(storagePath), filepath.FromSlash(rel))
		}
		if arc, ok := openArchiveByExt(target); ok {
			return arc, true
		}
	}
	if dirPrefix == "" && len(files) > 0 && fileIndex >= 0 {
		return nil, false
	}
	if arc, err := archive.OpenDir(storagePath); err == nil {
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
