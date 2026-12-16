// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	stats, err := s.store.GetCacheStats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	type overviewStorageUsage struct {
		storage.StorageUsage
		DebridBytes int64 `json:"debridBytes"`
	}
	usage := overviewStorageUsage{}
	if s.storage != nil {
		if measured, usageErr := s.storage.StorageUsage(r.Context()); usageErr == nil {
			usage.StorageUsage = measured
		}
	}
	if s.stream != nil {
		usage.DebridBytes = s.stream.DebridCacheBytes()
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
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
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
	normalizedTitle := strings.TrimSpace(body.NormalizedTitle)
	if normalizedTitle == "" {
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
	displayTitle := strings.TrimSpace(body.DisplayTitle)
	err := s.catalog.SaveManualTitleMappings(r.Context(), []string{normalizedTitle}, body.AniListID, displayTitle, customCover)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin saved title mapping override", "normalizedTitle", normalizedTitle, "anilistId", body.AniListID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) handleAdminDeleteMapping(w http.ResponseWriter, r *http.Request) {
	norm := strings.TrimSpace(r.PathValue("normalizedTitle"))
	if norm == "" {
		writeError(w, http.StatusBadRequest, "normalizedTitle is required")
		return
	}
	if err := s.store.DeleteTitleMapping(r.Context(), norm); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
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
