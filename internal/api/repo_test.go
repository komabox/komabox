// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/komabox/komabox/internal/config"
)

func TestRepoURLsIncludesPaperbackVersions(t *testing.T) {
	dir := t.TempDir()
	for _, client := range []string{"paperback", "paperback-08"} {
		clientDir := filepath.Join(dir, client)
		if err := os.MkdirAll(clientDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(clientDir, "versioning.json"), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := repoURLs(dir, "http://komabox.local")
	if got["paperback"] != "http://komabox.local/repo/paperback/versioning.json" {
		t.Fatalf("paperback url = %q", got["paperback"])
	}
	if got["paperback-08"] != "http://komabox.local/repo/paperback-08/versioning.json" {
		t.Fatalf("paperback-08 url = %q", got["paperback-08"])
	}
	if got["mihon"] != publicRepoBaseURL+"/mihon/index.min.json" {
		t.Fatalf("mihon fallback url = %q", got["mihon"])
	}
}

func TestHandleRepoFilePaperback08(t *testing.T) {
	dir := t.TempDir()
	pb08Dir := filepath.Join(dir, "paperback-08")
	if err := os.MkdirAll(pb08Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pb08Dir, "versioning.json"), []byte(`{"url":"__BASE_URL__"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := &Server{
		cfg: config.Config{RepoDir: dir},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repo/{client}/{path...}", srv.handleRepoFile)

	req := httptest.NewRequest(http.MethodGet, "http://example.test/repo/paperback-08/versioning.json", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); body != `{"url":"http://example.test"}` {
		t.Fatalf("body = %q", body)
	}
}
