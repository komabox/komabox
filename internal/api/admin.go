// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/store"
)

type downloadView struct {
	p2p.TransferStatus
	SelectedFiles []int                     `json:"selectedFiles"`
	Files         []store.TorrentFileRecord `json:"files,omitempty"`
}

type mappingView struct {
	store.TitleMappingRecord
	MatchedTitle string `json:"matchedTitle,omitempty"`
	MatchedCover string `json:"matchedCover,omitempty"`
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
		"stats":                 stats,
		"repos":                 repoURLs(cfg.RepoDir, baseURL),
	})
}

const publicRepoBaseURL = "https://komabox.github.io/komabox"

// repoIndexFiles maps each client to its repo index file name.
var repoIndexFiles = map[string]string{
	"mihon":     "index.min.json",
	"aidoku":    "index.json",
	"paperback": "versioning.json",
}

// repoURLs returns the repository URL for each client. A client uses the
// locally hosted /repo/... URL only when its index file exists in repoDir;
// otherwise it falls back to the public GitHub Pages URL.
func repoURLs(repoDir, baseURL string) map[string]string {
	out := make(map[string]string, len(repoIndexFiles))
	for client, file := range repoIndexFiles {
		local := false
		if repoDir != "" {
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
	var p2pViews []downloadView
	if s.p2p != nil {
		statuses, err := s.p2p.ListStatus(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, st := range statuses {
			files := s.p2p.ListTorrentFiles(r.Context(), st.InfoHash)
			selected := st.SelectedFiles
			if selected == nil {
				if rec, _ := s.store.GetP2PTorrent(r.Context(), st.InfoHash); rec != nil {
					selected = rec.SelectedFiles
				}
			}
			p2pViews = append(p2pViews, downloadView{
				TransferStatus: st,
				SelectedFiles:  selected,
				Files:          files,
			})
		}
	}

	var debTorrents []debrid.UserTorrent
	var debErr string
	if s.debrid != nil && s.debrid.Enabled() {
		items, err := s.debrid.ListUserTorrents(r.Context())
		if err != nil {
			debErr = err.Error()
		} else {
			debTorrents = items
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"p2p":         p2pViews,
		"debrid":      debTorrents,
		"debridError": debErr,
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
	if err := s.p2p.ResumeTorrent(r.Context(), r.PathValue("infoHash")); err != nil {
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
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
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
				slog.Warn("failed to enforce storage limit after unpin", "err", err)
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
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if err := s.p2p.SetSelectedFiles(r.Context(), r.PathValue("infoHash"), body.SelectedFiles); err != nil {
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
	slog.Info("admin storage scan completed", "torrents", res.ScannedTorrents, "adopted", res.AdoptedEntries, "pruned", res.PrunedEntries)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminCachePurge(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	scope := strings.ToLower(strings.TrimSpace(body.Scope))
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
	slog.Info("admin cache purged", "scope", scope)
	writeJSON(w, http.StatusOK, map[string]string{"purged": scope})
}

func (s *Server) handleAdminListMappings(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.ListTitleMappings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	now := time.Now().UTC()
	out := make([]mappingView, 0, len(rows))
	for _, m := range rows {
		view := mappingView{TitleMappingRecord: m}
		if m.AniListID > 0 {
			if meta, _, metaErr := s.store.GetMetadata(r.Context(), m.AniListID, now); metaErr == nil && meta != nil {
				view.MatchedTitle = meta.Title
				view.MatchedCover = meta.CoverURL
			}
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"mappings": out})
}

func (s *Server) handleAdminUpsertMapping(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NormalizedTitle string `json:"normalizedTitle"`
		AniListID       int    `json:"anilistId"`
		CustomCoverURL  string `json:"customCoverUrl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if strings.TrimSpace(body.NormalizedTitle) == "" {
		writeError(w, http.StatusBadRequest, "normalizedTitle is required")
		return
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
		CustomCoverURL:  strings.TrimSpace(body.CustomCoverURL),
		UpdatedAt:       time.Now().UTC().Unix(),
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	slog.Info("admin saved title mapping override", "normalizedTitle", body.NormalizedTitle, "anilistId", body.AniListID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) handleAdminDeleteMapping(w http.ResponseWriter, r *http.Request) {
	norm := r.PathValue("normalizedTitle")
	if err := s.store.DeleteTitleMapping(r.Context(), norm); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	slog.Info("admin deleted title mapping", "normalizedTitle", norm)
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
		"defaultUncachedPolicy": cfg.DefaultUncachedPolicy,
		"defaultBrowseOrder":    cfg.DefaultBrowseOrder,
		"defaultCategory":       cfg.DefaultCategory,
		"storageLimitBytes":     cfg.StorageLimitBytes,
		"debridCacheLimitBytes": cfg.DebridCacheLimitBytes,
		"p2pSeedRatio":          cfg.P2PSeedRatio,
		"p2pSeedMaxDurationSec": int64(cfg.P2PSeedMaxDuration.Seconds()),
		"p2pMaxUploadBps":       cfg.P2PMaxUploadBps,
		"p2pMaxDownloadBps":     cfg.P2PMaxDownloadBps,
		"cacheBypass":           cfg.CacheBypass,
		"hideUncachedTorrents":  cfg.HideUncachedTorrents,
		"dedupVolumes":          cfg.DedupVolumes,
		"hideChapters":          cfg.HideChapters,
		"torboxEnabled":         cfg.TorBoxEnabled,
		"hasTorboxApiKey":       cfg.TorBoxAPIKey != "",
		"torboxApiKeyMasked":    maskSecret(cfg.TorBoxAPIKey),
		"hasAdminKey":           cfg.AdminKey != "",
		"hasApiToken":           cfg.APIToken != "",
	})
}

func (s *Server) handleAdminUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body config.RuntimeOverrides
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}

	ctx := r.Context()
	save := func(k string, v any) error {
		return s.store.SetSetting(ctx, k, v)
	}

	if body.NyaaURL != nil {
		if err := save("nyaa_url", strings.TrimRight(strings.TrimSpace(*body.NyaaURL), "/")); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DefaultUncachedPolicy != nil {
		if err := save("default_uncached_policy", config.NormalizeUncachedPolicy(*body.DefaultUncachedPolicy)); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if body.DefaultBrowseOrder != nil {
		if err := save("default_browse_order", config.NormalizeBrowseOrder(*body.DefaultBrowseOrder)); err != nil {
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
	if body.DedupVolumes != nil {
		if err := save("dedup_volumes", *body.DedupVolumes); err != nil {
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
	updatedCfg.AdminKey = current.AdminKey
	updatedCfg.APIToken = current.APIToken
	s.setConfig(updatedCfg)

	if s.nyaa != nil {
		s.nyaa.SetBaseURL(updatedCfg.NyaaURL)
	}
	if s.debrid != nil {
		s.debrid.SetClient(debrid.NewTorBoxClient(updatedCfg.TorBoxURL, updatedCfg.ActiveTorBoxAPIKey(), updatedCfg.UserAgent, s.http))
	}
	if s.p2p != nil {
		s.p2p.UpdateConfig(updatedCfg)
		bg := context.WithoutCancel(ctx)
		go func() {
			if err := s.p2p.EnforceStorageLimit(bg); err != nil {
				slog.Warn("failed to enforce storage limit after settings update", "err", err)
			}
			if err := s.p2p.EnforceDebridCacheLimit(bg); err != nil {
				slog.Warn("failed to enforce debrid cache limit after settings update", "err", err)
			}
		}()
	}
	if s.stream != nil {
		s.stream.UpdateConfig(updatedCfg)
	}

	slog.Info("admin updated runtime settings",
		"nyaaUrl", updatedCfg.NyaaURL,
		"defaultUncachedPolicy", updatedCfg.DefaultUncachedPolicy,
		"defaultBrowseOrder", updatedCfg.DefaultBrowseOrder,
		"defaultCategory", updatedCfg.DefaultCategory,
		"storageLimitBytes", updatedCfg.StorageLimitBytes,
		"debridCacheLimitBytes", updatedCfg.DebridCacheLimitBytes,
		"debridEnabled", updatedCfg.ActiveTorBoxAPIKey() != "",
		"cacheBypass", updatedCfg.CacheBypass,
		"hideUncachedTorrents", updatedCfg.HideUncachedTorrents,
		"dedupVolumes", updatedCfg.DedupVolumes,
		"hideChapters", updatedCfg.HideChapters,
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

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 6 {
		return "******"
	}
	return s[:3] + "..." + s[len(s)-3:]
}
