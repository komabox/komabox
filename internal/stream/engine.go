// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package stream coordinates Debrid, P2P, archive streaming, grace-window timeouts, and PNG placeholders.
package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/komabox/komabox/internal/archive"
	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/placeholder"
	"github.com/komabox/komabox/internal/store"
)

var logger = logging.Module("stream")

const (
	defaultGraceWindow   = 6 * time.Second
	placeholderPageCount = 100
)

// PageInfo describes one streamable page in a release.
type PageInfo struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

// PagesResult describes either resolved archive pages or an active download placeholder.
type PagesResult struct {
	ReleaseToken  string     `json:"releaseToken"`
	Ready         bool       `json:"ready"`
	IsPlaceholder bool       `json:"isPlaceholder"`
	PageCount     int        `json:"pageCount"`
	Pages         []PageInfo `json:"pages"`
	Provider      string     `json:"provider,omitempty"`
	State         string     `json:"state,omitempty"`
	Progress      float64    `json:"progress,omitempty"`
	SpeedBps      int64      `json:"speedBps,omitempty"`
	Peers         int        `json:"peers,omitempty"`
	Seeders       int        `json:"seeders,omitempty"`
}

// Engine resolves release tokens across local storage, Debrid, and P2P.
type Engine struct {
	mu          sync.RWMutex
	cfg         config.Config
	store       *store.Store
	debrid      *debrid.Manager
	p2p         *p2p.Manager
	archives    *archive.Cache
	http        *http.Client
	graceWindow time.Duration
	nonceSeq    atomic.Uint64
}

// UpdateConfig refreshes the stream engine's active runtime configuration.
func (e *Engine) UpdateConfig(cfg config.Config) {
	e.mu.Lock()
	e.cfg = cfg
	e.mu.Unlock()
}

func (e *Engine) getConfig() config.Config {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.cfg
}

// NewEngine constructs a streaming Engine.
func NewEngine(
	cfg config.Config,
	st *store.Store,
	deb *debrid.Manager,
	p2pMgr *p2p.Manager,
	httpClient *http.Client,
) *Engine {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	return &Engine{
		cfg:         cfg,
		store:       st,
		debrid:      deb,
		p2p:         p2pMgr,
		archives:    archive.NewCache(32),
		http:        httpClient,
		graceWindow: defaultGraceWindow,
	}
}

// Close releases cached archive handles.
func (e *Engine) Close() {
	if e.archives != nil {
		e.archives.CloseAll()
	}
}

// GetPages resolves a release token and returns either page metadata or placeholder info.
func (e *Engine) GetPages(ctx context.Context, releaseToken, uncachedOverride string) (PagesResult, error) {
	res, err := e.resolveArchive(ctx, releaseToken, uncachedOverride, true)
	if err != nil {
		return PagesResult{}, err
	}
	if res.arc == nil {
		placeholderToken := res.canonicalToken
		noncePayload := res.payload
		noncePayload.Nonce = fmt.Sprintf("%x-%x", time.Now().UnixNano(), e.nonceSeq.Add(1))
		if tok, encErr := catalog.EncodeReleaseToken(noncePayload); encErr == nil {
			placeholderToken = tok
		}

		pages := make([]PageInfo, placeholderPageCount)
		pages[0] = PageInfo{Index: 0, Name: "status.png"}
		for i := 1; i < len(pages); i++ {
			pages[i] = PageInfo{Index: i, Name: "blank.png"}
		}
		return PagesResult{
			ReleaseToken:  placeholderToken,
			Ready:         false,
			IsPlaceholder: true,
			PageCount:     placeholderPageCount,
			Pages:         pages,
			Provider:      res.status.Provider,
			State:         res.status.State,
			Progress:      res.status.Progress,
			SpeedBps:      res.status.SpeedBps,
			Peers:         res.status.Peers,
			Seeders:       res.status.Seeders,
		}, nil
	}

	count := res.arc.PageCount()
	pages := make([]PageInfo, 0, count)
	for i := 0; i < count; i++ {
		name, _ := res.arc.PageName(i)
		pages = append(pages, PageInfo{Index: i, Name: name})
	}
	return PagesResult{
		ReleaseToken: res.canonicalToken,
		Ready:        true,
		PageCount:    count,
		Pages:        pages,
	}, nil
}

