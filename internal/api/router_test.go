// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/reload"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/stream"
	"github.com/komabox/komabox/internal/transfer"
	"github.com/komabox/komabox/web"
)

const testAdminKey = "test-admin-key-at-least-32-characters"

func withTestAdmin(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			r.Header.Set("Authorization", "Bearer "+testAdminKey)
		}
		h.ServeHTTP(w, r)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type stubEnricher struct{}

func (stubEnricher) SearchManga(_ context.Context, _ string, _ int) ([]metadata.SeriesMetadata, error) {
	return nil, nil
}
func (stubEnricher) GetMangaByID(_ context.Context, id int) (metadata.SeriesMetadata, error) {
	return metadata.SeriesMetadata{AniListID: id, Title: "Sample Series"}, nil
}
func (stubEnricher) MatchTitle(_ context.Context, title string) (metadata.SeriesMetadata, float64, error) {
	if nyaa.NormalizeTitle(title) == "sample series" {
		return metadata.SeriesMetadata{AniListID: 777, Title: "Sample Series"}, 1.0, nil
	}
	return metadata.SeriesMetadata{}, 0, nil
}

func TestAPIRoutesAndAuth(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/501">[GroupA] Sample Series Vol. 01 (CBZ)</a></td>
		<td><a href="/download/501.torrent">dl</a><a href="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">m</a></td>
		<td>40.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>15</td><td>1</td><td>40</td>
	</tr>
</tbody></table></body></html>`

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	cat := catalog.NewService(st, nyaaClient, stubEnricher{})

	cfg := config.Load()
	cfg.APIToken = "secret-token"
	cfg.NyaaURL = "https://mirror.example.test"
	router := NewRouter(testRuntime(t, cfg), st, cat, nil)

	// /healthz remains accessible without token, but omits nyaaUrl when auth is enabled.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("mirror.example.test")) || bytes.Contains(rec.Body.Bytes(), []byte(`"nyaaUrl"`)) {
		t.Fatalf("expected unauthenticated /healthz to omit nyaaUrl, got %s", rec.Body.String())
	}

	// Authenticated /healthz includes nyaaUrl.
	healthReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	healthReq.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, healthReq)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("mirror.example.test")) {
		t.Fatalf("expected authenticated /healthz to include nyaaUrl, got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// /api/v1/browse requires auth when APIToken is configured.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browse", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/browse?sort=seeders&category=3_1&page=1", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/browse, got %d body=%s", rec.Code, rec.Body.String())
	}

	var browseResp catalog.BrowseResult
	if err := json.Unmarshal(rec.Body.Bytes(), &browseResp); err != nil {
		t.Fatalf("unmarshal browse response: %v", err)
	}
	if len(browseResp.Items) != 1 || browseResp.Items[0].ID != "al:777" {
		t.Fatalf("unexpected browse items: %+v", browseResp.Items)
	}

	// Manga detail and releases endpoints.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/manga/al:777", nil)
	req.Header.Set("X-API-Token", "secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/manga/al:777, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/manga/al:777/releases?uncached=p2p", nil)
	req.Header.Set("X-API-Token", "secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on releases, got %d body=%s", rec.Code, rec.Body.String())
	}
	var releasesResp struct {
		Releases []struct {
			ReleaseToken string `json:"releaseToken"`
			TorrentSize  int64  `json:"torrentSize"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &releasesResp); err != nil {
		t.Fatalf("unmarshal releases: %v", err)
	}
	if len(releasesResp.Releases) == 0 || releasesResp.Releases[0].ReleaseToken == "" || releasesResp.Releases[0].TorrentSize <= 0 {
		t.Fatalf("unexpected releases payload: %+v", releasesResp.Releases)
	}

	// Query-string ?token= is rejected on JSON API routes (headers required).
	req = httptest.NewRequest(http.MethodGet, "/api/v1/release/"+releasesResp.Releases[0].ReleaseToken+"/series?token=secret-token", nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when using ?token= on JSON route, got %d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/release/"+releasesResp.Releases[0].ReleaseToken+"/series", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on release series lookup with header, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resolveResp struct {
		SeriesID string `json:"seriesId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resolveResp); err != nil || resolveResp.SeriesID != "al:777" {
		t.Fatalf("expected al:777 from release lookup, got %+v err=%v", resolveResp, err)
	}

	// When only APIToken is set and AdminKey is unset, /admin/api/* is disabled (403).
	req = httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on /admin/api/overview when only APIToken is set, got %d body=%s", rec.Code, rec.Body.String())
	}

	// When only AdminKey is set and APIToken is unset: /admin/api/* requires AdminKey, while /api/v1/* is open.
	cfg.AdminKey = "admin-only-key"
	cfg.APIToken = ""
	adminOnlyRouter := NewRouter(testRuntime(t, cfg), st, cat, nil)

	// /api/v1/browse is open (200) without any token when APIToken is unset.
	rec = httptest.NewRecorder()
	adminOnlyRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browse", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /api/v1/browse when only AdminKey is set and APIToken is unset, got %d", rec.Code)
	}
	// /admin/api/overview requires AdminKey (and rejects ?token=).
	rec = httptest.NewRecorder()
	adminOnlyRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/overview?token=admin-only-key", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /admin/api/overview with query token, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil)
	req.Header.Set("Authorization", "Bearer admin-only-key")
	rec = httptest.NewRecorder()
	adminOnlyRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /admin/api/overview with AdminKey, got %d body=%s", rec.Code, rec.Body.String())
	}

	// When both AdminKey and APIToken are set: APIToken cannot access /admin/api/*, while AdminKey is accepted via header on /api/v1/*.
	cfg.APIToken = "client-token"
	dualRouter := NewRouter(testRuntime(t, cfg), st, cat, nil)

	req = httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil)
	req.Header.Set("Authorization", "Bearer client-token")
	rec = httptest.NewRecorder()
	dualRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected client APIToken to be rejected on /admin/api/overview, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/browse", nil)
	req.Header.Set("Authorization", "Bearer admin-only-key")
	rec = httptest.NewRecorder()
	dualRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected AdminKey header to be accepted on /api/v1/browse, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/browse", nil)
	req.Header.Set("Authorization", "Bearer client-token")
	rec = httptest.NewRecorder()
	dualRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected APIToken to access /api/v1/browse, got %d", rec.Code)
	}
}

func TestAuthCheckEndpoints(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "auth-check.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.APIToken = "client-token"
	cfg.AdminKey = "admin-key"
	router := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)

	check := func(name, path, token string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: expected %d, got %d body=%s", name, want, rec.Code, rec.Body.String())
		}
	}

	check("api missing token", "/api/v1/auth-check", "", http.StatusUnauthorized)
	check("api wrong token", "/api/v1/auth-check", "wrong", http.StatusUnauthorized)
	check("api client token", "/api/v1/auth-check", "client-token", http.StatusOK)
	check("api admin key", "/api/v1/auth-check", "admin-key", http.StatusOK)
	check("admin missing token", "/admin/api/auth-check", "", http.StatusUnauthorized)
	check("admin wrong token", "/admin/api/auth-check", "wrong", http.StatusUnauthorized)
	check("admin client token", "/admin/api/auth-check", "client-token", http.StatusUnauthorized)
	check("admin key", "/admin/api/auth-check", "admin-key", http.StatusOK)

	cfg.APIToken = ""
	cfg.AdminKey = "admin-key"
	adminOnlyRouter := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)
	rec := httptest.NewRecorder()
	adminOnlyRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth-check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected open api auth-check without APIToken, got %d body=%s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodGet, "/admin/api/auth-check", nil)
	req.Header.Set("Authorization", "Bearer admin-key")
	rec = httptest.NewRecorder()
	adminOnlyRouter.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin auth-check with AdminKey, got %d body=%s", rec.Code, rec.Body.String())
	}

	cfg.AdminKey = ""
	headlessRouter := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)
	rec = httptest.NewRecorder()
	headlessRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/auth-check", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on admin auth-check when AdminKey is blank, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAuthErrorCodes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "auth-codes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.APIToken = "client-token"
	cfg.AdminKey = "admin-key"
	router := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)

	check := func(name, method, path string, headers map[string]string, wantCode, wantError string) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: expected 401, got %d body=%s", name, rec.Code, rec.Body.String())
		}
		var payload struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("%s: decode body: %v (body=%s)", name, err, rec.Body.String())
		}
		if payload.Code != wantCode || payload.Error != wantError {
			t.Fatalf("%s: expected error=%q code=%q, got error=%q code=%q", name, wantError, wantCode, payload.Error, payload.Code)
		}
	}

	check("api missing token", http.MethodGet, "/api/v1/browse", nil, "access_token_required", "access token required")
	check("api wrong bearer token", http.MethodGet, "/api/v1/browse", map[string]string{"Authorization": "Bearer wrong"}, "invalid_access_token", "invalid access token")
	check("api wrong header token", http.MethodGet, "/api/v1/browse", map[string]string{"X-API-Token": "wrong"}, "invalid_access_token", "invalid access token")
	check("api query token rejected as missing header", http.MethodGet, "/api/v1/browse?token=client-token", nil, "access_token_required", "access token required")
	check("page missing token", http.MethodGet, "/api/v1/stream/sample/pages/0", nil, "access_token_required", "access token required")
	check("page wrong header token", http.MethodGet, "/api/v1/stream/sample/pages/0", map[string]string{"Authorization": "Bearer wrong"}, "invalid_access_token", "invalid access token")
	check("page wrong query token", http.MethodGet, "/api/v1/stream/sample/pages/0?token=wrong", nil, "invalid_access_token", "invalid access token")
	check("page admin key rejected in query", http.MethodGet, "/api/v1/stream/sample/pages/0?token=admin-key", nil, "invalid_access_token", "invalid access token")
}

func TestStreamRoutesWithAdoptedStorage(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	_ = os.MkdirAll(torrentDir, 0o755)

	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, _ := zw.Create("01.jpg")
	_, _ = w.Write([]byte("sample-jpg-bytes"))
	_ = zw.Close()
	_ = os.WriteFile(filepath.Join(torrentDir, "Sample Series Vol. 01.cbz"), zbuf.Bytes(), 0o644)

	st, err := store.Open(filepath.Join(tmp, "api-stream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	if _, err := storageMgr.ScanStorage(context.Background()); err != nil {
		t.Fatal(err)
	}
	statuses, err := p2pMgr.ListStatus(context.Background())
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 adopted torrent, got %+v err=%v", statuses, err)
	}

	eng := stream.NewEngine(cfg, st, storageMgr, debrid.NewManager(nil, st), p2pMgr, nil)
	defer eng.Close()

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", nil)
	cat := catalog.NewService(st, nyaaClient, nil)
	router := NewRouter(testRuntime(t, cfg), st, cat, eng)

	tok, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  statuses[0].InfoHash,
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 01",
	})

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tok+"/pages", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /pages, got %d body=%s", rec.Code, rec.Body.String())
	}
	var pagesResp stream.PagesResult
	if err := json.Unmarshal(rec.Body.Bytes(), &pagesResp); err != nil {
		t.Fatal(err)
	}
	if !pagesResp.Ready || pagesResp.PageCount != 1 {
		t.Fatalf("unexpected pages response: %+v", pagesResp)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tok+"/pages/0", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "sample-jpg-bytes" {
		t.Fatalf("unexpected page 0 response: code=%d body=%q", rec.Code, rec.Body.String())
	}
	if cl := rec.Header().Get("Content-Length"); cl != "16" {
		t.Fatalf("expected Content-Length 16 on page 0, got %q", cl)
	}

	tokUncached, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  "3333333333333333333333333333333333333333",
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 02",
	})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tokUncached+"/pages?uncached=p2p", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on placeholder /pages, got %d body=%s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store on placeholder /pages, got %q", cc)
	}
	var phPagesResp stream.PagesResult
	if err := json.Unmarshal(rec.Body.Bytes(), &phPagesResp); err != nil {
		t.Fatal(err)
	}
	if phPagesResp.Ready || !phPagesResp.IsPlaceholder || phPagesResp.PageCount != 100 {
		t.Fatalf("unexpected placeholder pages response: %+v", phPagesResp)
	}
}

func TestAdminAPIRepoHostAndWebUI(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "admin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	repoMihon := filepath.Join(tmp, "repo", "mihon")
	_ = os.MkdirAll(repoMihon, 0o755)
	_ = os.WriteFile(filepath.Join(repoMihon, "index.min.json"), []byte(`{"baseUrl":"__BASE_URL__/repo/mihon"}`), 0o644)

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "cache")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.RepoDir = filepath.Join(tmp, "repo")
	cfg.AdminKey = testAdminKey

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", nil)
	debMgr := debrid.NewManager(nil, st)
	eng := stream.NewEngine(cfg, st, storageMgr, debMgr, p2pMgr, nil)
	defer eng.Close()

	transferMgr := transfer.NewManager(cfg, st, storageMgr, debMgr, p2pMgr, nyaaClient, nil)
	storageMgr.SetController(transferMgr)
	defer transferMgr.Close()
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:    testRuntime(t, cfg),
		Store:      st,
		Catalog:    catalog.NewService(st, nyaaClient, stubEnricher{}),
		Stream:     eng,
		Nyaa:       nyaaClient,
		Metadata:   stubEnricher{},
		Debrid:     debMgr,
		Storage:    storageMgr,
		Transfers:  transferMgr,
		WebHandler: web.Handler(),
	}))

	// Embedded Web UI index.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("<title>Komabox</title>")) {
		t.Fatalf("expected Web Admin UI HTML, got code=%d", rec.Code)
	}

	// Repo host __BASE_URL__ replacement (HTTP and reverse-proxy HTTPS).
	req := httptest.NewRequest(http.MethodGet, "/repo/mihon/index.min.json", nil)
	req.Host = "komabox.local:4511"
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("http://komabox.local:4511/repo/mihon")) {
		t.Fatalf("unexpected repo index response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	reqHTTPS := httptest.NewRequest(http.MethodGet, "/repo/mihon/index.min.json", nil)
	reqHTTPS.Host = "komabox.example.test"
	reqHTTPS.Header.Set("X-Forwarded-Proto", "https")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqHTTPS)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("https://komabox.example.test/repo/mihon")) {
		t.Fatalf("unexpected forwarded https repo index response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Admin settings hot-update.
	putReq := httptest.NewRequest(http.MethodPut, "/admin/api/settings", bytes.NewBufferString(`{"nyaaUrl":"https://mirror2.example.test","defaultUncachedPolicy":"hide","defaultSort":"latest","defaultCategory":"3_3","seriesAdminMode":"admin","storageLimitBytes":0,"debridCacheLimitBytes":0}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("mirror2.example.test")) || !bytes.Contains(rec.Body.Bytes(), []byte(`"defaultSort":"id"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"defaultCategory":"3_3"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"seriesAdminMode":"admin"`)) {
		t.Fatalf("unexpected settings update response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// /healthz reflects updated defaultSort, defaultCategory, and seriesAdminMode.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"defaultSort":"id"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"defaultCategory":"3_3"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"seriesAdminMode":"admin"`)) {
		t.Fatalf("unexpected healthz response: code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Admin mapping override.
	mapReq := httptest.NewRequest(http.MethodPut, "/admin/api/mappings", bytes.NewBufferString(`{"normalizedTitle":"sample series","anilistId":777}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, mapReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on mapping override, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Admin overview.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"storageLimitBytes":0`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"storage":`)) {
		t.Fatalf("unexpected overview response: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestDefaultBrowseOrderFallback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "browse-order.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/501">[GroupA] Sample Series Vol. 01 (CBZ)</a></td>
		<td><a href="/download/501.torrent">dl</a><a href="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">m</a></td>
		<td>40.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>15</td><td>1</td><td>40</td>
	</tr>
</tbody></table></body></html>`

	var seenSorts []string
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seenSorts = append(seenSorts, r.URL.Query().Get("s"))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	cat := catalog.NewService(st, nyaaClient, stubEnricher{})

	cfg := config.Load()
	cfg.NyaaURL = "https://mirror.example.test"
	cfg.DefaultSort = config.SortLatest
	router := NewRouter(testRuntime(t, cfg), st, cat, nil)

	// Omitting sort uses server DefaultSort ("id" -> Nyaa s=id).
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browse?category=3_1&page=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on default browse, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Explicit sort overrides DefaultSort.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browse?sort=seeders&category=3_1&page=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on explicit browse, got %d body=%s", rec.Code, rec.Body.String())
	}

	if len(seenSorts) != 2 || seenSorts[0] != nyaa.SortLatest || seenSorts[1] != nyaa.SortSeeders {
		t.Fatalf("unexpected upstream sort queries: %+v", seenSorts)
	}
}

func TestReleasesDiscoverQueryParam(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "discover-api.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	if err := st.UpsertTorrents(context.Background(), []store.TorrentRecord{{
		InfoHash:    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		NyaaID:      501,
		Title:       "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category:    nyaa.CategoryEnglish,
		Seeders:     15,
		PublishedAt: 1700000100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/502">[GroupB] Sample Series Vol. 02 (CBZ)</a></td>
		<td><a href="/download/502.torrent">dl</a><a href="magnet:?xt=urn:btih:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb">m</a></td>
		<td>42.0 MiB</td><td data-timestamp="1700000200">2023-11-14 22:16</td><td>25</td><td>1</td><td>50</td>
	</tr>
</tbody></table></body></html>`

	var queries []string
	var sorts []string
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/download/501.torrent" || r.URL.Path == "/download/502.torrent" {
				return &http.Response{StatusCode: 404, Body: io.NopCloser(bytes.NewBufferString("missing"))}, nil
			}
			queries = append(queries, r.URL.Query().Get("q"))
			sorts = append(sorts, r.URL.Query().Get("s"))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	cat := catalog.NewService(st, nyaaClient, stubEnricher{})

	cfg := config.Load()
	cfg.NyaaURL = "https://mirror.example.test"
	router := NewRouter(testRuntime(t, cfg), st, cat, nil)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/manga/al:777/releases?uncached=p2p&discover=latest", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on discover releases, got %d body=%s", rec.Code, rec.Body.String())
	}
	if len(queries) != 1 || queries[0] != "Sample Series" || sorts[0] != nyaa.SortLatest {
		t.Fatalf("unexpected discover upstream call: queries=%+v sorts=%+v", queries, sorts)
	}
	var resp struct {
		Releases []struct {
			InfoHash string `json:"infoHash"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal releases: %v", err)
	}
	if len(resp.Releases) != 2 {
		t.Fatalf("expected 2 releases after discover, got %d: %+v", len(resp.Releases), resp.Releases)
	}
}

func TestDefaultCategoryFallback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "default-category.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	if err := st.UpsertTorrents(context.Background(), []store.TorrentRecord{
		{
			InfoHash:    "1111111111111111111111111111111111111111",
			NyaaID:      601,
			Title:       "[GroupA] Sample Series Vol. 01 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     20,
			PublishedAt: 1700000100,
		},
		{
			InfoHash:    "2222222222222222222222222222222222222222",
			NyaaID:      602,
			Title:       "[RawGroup] Sample Series Vol. 01",
			Category:    nyaa.CategoryRaw,
			Seeders:     30,
			PublishedAt: 1700000200,
		},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/601">[GroupA] Sample Series Vol. 01 (CBZ)</a></td>
		<td><a href="/download/601.torrent">dl</a><a href="magnet:?xt=urn:btih:1111111111111111111111111111111111111111">m</a></td>
		<td>40.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>20</td><td>1</td><td>40</td>
	</tr>
</tbody></table></body></html>`

	var seenCats []string
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, ".torrent") {
				return &http.Response{StatusCode: 404, Body: io.NopCloser(bytes.NewBufferString("missing"))}, nil
			}
			seenCats = append(seenCats, r.URL.Query().Get("c"))
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	cat := catalog.NewService(st, nyaaClient, stubEnricher{})

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cfg.NyaaURL = "https://mirror.example.test"
	cfg.DefaultCategory = config.CategoryEnglish
	cfg.HideUncachedTorrents = false
	cfg.DedupReleases = false
	router := withTestAdmin(NewRouter(testRuntime(t, cfg), st, cat, nil))

	// Browse omitting category uses DefaultCategory (3_1); "default" hits the same cache or sends 3_1 when nocache=1.
	for _, path := range []string{"/api/v1/browse?page=1", "/api/v1/browse?category=default&page=1&nocache=1", "/api/v1/browse?category=3_0&page=1"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	if len(seenCats) != 3 || seenCats[0] != nyaa.CategoryEnglish || seenCats[1] != nyaa.CategoryEnglish || seenCats[2] != nyaa.CategoryAllLiterature {
		t.Fatalf("unexpected upstream browse categories: %+v", seenCats)
	}

	// Releases omitting category defaults to DefaultCategory (3_1), excluding Raw (3_3).
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/manga/al:777/releases", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on releases default category, got %d body=%s", rec.Code, rec.Body.String())
	}
	var defaultRelResp struct {
		Releases []struct {
			Category string `json:"category"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &defaultRelResp); err != nil {
		t.Fatalf("unmarshal default releases: %v", err)
	}
	if len(defaultRelResp.Releases) != 1 || defaultRelResp.Releases[0].Category != nyaa.CategoryEnglish {
		t.Fatalf("expected only English release when category omitted, got %+v", defaultRelResp.Releases)
	}

	// Explicit category=3_0 overrides DefaultCategory and returns both English and Raw.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/manga/al:777/releases?category=3_0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on releases all category, got %d body=%s", rec.Code, rec.Body.String())
	}
	var allRelResp struct {
		Releases []struct {
			Category string `json:"category"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &allRelResp); err != nil {
		t.Fatalf("unmarshal all releases: %v", err)
	}
	if len(allRelResp.Releases) != 2 {
		t.Fatalf("expected 2 releases with explicit category=3_0, got %+v", allRelResp.Releases)
	}
}

func TestBrowseRecentSortRoute(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "recent-api.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	h2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: h1, NyaaID: 601, Title: "[GroupA] Older Series Vol. 01 (CBZ)", Category: nyaa.CategoryEnglish},
		{InfoHash: h2, NyaaID: 602, Title: "[GroupA] Newer Series Vol. 01 (CBZ)", Category: nyaa.CategoryRaw},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     h1,
		State:        "seeding",
		AddedAt:      100,
		LastAccessed: 100,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}
	if err := st.RecordDebridDownload(ctx, h2, time.Unix(200, 0).UTC()); err != nil {
		t.Fatalf("RecordDebridDownload failed: %v", err)
	}

	nyaaCalls := 0
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			nyaaCalls++
			return &http.Response{StatusCode: 500, Body: io.NopCloser(bytes.NewBufferString("unexpected"))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	cat := catalog.NewService(st, nyaaClient, nil)
	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	router := withTestAdmin(NewRouter(testRuntime(t, cfg), st, cat, nil))

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/browse?sort=recent&page=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on recent browse, got %d body=%s", rec.Code, rec.Body.String())
	}
	if nyaaCalls != 0 {
		t.Fatalf("expected zero upstream Nyaa requests for sort=recent, got %d", nyaaCalls)
	}

	var resp struct {
		Source string `json:"source"`
		Items  []struct {
			Title string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal recent browse: %v", err)
	}
	if resp.Source != "local" || len(resp.Items) != 2 || resp.Items[0].Title != "Newer Series" || resp.Items[1].Title != "Older Series" {
		t.Fatalf("unexpected recent browse response: %+v", resp)
	}
}

type stubDebridChecker struct {
	cached map[string]bool
}

func (s stubDebridChecker) CheckCached(_ context.Context, hashes []string) (map[string]bool, error) {
	out := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		if s.cached[h] {
			out[h] = true
		}
	}
	return out, nil
}

func TestReleaseFilterSettingsClientVsWebUI(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "release-filters.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hVol1HighSeeded := "1111111111111111111111111111111111111111"
	hVol1LowSeeded := "2222222222222222222222222222222222222222"
	hVol2ZeroSeedUncached := "3333333333333333333333333333333333333333"
	hChap1Seeded := "4444444444444444444444444444444444444444"

	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{
			InfoHash:    hVol1HighSeeded,
			NyaaID:      801,
			Title:       "[GroupA] Sample Series Vol. 01 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     100,
			PublishedAt: 1700000100,
		},
		{
			InfoHash:    hVol1LowSeeded,
			NyaaID:      802,
			Title:       "[GroupB] Sample Series Vol. 01 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     30,
			PublishedAt: 1700000200,
		},
		{
			InfoHash:    hVol2ZeroSeedUncached,
			NyaaID:      803,
			Title:       "[GroupB] Sample Series Vol. 02 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     0,
			PublishedAt: 1700000300,
		},
		{
			InfoHash:    hChap1Seeded,
			NyaaID:      804,
			Title:       "[GroupC] Sample Series Ch. 10 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     50,
			PublishedAt: 1700000400,
		},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample series",
		AniListID:       500,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}

	cat := catalog.NewService(st, nil, nil)
	cat.SetDebridChecker(stubDebridChecker{cached: map[string]bool{}})

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	router := withTestAdmin(NewRouter(testRuntime(t, cfg), st, cat, nil))

	// 1. Admin GET settings returns all three defaults as true.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /admin/api/settings, got %d", rec.Code)
	}
	var settingsResp struct {
		HideUncachedTorrents bool `json:"hideUncachedTorrents"`
		DedupReleases        bool `json:"dedupReleases"`
		HideChapters         bool `json:"hideChapters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &settingsResp); err != nil {
		t.Fatalf("unmarshal settings: %v", err)
	}
	if !settingsResp.HideUncachedTorrents || !settingsResp.DedupReleases || !settingsResp.HideChapters {
		t.Fatalf("expected default settings true, got %+v", settingsResp)
	}

	getReleaseHashes := func(url string) []string {
		t.Helper()
		r := httptest.NewRecorder()
		router.ServeHTTP(r, httptest.NewRequest(http.MethodGet, url, nil))
		if r.Code != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d body=%s", url, r.Code, r.Body.String())
		}
		var out struct {
			Releases []struct {
				InfoHash string `json:"infoHash"`
			} `json:"releases"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", url, err)
		}
		hashes := make([]string, 0, len(out.Releases))
		for _, item := range out.Releases {
			hashes = append(hashes, item.InfoHash)
		}
		return hashes
	}

	getReleaseShowAllFlag := func(url string) bool {
		t.Helper()
		r := httptest.NewRecorder()
		router.ServeHTTP(r, httptest.NewRequest(http.MethodGet, url, nil))
		if r.Code != http.StatusOK {
			t.Fatalf("expected 200 on %s, got %d body=%s", url, r.Code, r.Body.String())
		}
		var out struct {
			HasMoreForShowAll bool `json:"hasMoreForShowAll"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal %s: %v", url, err)
		}
		return out.HasMoreForShowAll
	}

	// 2. Client app request on matched series (default settings): hides 0-seed uncached Vol. 2 and Ch. 10; keeps highest-seeded Vol. 1 (100 seeds).
	clientHashes := getReleaseHashes("/api/v1/manga/al:500/releases")
	if len(clientHashes) != 1 || clientHashes[0] != hVol1HighSeeded {
		t.Fatalf("unexpected client releases with defaults: %+v", clientHashes)
	}

	// 2b. Client app request on indexer fallback (nyaa:sample-series) with default settings:
	// ignores HideChapters and DedupVolumes, still hides 0-seed uncached Vol. 2.
	fallbackHashes := getReleaseHashes("/api/v1/manga/nyaa:sample-series/releases")
	if len(fallbackHashes) != 3 {
		t.Fatalf("expected 3 releases on indexer fallback (Ch. 10 + both Vol. 1), got %+v", fallbackHashes)
	}

	// 3. Web UI request (?view=web) on matched series: bypasses HideUncached, DedupReleases, and HideChapters, returning all 4 releases.
	webHashes := getReleaseHashes("/api/v1/manga/al:500/releases?view=web")
	if len(webHashes) != 4 {
		t.Fatalf("unexpected web UI releases with defaults: %+v", webHashes)
	}

	// 3b. Show All request (?view=all): bypasses HideUncached, DedupVolumes, and HideChapters, returning all 4 releases.
	allViewHashes := getReleaseHashes("/api/v1/manga/al:500/releases?view=all")
	if len(allViewHashes) != 4 {
		t.Fatalf("expected all 4 releases for ?view=all with defaults, got %+v", allViewHashes)
	}
	if !getReleaseShowAllFlag("/api/v1/manga/al:500/releases?checkShowAll=1") {
		t.Fatal("expected checkShowAll default view to report more show-all releases with filters enabled")
	}
	if !getReleaseShowAllFlag("/api/v1/manga/al:500/releases?view=all&checkShowAll=1") {
		t.Fatal("expected view=all checkShowAll to report extra filtered-out releases")
	}

	// 4. Disable all three settings via PUT /admin/api/settings and verify hot-reload.
	putReq := httptest.NewRequest(http.MethodPut, "/admin/api/settings", bytes.NewBufferString(`{"hideUncachedTorrents":false,"dedupReleases":false,"hideChapters":false}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /admin/api/settings, got %d body=%s", rec.Code, rec.Body.String())
	}

	clientAllHashes := getReleaseHashes("/api/v1/manga/al:500/releases")
	if len(clientAllHashes) != 4 {
		t.Fatalf("expected all 4 releases for client after disabling filters, got %+v", clientAllHashes)
	}
	if getReleaseShowAllFlag("/api/v1/manga/al:500/releases?checkShowAll=1") {
		t.Fatal("expected checkShowAll default view to report no extra show-all releases when filters are disabled")
	}

	// 5. Runtime hide policy hides uncached releases in the default view, but full views bypass it.
	putReq = httptest.NewRequest(http.MethodPut, "/admin/api/settings", bytes.NewBufferString(`{"defaultUncachedPolicy":"hide"}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 setting hide policy, got %d body=%s", rec.Code, rec.Body.String())
	}
	if hiddenClient := getReleaseHashes("/api/v1/manga/al:500/releases"); len(hiddenClient) != 0 {
		t.Fatalf("expected hide policy to hide uncached releases in default view, got %+v", hiddenClient)
	}
	if allHidden := getReleaseHashes("/api/v1/manga/al:500/releases?view=all"); len(allHidden) != 4 {
		t.Fatalf("expected view=all to bypass hide policy, got %+v", allHidden)
	}
	if webHidden := getReleaseHashes("/api/v1/manga/al:500/releases?view=web"); len(webHidden) != 4 {
		t.Fatalf("expected view=web to bypass hide policy, got %+v", webHidden)
	}
	if !getReleaseShowAllFlag("/api/v1/manga/al:500/releases?view=all&checkShowAll=1") {
		t.Fatal("expected view=all checkShowAll to report extra filtered-out releases")
	}
}

