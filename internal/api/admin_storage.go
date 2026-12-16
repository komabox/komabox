// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"strings"

	"github.com/komabox/komabox/internal/storage"
)

func (s *Server) handleAdminStorageScan(w http.ResponseWriter, r *http.Request) {
	if s.storage == nil {
		writeError(w, http.StatusServiceUnavailable, "storage manager unavailable")
		return
	}
	res, err := s.storage.ScanStorage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin storage scan completed", "torrents", res.ScannedTorrents, "adopted", res.AdoptedEntries, "pruned", res.PrunedEntries)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAdminStorageAnalyze(w http.ResponseWriter, r *http.Request) {
	if s.storage == nil {
		writeError(w, http.StatusServiceUnavailable, "storage manager unavailable")
		return
	}
	analysis, err := s.storage.AnalyzeStorage(r.Context())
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
	if s.storage == nil {
		writeError(w, http.StatusServiceUnavailable, "storage manager unavailable")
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
		storage.StorageIssueIncomplete:   true,
		storage.StorageIssueUnreadable:   true,
		storage.StorageIssueMissing:      true,
		storage.StorageIssueSizeMismatch: true,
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

	analysis, err := s.storage.AnalyzeStorage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var targets []storage.StorageIssue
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
	result, err := s.storage.CleanupStorageIssues(r.Context(), targets, body.IncludeProtected)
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
		if s.storage != nil {
			if _, err := s.storage.PurgeCacheTorrents(r.Context()); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if scope == "p2p_cache" {
			writeJSON(w, http.StatusOK, map[string]string{"purged": scope})
			return
		}
	}
	if (scope == "debrid" || scope == "all" || scope == "all_caches") && s.stream != nil {
		if err := s.stream.PurgeDebridCache(); err != nil {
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
