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
	InfoHash        string  `json:"infoHash"`
	Name            string  `json:"name"`
	State           string  `json:"state"`
	StorageTier     string  `json:"storageTier"`
	StoragePath     string  `json:"storagePath"`
	External        bool    `json:"external"`
	Pinned          bool    `json:"pinned"`
	Progress        float64 `json:"progress"`
	BytesDone       int64   `json:"bytesDone"`
	TotalBytes      int64   `json:"totalBytes"`
	BytesUploaded   int64   `json:"bytesUploaded"`
	DownloadRateBps int64   `json:"downloadRateBps"`
	UploadRateBps   int64   `json:"uploadRateBps"`
	Peers           int     `json:"peers"`
	Seeders         int     `json:"seeders"`
	LastAccessedAt  int64   `json:"lastAccessedAt"`
}

type rateSample struct {
	bytesDown int64
	bytesUp   int64
	at        time.Time
	downBps   int64
	upBps     int64
}

// Manager wraps an anacrolix/torrent Client with dual storage tiers, selective priorities, and quota enforcement.
type Manager struct {
	cfg          config.Config
	store        *store.Store
	client       *torrent.Client
	cacheStorage storage.ClientImplCloser
	permStorage  storage.ClientImplCloser

	mu      sync.Mutex
	samples map[string]rateSample
}

// UpdateConfig updates runtime quota, seeding, and permanent storage settings safely.
func (m *Manager) UpdateConfig(cfg config.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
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
}