func TestAdminServicesEndpoints(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "services.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	debMgr := debrid.NewMultiManager(nil, st)
	rt := testRuntime(t, cfg)
	reload.Subscribe(rt, reload.Targets{Debrid: debMgr, HTTP: http.DefaultClient})
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime: rt,
		Store:   st,
		Debrid:  debMgr,
	}))

	// 1. GET /admin/api/services lists registered TorBox provider as unconfigured.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/services", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /admin/api/services, got %d body=%s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Services []struct {
			ID                string            `json:"id"`
			Name              string            `json:"name"`
			Enabled           bool              `json:"enabled"`
			Configured        bool              `json:"configured"`
			Active            bool              `json:"active"`
			MaskedCredentials map[string]string `json:"maskedCredentials"`
		} `json:"services"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal services: %v", err)
	}
	if len(listResp.Services) != 5 || listResp.Services[0].ID != "torbox" || listResp.Services[0].Configured || listResp.Services[0].Active {
		t.Fatalf("unexpected initial services: %+v", listResp.Services)
	}
	expectedIDs := map[string]bool{"torbox": true, "realdebrid": true, "alldebrid": true, "premiumize": true, "debridlink": true}
	for _, svc := range listResp.Services {
		if !expectedIDs[svc.ID] {
			t.Fatalf("unexpected provider id %q in services list", svc.ID)
		}
		delete(expectedIDs, svc.ID)
	}
	if len(expectedIDs) != 0 {
		t.Fatalf("missing providers in services list: %+v", expectedIDs)
	}

	// 2. PUT /admin/api/services/torbox configures and activates TorBox.
	putReq := httptest.NewRequest(http.MethodPut, "/admin/api/services/torbox", bytes.NewBufferString(`{"enabled":true,"credentials":{"apiKey":"tb-1234567890"}}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /admin/api/services/torbox, got %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal updated services: %v", err)
	}
	if !listResp.Services[0].Configured || !listResp.Services[0].Active || listResp.Services[0].MaskedCredentials["apiKey"] == "" {
		t.Fatalf("expected active configured TorBox, got %+v", listResp.Services[0])
	}
	if !debMgr.Enabled() || debMgr.ProviderName() != "torbox" {
		t.Fatalf("expected live debrid manager enabled for torbox, got enabled=%v name=%q", debMgr.Enabled(), debMgr.ProviderName())
	}

	// 3. Toggling enabled=false disables TorBox without losing its saved key.
	putReq = httptest.NewRequest(http.MethodPut, "/admin/api/services/torbox", bytes.NewBufferString(`{"enabled":false}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on disable TorBox, got %d body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal disabled services: %v", err)
	}
	if !listResp.Services[0].Configured || listResp.Services[0].Active || listResp.Services[0].Enabled {
		t.Fatalf("expected configured-but-disabled TorBox, got %+v", listResp.Services[0])
	}
	if debMgr.Enabled() {
		t.Fatalf("expected live debrid manager disabled after toggle")
	}

	// 4. Configuring Real-Debrid and Premiumize activates them and supports reordering.
	for _, tc := range []struct {
		id  string
		key string
	}{
		{id: "realdebrid", key: "rd-secret-token"},
		{id: "premiumize", key: "pm-secret-key"},
	} {
		putReq = httptest.NewRequest(http.MethodPut, "/admin/api/services/"+tc.id, bytes.NewBufferString(`{"enabled":true,"credentials":{"apiKey":"`+tc.key+`"}}`))
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, putReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 configuring %s, got %d body=%s", tc.id, rec.Code, rec.Body.String())
		}
	}
	if names := debMgr.ProviderNames(); len(names) != 2 || names[0] != "premiumize" || names[1] != "realdebrid" {
		t.Fatalf("expected [premiumize realdebrid], got %+v", names)
	}
	orderReq := httptest.NewRequest(http.MethodPut, "/admin/api/services/order", bytes.NewBufferString(`{"order":["realdebrid","premiumize","torbox","alldebrid","debridlink"]}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, orderReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PUT /admin/api/services/order, got %d body=%s", rec.Code, rec.Body.String())
	}
	if names := debMgr.ProviderNames(); len(names) != 2 || names[0] != "realdebrid" || names[1] != "premiumize" {
		t.Fatalf("expected reordered [realdebrid premiumize], got %+v", names)
	}

	// 5. Unknown provider returns 404.
	putReq = httptest.NewRequest(http.MethodPut, "/admin/api/services/unknown", bytes.NewBufferString(`{"enabled":true}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, putReq)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown provider, got %d", rec.Code)
	}
}

type stubAdminDebridClient struct {
	torrents  []debrid.UserTorrent
	listCalls int
}

func (s *stubAdminDebridClient) Name() string             { return "torbox" }
func (s *stubAdminDebridClient) Enabled() bool            { return true }
func (s *stubAdminDebridClient) SupportsCacheCheck() bool { return true }
func (s *stubAdminDebridClient) CheckCached(_ context.Context, _ []string) (map[string]debrid.CachedTorrent, error) {
	return nil, nil
}
func (s *stubAdminDebridClient) ListUserTorrents(_ context.Context) ([]debrid.UserTorrent, error) {
	s.listCalls++
	return append([]debrid.UserTorrent(nil), s.torrents...), nil
}
func (s *stubAdminDebridClient) ResolveOrQueueFile(_ context.Context, _, _, _ string, _ bool) (debrid.ResolveResult, error) {
	return debrid.ResolveResult{}, nil
}

func TestAdminDownloadsFiltersDebridToInitiatedItems(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "downloads-debrid.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	hInitiated := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hExternal1 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hExternal2 := "cccccccccccccccccccccccccccccccccccccccc"

	stubClient := &stubAdminDebridClient{
		torrents: []debrid.UserTorrent{
			{ID: "1", Hash: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", Name: "Sample Series Vol. 1", Ready: true, Progress: 1, State: "cached"},
			{ID: "2", Hash: hExternal1, Name: "External Archive A", Ready: true, Progress: 1, State: "cached"},
			{ID: "3", Hash: hExternal2, Name: "External Archive B", Ready: false, Progress: 0.5, State: "downloading"},
		},
	}

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime: testRuntime(t, cfg),
		Store:   st,
		Debrid:  debrid.NewManager(stubClient, st),
	}))

	// 1. With no server-initiated debrid downloads, returns empty list and avoids querying provider.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/downloads", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /admin/api/downloads, got %d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Debrid      []debrid.UserTorrent `json:"debrid"`
		DebridError string               `json:"debridError"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal downloads: %v", err)
	}
	if len(resp.Debrid) != 0 || resp.DebridError != "" {
		t.Fatalf("expected empty debrid list with no error, got %+v err=%q", resp.Debrid, resp.DebridError)
	}
	if stubClient.listCalls != 0 {
		t.Fatalf("expected 0 provider calls when no debrid items initiated, got %d", stubClient.listCalls)
	}

	// 2. After recording one initiated hash, only that item is returned (case-insensitive hash match).
	if err := st.RecordDebridDownload(context.Background(), hInitiated, time.Now().UTC()); err != nil {
		t.Fatalf("RecordDebridDownload failed: %v", err)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/downloads", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /admin/api/downloads, got %d body=%s", rec.Code, rec.Body.String())
	}
	resp = struct {
		Debrid      []debrid.UserTorrent `json:"debrid"`
		DebridError string               `json:"debridError"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal downloads: %v", err)
	}
	if len(resp.Debrid) != 1 || resp.Debrid[0].ID != "1" {
		t.Fatalf("expected only initiated torrent ID=1, got %+v", resp.Debrid)
	}
	if stubClient.listCalls != 1 {
		t.Fatalf("expected 1 provider call, got %d", stubClient.listCalls)
	}

	// 3. Immediate repeat call hits the in-memory cache without re-querying provider.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/downloads", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on cached GET /admin/api/downloads, got %d", rec.Code)
	}
	if stubClient.listCalls != 1 {
		t.Fatalf("expected cached call to keep provider calls at 1, got %d", stubClient.listCalls)
	}

	// 4. Explicit refresh=true bypasses the cache.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/downloads?refresh=true", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on refresh GET /admin/api/downloads, got %d", rec.Code)
	}
	if stubClient.listCalls != 2 {
		t.Fatalf("expected refresh=true to trigger 2nd provider call, got %d", stubClient.listCalls)
	}
}

func TestAdminIndexerSearchAndImport(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "admin-indexer.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const hash = "e111111111111111111111111111111111111111"
	htmlPage := `<!doctype html><html><body><table class="torrent-list"><tbody>
<tr>
  <td><a href="/?c=3_1"></a></td>
  <td><a href="/view/5501">[ScanTeam] Deep Archive Vol. 01-10 (CBZ)</a></td>
  <td><a href="/download/5501.torrent">dl</a><a href="magnet:?xt=urn:btih:` + hash + `">m</a></td>
  <td>512.0 MiB</td>
  <td data-timestamp="1650000000">2022-04-15</td>
  <td>95</td><td>4</td><td>600</td>
</tr>
</tbody></table><ul class="pagination"><li class="next"><a href="/?p=4">»</a></li></ul></body></html>`

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "test-agent", &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(htmlPage)),
			}, nil
		}),
	})

	cat := catalog.NewService(st, nyaaClient, nil)
	cat.SetDebridChecker(stubDebridChecker{cached: map[string]bool{hash: true}})

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime: testRuntime(t, cfg),
		Store:   st,
		Catalog: cat,
		Nyaa:    nyaaClient,
	}))

	// 1. GET /admin/api/indexer/search returns raw page with checkDebrid=1.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/indexer/search?q=Deep+Archive&page=3&sort=seeders&checkDebrid=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /admin/api/indexer/search, got %d body=%s", rec.Code, rec.Body.String())
	}
	var searchResp catalog.IndexerSearchResult
	if err := json.Unmarshal(rec.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("unmarshal indexer search: %v", err)
	}
	if searchResp.Page != 3 || !searchResp.HasNextPage || len(searchResp.Items) != 1 {
		t.Fatalf("unexpected indexer search response: %+v", searchResp)
	}
	if searchResp.Items[0].InfoHash != hash || searchResp.Items[0].InCatalog {
		t.Fatalf("unexpected indexer item before import: %+v", searchResp.Items[0])
	}
	if searchResp.Items[0].DebridCached == nil || !*searchResp.Items[0].DebridCached {
		t.Fatalf("expected debridCached=true, got %+v", searchResp.Items[0])
	}

	// 2. POST /admin/api/indexer/import stores the torrent and returns its seriesId.
	payload := `{"torrent":{"infoHash":"` + hash + `","nyaaId":5501,"title":"[ScanTeam] Deep Archive Vol. 01-10 (CBZ)","category":"3_1","size":536870912,"sizeLabel":"512.0 MiB","seeders":95,"leechers":4,"completed":600,"publishedAt":1650000000},"inspect":false}`
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/api/indexer/import", strings.NewReader(payload)))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on POST /admin/api/indexer/import, got %d body=%s", rec.Code, rec.Body.String())
	}
	var importResp catalog.IndexerImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &importResp); err != nil {
		t.Fatalf("unmarshal indexer import: %v", err)
	}
	if importResp.InfoHash != hash || importResp.SeriesID != "nyaa:deep-archive" || len(importResp.Releases) != 1 {
		t.Fatalf("unexpected import response: %+v", importResp)
	}

	// 3. Re-querying search now reports inCatalog=true.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/indexer/search?q=Deep+Archive&page=3", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on 2nd GET /admin/api/indexer/search, got %d", rec.Code)
	}
	var searchResp2 catalog.IndexerSearchResult
	if err := json.Unmarshal(rec.Body.Bytes(), &searchResp2); err != nil {
		t.Fatalf("unmarshal 2nd indexer search: %v", err)
	}
	if len(searchResp2.Items) != 1 || !searchResp2.Items[0].InCatalog {
		t.Fatalf("expected inCatalog=true after import, got %+v", searchResp2.Items)
	}
}

func TestRepoURLPriority(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "repo-priority.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	repoMihon := filepath.Join(tmp, "repo", "mihon")
	if err := os.MkdirAll(repoMihon, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoMihon, "index.min.json"), []byte(`{"baseUrl":"__BASE_URL__"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	makeRouter := func(publicURL string) http.Handler {
		cfg := config.Load()
		cfg.AdminKey = testAdminKey
		cfg.DataDir = filepath.Join(tmp, "data")
		cfg.TorrentDir = filepath.Join(tmp, "torrents")
		cfg.RepoDir = filepath.Join(tmp, "repo")
		cfg.PublicURL = publicURL
		return withTestAdmin(NewRouterWithDeps(Dependencies{
			Runtime: testRuntime(t, cfg),
			Store:   st,
		}))
	}

	// 1. KOMABOX_PUBLIC_URL takes precedence over incoming request host for local repos,
	//    while missing local repos fall back to GitHub Pages.
	rWithPublicURL := makeRouter("https://komabox.example.test/")
	req := httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil)
	req.Host = "internal.local:4511"
	rec := httptest.NewRecorder()
	rWithPublicURL.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var ov struct {
		Repos     map[string]string `json:"repos"`
		ServerURL string            `json:"serverUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("unmarshal overview: %v", err)
	}
	if got := ov.Repos["mihon"]; got != "https://komabox.example.test/repo/mihon/index.min.json" {
		t.Fatalf("expected public URL for mihon, got %q", got)
	}
	if got := ov.Repos["aidoku"]; got != publicRepoBaseURL+"/aidoku/index.json" {
		t.Fatalf("expected GitHub Pages fallback for aidoku, got %q", got)
	}
	if got := ov.ServerURL; got != "https://komabox.example.test" {
		t.Fatalf("expected public URL serverUrl, got %q", got)
	}

	// Also verifies /repo/mihon/index.min.json substitutes KOMABOX_PUBLIC_URL.
	reqRepo := httptest.NewRequest(http.MethodGet, "/repo/mihon/index.min.json", nil)
	reqRepo.Host = "internal.local:4511"
	recRepo := httptest.NewRecorder()
	rWithPublicURL.ServeHTTP(recRepo, reqRepo)
	if recRepo.Code != http.StatusOK || !bytes.Contains(recRepo.Body.Bytes(), []byte(`"https://komabox.example.test"`)) {
		t.Fatalf("expected public URL in repo json, got code=%d body=%s", recRepo.Code, recRepo.Body.String())
	}

	// 2. When KOMABOX_PUBLIC_URL is unset, local repos use incoming HTTP request.
	rNoPublicURL := makeRouter("")
	req2 := httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil)
	req2.Host = "lan.example.test:4511"
	rec2 := httptest.NewRecorder()
	rNoPublicURL.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec2.Code)
	}
	ov.Repos = nil
	if err := json.Unmarshal(rec2.Body.Bytes(), &ov); err != nil {
		t.Fatalf("unmarshal overview 2: %v", err)
	}
	if got := ov.Repos["mihon"]; got != "http://lan.example.test:4511/repo/mihon/index.min.json" {
		t.Fatalf("expected request host URL for mihon, got %q", got)
	}
	if got := ov.Repos["aidoku"]; got != publicRepoBaseURL+"/aidoku/index.json" {
		t.Fatalf("expected GitHub Pages fallback for aidoku, got %q", got)
	}
	if got := ov.ServerURL; got != "http://lan.example.test:4511" {
		t.Fatalf("expected request host serverUrl, got %q", got)
	}
}

func TestAdminTestIndexerEndpoint(t *testing.T) {
	sampleHTML := `<html><body><table class="torrent-list"><tbody><tr>
		<td><a href="/?c=3_1">English</a></td>
		<td><a href="/view/1001" title="[Group] Sample Series Vol. 1">Sample Series Vol. 1</a></td>
		<td><a href="/download/1001.torrent">DL</a><a href="magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567">Mag</a></td>
		<td>120.5 MiB</td>
		<td data-timestamp="1700000000">2023-11-14</td>
		<td>25</td>
		<td>3</td>
		<td>100</td>
	</tr></tbody></table></body></html>`

	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Host {
			case "good-mirror.example.test":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/html"}},
					Body:       io.NopCloser(strings.NewReader(sampleHTML)),
				}, nil
			case "not-nyaa.example.test":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/html"}},
					Body:       io.NopCloser(strings.NewReader("<html><body>Hello world</body></html>")),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Body:       io.NopCloser(strings.NewReader("upstream error")),
				}, nil
			}
		}),
	}

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:    testRuntime(t, cfg),
		HTTPClient: httpClient,
	}))

	callTest := func(rawURL string) struct {
		OK          bool   `json:"ok"`
		URL         string `json:"url"`
		Source      string `json:"source"`
		ResultCount int    `json:"resultCount"`
		Error       string `json:"error"`
	} {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"url": rawURL})
		req := httptest.NewRequest(http.MethodPost, "/admin/api/indexer/test", bytes.NewReader(payload))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on POST /admin/api/indexer/test, got %d body=%s", rec.Code, rec.Body.String())
		}
		var out struct {
			OK          bool   `json:"ok"`
			URL         string `json:"url"`
			Source      string `json:"source"`
			ResultCount int    `json:"resultCount"`
			Error       string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		return out
	}

	// 1. Valid Nyaa-compatible mirror succeeds.
	okRes := callTest("https://good-mirror.example.test/")
	if !okRes.OK || okRes.Source != "html" || okRes.ResultCount != 1 {
		t.Fatalf("expected ok html result with 1 torrent, got %+v", okRes)
	}

	// 2. Non-Nyaa site fails validation.
	badRes := callTest("https://not-nyaa.example.test")
	if badRes.OK || badRes.Error == "" {
		t.Fatalf("expected failure for non-nyaa site, got %+v", badRes)
	}

	// 3. Invalid URL syntax fails fast.
	invalidRes := callTest("not-a-url")
	if invalidRes.OK || invalidRes.Error == "" {
		t.Fatalf("expected failure for invalid URL, got %+v", invalidRes)
	}
}

func TestAdminTestServiceEndpoint(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Authorization") == "Bearer good-tb-key" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"success":true,"data":[]}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"success":false,"detail":"invalid api key"}`)),
			}, nil
		}),
	}

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:    testRuntime(t, cfg),
		HTTPClient: httpClient,
	}))

	callTest := func(provider string, body string) struct {
		OK       bool   `json:"ok"`
		Provider string `json:"provider"`
		Error    string `json:"error"`
	} {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/admin/api/services/"+provider+"/test", strings.NewReader(body))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 on POST /admin/api/services/%s/test, got %d body=%s", provider, rec.Code, rec.Body.String())
		}
		var out struct {
			OK       bool   `json:"ok"`
			Provider string `json:"provider"`
			Error    string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		return out
	}

	// 1. Missing credentials returns ok:false cleanly.
	missing := callTest("torbox", `{}`)
	if missing.OK || missing.Error == "" {
		t.Fatalf("expected failure when credentials missing, got %+v", missing)
	}

	// 2. Valid draft key returns ok:true.
	okRes := callTest("torbox", `{"credentials":{"apiKey":"good-tb-key"}}`)
	if !okRes.OK || okRes.Provider != "torbox" {
		t.Fatalf("expected ok result for valid TorBox key, got %+v", okRes)
	}

	// 3. Invalid draft key returns ok:false with upstream error.
	badRes := callTest("torbox", `{"credentials":{"apiKey":"bad-tb-key"}}`)
	if badRes.OK || badRes.Error == "" {
		t.Fatalf("expected failure for invalid TorBox key, got %+v", badRes)
	}

	// 4. Unknown provider returns 404.
	rec404 := httptest.NewRecorder()
	router.ServeHTTP(rec404, httptest.NewRequest(http.MethodPost, "/admin/api/services/unknown/test", strings.NewReader(`{}`)))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown provider, got %d", rec404.Code)
	}
}

