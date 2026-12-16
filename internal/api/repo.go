// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func (s *Server) handleRepos(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	baseURL := s.resolveBaseURL(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"serverUrl": baseURL,
		"repos":     repoURLs(cfg.RepoDir, baseURL),
	})
}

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
		escapedBaseURL := baseURL
		if rawJSON, encErr := json.Marshal(baseURL); encErr == nil && len(rawJSON) >= 2 {
			escapedBaseURL = string(rawJSON[1 : len(rawJSON)-1])
		}
		rendered := bytes.ReplaceAll(raw, []byte("__BASE_URL__"), []byte(escapedBaseURL))
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rendered)
		return
	}

	http.ServeFile(w, r, target)
}

func isLoopbackURL(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) resolveBaseURL(r *http.Request) string {
	if publicURL := strings.TrimRight(strings.TrimSpace(s.getConfig().PublicURL), "/"); publicURL != "" {
		return publicURL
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
