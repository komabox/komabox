// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package transfer coordinates policy-aware local downloads across Debrid HTTPS writers and the P2P swarm,
// enforcing single-writer exclusivity per infoHash and unified availability/status reporting.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

var logger = logging.Module("transfer")

const defaultDebridPollInterval = 5 * time.Second

// Status is the live or persisted transfer status returned for dashboard and placeholder views.
type Status = p2p.TransferStatus

// StartRequest describes a policy-aware local download or selection update into TorrentDir.
type StartRequest struct {
	InfoHash         string
	FallbackTitle    string
	FileIndices      []int
	DirPrefix        string
	AllFiles         bool
	ReplaceSelection bool
	Pinned           bool
}

// Manager is the single owner of policy-aware local download orchestration, metainfo hydration,
// Debrid-to-local HTTPS download jobs, and per-infoHash writer exclusivity over the P2P swarm.
type Manager struct {
	cfgMu sync.RWMutex
	cfg   config.Config

	store        *store.Store
	storage      *storage.Manager
	debrid       *debrid.Manager
	p2p          *p2p.Manager
	nyaa         *nyaa.Client
	downloadHTTP *http.Client
	pollInterval time.Duration

	mu         sync.Mutex
	debridJobs map[string]*debridDownloadJob
}

// NewManager constructs a transfer Manager.
func NewManager(
	cfg config.Config,
	st *store.Store,
	storageMgr *storage.Manager,
	deb *debrid.Manager,
	p2pMgr *p2p.Manager,
	nyaaClient *nyaa.Client,
	httpClient *http.Client,
) *Manager {
	if storageMgr == nil {
		storageMgr = storage.NewManager(cfg, st)
	}
	downloadHTTP := &http.Client{Timeout: 0}
	if httpClient != nil {
		// Full file downloads must not inherit short API request timeouts.
		downloadHTTP = &http.Client{
			Transport:     httpClient.Transport,
			CheckRedirect: httpClient.CheckRedirect,
			Jar:           httpClient.Jar,
		}
	}
	return &Manager{
		cfg:          cfg,
		store:        st,
		storage:      storageMgr,
		debrid:       deb,
		p2p:          p2pMgr,
		nyaa:         nyaaClient,
		downloadHTTP: downloadHTTP,
		pollInterval: defaultDebridPollInterval,
		debridJobs:   make(map[string]*debridDownloadJob),
	}
}

// UpdateConfig refreshes the transfer manager's runtime config and propagates it to storage and P2P.
func (m *Manager) UpdateConfig(cfg config.Config) {
	if m == nil {
		return
	}
	m.cfgMu.Lock()
	m.cfg = cfg
	m.cfgMu.Unlock()
	if m.storage != nil {
		m.storage.UpdateConfig(cfg)
	}
	if m.p2p != nil {
		m.p2p.UpdateConfig(cfg)
	}
}

func (m *Manager) getConfig() config.Config {
	m.cfgMu.RLock()
	defer m.cfgMu.RUnlock()
	return m.cfg
}

// Close cancels all active Debrid-to-local download jobs and waits for them to exit.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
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
		done := job.done
		job.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
	}
	return nil
}

