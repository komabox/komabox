// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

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
		Torrent store.TorrentRecord `json:"torrent"`
		Inspect *bool               `json:"inspect"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	inspect := true
	if body.Inspect != nil {
		inspect = *body.Inspect
	}
	res, err := s.catalog.ImportIndexerTorrent(r.Context(), body.Torrent, inspect)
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
