// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"encoding/json"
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

func TestHandleReposEndpoint(t *testing.T) {
	dir := t.TempDir()
	mihonDir := filepath.Join(dir, "mihon")
	if err := os.MkdirAll(mihonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mihonDir, "index.min.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	srv := &Server{rt: testRuntime(t, config.Config{Bootstrap: config.Bootstrap{
		RepoDir:   dir,
		PublicURL: "https://komabox.example.test",
	}})}
	handler := srv.withAPIAuth(srv.handleRepos)

	req := httptest.NewRequest(http.MethodGet, "http://internal.local/api/v1/repos", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Repos     map[string]string `json:"repos"`
		ServerURL string            `json:"serverUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal repos: %v", err)
	}
	if got := payload.Repos["mihon"]; got != "https://komabox.example.test/repo/mihon/index.min.json" {
		t.Fatalf("mihon url = %q", got)
	}
	if got := payload.Repos["aidoku"]; got != publicRepoBaseURL+"/aidoku/index.json" {
		t.Fatalf("aidoku url = %q", got)
	}
	if got := payload.ServerURL; got != "https://komabox.example.test" {
		t.Fatalf("serverUrl = %q, want https://komabox.example.test", got)
	}
}

func TestRepoURLsFallsBackToPublicForLoopbackBaseURL(t *testing.T) {
	dir := t.TempDir()
	indexFiles := map[string]string{
		"mihon":        "index.min.json",
		"aidoku":       "index.json",
		"paperback":    "versioning.json",
		"paperback-08": "versioning.json",
	}
	for client, file := range indexFiles {
		clientDir := filepath.Join(dir, client)
		if err := os.MkdirAll(clientDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(clientDir, file), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, baseURL := range []string{
		"http://localhost:4511",
		"http://127.0.0.1:4511",
		"http://127.0.1.1:4511",
		"https://[::1]:4511",
	} {
		got := repoURLs(dir, baseURL)
		for client, file := range indexFiles {
			want := publicRepoBaseURL + "/" + client + "/" + file
			if got[client] != want {
				t.Fatalf("%s: %s url = %q, want %q", baseURL, client, got[client], want)
			}
		}
	}
}

func TestHandleReposEndpointRequestHost(t *testing.T) {
	dir := t.TempDir()
	mihonDir := filepath.Join(dir, "mihon")
	if err := os.MkdirAll(mihonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mihonDir, "index.min.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := &Server{rt: testRuntime(t, config.Config{Bootstrap: config.Bootstrap{RepoDir: dir}})}
	handler := srv.withAPIAuth(srv.handleRepos)

	for _, tc := range []struct {
		name         string
		host         string
		proto        string
		expect       string
		expectServer string
	}{
		{name: "http", host: "lan.example.test:4511", expect: "http://lan.example.test:4511/repo/mihon/index.min.json", expectServer: "http://lan.example.test:4511"},
		{name: "forwarded https", host: "lan.example.test:4511", proto: "https", expect: "https://lan.example.test:4511/repo/mihon/index.min.json", expectServer: "https://lan.example.test:4511"},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/api/v1/repos", nil)
		req.Host = tc.host
		if tc.proto != "" {
			req.Header.Set("X-Forwarded-Proto", tc.proto)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d", tc.name, rec.Code)
		}
		var payload struct {
			Repos     map[string]string `json:"repos"`
			ServerURL string            `json:"serverUrl"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		if got := payload.Repos["mihon"]; got != tc.expect {
			t.Fatalf("%s: mihon url = %q, want %q", tc.name, got, tc.expect)
		}
		if got := payload.ServerURL; got != tc.expectServer {
			t.Fatalf("%s: serverUrl = %q, want %q", tc.name, got, tc.expectServer)
		}
	}
}

func TestHandleReposEndpointRequiresAPIToken(t *testing.T) {
	srv := &Server{rt: testRuntime(t, config.Config{Bootstrap: config.Bootstrap{APIToken: "secret-access-token"}})}
	handler := srv.withAPIAuth(srv.handleRepos)

	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/repos", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/repos", nil)
	req2.Header.Set("Authorization", "Bearer secret-access-token")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d, want 200", rec2.Code)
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

	srv := &Server{rt: testRuntime(t, config.Config{Bootstrap: config.Bootstrap{RepoDir: dir}})}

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