func TestSecurityPathTraversalAndSymlinks(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	seriesDir := filepath.Join(torrentDir, "Sample Series")
	_ = os.MkdirAll(seriesDir, 0o755)
	_ = os.WriteFile(filepath.Join(seriesDir, "01.jpg"), []byte("legit-page-bytes"), 0o644)

	secretDir := filepath.Join(tmp, "secret")
	_ = os.MkdirAll(secretDir, 0o755)
	secretFile := filepath.Join(secretDir, "private.png")
	_ = os.WriteFile(secretFile, []byte("SECRET-BYTES-OUTSIDE-TORRENT-DIR"), 0o644)

	// Place a symlink inside TorrentDir pointing to a secret image outside TorrentDir.
	_ = os.Symlink(secretFile, filepath.Join(seriesDir, "02.png"))

	st, err := store.Open(filepath.Join(tmp, "sec.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.AdminKey = "admin-secret-value-at-least-32-chars"
	cfg.APIToken = "client-token-value-at-least-32-chars"

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()
	if _, err := storageMgr.ScanStorage(context.Background()); err != nil {
		t.Fatal(err)
	}
	statuses, _ := p2pMgr.ListStatus(context.Background())
	if len(statuses) != 1 {
		t.Fatalf("expected 1 adopted torrent, got %+v", statuses)
	}

	eng := stream.NewEngine(cfg, st, storageMgr, debrid.NewManager(nil, st), p2pMgr, nil)
	defer eng.Close()
	cat := catalog.NewService(st, nyaa.NewClient("https://mirror.example.test", "t", nil), nil)
	router := NewRouter(testRuntime(t, cfg), st, cat, eng)

	// 1. Crafted unsigned base64 token with DirPrefix="../../secret" must be rejected.
	rawTraversal := `{"h":"` + statuses[0].InfoHash + `","i":-1,"d":"../../secret"}`
	// RawURLEncoding without padding.
	forgedTok := encodeBase64RawURL([]byte(rawTraversal))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+forgedTok+"/pages/0", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "SECRET-BYTES") {
		t.Fatalf("path traversal succeeded: status=%d body=%q", rec.Code, rec.Body.String())
	}

	// 2. Legitimate folder token must serve 01.jpg and MUST NOT expose symlinked 02.png.
	legitTok, err := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  statuses[0].InfoHash,
		FileIndex: -1,
		DirPrefix: "Sample Series",
	})
	if err != nil {
		t.Fatalf("EncodeReleaseToken failed: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+legitTok+"/pages", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on legit folder /pages, got %d body=%s", rec.Code, rec.Body.String())
	}
	var pagesResp stream.PagesResult
	if err := json.Unmarshal(rec.Body.Bytes(), &pagesResp); err != nil {
		t.Fatal(err)
	}
	if pagesResp.PageCount != 1 {
		t.Fatalf("expected symlinked image to be excluded (pageCount=1), got %+v", pagesResp)
	}

	// 3. Page image auth: ?token=APIToken works with Cache-Control: private, while ?token=AdminKey is rejected.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+legitTok+"/pages/0?token="+cfg.APIToken, nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "legit-page-bytes" {
		t.Fatalf("expected 200 with ?token=APIToken on page stream, got %d body=%q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=3600" {
		t.Fatalf("expected Cache-Control private on authenticated page stream, got %q", cc)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+legitTok+"/pages/0?token="+cfg.AdminKey, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when passing AdminKey in ?token= query param, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	adminPageReq := httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+legitTok+"/pages/0", nil)
	adminPageReq.Header.Set("Authorization", "Bearer "+cfg.AdminKey)
	router.ServeHTTP(rec, adminPageReq)
	if rec.Code != http.StatusOK || rec.Body.String() != "legit-page-bytes" {
		t.Fatalf("expected 200 with AdminKey Authorization header on page stream, got %d body=%q", rec.Code, rec.Body.String())
	}
}

