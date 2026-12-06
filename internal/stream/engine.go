// Package stream coordinates Debrid, P2P, archive streaming, grace-window timeouts, and PNG placeholders.
package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/eridil3/komabox/internal/archive"
	"github.com/eridil3/komabox/internal/catalog"
	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/debrid"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/p2p"
	"github.com/eridil3/komabox/internal/placeholder"
	"github.com/eridil3/komabox/internal/store"
)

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

// Engine resolves release tokens across local/permanent storage, Debrid, and P2P.
type Engine struct {
	mu          sync.RWMutex
	cfg         config.Config
	store       *store.Store
	debrid      *debrid.Manager
	p2p         *p2p.Manager
	archives    *archive.Cache
	http        *http.Client
	graceWindow time.Duration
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

// GetPages resolves a release token within the grace window and returns either page metadata or placeholder info.
func (e *Engine) GetPages(ctx context.Context, releaseToken, uncachedOverride string) (PagesResult, error) {
	arc, status, err := e.resolveArchive(ctx, releaseToken, uncachedOverride)
	if err != nil {
		return PagesResult{}, err
	}
	if arc == nil {
		pages := make([]PageInfo, placeholderPageCount)
		for i := range pages {
			pages[i] = PageInfo{Index: i, Name: "status.png"}
		}
		return PagesResult{
			ReleaseToken:  releaseToken,
			Ready:         false,
			IsPlaceholder: true,
			PageCount:     placeholderPageCount,
			Pages:         pages,
			Provider:      status.Provider,
			State:         status.State,
			Progress:      status.Progress,
			SpeedBps:      status.SpeedBps,
			Peers:         status.Peers,
			Seeders:       status.Seeders,
		}, nil
	}

	count := arc.PageCount()
	pages := make([]PageInfo, 0, count)
	for i := 0; i < count; i++ {
		name, _ := arc.PageName(i)
		pages = append(pages, PageInfo{Index: i, Name: name})
	}
	return PagesResult{
		ReleaseToken: releaseToken,
		Ready:        true,
		PageCount:    count,
		Pages:        pages,
	}, nil
}

// OpenPage streams raw image bytes for pageIndex, or a dynamic PNG placeholder if still downloading.
// The boolean return value is true when the returned stream is a placeholder image.
func (e *Engine) OpenPage(ctx context.Context, releaseToken string, pageIndex int, uncachedOverride string) (io.ReadCloser, string, string, bool, error) {
	arc, status, err := e.resolveArchive(ctx, releaseToken, uncachedOverride)
	if err != nil {
		return nil, "", "", false, err
	}
	if arc == nil {
		pngBytes, renderErr := placeholder.RenderStatusPNG(status)
		if renderErr != nil {
			return nil, "", "", false, renderErr
		}
		return io.NopCloser(bytes.NewReader(pngBytes)), "status.png", "image/png", true, nil
	}
	rc, name, ct, err := arc.OpenPage(ctx, pageIndex)
	if err != nil {
		return nil, "", "", false, err
	}
	return rc, name, ct, false, nil
}

func (e *Engine) resolveArchive(ctx context.Context, releaseToken, uncachedOverride string) (archive.PageArchive, placeholder.Status, error) {
	if arc, ok := e.archives.Get(releaseToken); ok {
		return arc, placeholder.Status{}, nil
	}

	payload, err := catalog.DecodeReleaseToken(releaseToken)
	if err != nil {
		return nil, placeholder.Status{}, err
	}

	cfg := e.getConfig()
	policy := cfg.DefaultUncachedPolicy
	if strings.TrimSpace(uncachedOverride) != "" {
		policy = config.NormalizeUncachedPolicy(uncachedOverride)
	}

	var torrentTitle string
	var rawMetainfo []byte
	var filePath string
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
	displayTitle := torrentTitle
	if filePath != "" {
		displayTitle = path.Base(filePath)
	}

	graceCtx, cancel := context.WithTimeout(ctx, e.graceWindow)
	defer cancel()

	// 1. Check local/permanent storage via P2P manager if already present on disk.
	if e.p2p != nil && e.store != nil {
		if p2pRec, _ := e.store.GetP2PTorrent(ctx, payload.InfoHash); p2pRec != nil && p2pRec.StoragePath != "" {
			if arc, _, openErr := e.p2p.OpenRelease(graceCtx, payload.InfoHash, "", rawMetainfo, payload.FileIndex, payload.DirPrefix); openErr == nil && arc != nil {
				slog.Info("stream resolved from local storage", "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex, "tier", p2pRec.StorageTier)
				e.archives.Put(releaseToken, arc)
				return arc, placeholder.Status{}, nil
			}
		}
	}

	magnet := nyaa.BuildMagnet(payload.InfoHash, torrentTitle)

	// 2. Try Debrid if configured.
	if e.debrid != nil && e.debrid.Enabled() {
		cachedMap, checkErr := e.debrid.CheckCached(graceCtx, []string{payload.InfoHash})
		isCached := checkErr == nil && cachedMap[payload.InfoHash]
		if isCached || policy == config.UncachedPolicyDebrid {
			res, resErr := e.debrid.ResolveOrQueueFile(graceCtx, magnet, payload.InfoHash, filePath, policy == config.UncachedPolicyDebrid)
			if resErr != nil {
				slog.Warn("debrid stream resolution failed", "provider", e.debrid.ProviderName(), "infoHash", payload.InfoHash, "policy", policy, "err", resErr)
				if policy == config.UncachedPolicyDebrid {
					return nil, placeholder.Status{}, resErr
				}
			}
			if resErr == nil {
				if !res.Ready {
					slog.Info("stream queued on debrid, serving placeholder", "provider", e.debrid.ProviderName(), "infoHash", payload.InfoHash, "state", res.State, "progress", res.Progress)
					return nil, placeholder.Status{
						Provider: e.debrid.ProviderName(),
						Title:    displayTitle,
						State:    res.State,
						Progress: res.Progress,
					}, nil
				}
				arc, openErr := e.openDebridURL(ctx, payload.InfoHash, filePath, res.URL)
				if openErr != nil {
					slog.Warn("failed to open debrid archive", "provider", e.debrid.ProviderName(), "infoHash", payload.InfoHash, "err", openErr)
					return nil, placeholder.Status{}, openErr
				}
				slog.Info("stream resolved via debrid", "provider", e.debrid.ProviderName(), "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex)
				e.archives.Put(releaseToken, arc)
				return arc, placeholder.Status{}, nil
			}
		}
	} else if policy == config.UncachedPolicyDebrid {
		return nil, placeholder.Status{}, errors.New("debrid-only policy selected but no debrid provider is configured")
	}

	if policy == config.UncachedPolicyHide {
		return nil, placeholder.Status{}, errors.New("release is uncached and policy is set to hide")
	}

	// 3. P2P selective & piece-prioritized streaming.
	if e.p2p == nil {
		return nil, placeholder.Status{}, errors.New("p2p engine is not available")
	}
	arc, p2pStatus, err := e.p2p.OpenRelease(graceCtx, payload.InfoHash, magnet, rawMetainfo, payload.FileIndex, payload.DirPrefix)
	if err == nil && arc != nil {
		slog.Info("stream resolved via p2p", "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex, "tier", p2pStatus.StorageTier)
		e.archives.Put(releaseToken, arc)
		return arc, placeholder.Status{}, nil
	}
	if errors.Is(err, p2p.ErrTransferInProgress) || errors.Is(graceCtx.Err(), context.DeadlineExceeded) {
		slog.Info("p2p transfer in progress, serving placeholder", "infoHash", payload.InfoHash, "state", p2pStatus.State, "progress", p2pStatus.Progress, "peers", p2pStatus.Peers)
		return nil, placeholder.Status{
			Provider: "P2P",
			Title:    displayTitle,
			State:    p2pStatus.State,
			Progress: p2pStatus.Progress,
			SpeedBps: p2pStatus.DownloadRateBps,
			Peers:    p2pStatus.Peers,
			Seeders:  p2pStatus.Seeders,
		}, nil
	}
	slog.Warn("p2p stream resolution failed", "infoHash", payload.InfoHash, "fileIndex", payload.FileIndex, "err", err)
	return nil, placeholder.Status{}, err
}

func (e *Engine) openDebridURL(ctx context.Context, infoHash, filePath, cdnURL string) (archive.PageArchive, error) {
	ext := strings.ToLower(path.Ext(filePath))
	if ext == ".cbr" || ext == ".rar" {
		baseName := path.Base(filePath)
		if baseName == "" || baseName == "." {
			baseName = infoHash + ".cbr"
		}
		dst := filepath.Join(e.getConfig().TorrentDir, "debrid", infoHash, baseName)
		if _, err := os.Stat(dst); err != nil {
			if dlErr := archive.DownloadToFile(ctx, e.http, cdnURL, dst); dlErr != nil {
				return nil, fmt.Errorf("download debrid rar archive: %w", dlErr)
			}
		}
		return archive.OpenRAR(dst)
	}
	return archive.OpenRemoteZIP(context.Background(), e.http, cdnURL)
}