// OpenPage streams raw image bytes for pageIndex, or a dynamic PNG placeholder if still downloading.
// Requests using a nonce-tagged placeholder token never block for the full grace window and never serve
// real manga pages, prompting the client to reopen the chapter once ready so the real page count loads.
// The boolean return value is true when the returned stream is a placeholder image.
func (e *Engine) OpenPage(ctx context.Context, releaseToken string, pageIndex int, uncachedOverride string) (io.ReadCloser, string, string, bool, error) {
	payload, err := catalog.DecodeReleaseToken(releaseToken)
	if err != nil {
		return nil, "", "", false, err
	}
	if payload.Nonce != "" {
		if pageIndex < 0 || pageIndex >= placeholderPageCount {
			return nil, "", "", false, fmt.Errorf("page index %d out of range [0, %d)", pageIndex, placeholderPageCount)
		}
		if pageIndex > 0 {
			return openBlankPNG()
		}
		res, resErr := e.resolveArchive(ctx, releaseToken, uncachedOverride, true)
		if resErr != nil {
			return nil, "", "", false, resErr
		}
		if res.arc != nil {
			return openStatusPNG(placeholder.Status{
				Provider: res.provider,
				Title:    res.displayTitle,
				State:    "Ready",
				Progress: 1.0,
				Detail:   fmt.Sprintf("%d pages ready - close and reopen chapter to read", res.arc.PageCount()),
			})
		}
		return openStatusPNG(res.status)
	}

	res, err := e.resolveArchive(ctx, releaseToken, uncachedOverride, false)
	if err != nil {
		return nil, "", "", false, err
	}
	if res.arc == nil {
		if pageIndex < 0 || pageIndex >= placeholderPageCount {
			return nil, "", "", false, fmt.Errorf("page index %d out of range [0, %d)", pageIndex, placeholderPageCount)
		}
		if pageIndex == 0 {
			return openStatusPNG(res.status)
		}
		return openBlankPNG()
	}
	rc, name, ct, err := res.arc.OpenPage(ctx, pageIndex)
	if err != nil {
		return nil, "", "", false, err
	}
	return rc, name, ct, false, nil
}

func openStatusPNG(st placeholder.Status) (io.ReadCloser, string, string, bool, error) {
	pngBytes, err := placeholder.RenderStatusPNG(st)
	if err != nil {
		return nil, "", "", false, err
	}
	return archive.WrapSized(io.NopCloser(bytes.NewReader(pngBytes)), int64(len(pngBytes))), "status.png", "image/png", true, nil
}

func openBlankPNG() (io.ReadCloser, string, string, bool, error) {
	pngBytes, err := placeholder.RenderBlankPNG()
	if err != nil {
		return nil, "", "", false, err
	}
	return archive.WrapSized(io.NopCloser(bytes.NewReader(pngBytes)), int64(len(pngBytes))), "blank.png", "image/png", true, nil
}

type resolvedArchive struct {
	arc            archive.PageArchive
	status         placeholder.Status
	canonicalToken string
	payload        catalog.ReleaseTokenPayload
	hasNonce       bool
	provider       string
	displayTitle   string
}

func (e *Engine) resolveMeta(ctx context.Context, payload catalog.ReleaseTokenPayload) (torrentTitle, displayTitle, filePath string, rawMetainfo []byte) {
	if e.store != nil {
		if rec, _ := e.store.GetTorrentByInfoHash(ctx, payload.InfoHash); rec != nil {
			torrentTitle = rec.Title
			rawMetainfo = rec.RawMetainfo
		}
		if files, _ := e.store.GetTorrentFiles(ctx, payload.InfoHash); payload.FileIndex >= 0 && payload.FileIndex < len(files) {
			filePath = files[payload.FileIndex].Path
		}
	}
	if torrentTitle == "" {
		torrentTitle = payload.Torrent
	}
	displayTitle = torrentTitle
	if filePath != "" {
		displayTitle = path.Base(filePath)
	}
	return torrentTitle, displayTitle, filePath, rawMetainfo
}