func TestSecurityPolicyClampNoCacheHeadersAndInputValidation(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "sec-policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/901">[GroupA] Sample Series Vol. 01 (CBZ)</a></td>
		<td><a href="/download/901.torrent">dl</a><a href="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">m</a></td>
		<td>40.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>15</td><td>1</td><td>40</td>
	</tr>
</tbody></table></body></html>`

	upstreamHits := 0
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamHits++
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	cat := catalog.NewService(st, nyaaClient, stubEnricher{})

	cfg := config.Load()
	cfg.NyaaURL = "https://mirror.example.test"
	cfg.DefaultUncachedPolicy = config.UncachedPolicyHide
	cfg.AdminKey = "admin-secret-value-at-least-32-chars"
	cfg.APIToken = "client-token-value-at-least-32-chars"

	eng := stream.NewEngine(cfg, st, nil, debrid.NewManager(nil, st), nil, httpClient)
	defer eng.Close()
	router := NewRouter(testRuntime(t, cfg), st, cat, eng)

	// 1. Security headers present on responses.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("Referrer-Policy") != "no-referrer" ||
		rec.Header().Get("X-Frame-Options") != "DENY" ||
		!strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("missing expected security headers: %+v", rec.Header())
	}

	// 2. Client ?nocache=1 is ignored for APIToken, honored for AdminKey (when APIToken is unset).
	browseWith := func(rtr http.Handler, tok, query string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/browse"+query, nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		r := httptest.NewRecorder()
		rtr.ServeHTTP(r, req)
		if r.Code != http.StatusOK {
			t.Fatalf("expected 200 on browse, got %d body=%s", r.Code, r.Body.String())
		}
	}
	browseWith(router, cfg.APIToken, "?page=1")
	browseWith(router, cfg.APIToken, "?page=1&nocache=1")
	if upstreamHits != 1 {
		t.Fatalf("expected client ?nocache=1 to be ignored (upstreamHits=1), got %d", upstreamHits)
	}
	openAPICfg := cfg
	openAPICfg.APIToken = ""
	openAPIRouter := NewRouter(testRuntime(t, openAPICfg), st, cat, eng)
	browseWith(openAPIRouter, cfg.AdminKey, "?page=1&nocache=1")
	if upstreamHits != 2 {
		t.Fatalf("expected admin ?nocache=1 to bypass cache (upstreamHits=2), got %d", upstreamHits)
	}

	// 3. Client ?uncached=p2p cannot override server DefaultUncachedPolicy="hide".
	tok, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		FileIndex: 0,
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tok+"/pages?uncached=p2p", nil)
	req.Header.Set("Authorization", "Bearer "+cfg.APIToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "hide") {
		t.Fatalf("expected policy clamp to keep hide, got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Reject javascript: URLs in admin settings and mappings.
	badSettings := httptest.NewRequest(http.MethodPut, "/admin/api/settings", strings.NewReader(`{"nyaaUrl":"javascript:alert(1)//"}`))
	badSettings.Header.Set("Authorization", "Bearer "+cfg.AdminKey)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, badSettings)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: nyaaUrl, got %d body=%s", rec.Code, rec.Body.String())
	}

	badMapping := httptest.NewRequest(http.MethodPut, "/admin/api/mappings", strings.NewReader(`{"normalizedTitle":"sample","customCoverUrl":"javascript:alert(1)"}`))
	badMapping.Header.Set("Authorization", "Bearer "+cfg.AdminKey)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, badMapping)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for javascript: customCoverUrl, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 5. Oversized (> 1 MiB) JSON body is rejected.
	huge := `{"nyaaUrl":"https://mirror.example.test/` + strings.Repeat("a", 1<<20+1024) + `"}`
	hugeReq := httptest.NewRequest(http.MethodPut, "/admin/api/settings", strings.NewReader(huge))
	hugeReq.Header.Set("Authorization", "Bearer "+cfg.AdminKey)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, hugeReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for >1MiB JSON body, got %d", rec.Code)
	}
}

func TestHeadlessModeDisablesAdminDashboardWhenAdminKeyBlank(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "headless.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.AdminKey = ""
	cfg.APIToken = ""
	cfg.SeriesAdminMode = config.SeriesAdminModeShow
	router := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)

	// /admin/api/* is disabled (403) even when both keys are blank.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on /admin/api/overview when KOMABOX_ADMIN_KEY is blank, got %d body=%s", rec.Code, rec.Body.String())
	}

	// /healthz reports adminEnabled=false and seriesAdminMode=hide.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK ||
		!bytes.Contains(rec.Body.Bytes(), []byte(`"adminEnabled":false`)) ||
		!bytes.Contains(rec.Body.Bytes(), []byte(`"seriesAdminMode":"hide"`)) {
		t.Fatalf("unexpected headless /healthz payload: code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestIndexerSSRFProtection(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ssrf.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var outboundCalls int
	mockHTTP := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			outboundCalls++
			if strings.Contains(r.URL.String(), "redirect-to-loopback") {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"http://127.0.0.1:8080/internal"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("<html></html>")),
			}, nil
		}),
	}

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cfg.AllowPrivateIndexer = false
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:    testRuntime(t, cfg),
		Store:      st,
		Catalog:    catalog.NewService(st, nyaa.NewClient("https://mirror.example.test", "test/1", mockHTTP), nil),
		HTTPClient: mockHTTP,
	}))

	// Private/loopback/metadata indexer URLs are rejected on PUT /admin/api/settings.
	for _, blocked := range []string{
		"http://127.0.0.1:8080",
		"http://localhost:9000",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5:8080",
	} {
		req := httptest.NewRequest(http.MethodPut, "/admin/api/settings", strings.NewReader(`{"nyaaUrl":"`+blocked+`"}`))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for blocked nyaaUrl %q, got %d body=%s", blocked, rec.Code, rec.Body.String())
		}
	}

	// Private URLs and redirects to loopback are blocked on POST /admin/api/indexer/test without dialing.
	req := httptest.NewRequest(http.MethodPost, "/admin/api/indexer/test", strings.NewReader(`{"url":"http://169.254.169.254/latest/meta-data/"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"ok":false`)) || outboundCalls != 0 {
		t.Fatalf("expected ok=false with 0 outbound calls for metadata URL, got code=%d calls=%d body=%s", rec.Code, outboundCalls, rec.Body.String())
	}

	redirReq := httptest.NewRequest(http.MethodPost, "/admin/api/indexer/test", strings.NewReader(`{"url":"https://mirror.example.test/redirect-to-loopback"}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, redirReq)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"ok":false`)) {
		t.Fatalf("expected ok=false when indexer test redirects to loopback, got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Opt-in KOMABOX_ALLOW_PRIVATE_INDEXER=true permits private indexer URLs.
	cfg.AllowPrivateIndexer = true
	allowRouter := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:    testRuntime(t, cfg),
		Store:      st,
		Catalog:    catalog.NewService(st, nyaa.NewClient("https://mirror.example.test", "test/1", mockHTTP), nil),
		HTTPClient: mockHTTP,
	}))
	allowReq := httptest.NewRequest(http.MethodPut, "/admin/api/settings", strings.NewReader(`{"nyaaUrl":"http://127.0.0.1:8080"}`))
	rec = httptest.NewRecorder()
	allowRouter.ServeHTTP(rec, allowReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 when AllowPrivateIndexer=true, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHealthzDetailsTrimmingAndClientErrorSanitization(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "healthz-trim.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	failingHTTP := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, io.ErrUnexpectedEOF
		}),
	}
	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cfg.APIToken = "client-token-xyz"
	cfg.NyaaURL = "https://mirror.example.test"
	nyaaClient := nyaa.NewClient(cfg.NyaaURL, "test/1", failingHTTP)
	router := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nyaaClient, nil), nil)

	// Unauthenticated /healthz omits non-essential operational metadata.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, hidden := range []string{`"uptimeSec"`, `"storageLimitBytes"`, `"defaultSort"`, `"defaultCategory"`, `"nyaaUrl"`, `"version"`} {
		if strings.Contains(body, hidden) {
			t.Fatalf("expected unauthenticated /healthz to omit %s, got %s", hidden, body)
		}
	}

	// Authenticated /healthz includes operational metadata.
	authReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	authReq.Header.Set("Authorization", "Bearer client-token-xyz")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, authReq)
	body = rec.Body.String()
	for _, shown := range []string{`"uptimeSec"`, `"storageLimitBytes"`, `"defaultSort"`, `"defaultCategory"`, `"nyaaUrl"`} {
		if !strings.Contains(body, shown) {
			t.Fatalf("expected authenticated /healthz to include %s, got %s", shown, body)
		}
	}

	// Client-facing /api/v1/browse error does not leak internal upstream URLs.
	browseReq := httptest.NewRequest(http.MethodGet, "/api/v1/browse", nil)
	browseReq.Header.Set("Authorization", "Bearer client-token-xyz")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, browseReq)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream failure, got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "mirror.example.test") {
		t.Fatalf("expected sanitized client error without internal URL, got %s", rec.Body.String())
	}
}

func TestHealthzExposesAccessTokenRequired(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "healthz-token.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cfg.APIToken = "client-token-xyz"
	cfg.NyaaURL = "https://mirror.example.test"
	nyaaClient := nyaa.NewClient(cfg.NyaaURL, "test/1", &http.Client{})
	router := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nyaaClient, nil), nil)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"accessTokenRequired":true`) {
		t.Fatalf("expected accessTokenRequired=true, got %s", body)
	}
	if !strings.Contains(body, `"adminEnabled":true`) {
		t.Fatalf("expected adminEnabled=true, got %s", body)
	}

	cfg.APIToken = ""
	routerNoToken := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nyaaClient, nil), nil)
	rec = httptest.NewRecorder()
	routerNoToken.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz without access token, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"accessTokenRequired":false`) {
		t.Fatalf("expected accessTokenRequired=false, got %s", rec.Body.String())
	}
}

func TestHealthzExposesIndexerConfigured(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "healthz-indexer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cfg.APIToken = "client-token-xyz"
	cfg.NyaaURL = ""
	cfg.SetupCompleted = true
	router := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"indexerConfigured":false`) {
		t.Fatalf("expected indexerConfigured=false for skipped setup with empty URL, got %s", body)
	}

	cfg.NyaaURL = "https://mirror.example.test"
	cfg.SetupCompleted = false
	configuredRouter := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)
	rec = httptest.NewRecorder()
	configuredRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on configured /healthz, got %d body=%s", rec.Code, rec.Body.String())
	}
	body = rec.Body.String()
	if !strings.Contains(body, `"indexerConfigured":true`) {
		t.Fatalf("expected unauthenticated /healthz to include indexerConfigured=true, got %s", body)
	}
	if strings.Contains(body, "mirror.example.test") || strings.Contains(body, `"nyaaUrl"`) {
		t.Fatalf("expected unauthenticated /healthz to keep nyaaUrl hidden, got %s", body)
	}
}

