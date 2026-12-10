// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) handleRepoFile(w http.ResponseWriter, r *http.Request) {
	clientName := strings.TrimSpace(r.PathValue("client"))
	switch clientName {
	case "mihon", "aidoku", "paperback", "paperback-08":
	default:
		http.NotFound(w, r)
		return
	}

	rel := strings.TrimPrefix(filepath.Clean("/"+r.PathValue("path")), "/")
	if rel == "" || rel == "." {
		switch clientName {
		case "mihon":
			rel = "index.min.json"
		case "aidoku":
			rel = "index.json"
		case "paperback", "paperback-08":
			rel = "versioning.json"
		}
	}

	cfg := s.getConfig()
	baseDir := filepath.Clean(filepath.Join(cfg.RepoDir, clientName))
	target := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(rel)))
	if target != baseDir && !strings.HasPrefix(target, baseDir+string(filepath.Separator)) {
		http.NotFound(w, r)
		return
	}

	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}

	if strings.HasSuffix(strings.ToLower(target), ".json") {
		raw, err := os.ReadFile(target)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		baseURL := s.resolveBaseURL(r)
		rendered := bytes.ReplaceAll(raw, []byte("__BASE_URL__"), []byte(baseURL))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rendered)
		return
	}

	http.ServeFile(w, r, target)
}

func (s *Server) resolveBaseURL(r *http.Request) string {
	if extURL := strings.TrimRight(strings.TrimSpace(s.getConfig().ExtensionDefaultURL), "/"); extURL != "" {
		return extURL
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost:4511"
	}
	return scheme + "://" + host
}
