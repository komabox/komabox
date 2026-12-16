// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/transfer"
)

type downloadView struct {
	transfer.Status
	SeriesID      string                    `json:"seriesId,omitempty"`
	SelectedFiles []int                     `json:"selectedFiles"`
	Files         []store.TorrentFileRecord `json:"files,omitempty"`
}

type debridDownloadView struct {
	debrid.UserTorrent
	SeriesID string `json:"seriesId,omitempty"`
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

	if s.transfers != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses, err := s.transfers.ListStatus(ctx)
			if err != nil {
				p2pErr = err
				return
			}
			var seriesByHash map[string]string
			if s.catalog != nil && len(statuses) > 0 {
				lookups := make([]catalog.TorrentSeriesLookup, 0, len(statuses))
				for _, st := range statuses {
					lookups = append(lookups, catalog.TorrentSeriesLookup{
						InfoHash:      st.InfoHash,
						FallbackTitle: st.Name,
					})
				}
				seriesByHash = s.catalog.ResolveSeriesForTorrents(ctx, lookups)
			}
			views := make([]downloadView, 0, len(statuses))
			for _, st := range statuses {
				hash := strings.ToLower(strings.TrimSpace(st.InfoHash))
				views = append(views, downloadView{
					Status:        st,
					SeriesID:      seriesByHash[hash],
					SelectedFiles: st.SelectedFiles,
					Files:         s.transfers.ListTorrentFiles(ctx, st.InfoHash),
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
			matched := make([]debrid.UserTorrent, 0, len(items))
			lookups := make([]catalog.TorrentSeriesLookup, 0, len(items))
			for _, item := range items {
				hash := strings.ToLower(strings.TrimSpace(item.Hash))
				if _, ok := initiated[hash]; ok {
					matched = append(matched, item)
					lookups = append(lookups, catalog.TorrentSeriesLookup{
						InfoHash:      hash,
						FallbackTitle: item.Name,
					})
				}
			}
			var seriesByHash map[string]string
			if s.catalog != nil && len(lookups) > 0 {
				seriesByHash = s.catalog.ResolveSeriesForTorrents(ctx, lookups)
			}
			for _, item := range matched {
				hash := strings.ToLower(strings.TrimSpace(item.Hash))
				debTorrents = append(debTorrents, debridDownloadView{
					UserTorrent: item,
					SeriesID:    seriesByHash[hash],
				})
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

func (s *Server) handleAdminStartDownload(w http.ResponseWriter, r *http.Request) {
	if s.transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfer engine unavailable")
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

	req := transfer.StartRequest{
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
		req.InfoHash = strings.ToLower(strings.TrimSpace(payload.InfoHash))
		req.FallbackTitle = payload.Torrent
		if payload.DirPrefix != "" {
			req.DirPrefix = payload.DirPrefix
			req.FileIndices = nil
			req.AllFiles = false
		} else if payload.FileIndex >= 0 {
			req.FileIndices = []int{payload.FileIndex}
			req.DirPrefix = ""
			req.AllFiles = false
		}
	}

	if req.InfoHash == "" {
		writeError(w, http.StatusBadRequest, "infoHash or releaseToken is required")
		return
	}

	source, st, err := s.transfers.Start(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	adminLogger.InfoContext(r.Context(), "admin started local download",
		"infoHash", req.InfoHash,
		"source", source,
		"pinned", pinned,
		"allFiles", req.AllFiles,
		"fileCount", len(req.FileIndices),
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"source":   source,
		"download": st,
	})
}

func (s *Server) handleAdminPause(w http.ResponseWriter, r *http.Request) {
	if s.transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfer engine unavailable")
		return
	}
	if err := s.transfers.Pause(r.Context(), r.PathValue("infoHash")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

func (s *Server) handleAdminResume(w http.ResponseWriter, r *http.Request) {
	if s.transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfer engine unavailable")
		return
	}
	source, st, err := s.transfers.Resume(r.Context(), r.PathValue("infoHash"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "resumed",
		"source":   source,
		"download": st,
	})
}

func (s *Server) handleAdminPin(w http.ResponseWriter, r *http.Request) {
	if s.storage == nil {
		writeError(w, http.StatusServiceUnavailable, "storage manager unavailable")
		return
	}
	var body struct {
		Pinned bool `json:"pinned"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	if err := s.storage.SetPinned(r.Context(), r.PathValue("infoHash"), body.Pinned); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !body.Pinned {
		bg := context.WithoutCancel(r.Context())
		go func() {
			if err := s.storage.EnforceStorageLimit(bg); err != nil {
				adminLogger.WarnContext(bg, "failed to enforce storage limit after unpin", "err", err)
			}
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "pinned": body.Pinned})
}

func (s *Server) handleAdminSetFiles(w http.ResponseWriter, r *http.Request) {
	if s.transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfer engine unavailable")
		return
	}
	var body struct {
		SelectedFiles []int `json:"selectedFiles"`
	}
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json body")
		return
	}
	source, st, err := s.transfers.SetSelectedFiles(r.Context(), r.PathValue("infoHash"), body.SelectedFiles)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(body.SelectedFiles) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "selectedFiles": []int{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "ok",
		"source":        source,
		"selectedFiles": st.SelectedFiles,
		"download":      st,
	})
}

func (s *Server) handleAdminRemove(w http.ResponseWriter, r *http.Request) {
	if s.transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfer engine unavailable")
		return
	}
	deleteFiles := strings.EqualFold(r.URL.Query().Get("deleteFiles"), "true")
	if err := s.transfers.Remove(r.Context(), r.PathValue("infoHash"), deleteFiles); err != nil {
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
