// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package web embeds the compiled Komabox SPA assets and serves them with client-side route fallback.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var assets embed.FS

// Handler returns an http.Handler serving the embedded SPA with index.html fallback for client routes.
func Handler() http.Handler {
	distFS, err := fs.Sub(assets, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(distFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		reqPath := r.URL.Path
		if strings.HasPrefix(reqPath, "/api/") || strings.HasPrefix(reqPath, "/admin/api/") || strings.HasPrefix(reqPath, "/repo/") {
			http.NotFound(w, r)
			return
		}

		clean := strings.TrimPrefix(path.Clean("/"+reqPath), "/")
		if clean == "" || clean == "." {
			serveIndex(w, distFS)
			return
		}

		if info, statErr := fs.Stat(distFS, clean); statErr == nil && !info.IsDir() {
			switch clean {
			case "manifest.webmanifest":
				w.Header().Set("Content-Type", "application/manifest+json")
				w.Header().Set("Cache-Control", "no-cache")
			case "sw.js":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache")
			}
			if strings.HasPrefix(clean, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			fileServer.ServeHTTP(w, r)
			return
		}

		// Missing static asset files should 404 rather than returning index.html.
		if strings.HasPrefix(clean, "assets/") || path.Ext(clean) != "" {
			http.NotFound(w, r)
			return
		}

		serveIndex(w, distFS)
	})
}

func serveIndex(w http.ResponseWriter, distFS fs.FS) {
	data, err := fs.ReadFile(distFS, "index.html")
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