// SetSelectedFiles updates which files inside a multi-file torrent are actively downloaded.
func (m *Manager) SetSelectedFiles(ctx context.Context, infoHash string, selected []int) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	want := make(map[int]bool, len(selected))
	for _, idx := range selected {
		want[idx] = true
	}
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), hash) {
			files := t.Files()
			for i, f := range files {
				if want[i] {
					f.SetPriority(torrent.PiecePriorityNormal)
				} else {
					f.SetPriority(torrent.PiecePriorityNone)
				}
			}
			break
		}
	}
	rec, err := m.store.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		return fmt.Errorf("torrent %s not found", hash)
	}
	rec.SelectedFiles = selected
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
	if cfg.P2PMaxUploadBps > 0 {
		tcfg.UploadRateLimiter = rate.NewLimiter(rate.Limit(cfg.P2PMaxUploadBps), max(64*1024, int(cfg.P2PMaxUploadBps)))
	}
	if cfg.P2PMaxDownloadBps > 0 {
		tcfg.DownloadRateLimiter = rate.NewLimiter(rate.Limit(cfg.P2PMaxDownloadBps), max(64*1024, int(cfg.P2PMaxDownloadBps)))
	}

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
		samples:      make(map[string]rateSample),
	}, nil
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
	hash := strings.ToLower(strings.TrimSpace(infoHash))

	// Fast path: check if an already-adopted local path exists on disk (e.g. external permanent storage).
	if rec, err := m.store.GetP2PTorrent(ctx, hash); err == nil && rec != nil && rec.StoragePath != "" {
		if arc, ok := openFromKnownPath(rec.StoragePath, fileIndex, dirPrefix, m.store, ctx, hash); ok {
			_ = m.touchAccess(ctx, rec)
			return arc, TransferStatus{
				InfoHash:    hash,
				Name:        filepath.Base(rec.StoragePath),
				State:       rec.State,
				StorageTier: rec.StorageTier,
				StoragePath: rec.StoragePath,
				External:    rec.External,
				Pinned:      rec.Pinned,
				Progress:    1,
			}, nil
		}
	}

	t, err := m.addOrGetTorrent(ctx, hash, magnet, rawMetainfo)
	if err != nil {
		slog.Warn("p2p failed to add torrent", "infoHash", hash, "err", err)
		return nil, TransferStatus{InfoHash: hash, State: "error"}, err
	}

	select {
	case <-t.GotInfo():
	case <-ctx.Done():
		st := m.snapshotForTorrent(ctx, t)
		return nil, st, fmt.Errorf("%w: awaiting torrent metadata", ErrTransferInProgress)
	}

	tier, baseDir := m.resolveTorrentStorage(ctx, hash)
	torrentRoot := filepath.Join(baseDir, t.Name())

	if dirPrefix != "" {
		return m.openLooseDirFromTorrent(ctx, t, hash, tier, torrentRoot, dirPrefix)
	}

	files := t.Files()
	if fileIndex < 0 || fileIndex >= len(files) {
		return nil, m.snapshotForTorrent(ctx, t), fmt.Errorf("file index %d out of range [0, %d)", fileIndex, len(files))
	}
	targetFile := files[fileIndex]
	m.recordSelectedFile(ctx, t, hash, tier, torrentRoot, fileIndex)

	fullPath := filepath.Join(baseDir, filepath.FromSlash(targetFile.Path()))
	ext := strings.ToLower(filepath.Ext(targetFile.Path()))

	// If file is already completely on disk, open directly with os.File / rardecode.
	if targetFile.BytesCompleted() >= targetFile.Length() && fileExists(fullPath) {
		switch ext {
		case ".cbz", ".zip":
			arc, openErr := archive.OpenLocalZIP(fullPath)
			if openErr == nil {
				return arc, m.snapshotForFiles(ctx, t, targetFile), nil
			}
		case ".cbr", ".rar":
			arc, openErr := archive.OpenRAR(fullPath)
			if openErr == nil {
				return arc, m.snapshotForFiles(ctx, t, targetFile), nil
			}
		}
	}

	if ext == ".cbr" || ext == ".rar" {
		targetFile.SetPriority(torrent.PiecePriorityHigh)
		if err := waitForFileComplete(ctx, targetFile); err != nil {
			return nil, m.snapshotForFiles(ctx, t, targetFile), ErrTransferInProgress
		}
		arc, err := archive.OpenRAR(fullPath)
		if err != nil {
			return nil, m.snapshotForFiles(ctx, t, targetFile), err
		}
		return arc, m.snapshotForFiles(ctx, t, targetFile), nil
	}

	// Default streaming path for .cbz/.zip: prioritize tail pieces (ZIP CD) + first piece, then open ReaderAt.
	ra := newTorrentFileReaderAt(ctx, t, targetFile)
	arc, err := archive.OpenZIPReaderAt(ra, targetFile.Length(), ra)
	if err != nil {
		_ = ra.Close()
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return nil, m.snapshotForFiles(ctx, t, targetFile), ErrTransferInProgress
		}
		return nil, m.snapshotForFiles(ctx, t, targetFile), ErrTransferInProgress
	}
	// Detach from the short grace-window context so subsequent page reads use request contexts/live stream.
	ra.SetContext(context.Background())
	return arc, m.snapshotForFiles(ctx, t, targetFile), nil
}

func (m *Manager) openLooseDirFromTorrent(
	ctx context.Context,
	t *torrent.Torrent,
	hash, tier, torrentRoot, dirPrefix string,
) (archive.PageArchive, TransferStatus, error) {
	selected, indices := matchingLooseDirFiles(t, dirPrefix)
	if len(selected) == 0 {
		return nil, m.snapshotForTorrent(ctx, t), fmt.Errorf("no image files found under %q", dirPrefix)
	}
	allDone := true
	for i, f := range selected {
		f.SetPriority(torrent.PiecePriorityNormal)
		if i < 2 {
			f.SetPriority(torrent.PiecePriorityHigh)
		}
		if f.BytesCompleted() < f.Length() {
			allDone = false
		}
	}
	for _, idx := range indices {
		m.recordSelectedFile(ctx, t, hash, tier, torrentRoot, idx)
	}

	if allDone {
		_, baseDir := m.resolveTorrentStorage(ctx, hash)
		dirOnDisk := filepath.Join(baseDir, filepath.FromSlash(selected[0].Path()))
		dirOnDisk = filepath.Dir(dirOnDisk)
		if arc, err := archive.OpenDir(dirOnDisk); err == nil {
			return arc, m.snapshotForFiles(ctx, t, selected...), nil
		}
	}

	// Ensure at least the first image is ready within the grace window, otherwise return status placeholder.
	if err := waitForFileComplete(ctx, selected[0]); err != nil {
		return nil, m.snapshotForFiles(ctx, t, selected...), ErrTransferInProgress
	}
	arc, err := newTorrentDirArchive(selected)
	if err != nil {
		return nil, m.snapshotForFiles(ctx, t, selected...), err
	}
	return arc, m.snapshotForFiles(ctx, t, selected...), nil
}

