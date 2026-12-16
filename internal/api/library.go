// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/store"
)

func normalizeLibraryKeys(raw []string) []string {
	seen := make(map[string]bool, len(raw))
	keys := make([]string, 0, len(raw))
	for _, k := range raw {
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	return keys
}

func (s *Server) buildLibraryEntries(ctx context.Context) ([]catalog.LibraryEntry, error) {
	recs, err := s.store.ListP2PTorrents(ctx)
	if err != nil {
		return nil, err
	}
	statusByHash := map[string]p2p.TransferStatus{}
	if s.transfers != nil {
		if statuses, err := s.transfers.ListStatus(ctx); err == nil {
			for _, st := range statuses {
				statusByHash[strings.ToLower(strings.TrimSpace(st.InfoHash))] = st
			}
		}
	} else if s.p2p != nil {
		if statuses, err := s.p2p.ListStatus(ctx); err == nil {
			for _, st := range statuses {
				statusByHash[strings.ToLower(strings.TrimSpace(st.InfoHash))] = st
			}
		}
	}
	entries := make([]catalog.LibraryEntry, 0, len(recs))
	for _, rec := range recs {
		hash := strings.ToLower(strings.TrimSpace(rec.InfoHash))
		if hash == "" {
			continue
		}
		tRec, err := s.store.GetTorrentByInfoHash(ctx, hash)
		if err != nil {
			return nil, err
		}
		title := ""
		category := ""
		var size int64
		if tRec != nil {
			title = tRec.Title
			category = tRec.Category
			size = tRec.Size
		}
		status, hasStatus := statusByHash[hash]
		if title == "" && hasStatus && strings.TrimSpace(status.Name) != "" {
			title = status.Name
		}
		if title == "" {
			title = hash
		}
		state := rec.State
		missing := false
		bytesDone := rec.BytesDone
		if hasStatus {
			if status.State != "" {
				state = status.State
			}
			missing = status.Missing
			if status.BytesDone > bytesDone {
				bytesDone = status.BytesDone
			}
			if size <= 0 {
				size = status.TotalBytes
			}
		}
		entries = append(entries, catalog.LibraryEntry{
			InfoHash:  hash,
			Title:     title,
			Category:  category,
			Pinned:    rec.Pinned,
			State:     state,
			External:  rec.External,
			Missing:   missing,
			Size:      size,
			BytesDone: bytesDone,
		})
	}
	return entries, nil
}

func (s *Server) handleAdminLibraryList(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	q := r.URL.Query()
	scope := strings.ToLower(strings.TrimSpace(q.Get("scope")))
	if scope == "" {
		scope = "local"
	}
	if scope != "local" && scope != "all" {
		writeError(w, http.StatusBadRequest, "scope must be local or all")
		return
	}
	entries, err := s.buildLibraryEntries(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	page, err := s.catalog.ListLibrary(r.Context(), entries, catalog.LibraryQuery{
		Scope:  scope,
		Query:  q.Get("q"),
		Filter: q.Get("filter"),
		Page:   parsePositiveInt(q.Get("page"), 1),
		Limit:  parsePositiveInt(q.Get("limit"), 50),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleAdminLibraryUpdateSeries(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NormalizedTitles []string `json:"normalizedTitles"`
		AniListID        int      `json:"anilistId"`
		DisplayTitle     string   `json:"displayTitle"`
		CustomCoverURL   string   `json:"customCoverUrl"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	keys := normalizeLibraryKeys(body.NormalizedTitles)
	if len(keys) == 0 {
		writeError(w, http.StatusBadRequest, "normalizedTitles is required")
		return
	}
	if body.AniListID < 0 {
		writeError(w, http.StatusBadRequest, "anilistId must be non-negative")
		return
	}
	displayTitle := strings.TrimSpace(body.DisplayTitle)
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
	now := time.Now().UTC().Unix()
	for _, key := range keys {
		if err := s.store.UpsertTitleMapping(r.Context(), store.TitleMappingRecord{
			NormalizedTitle: key,
			AniListID:       body.AniListID,
			ManualOverride:  true,
			CustomCoverURL:  customCover,
			DisplayTitle:    displayTitle,
			UpdatedAt:       now,
		}); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	adminLogger.InfoContext(r.Context(), "admin saved library series mapping", "keys", len(keys), "anilistId", body.AniListID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) handleAdminLibraryResetMapping(w http.ResponseWriter, r *http.Request) {
	var body struct {
		NormalizedTitles []string `json:"normalizedTitles"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	keys := normalizeLibraryKeys(body.NormalizedTitles)
	if len(keys) == 0 {
		writeError(w, http.StatusBadRequest, "normalizedTitles is required")
		return
	}
	for _, key := range keys {
		if err := s.store.DeleteTitleMapping(r.Context(), key); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	adminLogger.InfoContext(r.Context(), "admin reset library series mapping", "keys", len(keys))
	writeJSON(w, http.StatusOK, map[string]string{"status": "reset"})
}

func (s *Server) handleAdminLibraryUpdateTorrentMatch(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	var body struct {
		AniListID int `json:"anilistId"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if body.AniListID < 0 {
		writeError(w, http.StatusBadRequest, "anilistId must be non-negative")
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
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("infoHash")))
	if err := s.catalog.UpdateTorrentMatch(r.Context(), hash, body.AniListID); err != nil {
		if errors.Is(err, catalog.ErrTorrentNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin saved torrent match", "infoHash", hash, "anilistId", body.AniListID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) handleAdminLibraryResetTorrentMatch(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("infoHash")))
	if err := s.catalog.ResetTorrentMatch(r.Context(), hash); err != nil {
		if errors.Is(err, catalog.ErrTorrentNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin reset torrent match", "infoHash", hash)
	writeJSON(w, http.StatusOK, map[string]string{"status": "reset"})
}

func (s *Server) handleAdminLibraryListReleases(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("infoHash")))
	units, err := s.catalog.ListReleaseUnits(r.Context(), hash)
	if err != nil {
		if errors.Is(err, catalog.ErrTorrentNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, catalog.ReleaseUnitsResponse{InfoHash: hash, Units: units})
}

func (s *Server) handleAdminLibraryUpdateRelease(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	var body struct {
		ReleaseKey string  `json:"releaseKey"`
		Volume     *string `json:"volume"`
		Chapter    *string `json:"chapter"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	hash := strings.ToLower(strings.TrimSpace(r.PathValue("infoHash")))
	if err := s.catalog.UpdateReleaseUnitOverride(r.Context(), hash, body.ReleaseKey, body.Volume, body.Chapter); err != nil {
		if errors.Is(err, catalog.ErrTorrentNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}

func (s *Server) handleAdminLibraryUpdateTorrentCategory(w http.ResponseWriter, r *http.Request) {
	if s.catalog == nil {
		writeError(w, http.StatusServiceUnavailable, "catalog service unavailable")
		return
	}
	var body struct {
		Category string `json:"category"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if err := s.catalog.UpdateTorrentCategory(r.Context(), r.PathValue("infoHash"), body.Category); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "category": body.Category})
}
