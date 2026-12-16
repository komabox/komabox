// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/store"
)

type downloadView struct {
	p2p.TransferStatus
	SeriesID      string                    `json:"seriesId,omitempty"`
	SelectedFiles []int                     `json:"selectedFiles"`
	Files         []store.TorrentFileRecord `json:"files,omitempty"`
}

type debridDownloadView struct {
	debrid.UserTorrent
	SeriesID string `json:"seriesId,omitempty"`
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	stats, err := s.store.GetCacheStats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	usage := p2p.StorageUsage{}
	if s.p2p != nil {
		if measured, usageErr := s.p2p.StorageUsage(r.Context()); usageErr == nil {
			usage = measured
		}
	}
	baseURL := s.resolveBaseURL(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"service":               "komabox",
		"uptimeSec":             int64(time.Since(s.startedAt).Seconds()),
		"cacheDir":              cfg.TorrentDir,
		"storageLimitBytes":     cfg.StorageLimitBytes,
		"debridCacheLimitBytes": cfg.DebridCacheLimitBytes,
		"storage":               usage,
		"debridProvider":        s.debridProviderName(),
		"debridProviders":       s.debridProviderNames(),
		"p2pDisabled":           cfg.P2PDisabled,
		"setupCompleted":        cfg.SetupCompleted,
		"stats":                 stats,
		"serverUrl":             baseURL,
		"repos":                 repoURLs(cfg.RepoDir, baseURL),
	})
}

const publicRepoBaseURL = "https://komabox.github.io/komabox"

// repoIndexFiles maps each client to its repo index file name.
var repoIndexFiles = map[string]string{
	"mihon":        "index.min.json",
	"aidoku":       "index.json",
	"paperback":    "versioning.json",
	"paperback-08": "versioning.json",
}

// repoURLs returns the repository URL for each client. A client uses the
// locally hosted /repo/... URL only when its index file exists in repoDir and
// the base URL is not loopback; otherwise it falls back to the public GitHub
// Pages URL.
func repoURLs(repoDir, baseURL string) map[string]string {
	loopback := isLoopbackURL(baseURL)
	out := make(map[string]string, len(repoIndexFiles))
	for client, file := range repoIndexFiles {
		local := false
		if !loopback && repoDir != "" {
			if st, err := os.Stat(filepath.Join(repoDir, client, file)); err == nil && !st.IsDir() {
				local = true
			}
		}
		if local {
			out[client] = baseURL + "/repo/" + client + "/" + file
		} else {
			out[client] = publicRepoBaseURL + "/" + client + "/" + file
		}
	}
	return out
}

func (s *Server) handleAdminDownloads(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	forceRefresh := strings.EqualFold(r.URL.Query().Get("refresh"), "true")

	var (
		wg          sync.WaitGroup
		p2pViews    []downloadView
		p2pErr      error
		debTorrents []debridDownloadView
		debErr      string
	)

	if s.p2p != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses, err := s.p2p.ListStatus(ctx)
			if err != nil {
				p2pErr = err
				return
			}
			views := make([]downloadView, 0, len(statuses))
			for _, st := range statuses {
				files := s.p2p.ListTorrentFiles(ctx, st.InfoHash)
				seriesID := ""
				if s.catalog != nil {
					seriesID = s.catalog.ResolveSeriesForTorrent(ctx, st.InfoHash, st.Name)
				}
				views = append(views, downloadView{
					TransferStatus: st,
					SeriesID:       seriesID,
					SelectedFiles:  st.SelectedFiles,
					Files:          files,
				})
			}
			p2pViews = views
		}()
	}

	if s.debrid != nil && s.debrid.Enabled() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			initiated, err := s.store.ListDebridDownloadHashes(ctx)
			if err != nil {
				debErr = err.Error()
				return
			}
			if len(initiated) == 0 {
				return
			}
			var items []debrid.UserTorrent
			if forceRefresh {
				items, err = s.debrid.ListUserTorrentsFresh(ctx)
			} else {
				items, err = s.debrid.ListUserTorrents(ctx)
			}
			if err != nil {
				debErr = err.Error()
				return
			}
			for _, item := range items {
				if _, ok := initiated[strings.ToLower(strings.TrimSpace(item.Hash))]; ok {
					seriesID := ""
					if s.catalog != nil {
						seriesID = s.catalog.ResolveSeriesForTorrent(ctx, item.Hash, item.Name)
					}
					debTorrents = append(debTorrents, debridDownloadView{
						UserTorrent: item,
						SeriesID:    seriesID,
					})
				}
			}
		}()
	}

	wg.Wait()
	if p2pErr != nil {
		writeError(w, http.StatusInternalServerError, p2pErr.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"p2p":         p2pViews,
		"debrid":      debTorrents,
		"debridError": debErr,
	})
}

type localDownloadParams struct {
	InfoHash         string
	FallbackTitle    string
	FileIndices      []int
	DirPrefix        string
	AllFiles         bool
	ReplaceSelection bool
	Pinned           bool
}