func (m *Manager) addOrGetTorrent(ctx context.Context, infoHash, magnet string, rawMetainfo []byte) (*torrent.Torrent, error) {
	tier, baseDir := m.resolveTorrentStorage(ctx, infoHash)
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
			magnet = nyaa.BuildMagnet(infoHash, infoHash)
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
	if isNew {
		// Wait briefly if Info is already available (from rawMetainfo) to zero out unselected file priorities.
		select {
		case <-t.GotInfo():
			for _, f := range t.Files() {
				f.SetPriority(torrent.PiecePriorityNone)
			}
		default:
		}
	}

	_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     infoHash,
		State:        "active",
		StorageTier:  tier,
		StoragePath:  filepath.Join(baseDir, t.Name()),
		LastAccessed: time.Now().UTC().Unix(),
	})
	return t, nil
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

func (m *Manager) recordSelectedFile(ctx context.Context, t *torrent.Torrent, hash, tier, storagePath string, fileIndex int) {
	rec, _ := m.store.GetP2PTorrent(ctx, hash)
	var selected []int
	pinned := false
	external := false
	if rec != nil {
		selected = rec.SelectedFiles
		pinned = rec.Pinned
		external = rec.External
	}
	found := false
	for _, idx := range selected {
		if idx == fileIndex {
			found = true
			break
		}
	}
	if !found {
		selected = append(selected, fileIndex)
	}
	state := "downloading"
	if t.BytesMissing() == 0 {
		state = "seeding"
	}
	_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      hash,
		State:         state,
		StorageTier:   tier,
		StoragePath:   storagePath,
		External:      external,
		SelectedFiles: selected,
		BytesDone:     t.BytesCompleted(),
		Pinned:        pinned,
		LastAccessed:  time.Now().UTC().Unix(),
	})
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

// SyncAndEnforcePolicies updates P2P metrics in SQLite, stops torrents past seeding limits, and evicts LRU cache entries.
func (m *Manager) SyncAndEnforcePolicies(ctx context.Context) {
	now := time.Now().UTC()
	for _, t := range m.client.Torrents() {
		hash := t.InfoHash().HexString()
		rec, _ := m.store.GetP2PTorrent(ctx, hash)
		tier := m.cfg.ActiveStorageTier()
		pinned := false
		external := false
		var selected []int
		var completedAt int64
		var storagePath string
		if rec != nil {
			tier = rec.StorageTier
			pinned = rec.Pinned
			external = rec.External
			selected = rec.SelectedFiles
			completedAt = rec.CompletedAt
			storagePath = rec.StoragePath
		}
		if storagePath == "" {
			storagePath = filepath.Join(m.cfg.ActiveTorrentDir(), t.Name())
		}

		stats := t.Stats()
		bytesDone := t.BytesCompleted()
		bytesUp := stats.BytesWrittenData.Int64()
		state := "downloading"
		if t.BytesMissing() == 0 && t.Length() > 0 {
			state = "seeding"
			if completedAt == 0 {
				completedAt = now.Unix()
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
	if rec != nil && rec.External {
		return catalog.LocalReleaseState{
			Availability: catalog.AvailLocal,
			StorageTier:  tier,
			Progress:     1,
		}
	}

	if m.client != nil {
		for _, t := range m.client.Torrents() {
			if !strings.EqualFold(t.InfoHash().HexString(), hash) {
				continue
			}
			select {
			case <-t.GotInfo():
			default:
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
			if isReleaseActive(targetFiles, fileIndex, rec) {
				return catalog.LocalReleaseState{
					Availability: catalog.AvailDownloading,
					StorageTier:  tier,
					Progress:     prog,
				}
			}
			return catalog.LocalReleaseState{}
		}
	}

	if rec != nil && (rec.State == "seeding" || rec.State == "completed") {
		return catalog.LocalReleaseState{
			Availability: catalog.AvailLocal,
			StorageTier:  tier,
			Progress:     1,
		}
	}
	return catalog.LocalReleaseState{}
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
		live[t.InfoHash().HexString()] = t
	}

	out := make([]TransferStatus, 0, len(recs))
	for _, r := range recs {
		if t, ok := live[r.InfoHash]; ok {
			st := m.snapshotForTorrent(ctx, t)
			st.StorageTier = r.StorageTier
			st.StoragePath = r.StoragePath
			st.External = r.External
			st.Pinned = r.Pinned
			st.LastAccessedAt = r.LastAccessed
			out = append(out, st)
			continue
		}
		var prog float64
		if r.State == "completed" || r.State == "seeding" {
			prog = 1
		}
		out = append(out, TransferStatus{
			InfoHash:       r.InfoHash,
			Name:           filepath.Base(r.StoragePath),
			State:          r.State,
			StorageTier:    r.StorageTier,
			StoragePath:    r.StoragePath,
			External:       r.External,
			Pinned:         r.Pinned,
			Progress:       prog,
			BytesDone:      r.BytesDone,
			BytesUploaded:  r.BytesUploaded,
			LastAccessedAt: r.LastAccessed,
		})
	}
	return out, nil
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
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), infoHash) {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
			break
		}
	}
	if rec, err := m.store.GetP2PTorrent(ctx, infoHash); err == nil && rec != nil {
		rec.State = "paused"
		return m.store.UpsertP2PTorrent(ctx, *rec)
	}
	return nil
}