func (e *Engine) resolveArchive(ctx context.Context, releaseToken, uncachedOverride string, quickP2PProbe bool) (resolvedArchive, error) {
	payload, err := catalog.DecodeReleaseToken(releaseToken)
	if err != nil {
		return resolvedArchive{}, err
	}
	hasNonce := payload.Nonce != ""
	canonicalToken := releaseToken
	if hasNonce {
		canonicalPayload := payload
		canonicalPayload.Nonce = ""
		if tok, encErr := catalog.EncodeReleaseToken(canonicalPayload); encErr == nil {
			canonicalToken = tok
		}
		payload = canonicalPayload
	}
	if arc, ok := e.archives.Get(canonicalToken); ok {
		if e.p2p != nil && e.p2p.StorageRootMissing(ctx, payload.InfoHash) {
			e.archives.Delete(canonicalToken)
		} else {
			if e.p2p != nil {
				e.p2p.TouchRelease(ctx, payload.InfoHash)
			}
			displayTitle := payload.Torrent
			if hasNonce {
				_, displayTitle, _, _ = e.resolveMeta(ctx, payload)
			}
			return resolvedArchive{
				arc:            arc,
				canonicalToken: canonicalToken,
				payload:        payload,
				hasNonce:       hasNonce,
				displayTitle:   displayTitle,
			}, nil
		}
	}

	cfg := e.getConfig()
	policy := config.ClampUncachedPolicy(cfg.EffectiveUncachedPolicy(), uncachedOverride)

	torrentTitle, displayTitle, filePath, rawMetainfo := e.resolveMeta(ctx, payload)

	graceCtx, cancel := context.WithTimeout(ctx, e.graceWindow)
	defer cancel()

	var p2pRec *store.P2PTorrentRecord
	if e.store != nil {
		p2pRec, _ = e.store.GetP2PTorrent(ctx, payload.InfoHash)
	}

	// 1. Check local storage without mutating P2P state or starting downloads if not already complete on disk.
	if e.p2p != nil && p2pRec != nil && p2pRec.StoragePath != "" {
		if arc, ok := e.p2p.TryOpenLocalRelease(ctx, payload.InfoHash, payload.FileIndex, payload.DirPrefix); ok && arc != nil {
			logger.InfoContext(ctx, "stream resolved from local storage", "title", displayTitle, "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex)
			e.archives.Put(canonicalToken, arc)
			return resolvedArchive{
				arc:            arc,
				canonicalToken: canonicalToken,
				payload:        payload,
				hasNonce:       hasNonce,
				provider:       "Local",
				displayTitle:   displayTitle,
			}, nil
		}
	}

	magnet := nyaa.BuildMagnet(payload.InfoHash, torrentTitle)

	// 2. Try Debrid if configured (skip redundant check on P2P placeholder status refreshes).
	skipDebrid := hasNonce && quickP2PProbe && p2pRec != nil && policy == config.UncachedPolicyP2P
	if !skipDebrid && e.debrid != nil && e.debrid.Enabled() {
		cachedMap, checkErr := e.debrid.CheckCached(graceCtx, []string{payload.InfoHash})
		isCached := checkErr == nil && cachedMap[payload.InfoHash]
		shouldTryDebrid := isCached || e.debrid.HasProbeProvider() || policy == config.UncachedPolicyDebrid
		if shouldTryDebrid {
			probeCtx := graceCtx
			if policy == config.UncachedPolicyP2P && !cfg.DeleteUncachedProbe {
				probeCtx = debrid.WithKeepUncachedProbe(graceCtx)
			}
			res, resErr := e.debrid.ResolveOrQueueFile(probeCtx, magnet, payload.InfoHash, filePath, policy == config.UncachedPolicyDebrid)
			if resErr != nil {
				if errors.Is(resErr, debrid.ErrNotCached) {
					logger.DebugContext(ctx, "release not cached on debrid providers", "title", displayTitle, "infoHash", payload.InfoHash, "policy", policy)
				} else {
					logger.WarnContext(ctx, "debrid stream resolution failed", "title", displayTitle, "provider", e.debrid.ProviderName(), "infoHash", payload.InfoHash, "policy", policy, "err", resErr)
				}
				if policy == config.UncachedPolicyDebrid {
					return resolvedArchive{}, resErr
				}
			}
			if resErr == nil {
				providerName := res.Provider
				if providerName == "" {
					providerName = e.debrid.ProviderName()
				}
				if e.store != nil {
					_ = e.store.RecordDebridDownload(ctx, payload.InfoHash, time.Now().UTC())
				}
				if !res.Ready {
					if policy == config.UncachedPolicyP2P {
						logger.InfoContext(ctx, "probe kept uncached torrent queued on debrid, falling back to p2p", "title", displayTitle, "provider", providerName, "infoHash", payload.InfoHash, "state", res.State, "progress", res.Progress)
					} else {
						logger.InfoContext(ctx, "stream queued on debrid, serving placeholder", "title", displayTitle, "provider", providerName, "infoHash", payload.InfoHash, "state", res.State, "progress", res.Progress)
						return resolvedArchive{
							status: placeholder.Status{
								Provider: providerName,
								Title:    displayTitle,
								State:    res.State,
								Progress: res.Progress,
							},
							canonicalToken: canonicalToken,
							payload:        payload,
							hasNonce:       hasNonce,
							provider:       providerName,
							displayTitle:   displayTitle,
						}, nil
					}
				} else {
					arc, openErr := e.openDebridURL(ctx, payload.InfoHash, filePath, res.URL)
					if openErr != nil {
						logger.WarnContext(ctx, "failed to open debrid archive", "title", displayTitle, "provider", providerName, "infoHash", payload.InfoHash, "err", openErr)
						if policy == config.UncachedPolicyDebrid {
							return resolvedArchive{}, openErr
						}
					} else {
						logger.InfoContext(ctx, "stream resolved via debrid", "title", displayTitle, "provider", providerName, "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex)
						e.archives.Put(canonicalToken, arc)
						return resolvedArchive{
							arc:            arc,
							canonicalToken: canonicalToken,
							payload:        payload,
							hasNonce:       hasNonce,
							provider:       providerName,
							displayTitle:   displayTitle,
						}, nil
					}
				}
			}
		}
	} else if policy == config.UncachedPolicyDebrid {
		return resolvedArchive{}, errors.New("debrid-only policy selected but no debrid provider is configured")
	}

	if policy == config.UncachedPolicyHide {
		return resolvedArchive{}, errors.New("release is uncached and policy is set to hide")
	}

	// 3. P2P selective & piece-prioritized streaming.
	if cfg.P2PDisabled {
		return resolvedArchive{}, errors.New("p2p streaming is disabled (KOMABOX_P2P_DISABLED=true)")
	}
	if e.p2p == nil {
		return resolvedArchive{}, errors.New("p2p engine is not available")
	}
	var (
		arc       archive.PageArchive
		p2pStatus p2p.TransferStatus
	)
	if quickP2PProbe {
		arc, p2pStatus, err = e.p2p.TryOpenRelease(ctx, payload.InfoHash, magnet, rawMetainfo, payload.FileIndex, payload.DirPrefix)
	} else {
		arc, p2pStatus, err = e.p2p.OpenRelease(graceCtx, payload.InfoHash, magnet, rawMetainfo, payload.FileIndex, payload.DirPrefix)
	}
	if err == nil && arc != nil {
		logger.InfoContext(ctx, "stream resolved via p2p", "title", displayTitle, "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex)
		e.archives.Put(canonicalToken, arc)
		return resolvedArchive{
			arc:            arc,
			canonicalToken: canonicalToken,
			payload:        payload,
			hasNonce:       hasNonce,
			provider:       "P2P",
			displayTitle:   displayTitle,
		}, nil
	}
	if errors.Is(err, p2p.ErrTransferInProgress) || errors.Is(graceCtx.Err(), context.DeadlineExceeded) {
		logger.InfoContext(ctx, "p2p transfer in progress, serving placeholder", "title", displayTitle, "infoHash", payload.InfoHash, "state", p2pStatus.State, "progress", p2pStatus.Progress, "peers", p2pStatus.Peers)
		return resolvedArchive{
			status: placeholder.Status{
				Provider: "P2P",
				Title:    displayTitle,
				State:    p2pStatus.State,
				Progress: p2pStatus.Progress,
				SpeedBps: p2pStatus.DownloadRateBps,
				Peers:    p2pStatus.Peers,
				Seeders:  p2pStatus.Seeders,
			},
			canonicalToken: canonicalToken,
			payload:        payload,
			hasNonce:       hasNonce,
			provider:       "P2P",
			displayTitle:   displayTitle,
		}, nil
	}
	logger.WarnContext(ctx, "p2p stream resolution failed", "title", displayTitle, "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex, "err", err)
	return resolvedArchive{}, err
}

func (e *Engine) openDebridURL(ctx context.Context, infoHash, filePath, cdnURL string) (archive.PageArchive, error) {
	normHash := strings.ToLower(strings.TrimSpace(infoHash))
	if !nyaa.IsValidInfoHash(normHash) {
		return nil, errors.New("invalid infoHash")
	}
	ext := strings.ToLower(path.Ext(filePath))
	if ext == ".cbr" || ext == ".rar" {
		baseName := path.Base(strings.ReplaceAll(filePath, "\\", "/"))
		if baseName == "" || baseName == "." || baseName == ".." || baseName == "/" {
			baseName = normHash + ".cbr"
		}
		cacheDir := filepath.Clean(e.getConfig().DebridCacheDir())
		dst := filepath.Clean(filepath.Join(cacheDir, normHash, baseName))
		if dst == cacheDir || !strings.HasPrefix(dst, cacheDir+string(filepath.Separator)) {
			return nil, errors.New("invalid debrid cache destination")
		}
		if _, err := os.Stat(dst); err != nil {
			if dlErr := archive.DownloadToFileWithLimit(ctx, e.http, cdnURL, dst, e.getConfig().DebridCacheLimitBytes); dlErr != nil {
				return nil, fmt.Errorf("download debrid rar archive: %w", dlErr)
			}
			if e.p2p != nil {
				e.p2p.NotifyDebridCacheWrite()
			}
		}
		return archive.OpenRAR(dst)
	}
	// The range reader keeps its context for every later page read, so this must not be
	// tied to the current request's lifetime.
	return archive.OpenRemoteArchive(context.Background(), e.http, cdnURL, path.Base(strings.ReplaceAll(filePath, "\\", "/")))
}