// startLocalDownloadByPolicy is the single source of truth for starting, resuming, or updating
// file selections on local downloads, routing to Debrid or P2P strictly by the server's uncached policy.
func (s *Server) startLocalDownloadByPolicy(ctx context.Context, params localDownloadParams) (string, p2p.TransferStatus, error) {
	if s.p2p == nil {
		return "", p2p.TransferStatus{}, errors.New("p2p engine unavailable")
	}
	infoHash := strings.ToLower(strings.TrimSpace(params.InfoHash))
	if !nyaa.IsValidInfoHash(infoHash) {
		return "", p2p.TransferStatus{}, errors.New("valid 40-char hex infoHash is required")
	}

	var (
		torrentTitle string
		rawMetainfo  []byte
		files        []store.TorrentFileRecord
	)
	if s.store != nil {
		if meta, err := s.store.GetTorrentByInfoHash(ctx, infoHash); err == nil && meta != nil {
			torrentTitle = meta.Title
			rawMetainfo = meta.RawMetainfo
			if len(rawMetainfo) == 0 && meta.NyaaID > 0 && s.nyaa != nil {
				torrentURL := fmt.Sprintf("/download/%d.torrent", meta.NyaaID)
				if mi, raw, dlErr := s.nyaa.FetchMetainfo(ctx, torrentURL); dlErr == nil && len(raw) > 0 {
					rawMetainfo = raw
					_ = s.store.SaveTorrentMetainfo(ctx, infoHash, raw)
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
						_ = s.store.ReplaceTorrentFiles(ctx, infoHash, recs)
						files = recs
					}
				}
			}
		}
		if len(files) == 0 {
			files, _ = s.store.GetTorrentFiles(ctx, infoHash)
		}
	}
	if torrentTitle == "" {
		torrentTitle = params.FallbackTitle
	}
	if torrentTitle == "" {
		torrentTitle = infoHash
	}

	magnet := nyaa.BuildMagnet(infoHash, torrentTitle)
	policy := s.getConfig().EffectiveUncachedPolicy()

	// Follow server policy: use Debrid directly when enabled and cached (or when policy is debrid).
	if s.debrid != nil && s.debrid.Enabled() {
		cachedMap, checkErr := s.debrid.CheckCached(ctx, []string{infoHash})
		isCached := checkErr == nil && cachedMap[infoHash]
		allowUncached := policy == config.UncachedPolicyDebrid
		canUseDebrid := (isCached || allowUncached || s.debrid.HasProbeProvider()) && (len(files) > 0 || len(rawMetainfo) > 0)

		if canUseDebrid && !isCached && !allowUncached && s.debrid.HasProbeProvider() {
			probePath := ""
			if len(files) > 0 {
				probePath = files[0].Path
				if len(params.FileIndices) > 0 {
					for _, f := range files {
						if f.FileIndex == params.FileIndices[0] {
							probePath = f.Path
							break
						}
					}
				}
			}
			probeCtx := ctx
			if policy == config.UncachedPolicyP2P && !s.getConfig().DeleteUncachedProbe {
				probeCtx = debrid.WithKeepUncachedProbe(ctx)
			}
			probeRes, probeErr := s.debrid.ResolveOrQueueFile(probeCtx, magnet, infoHash, probePath, false)
			if probeErr != nil {
				if !errors.Is(probeErr, debrid.ErrNotCached) {
					adminLogger.WarnContext(ctx, "debrid probe failed before local download", "infoHash", infoHash, "err", probeErr)
				}
				canUseDebrid = false
			} else if !probeRes.Ready {
				if s.store != nil {
					_ = s.store.RecordDebridDownload(context.WithoutCancel(ctx), infoHash, time.Now().UTC())
				}
				canUseDebrid = false
			}
		}

		if canUseDebrid {
			st, err := s.p2p.StartDebridDownload(ctx, p2p.DebridDownloadRequest{
				InfoHash:         infoHash,
				Title:            torrentTitle,
				Magnet:           magnet,
				RawMetainfo:      rawMetainfo,
				Files:            files,
				TargetIndices:    params.FileIndices,
				DirPrefix:        params.DirPrefix,
				AllFiles:         params.AllFiles,
				ReplaceSelection: params.ReplaceSelection,
				AllowUncached:    allowUncached,
				Pinned:           params.Pinned,
				Provider:         s.debrid.ProviderName(),
				HTTPClient:       s.http,
				Resolver: func(dlCtx context.Context, mag, hash, filePath string, allowUnc bool) (p2p.DebridFileResult, error) {
					res, resErr := s.debrid.ResolveOrQueueFile(dlCtx, mag, hash, filePath, allowUnc)
					if resErr != nil {
						return p2p.DebridFileResult{}, resErr
					}
					return p2p.DebridFileResult{
						Provider: res.Provider,
						Ready:    res.Ready,
						URL:      res.URL,
						Progress: res.Progress,
						State:    res.State,
					}, nil
				},
				OnDebridQueued: func(dlCtx context.Context, hash string) {
					if s.store != nil {
						_ = s.store.RecordDebridDownload(context.WithoutCancel(dlCtx), hash, time.Now().UTC())
					}
				},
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
	if s.getConfig().P2PDisabled {
		return "", p2p.TransferStatus{}, errors.New("p2p downloading is disabled (KOMABOX_P2P_DISABLED=true)")
	}

	st, err := s.p2p.StartP2PDownload(ctx, p2p.P2PDownloadRequest{
		InfoHash:         infoHash,
		Magnet:           magnet,
		RawMetainfo:      rawMetainfo,
		FileIndices:      params.FileIndices,
		DirPrefix:        params.DirPrefix,
		AllFiles:         params.AllFiles,
		ReplaceSelection: params.ReplaceSelection,
		Pinned:           params.Pinned,
	})
	if err != nil {
		return "", p2p.TransferStatus{}, err
	}
	return "p2p", st, nil
}

func (s *Server) handleAdminStartDownload(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	var body struct {
		InfoHash     string `json:"infoHash"`
		ReleaseToken string `json:"releaseToken"`
		FileIndices  []int  `json:"fileIndices"`
		DirPrefix    string `json:"dirPrefix"`
		AllFiles     bool   `json:"allFiles"`
		Pinned       *bool  `json:"pinned"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	pinned := true
	if body.Pinned != nil {
		pinned = *body.Pinned
	}

	params := localDownloadParams{
		InfoHash:    strings.ToLower(strings.TrimSpace(body.InfoHash)),
		FileIndices: body.FileIndices,
		DirPrefix:   strings.TrimSpace(body.DirPrefix),
		AllFiles:    body.AllFiles,
		Pinned:      pinned,
	}

	if tok := strings.TrimSpace(body.ReleaseToken); tok != "" {
		payload, err := catalog.DecodeReleaseToken(tok)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid releaseToken: "+err.Error())
			return
		}
		params.InfoHash = strings.ToLower(strings.TrimSpace(payload.InfoHash))
		params.FallbackTitle = payload.Torrent
		if payload.DirPrefix != "" {
			params.DirPrefix = payload.DirPrefix
			params.FileIndices = nil
			params.AllFiles = false
		} else if payload.FileIndex >= 0 {
			params.FileIndices = []int{payload.FileIndex}
			params.DirPrefix = ""
			params.AllFiles = false
		}
	}

	if params.InfoHash == "" {
		writeError(w, http.StatusBadRequest, "infoHash or releaseToken is required")
		return
	}

	source, st, err := s.startLocalDownloadByPolicy(r.Context(), params)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin started local download",
		"infoHash", params.InfoHash,
		"source", source,
		"pinned", pinned,
		"allFiles", params.AllFiles,
		"fileCount", len(params.FileIndices),
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"source":   source,
		"download": st,
	})
}

func (s *Server) handleAdminPause(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	if err := s.p2p.PauseTorrent(r.Context(), r.PathValue("infoHash")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

func (s *Server) handleAdminResume(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	ctx := r.Context()
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("infoHash")))
	if s.store != nil {
		if rec, err := s.store.GetP2PTorrent(ctx, hash); err == nil && rec != nil {
			source, st, dlErr := s.startLocalDownloadByPolicy(ctx, localDownloadParams{
				InfoHash:         hash,
				FileIndices:      rec.SelectedFiles,
				AllFiles:         len(rec.SelectedFiles) == 0,
				ReplaceSelection: len(rec.SelectedFiles) > 0,
				Pinned:           rec.Pinned,
			})
			if dlErr != nil {
				writeError(w, http.StatusBadRequest, dlErr.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"status":   "resumed",
				"source":   source,
				"download": st,
			})
			return
		}
	}
	if err := s.p2p.ResumeTorrent(ctx, hash); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "resumed"})
}

func (s *Server) handleAdminPin(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	var body struct {
		Pinned bool `json:"pinned"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if err := s.p2p.SetPinned(r.Context(), r.PathValue("infoHash"), body.Pinned); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.Pinned {
		bg := context.WithoutCancel(r.Context())
		go func() {
			if err := s.p2p.EnforceStorageLimit(bg); err != nil {
				adminLogger.WarnContext(bg, "failed to enforce storage limit after unpin", "err", err)
			}
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "pinned": body.Pinned})
}

func (s *Server) handleAdminSetFiles(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	var body struct {
		SelectedFiles []int `json:"selectedFiles"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	ctx := r.Context()
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("infoHash")))
	if s.store != nil {
		rec, err := s.store.GetP2PTorrent(ctx, hash)
		if err != nil || rec == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("torrent %s not found", hash))
			return
		}
		if len(body.SelectedFiles) == 0 {
			_ = s.p2p.PauseTorrent(ctx, hash)
			if err := s.p2p.SetSelectedFiles(ctx, hash, []int{}); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "selectedFiles": []int{}})
			return
		}
		source, st, dlErr := s.startLocalDownloadByPolicy(ctx, localDownloadParams{
			InfoHash:         hash,
			FileIndices:      body.SelectedFiles,
			ReplaceSelection: true,
			Pinned:           rec.Pinned,
		})
		if dlErr != nil {
			writeError(w, http.StatusBadRequest, dlErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":        "ok",
			"source":        source,
			"selectedFiles": st.SelectedFiles,
			"download":      st,
		})
		return
	}
	if err := s.p2p.SetSelectedFiles(ctx, hash, body.SelectedFiles); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "selectedFiles": body.SelectedFiles})
}

func (s *Server) handleAdminRemove(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	deleteFiles := strings.EqualFold(r.URL.Query().Get("deleteFiles"), "true")
	if err := s.p2p.RemoveTorrent(r.Context(), r.PathValue("infoHash"), deleteFiles); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

func (s *Server) handleAdminRemoveDebrid(w http.ResponseWriter, r *http.Request) {
	if s.debrid == nil || !s.debrid.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "debrid service unavailable")
		return
	}
	provider := strings.TrimSpace(r.PathValue("provider"))
	id := strings.TrimSpace(r.PathValue("id"))
	hash := strings.TrimSpace(r.URL.Query().Get("hash"))
	if err := s.debrid.DeleteUserTorrent(r.Context(), provider, id, hash); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin removed debrid torrent", "provider", provider, "id", id, "infoHash", hash)
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

func (s *Server) handleAdminStorageScan(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	res, err := s.p2p.ScanStorage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin storage scan completed", "torrents", res.ScannedTorrents, "adopted", res.AdoptedEntries, "pruned", res.PrunedEntries)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminStorageAnalyze(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	analysis, err := s.p2p.AnalyzeStorage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin storage analyze completed",
		"torrents", analysis.ScannedTorrents,
		"files", analysis.ScannedFiles,
		"issues", len(analysis.Issues),
		"incomplete", analysis.IncompleteCount,
		"unreadable", analysis.UnreadableCount,
		"missing", analysis.MissingCount,
		"sizeMismatch", analysis.SizeMismatchCount,
	)
	writeJSON(w, http.StatusOK, analysis)
}

func (s *Server) handleAdminStorageCleanup(w http.ResponseWriter, r *http.Request) {
	if s.p2p == nil {
		writeError(w, http.StatusServiceUnavailable, "p2p engine unavailable")
		return
	}
	var body struct {
		InfoHash         string   `json:"infoHash"`
		FileIndex        *int     `json:"fileIndex"`
		Kinds            []string `json:"kinds"`
		IncludeProtected bool     `json:"includeProtected"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	single := strings.TrimSpace(body.InfoHash) != "" && body.FileIndex != nil
	allowedKinds := map[string]bool{
		p2p.StorageIssueIncomplete:   true,
		p2p.StorageIssueUnreadable:   true,
		p2p.StorageIssueMissing:      true,
		p2p.StorageIssueSizeMismatch: true,
	}
	selectedKinds := make(map[string]bool, len(body.Kinds))
	if !single {
		for _, kind := range body.Kinds {
			kind = strings.ToLower(strings.TrimSpace(kind))
			if kind == "" {
				continue
			}
			if !allowedKinds[kind] {
				writeError(w, http.StatusBadRequest, "unknown storage issue kind: "+kind)
				return
			}
			selectedKinds[kind] = true
		}
		if len(selectedKinds) == 0 {
			writeError(w, http.StatusBadRequest, "provide infoHash+fileIndex or at least one kind")
			return
		}
	}

	analysis, err := s.p2p.AnalyzeStorage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var targets []p2p.StorageIssue
	for _, issue := range analysis.Issues {
		if single {
			if strings.EqualFold(issue.InfoHash, body.InfoHash) && issue.FileIndex == *body.FileIndex {
				targets = append(targets, issue)
			}
			continue
		}
		if selectedKinds[issue.Kind] {
			targets = append(targets, issue)
		}
	}
	result, err := s.p2p.CleanupStorageIssues(r.Context(), targets, body.IncludeProtected)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin storage cleanup completed",
		"matched", len(targets),
		"cleaned", result.CleanedIssues,
		"removedFiles", result.RemovedFiles,
		"removedBytes", result.RemovedBytes,
		"skippedProtected", result.SkippedProtected,
	)
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleAdminCachePurge(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope string `json:"scope"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	scope := strings.ToLower(strings.TrimSpace(body.Scope))
	if scope == "unused_torrents" {
		pruned, err := s.store.PruneUnusedTorrents(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		adminLogger.InfoContext(r.Context(), "admin pruned unused catalog torrents", "pruned", pruned)
		writeJSON(w, http.StatusOK, map[string]any{
			"purged": scope,
			"pruned": pruned,
		})
		return
	}
	if scope == "p2p_cache" || scope == "all" {
		if s.p2p != nil {
			if _, err := s.p2p.PurgeCacheTorrents(r.Context()); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if scope == "p2p_cache" {
			writeJSON(w, http.StatusOK, map[string]string{"purged": scope})
			return
		}
	}
	if (scope == "debrid" || scope == "all") && s.p2p != nil {
		if err := s.p2p.PurgeDebridCache(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.store.PurgeCache(r.Context(), scope); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin cache purged", "scope", scope)
	writeJSON(w, http.StatusOK, map[string]string{"purged": scope})
}

func (s *Server) handleAdminListMappings(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	res, err := s.store.QueryTitleMappings(r.Context(), store.TitleMappingQuery{
		Query:  q.Get("q"),
		Filter: q.Get("filter"),
		Page:   page,
		Limit:  limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminUpsertMapping(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NormalizedTitle string `json:"normalizedTitle"`
		AniListID       int    `json:"anilistId"`
		CustomCoverURL  string `json:"customCoverUrl"`
		DisplayTitle    string `json:"displayTitle"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if strings.TrimSpace(body.NormalizedTitle) == "" {
		writeError(w, http.StatusBadRequest, "normalizedTitle is required")
		return
	}
	customCover := strings.TrimSpace(body.CustomCoverURL)
	if customCover != "" {
		if err := validateHTTPURL(customCover); err != nil {
			writeError(w, http.StatusBadRequest, "invalid customCoverUrl: "+err.Error())
			return
		}
	}
	if body.AniListID > 0 && s.metadata != nil {
		if meta, err := s.metadata.GetMangaByID(r.Context(), body.AniListID); err == nil {
			_ = s.store.UpsertMetadata(r.Context(), store.MetadataRecord{
				AniListID:   meta.AniListID,
				Title:       meta.Title,
				AltTitles:   meta.AltTitles,
				CoverURL:    meta.CoverURL,
				Description: meta.Description,
				Genres:      meta.Genres,
				Status:      meta.Status,
				ExpiresAt:   time.Now().UTC().Add(24 * time.Hour).Unix(),
			})
		}
	}
	err := s.store.UpsertTitleMapping(r.Context(), store.TitleMappingRecord{
		NormalizedTitle: body.NormalizedTitle,
		AniListID:       body.AniListID,
		ManualOverride:  true,
		CustomCoverURL:  customCover,
		DisplayTitle:    strings.TrimSpace(body.DisplayTitle),
		UpdatedAt:       time.Now().UTC().Unix(),
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin saved title mapping override", "normalizedTitle", body.NormalizedTitle, "anilistId", body.AniListID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) handleAdminDeleteMapping(w http.ResponseWriter, r *http.Request) {
	norm := r.PathValue("normalizedTitle")
	if err := s.store.DeleteTitleMapping(r.Context(), norm); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin deleted title mapping", "normalizedTitle", norm)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleAdminAniListSearch(w http.ResponseWriter, r *http.Request) {
	if s.metadata == nil {
		writeError(w, http.StatusServiceUnavailable, "metadata enricher unavailable")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	items, err := s.metadata.SearchManga(r.Context(), q, 10)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": items})
}

func (s *Server) handleAdminGetSettings(w http.ResponseWriter, _ *http.Request) {
	cfg := s.getConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"nyaaUrl":               cfg.NyaaURL,
		"defaultUncachedPolicy": cfg.EffectiveUncachedPolicy(),
		"defaultSort":           cfg.DefaultSort,
		"defaultCategory":       cfg.DefaultCategory,
		"storageLimitBytes":     cfg.StorageLimitBytes,
		"debridCacheLimitBytes": cfg.DebridCacheLimitBytes,
		"p2pDisabled":           cfg.P2PDisabled,
		"p2pSeedRatio":          cfg.P2PSeedRatio,
		"p2pSeedMaxDurationSec": int64(cfg.P2PSeedMaxDuration.Seconds()),
		"p2pMaxUploadBps":       cfg.P2PMaxUploadBps,
		"p2pMaxDownloadBps":     cfg.P2PMaxDownloadBps,
		"cacheBypass":           cfg.CacheBypass,
		"hideUncachedTorrents":  cfg.HideUncachedTorrents,
		"dedupReleases":         cfg.DedupReleases,
		"hideChapters":          cfg.HideChapters,
		"seriesAdminMode":       cfg.SeriesAdminMode,
		"setupCompleted":        cfg.SetupCompleted,
		"deleteUncachedProbe":   cfg.DeleteUncachedProbe,
		"torboxEnabled":         cfg.TorBoxEnabled,
		"hasTorboxApiKey":       cfg.TorBoxAPIKey != "",
		"torboxApiKeyMasked":    maskSecret(cfg.TorBoxAPIKey),
		"hasAdminKey":           cfg.AdminKey != "",
		"hasApiToken":           cfg.APIToken != "",
		"logLevel":              cfg.LogLevel,
		"logFormat":             cfg.LogFormat,
		"logSensitiveInfo":      cfg.LogSensitiveInfo,
		"logViewerMaxMb":        cfg.LogViewerMaxMB,
	})
}

func (s *Server) handleAdminUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body config.RuntimeOverrides
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	ctx := r.Context()
	save := func(k string, v any) error {
		return s.store.SetSetting(ctx, k, v)
	}

	if body.NyaaURL != nil {
		trimmed := strings.TrimRight(strings.TrimSpace(*body.NyaaURL), "/")
		if trimmed != "" {
			if err := nyaa.ValidateIndexerURL(trimmed, s.getConfig().AllowPrivateIndexer); err != nil {
				writeError(w, http.StatusBadRequest, "invalid nyaaUrl: "+err.Error())
				return
			}
		}
		if err := save("nyaa_url", trimmed); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DefaultUncachedPolicy != nil {
		normalizedPolicy := config.NormalizeUncachedPolicy(*body.DefaultUncachedPolicy)
		if s.getConfig().P2PDisabled && normalizedPolicy == config.UncachedPolicyP2P {
			writeError(w, http.StatusBadRequest, "p2p policy cannot be selected when KOMABOX_P2P_DISABLED=true")
			return
		}
		if err := save("default_uncached_policy", normalizedPolicy); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DefaultSort != nil {
		if err := save("default_sort", config.NormalizeSort(*body.DefaultSort)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DefaultCategory != nil {
		if err := save("default_category", config.NormalizeCategory(*body.DefaultCategory)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.TorBoxAPIKey != nil {
		if err := save("torbox_api_key", strings.TrimSpace(*body.TorBoxAPIKey)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.TorBoxEnabled != nil {
		if err := save("torbox_enabled", *body.TorBoxEnabled); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.StorageLimitBytes != nil && *body.StorageLimitBytes >= 0 {
		if err := save("storage_limit_bytes", *body.StorageLimitBytes); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DebridCacheLimitBytes != nil && *body.DebridCacheLimitBytes >= 0 {
		if err := save("debrid_cache_limit_bytes", *body.DebridCacheLimitBytes); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.P2PSeedRatio != nil && *body.P2PSeedRatio >= 0 {
		if err := save("p2p_seed_ratio", *body.P2PSeedRatio); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.P2PSeedMaxDurationSec != nil && *body.P2PSeedMaxDurationSec >= 0 {
		if err := save("p2p_seed_max_duration_sec", *body.P2PSeedMaxDurationSec); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.P2PMaxUploadBps != nil && *body.P2PMaxUploadBps >= 0 {
		if err := save("p2p_max_upload_bps", *body.P2PMaxUploadBps); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.P2PMaxDownloadBps != nil && *body.P2PMaxDownloadBps >= 0 {
		if err := save("p2p_max_download_bps", *body.P2PMaxDownloadBps); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.CacheBypass != nil {
		if err := save("cache_bypass", *body.CacheBypass); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.HideUncachedTorrents != nil {
		if err := save("hide_uncached_torrents", *body.HideUncachedTorrents); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if dedupVal := body.DedupReleases; dedupVal != nil {
		if err := save("dedup_releases", *dedupVal); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else if body.DedupVolumes != nil {
		if err := save("dedup_releases", *body.DedupVolumes); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.HideChapters != nil {
		if err := save("hide_chapters", *body.HideChapters); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.SeriesAdminMode != nil {
		if err := save("series_admin_mode", config.NormalizeSeriesAdminMode(*body.SeriesAdminMode)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.SetupCompleted != nil {
		if err := save("setup_completed", *body.SetupCompleted); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DeleteUncachedProbe != nil {
		if err := save("delete_uncached_probe", *body.DeleteUncachedProbe); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.LogLevel != nil {
		if err := save("log_level", logging.NormalizeLevel(*body.LogLevel)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.LogFormat != nil {
		if err := save("log_format", logging.NormalizeFormat(*body.LogFormat)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	allSettings, err := s.store.GetAllSettings(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	current := s.getConfig()
	updatedCfg := config.Load().ApplySettings(allSettings)
	// Bootstrap paths and credentials are environment-only and must not be reset by runtime settings.
	updatedCfg.Addr = current.Addr
	updatedCfg.DataDir = current.DataDir
	updatedCfg.DBPath = current.DBPath
	updatedCfg.TorrentDir = current.TorrentDir
	updatedCfg.RepoDir = current.RepoDir
	updatedCfg.PublicURL = current.PublicURL
	updatedCfg.AdminKey = current.AdminKey
	updatedCfg.APIToken = current.APIToken
	updatedCfg.AllowPrivateIndexer = current.AllowPrivateIndexer
	updatedCfg.P2PDisabled = current.P2PDisabled
	updatedCfg.LogColor = current.LogColor
	updatedCfg.LogSensitiveInfo = current.LogSensitiveInfo
	updatedCfg.LogViewerMaxMB = current.LogViewerMaxMB
	updatedCfg.LogBufferMaxEntries = current.LogBufferMaxEntries
	s.setConfig(updatedCfg)

	if logMgr := s.logManager(); logMgr != nil {
		logMgr.SetLevel(updatedCfg.LogLevel)
		logMgr.SetFormat(updatedCfg.LogFormat)
		logMgr.RegisterSecrets(updatedCfg.SensitiveSecrets()...)
	}

	if s.nyaa != nil {
		s.nyaa.SetBaseURL(updatedCfg.NyaaURL)
	}
	if s.debrid != nil {
		s.debrid.SetClients(debrid.BuildClients(updatedCfg, s.http))
	}
	if s.p2p != nil {
		s.p2p.UpdateConfig(updatedCfg)
		bg := context.WithoutCancel(ctx)
		go func() {
			if err := s.p2p.EnforceStorageLimit(bg); err != nil {
				adminLogger.WarnContext(bg, "failed to enforce storage limit after settings update", "err", err)
			}
			if err := s.p2p.EnforceDebridCacheLimit(bg); err != nil {
				adminLogger.WarnContext(bg, "failed to enforce debrid cache limit after settings update", "err", err)
			}
		}()
	}
	if s.stream != nil {
		s.stream.UpdateConfig(updatedCfg)
	}

	adminLogger.InfoContext(ctx, "admin updated runtime settings",
		"nyaaUrl", updatedCfg.NyaaURL,
		"defaultUncachedPolicy", updatedCfg.DefaultUncachedPolicy,
		"defaultSort", updatedCfg.DefaultSort,
		"defaultCategory", updatedCfg.DefaultCategory,
		"storageLimitBytes", updatedCfg.StorageLimitBytes,
		"debridCacheLimitBytes", updatedCfg.DebridCacheLimitBytes,
		"debridEnabled", s.debrid != nil && s.debrid.Enabled(),
		"cacheBypass", updatedCfg.CacheBypass,
		"hideUncachedTorrents", updatedCfg.HideUncachedTorrents,
		"dedupReleases", updatedCfg.DedupReleases,
		"hideChapters", updatedCfg.HideChapters,
		"logLevel", updatedCfg.LogLevel,
		"logFormat", updatedCfg.LogFormat,
		"adminAuthEnabled", updatedCfg.AdminKey != "",
		"apiAuthEnabled", updatedCfg.APIToken != "",
	)
	s.handleAdminGetSettings(w, r)
}

func (s *Server) debridProviderName() string {
	if s.debrid == nil || !s.debrid.Enabled() {
		return ""
	}
	return s.debrid.ProviderName()
}

func (s *Server) debridProviderNames() []string {
	if s.debrid == nil || !s.debrid.Enabled() {
		return []string{}
	}
	names := s.debrid.ProviderNames()
	if names == nil {
		return []string{}
	}
	return names
}

type debridServiceView struct {
	debrid.ProviderMetadata
	Enabled           bool              `json:"enabled"`
	Configured        bool              `json:"configured"`
	Active            bool              `json:"active"`
	MaskedCredentials map[string]string `json:"maskedCredentials"`
}

func buildOrderedServicesConfig(cfg config.Config) []config.DebridServiceConfig {
	registered := debrid.ListProviders()
	byID := make(map[string]config.DebridServiceConfig, len(cfg.DebridServices))
	order := make([]string, 0, len(registered))
	seen := make(map[string]struct{}, len(registered))

	for _, svc := range cfg.DebridServices {
		id := strings.ToLower(strings.TrimSpace(svc.ID))
		if _, ok := debrid.GetProvider(id); !ok {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		byID[id] = svc
		order = append(order, id)
	}
	for _, meta := range registered {
		if _, ok := seen[meta.ID]; !ok {
			seen[meta.ID] = struct{}{}
			order = append(order, meta.ID)
		}
	}

	out := make([]config.DebridServiceConfig, 0, len(order))
	for _, id := range order {
		if svc, ok := byID[id]; ok {
			creds := make(map[string]string, len(svc.Credentials))
			for k, v := range svc.Credentials {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					creds[k] = trimmed
				}
			}
			out = append(out, config.DebridServiceConfig{
				ID:          id,
				Enabled:     svc.Enabled,
				Credentials: creds,
			})
		} else {
			out = append(out, config.DebridServiceConfig{
				ID:          id,
				Enabled:     false,
				Credentials: map[string]string{},
			})
		}
	}
	return out
}

func (s *Server) buildServiceViews(cfg config.Config) []debridServiceView {
	ordered := buildOrderedServicesConfig(cfg)
	views := make([]debridServiceView, 0, len(ordered))
	for _, svc := range ordered {
		spec, ok := debrid.GetProvider(svc.ID)
		if !ok {
			continue
		}
		masked := make(map[string]string, len(spec.Metadata.Fields))
		configured := true
		for _, field := range spec.Metadata.Fields {
			val := strings.TrimSpace(svc.Credentials[field.Key])
			if val == "" {
				if field.Required {
					configured = false
				}
				continue
			}
			if field.Secret {
				masked[field.Key] = maskSecret(val)
			} else {
				masked[field.Key] = val
			}
		}
		if len(spec.Metadata.Fields) == 0 {
			configured = true
		}
		views = append(views, debridServiceView{
			ProviderMetadata:  spec.Metadata,
			Enabled:           svc.Enabled,
			Configured:        configured,
			Active:            configured && svc.Enabled,
			MaskedCredentials: masked,
		})
	}
	return views
}

func (s *Server) persistAndReloadServices(ctx context.Context, services []config.DebridServiceConfig) (config.Config, error) {
	if err := s.store.SetSetting(ctx, "debrid_services", services); err != nil {
		return config.Config{}, err
	}
	// Keep legacy torbox settings synchronized for backward compatibility.
	for _, svc := range services {
		if svc.ID == "torbox" {
			_ = s.store.SetSetting(ctx, "torbox_api_key", strings.TrimSpace(svc.Credentials["apiKey"]))
			_ = s.store.SetSetting(ctx, "torbox_enabled", svc.Enabled)
		}
	}
	allSettings, err := s.store.GetAllSettings(ctx)
	if err != nil {
		return config.Config{}, err
	}
	current := s.getConfig()
	updatedCfg := config.Load().ApplySettings(allSettings)
	updatedCfg.Addr = current.Addr
	updatedCfg.DataDir = current.DataDir
	updatedCfg.DBPath = current.DBPath
	updatedCfg.TorrentDir = current.TorrentDir
	updatedCfg.RepoDir = current.RepoDir
	updatedCfg.PublicURL = current.PublicURL
	updatedCfg.AdminKey = current.AdminKey
	updatedCfg.APIToken = current.APIToken
	updatedCfg.AllowPrivateIndexer = current.AllowPrivateIndexer
	updatedCfg.P2PDisabled = current.P2PDisabled
	updatedCfg.LogColor = current.LogColor
	updatedCfg.LogSensitiveInfo = current.LogSensitiveInfo
	updatedCfg.LogViewerMaxMB = current.LogViewerMaxMB
	updatedCfg.LogBufferMaxEntries = current.LogBufferMaxEntries
	s.setConfig(updatedCfg)

	if logMgr := s.logManager(); logMgr != nil {
		logMgr.RegisterSecrets(updatedCfg.SensitiveSecrets()...)
	}

	if s.debrid != nil {
		s.debrid.SetClients(debrid.BuildClients(updatedCfg, s.http))
	}
	if s.stream != nil {
		s.stream.UpdateConfig(updatedCfg)
	}
	return updatedCfg, nil
}

func (s *Server) handleAdminListServices(w http.ResponseWriter, _ *http.Request) {
	cfg := s.getConfig()
	writeJSON(w, http.StatusOK, map[string]any{
		"services": s.buildServiceViews(cfg),
	})
}

func (s *Server) handleAdminUpdateService(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	spec, ok := debrid.GetProvider(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown debrid provider")
		return
	}

	var body struct {
		Enabled     *bool             `json:"enabled,omitempty"`
		Credentials map[string]string `json:"credentials,omitempty"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	allowedFields := make(map[string]struct{}, len(spec.Metadata.Fields))
	for _, f := range spec.Metadata.Fields {
		allowedFields[f.Key] = struct{}{}
	}

	services := buildOrderedServicesConfig(s.getConfig())
	for i := range services {
		if services[i].ID != id {
			continue
		}
		if services[i].Credentials == nil {
			services[i].Credentials = map[string]string{}
		}
		for k, v := range body.Credentials {
			if _, allowed := allowedFields[k]; !allowed {
				continue
			}
			trimmed := strings.TrimSpace(v)
			if trimmed == "" {
				delete(services[i].Credentials, k)
			} else {
				services[i].Credentials[k] = trimmed
			}
		}
		if body.Enabled != nil {
			services[i].Enabled = *body.Enabled
		}
		break
	}

	updatedCfg, err := s.persistAndReloadServices(r.Context(), services)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin updated debrid service", "provider", id, "activeProviders", s.debridProviderNames())
	writeJSON(w, http.StatusOK, map[string]any{
		"services": s.buildServiceViews(updatedCfg),
	})
}

func (s *Server) handleAdminTestService(w http.ResponseWriter, r *http.Request) {
	id := strings.ToLower(strings.TrimSpace(r.PathValue("id")))
	spec, ok := debrid.GetProvider(id)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown debrid provider")
		return
	}

	var body struct {
		Credentials map[string]string `json:"credentials,omitempty"`
	}
	if r.Body != nil {
		if err := decodeJSONBody(w, r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid json body")
			return
		}
	}

	allowedFields := make(map[string]struct{}, len(spec.Metadata.Fields))
	for _, f := range spec.Metadata.Fields {
		allowedFields[f.Key] = struct{}{}
	}

	cfg := s.getConfig()
	mergedCreds := make(map[string]string)
	for _, svc := range buildOrderedServicesConfig(cfg) {
		if svc.ID == id {
			for k, v := range svc.Credentials {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					mergedCreds[k] = trimmed
				}
			}
			break
		}
	}
	for k, v := range body.Credentials {
		if _, allowed := allowedFields[k]; !allowed {
			continue
		}
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			mergedCreds[k] = trimmed
		}
	}

	client := spec.Build(cfg, config.DebridServiceConfig{
		ID:          id,
		Enabled:     true,
		Credentials: mergedCreds,
	}, s.http)
	if client == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       false,
			"provider": id,
			"error":    "API credentials are required",
		})
		return
	}

	testCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	start := time.Now()
	_, err := client.ListUserTorrents(testCtx)
	latencyMs := time.Since(start).Milliseconds()

	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        false,
			"provider":  id,
			"latencyMs": latencyMs,
			"error":     err.Error(),
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"provider":  id,
		"latencyMs": latencyMs,
	})
}

func (s *Server) handleAdminReorderServices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Order []string `json:"order"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	current := buildOrderedServicesConfig(s.getConfig())
	byID := make(map[string]config.DebridServiceConfig, len(current))
	for _, svc := range current {
		byID[svc.ID] = svc
	}

	reordered := make([]config.DebridServiceConfig, 0, len(current))
	seen := make(map[string]struct{}, len(current))
	for _, rawID := range body.Order {
		id := strings.ToLower(strings.TrimSpace(rawID))
		if svc, ok := byID[id]; ok {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				reordered = append(reordered, svc)
			}
		}
	}
	for _, svc := range current {
		if _, ok := seen[svc.ID]; !ok {
			reordered = append(reordered, svc)
		}
	}

	updatedCfg, err := s.persistAndReloadServices(r.Context(), reordered)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin reordered debrid services", "activeProviders", s.debridProviderNames())
	writeJSON(w, http.StatusOK, map[string]any{
		"services": s.buildServiceViews(updatedCfg),
	})
}

func (s *Server) handleAdminIndexerSearch(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	cfg := s.getConfig()
	q := r.URL.Query()
	cat := strings.TrimSpace(q.Get("category"))
	if cat == "" || strings.EqualFold(cat, "default") {
		cat = cfg.DefaultCategory
	}
	sortKey := strings.TrimSpace(q.Get("sort"))
	if sortKey == "" {
		sortKey = nyaa.SortSeeders
	}
	page := parsePositiveInt(q.Get("page"), 1)
	rawCheckDebrid := strings.TrimSpace(q.Get("checkDebrid"))
	checkDebrid := strings.EqualFold(rawCheckDebrid, "true") || rawCheckDebrid == "1"

	res, err := s.catalog.SearchIndexer(r.Context(), catalog.IndexerSearchRequest{
		Query:       q.Get("q"),
		Category:    cat,
		Sort:        sortKey,
		Page:        page,
		CheckDebrid: checkDebrid,
		BypassCache: s.requestCacheBypass(r),
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminIndexerImport(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	var body struct {
		Torrent struct {
			InfoHash    string `json:"infoHash"`
			NyaaID      int64  `json:"nyaaId"`
			Title       string `json:"title"`
			Category    string `json:"category"`
			Size        int64  `json:"size"`
			SizeLabel   string `json:"sizeLabel"`
			Seeders     int    `json:"seeders"`
			Leechers    int    `json:"leechers"`
			Completed   int    `json:"completed"`
			PublishedAt int64  `json:"publishedAt"`
		} `json:"torrent"`
		Inspect *bool `json:"inspect"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	inspect := true
	if body.Inspect != nil {
		inspect = *body.Inspect
	}
	res, err := s.catalog.ImportIndexerTorrent(r.Context(), store.TorrentRecord{
		InfoHash:    body.Torrent.InfoHash,
		NyaaID:      body.Torrent.NyaaID,
		Title:       body.Torrent.Title,
		Category:    body.Torrent.Category,
		Size:        body.Torrent.Size,
		SizeLabel:   body.Torrent.SizeLabel,
		Seeders:     body.Torrent.Seeders,
		Leechers:    body.Torrent.Leechers,
		Completed:   body.Torrent.Completed,
		PublishedAt: body.Torrent.PublishedAt,
	}, inspect)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin imported indexer torrent",
		"infoHash", res.InfoHash,
		"seriesId", res.SeriesID,
		"matched", res.Matched,
		"fileCount", res.FileCount,
		"releases", len(res.Releases),
	)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminTestIndexer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	rawURL := strings.TrimRight(strings.TrimSpace(body.URL), "/")
	if rawURL == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"url":   "",
			"error": "indexer URL is required",
		})
		return
	}

	cfg := s.getConfig()
	if err := nyaa.ValidateIndexerURL(rawURL, cfg.AllowPrivateIndexer); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"url":   rawURL,
			"error": err.Error(),
		})
		return
	}

	testCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	start := time.Now()
	safeHTTP := nyaa.NewSafeHTTPClient(s.http, cfg.AllowPrivateIndexer)
	client := nyaa.NewClient(rawURL, cfg.UserAgent, safeHTTP)
	res, searchErr := client.Search(testCtx, nyaa.SearchQuery{
		Category: nyaa.CategoryAllLiterature,
		Sort:     nyaa.SortSeeders,
		Page:     1,
	})
	latencyMs := time.Since(start).Milliseconds()

	if searchErr != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        false,
			"url":       rawURL,
			"latencyMs": latencyMs,
			"error":     searchErr.Error(),
		})
		return
	}
	if len(res.Torrents) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        false,
			"url":       rawURL,
			"latencyMs": latencyMs,
			"error":     "no compatible releases found at this URL",
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"url":         rawURL,
		"source":      res.Source,
		"resultCount": len(res.Torrents),
		"latencyMs":   latencyMs,
	})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)).Decode(dst)
}

func validateHTTPURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || strings.TrimSpace(parsed.Host) == "" {
		return errors.New("must be a valid http:// or https:// URL")
	}
	return nil
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••••"
	}
	return "••••••" + s[len(s)-3:]
}