func TestHealthzExposesBrowserReaderEnabled(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "healthz-reader.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.AdminKey = testAdminKey
	cfg.APIToken = ""
	router := NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"browserReaderEnabled":true`) {
		t.Fatalf("expected browserReaderEnabled=true, got code=%d body=%s", rec.Code, rec.Body.String())
	}

	cfg.BrowserReaderDisabled = true
	router = NewRouter(testRuntime(t, cfg), st, catalog.NewService(st, nil, nil), nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"browserReaderEnabled":false`) {
		t.Fatalf("expected browserReaderEnabled=false, got code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestP2PDisabledBlocksUncachedFallbackAndAdminDownload(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p-disabled.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.AdminKey = testAdminKey
	cfg.P2PDisabled = true

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	eng := stream.NewEngine(cfg, st, storageMgr, debrid.NewManager(nil, st), p2pMgr, nil)
	defer eng.Close()

	debDisabled := debrid.NewManager(nil, st)
	transferDisabled := transfer.NewManager(cfg, st, storageMgr, debDisabled, p2pMgr, nil, nil)
	storageMgr.SetController(transferDisabled)
	defer transferDisabled.Close()
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:   testRuntime(t, cfg),
		Store:     st,
		Catalog:   catalog.NewService(st, nyaa.NewClient("https://mirror.example.test", "test/1", nil), nil),
		Stream:    eng,
		Debrid:    debDisabled,
		Storage:   storageMgr,
		Transfers: transferDisabled,
	}))

	// Settings and overview report p2pDisabled=true and clamp defaultUncachedPolicy away from "p2p" to "debrid".
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/settings", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"p2pDisabled":true`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`"defaultUncachedPolicy":"debrid"`)) {
		t.Fatalf("unexpected settings response when P2PDisabled=true: code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/api/overview", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"p2pDisabled":true`)) {
		t.Fatalf("expected p2pDisabled=true on overview, got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Selecting "p2p" policy via settings update is rejected when P2PDisabled=true.
	badPolicyReq := httptest.NewRequest(http.MethodPut, "/admin/api/settings", strings.NewReader(`{"defaultUncachedPolicy":"p2p"}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, badPolicyReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when setting defaultUncachedPolicy=p2p with P2PDisabled=true, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Uncached P2P streaming fails cleanly instead of starting a BitTorrent download.
	tokUncached, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  "4444444444444444444444444444444444444444",
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 03",
	})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tokUncached+"/pages?uncached=p2p", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on uncached stream when P2PDisabled=true, got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Admin P2P download request is also rejected when P2P is disabled.
	dlReq := httptest.NewRequest(http.MethodPost, "/admin/api/downloads", strings.NewReader(`{"infoHash":"4444444444444444444444444444444444444444","policy":"p2p","name":"Sample Series"}`))
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, dlReq)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on admin P2P download when P2PDisabled=true, got code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func encodeBase64RawURL(b []byte) string {
	const enc = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var out strings.Builder
	for i := 0; i < len(b); i += 3 {
		var val uint32
		rem := len(b) - i
		val |= uint32(b[i]) << 16
		if rem > 1 {
			val |= uint32(b[i+1]) << 8
		}
		if rem > 2 {
			val |= uint32(b[i+2])
		}
		out.WriteByte(enc[(val>>18)&0x3f])
		out.WriteByte(enc[(val>>12)&0x3f])
		if rem > 1 {
			out.WriteByte(enc[(val>>6)&0x3f])
		}
		if rem > 2 {
			out.WriteByte(enc[val&0x3f])
		}
	}
	return out.String()
}

// testRuntime builds a config.Runtime over a fresh temp SQLite store.
func testRuntime(t *testing.T, cfg config.Config) *config.Runtime {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatalf("open settings store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	rt, err := config.NewRuntime(context.Background(), cfg, st)
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	return rt
}