// ResumeTorrent resumes data transfers for infoHash in the active BitTorrent client.
func (m *Manager) ResumeTorrent(ctx context.Context, infoHash string) error {
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), infoHash) {
			t.AllowDataDownload()
			t.AllowDataUpload()
			break
		}
	}
	if rec, err := m.store.GetP2PTorrent(ctx, infoHash); err == nil && rec != nil {
		rec.State = "downloading"
		return m.store.UpsertP2PTorrent(ctx, *rec)
	}
	return nil
}

// RemoveTorrent drops a torrent from the BitTorrent client and store; permanent/external files are never deleted automatically.
func (m *Manager) RemoveTorrent(ctx context.Context, infoHash string, deleteCacheFiles bool) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	for _, t := range m.client.Torrents() {
		if strings.EqualFold(t.InfoHash().HexString(), hash) {
			t.Drop()
			break
		}
	}
	rec, _ := m.store.GetP2PTorrent(ctx, hash)
	if deleteCacheFiles && rec != nil && rec.StorageTier == config.StorageTierCache && rec.StoragePath != "" {
		// Guard against deleting the base cache root itself.
		cleanPath := filepath.Clean(rec.StoragePath)
		cleanRoot := filepath.Clean(m.cfg.TorrentDir)
		if cleanPath != cleanRoot && strings.HasPrefix(cleanPath, cleanRoot+string(filepath.Separator)) {
			_ = os.RemoveAll(cleanPath)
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
	hash := t.InfoHash().HexString()
	stats := t.Stats()
	done := t.BytesCompleted()
	total := t.Length()
	up := stats.BytesWrittenData.Int64()

	var prog float64
	if total > 0 {
		prog = float64(done) / float64(total)
	}
	state := "downloading"
	if total > 0 && t.BytesMissing() == 0 {
		state = "seeding"
	}

	now := time.Now()
	m.mu.Lock()
	prev, ok := m.samples[hash]
	downBps := prev.downBps
	upBps := prev.upBps
	if !ok {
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
	return TransferStatus{
		InfoHash:        hash,
		Name:            t.Name(),
		State:           state,
		StorageTier:     tier,
		StoragePath:     filepath.Join(baseDir, t.Name()),
		Progress:        prog,
		BytesDone:       done,
		TotalBytes:      total,
		BytesUploaded:   up,
		DownloadRateBps: downBps,
		UploadRateBps:   upBps,
		Peers:           stats.ActivePeers,
		Seeders:         stats.ConnectedSeeders,
	}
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