// Start is the single source of truth for starting, resuming, or updating file selections
// on local downloads, routing to Debrid HTTPS or P2P strictly by the server's active uncached policy.
func (m *Manager) Start(ctx context.Context, req StartRequest) (string, p2p.TransferStatus, error) {
	if m == nil || m.p2p == nil {
		return "", p2p.TransferStatus{}, errors.New("p2p engine unavailable")
	}
	infoHash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if !nyaa.IsValidInfoHash(infoHash) {
		return "", p2p.TransferStatus{}, errors.New("valid 40-char hex infoHash is required")
	}

	torrentTitle, rawMetainfo, files := m.hydrateMetainfo(ctx, infoHash)
	if torrentTitle == "" {
		torrentTitle = req.FallbackTitle
	}
	if torrentTitle == "" {
		torrentTitle = infoHash
	}

	magnet := nyaa.BuildMagnet(infoHash, torrentTitle)
	cfg := m.getConfig()
	policy := cfg.EffectiveUncachedPolicy()

	// Follow server policy: use Debrid directly when enabled and cached (or when policy is debrid).
	if m.debrid != nil && m.debrid.Enabled() {
		cachedMap, checkErr := m.debrid.CheckCached(ctx, []string{infoHash})
		isCached := checkErr == nil && cachedMap[infoHash]
		allowUncached := policy == config.UncachedPolicyDebrid
		canUseDebrid := (isCached || allowUncached || m.debrid.HasProbeProvider()) && (len(files) > 0 || len(rawMetainfo) > 0)

		if canUseDebrid && !isCached && !allowUncached && m.debrid.HasProbeProvider() {
			probePath := selectProbePath(files, req.FileIndices)
			outcome := m.debrid.Resolve(ctx, debrid.ResolveRequest{
				Magnet:              magnet,
				InfoHash:            infoHash,
				FilePath:            probePath,
				Policy:              policy,
				DeleteUncachedProbe: cfg.DeleteUncachedProbe,
			})
			if outcome.Err != nil {
				if !errors.Is(outcome.Err, debrid.ErrNotCached) {
					logger.WarnContext(ctx, "debrid probe failed before local download", "infoHash", infoHash, "err", outcome.Err)
				}
				canUseDebrid = false
			} else if !outcome.Attempted || !outcome.Result.Ready {
				canUseDebrid = false
			}
		}

		if canUseDebrid {
			st, err := m.startDebridDownload(ctx, debridDownloadParams{
				InfoHash:         infoHash,
				Title:            torrentTitle,
				Magnet:           magnet,
				RawMetainfo:      rawMetainfo,
				Files:            files,
				TargetIndices:    req.FileIndices,
				DirPrefix:        req.DirPrefix,
				AllFiles:         req.AllFiles,
				ReplaceSelection: req.ReplaceSelection,
				AllowUncached:    allowUncached,
				Pinned:           req.Pinned,
				Provider:         m.debrid.ProviderName(),
			})
			if err != nil {
				return "", p2p.TransferStatus{}, err
			}
			return "debrid", st, nil
		}
	} else if policy == config.UncachedPolicyDebrid {
		return "", p2p.TransferStatus{}, errors.New("debrid-only policy selected but no debrid provider is configured")
	}

	if policy == config.UncachedPolicyHide {
		return "", p2p.TransferStatus{}, errors.New("torrent is uncached and server policy is set to hide")
	}
	if cfg.P2PDisabled {
		return "", p2p.TransferStatus{}, errors.New("p2p downloading is disabled (KOMABOX_P2P_DISABLED=true)")
	}

	// Mutual exclusion: ensure no Debrid HTTPS job is writing to this torrent concurrently.
	m.cancelDebridJobAndWait(infoHash, false, true)

	st, err := m.p2p.StartP2PDownload(ctx, p2p.P2PDownloadRequest{
		InfoHash:         infoHash,
		Magnet:           magnet,
		RawMetainfo:      rawMetainfo,
		FileIndices:      req.FileIndices,
		DirPrefix:        req.DirPrefix,
		AllFiles:         req.AllFiles,
		ReplaceSelection: req.ReplaceSelection,
		Pinned:           req.Pinned,
	})
	if err != nil {
		return "", p2p.TransferStatus{}, err
	}
	return "p2p", st, nil
}

// Resume restarts a paused or incomplete local torrent strictly following the active server policy.
func (m *Manager) Resume(ctx context.Context, infoHash string) (string, p2p.TransferStatus, error) {
	if m == nil || m.p2p == nil {
		return "", p2p.TransferStatus{}, errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if m.store != nil {
		if rec, err := m.store.GetP2PTorrent(ctx, hash); err == nil && rec != nil {
			return m.Start(ctx, StartRequest{
				InfoHash:         hash,
				FileIndices:      rec.SelectedFiles,
				AllFiles:         len(rec.SelectedFiles) == 0,
				ReplaceSelection: len(rec.SelectedFiles) > 0,
				Pinned:           rec.Pinned,
			})
		}
	}
	if err := m.p2p.ResumeTorrent(ctx, hash); err != nil {
		return "", p2p.TransferStatus{}, err
	}
	return "p2p", p2p.TransferStatus{InfoHash: hash}, nil
}

// SetSelectedFiles updates selected files for a tracked torrent under the active server policy.
// An empty slice pauses the torrent and clears selected files.
func (m *Manager) SetSelectedFiles(ctx context.Context, infoHash string, selectedFiles []int) (string, p2p.TransferStatus, error) {
	if m == nil || m.p2p == nil {
		return "", p2p.TransferStatus{}, errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if m.store != nil {
		rec, err := m.store.GetP2PTorrent(ctx, hash)
		if err != nil || rec == nil {
			return "", p2p.TransferStatus{}, fmt.Errorf("torrent %s not found", hash)
		}
		if len(selectedFiles) == 0 {
			_ = m.Pause(ctx, hash)
			if err := m.p2p.SetSelectedFiles(ctx, hash, []int{}); err != nil {
				return "", p2p.TransferStatus{}, err
			}
			return "", p2p.TransferStatus{InfoHash: hash, SelectedFiles: []int{}}, nil
		}
		return m.Start(ctx, StartRequest{
			InfoHash:         hash,
			FileIndices:      selectedFiles,
			ReplaceSelection: true,
			Pinned:           rec.Pinned,
		})
	}
	if err := m.p2p.SetSelectedFiles(ctx, hash, selectedFiles); err != nil {
		return "", p2p.TransferStatus{}, err
	}
	return "p2p", p2p.TransferStatus{InfoHash: hash, SelectedFiles: selectedFiles}, nil
}

// Pause halts any active Debrid HTTPS download or P2P swarm transfer for infoHash.
func (m *Manager) Pause(ctx context.Context, infoHash string) error {
	if m == nil || m.p2p == nil {
		return errors.New("p2p engine unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	foundDebrid := m.cancelDebridJob(hash, true, false)
	if err := m.p2p.PauseTorrent(ctx, hash); err != nil {
		if foundDebrid {
			return nil
		}
		return err
	}
	return nil
}

// Remove stops any active Debrid HTTPS download or P2P swarm handle and deletes the tracked record
// (and files inside TorrentDir when deleteFiles is true).
func (m *Manager) Remove(ctx context.Context, infoHash string, deleteFiles bool) error {
	if m == nil || m.storage == nil {
		return errors.New("storage manager unavailable")
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	var liveName string
	if m.p2p != nil {
		liveName = m.p2p.LiveTorrentName(hash)
	}
	m.StopTransfer(hash)
	return m.storage.RemoveTorrentWithFallbackName(ctx, hash, deleteFiles, liveName)
}

// StopDebridJob cancels and waits for any active Debrid HTTPS download for infoHash.
// Used before starting a P2P stream fallback so P2P never races a Debrid writer on the same path.
func (m *Manager) StopDebridJob(infoHash string) bool {
	if m == nil {
		return false
	}
	return m.cancelDebridJobAndWait(strings.ToLower(strings.TrimSpace(infoHash)), false, true)
}

// StopTransfer halts any active Debrid HTTPS job and drops any live P2P swarm handle for infoHash.
func (m *Manager) StopTransfer(infoHash string) {
	if m == nil {
		return
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	m.cancelDebridJobAndWait(hash, false, true)
	if m.p2p != nil {
		m.p2p.StopLiveTorrent(hash)
	}
}

// HasActiveReaders reports whether a streaming reader currently holds a lease on infoHash.
func (m *Manager) HasActiveReaders(infoHash string) bool {
	if m == nil || m.p2p == nil {
		return false
	}
	return m.p2p.HasActiveReaders(infoHash)
}

// LiveFileProgress implements storage.TransferController for P2P swarm piece completion inspection.
func (m *Manager) LiveFileProgress(infoHash string, fileIndex int) (int64, int64, bool) {
	if m == nil || m.p2p == nil {
		return 0, 0, false
	}
	return m.p2p.LiveFileProgress(infoHash, fileIndex)
}

// SyncSelectedFiles implements storage.TransferController to align live P2P priorities after cleanup.
func (m *Manager) SyncSelectedFiles(infoHash string, selectedFiles []int) {
	if m == nil || m.p2p == nil {
		return
	}
	m.p2p.SyncSelectedFiles(infoHash, selectedFiles)
}

// VerifyAdoptedTorrent implements storage.TransferController to verify adopted .torrent payloads.
func (m *Manager) VerifyAdoptedTorrent(ctx context.Context, infoHash string, rawMetainfo []byte) (int64, bool) {
	if m == nil || m.p2p == nil {
		return 0, false
	}
	return m.p2p.VerifyAdoptedTorrent(ctx, infoHash, rawMetainfo)
}

// NotifyMaintenance implements storage.TransferController to wake the P2P maintenance loop.
func (m *Manager) NotifyMaintenance() {
	if m == nil || m.p2p == nil {
		return
	}
	m.p2p.NotifyMaintenance()
}

// ListStatus returns TransferStatus for all tracked torrents, overlaying live Debrid HTTPS job progress.
func (m *Manager) ListStatus(ctx context.Context) ([]p2p.TransferStatus, error) {
	if m == nil || m.p2p == nil {
		return nil, nil
	}
	statuses, err := m.p2p.ListStatus(ctx)
	if err != nil {
		return nil, err
	}
	for i := range statuses {
		hash := strings.ToLower(strings.TrimSpace(statuses[i].InfoHash))
		if job := m.getDebridJob(hash); job != nil {
			statuses[i] = job.snapshot(statuses[i].SelectedFiles, statuses[i].LastAccessedAt)
		}
	}
	return statuses, nil
}

// ListTorrentFiles returns stored or live file metadata for infoHash.
func (m *Manager) ListTorrentFiles(ctx context.Context, infoHash string) []store.TorrentFileRecord {
	if m == nil || m.p2p == nil {
		return nil
	}
	return m.p2p.ListTorrentFiles(ctx, infoHash)
}

// CheckReleaseAvailability implements catalog.LocalChecker across active Debrid HTTPS downloads,
// active P2P swarm transfers, and completed local files on disk.
func (m *Manager) CheckReleaseAvailability(ctx context.Context, infoHash string, fileIndex int, dirPrefix string) catalog.LocalReleaseState {
	if m == nil {
		return catalog.LocalReleaseState{}
	}
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return catalog.LocalReleaseState{}
	}
	if job := m.getDebridJob(hash); job != nil {
		rootName := filepath.Base(filepath.Clean(job.storagePath))
		if st, ok := job.fileAvailability(fileIndex, dirPrefix, rootName); ok {
			return st
		}
	}
	if m.p2p == nil {
		return catalog.LocalReleaseState{}
	}
	return m.p2p.CheckReleaseAvailability(ctx, hash, fileIndex, dirPrefix)
}

func (m *Manager) hydrateMetainfo(ctx context.Context, infoHash string) (string, []byte, []store.TorrentFileRecord) {
	var (
		torrentTitle string
		rawMetainfo  []byte
		files        []store.TorrentFileRecord
	)
	if m.store == nil {
		return "", nil, nil
	}
	if meta, err := m.store.GetTorrentByInfoHash(ctx, infoHash); err == nil && meta != nil {
		torrentTitle = meta.Title
		rawMetainfo = meta.RawMetainfo
		if len(rawMetainfo) == 0 && meta.NyaaID > 0 && m.nyaa != nil {
			torrentURL := fmt.Sprintf("/download/%d.torrent", meta.NyaaID)
			if mi, raw, dlErr := m.nyaa.FetchMetainfo(ctx, torrentURL); dlErr == nil && len(raw) > 0 {
				rawMetainfo = raw
				_ = m.store.SaveTorrentMetainfo(ctx, infoHash, raw)
				if mi != nil && len(mi.Files) > 0 {
					recs := make([]store.TorrentFileRecord, 0, len(mi.Files))
					for _, f := range mi.Files {
						recs = append(recs, store.TorrentFileRecord{
							InfoHash:         infoHash,
							FileIndex:        f.Index,
							Path:             f.Path,
							Size:             f.Size,
							ParsedVolume:     f.Meta.Volume,
							ParsedChapter:    f.Meta.Chapter,
							GroupName:        f.Meta.Group,
							NormalizedSeries: f.Meta.NormalizedTitle,
							IsArchive:        f.IsArchive,
						})
					}
					_ = m.store.ReplaceTorrentFiles(ctx, infoHash, recs)
					files = recs
				}
			}
		}
	}
	if len(files) == 0 {
		files, _ = m.store.GetTorrentFiles(ctx, infoHash)
	}
	return torrentTitle, rawMetainfo, files
}

func selectProbePath(files []store.TorrentFileRecord, fileIndices []int) string {
	if len(files) == 0 {
		return ""
	}
	probePath := files[0].Path
	if len(fileIndices) > 0 {
		for _, f := range files {
			if f.FileIndex == fileIndices[0] {
				return f.Path
			}
		}
	}
	return probePath
}
