// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func buildZIPBytes(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildStoredZIPBytes(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// rangeCDNClient serves raw archive bytes over HTTP Range requests.
func rangeCDNClient(raw []byte) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodHead {
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(raw)),
					Header:        http.Header{"Accept-Ranges": []string{"bytes"}},
					Body:          io.NopCloser(bytes.NewReader(nil)),
				}, nil
			}
			rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
			parts := strings.SplitN(rng, "-", 2)
			if len(parts) != 2 {
				return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
			start, _ := strconv.Atoi(parts[0])
			end, _ := strconv.Atoi(parts[1])
			if end >= len(raw) {
				end = len(raw) - 1
			}
			slice := raw[start : end+1]
			return &http.Response{
				StatusCode:    http.StatusPartialContent,
				ContentLength: int64(len(slice)),
				Header: http.Header{
					"Content-Range": []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(raw))},
				},
				Body: io.NopCloser(bytes.NewReader(slice)),
			}, nil
		}),
	}
}

func TestStreamEngineDebridNestedBundleServesRequestedChapter(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "nested.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	chapterOne := buildZIPBytes(t, map[string][]byte{"001.jpg": []byte("c001-page")})
	chapterTwo := buildZIPBytes(t, map[string][]byte{"001.jpg": []byte("c002-page")})
	bundle := buildStoredZIPBytes(t, map[string][]byte{
		"Sample Series (2026) (Digital)/Sample Series c001 (2026) (Digital).cbz": chapterOne,
		"Sample Series (2026) (Digital)/Sample Series c002 (2026) (Digital).cbz": chapterTwo,
	})

	cfg := config.Load()
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.TorrentDir = filepath.Join(tmp, "torrents")

	hash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := st.UpsertTorrents(context.Background(), []store.TorrentRecord{{
		InfoHash: hash,
		NyaaID:   902,
		Title:    "Sample Series (2026) (Digital)",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTorrentFiles(context.Background(), hash, []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 0, Path: "Sample Series (2026) (Digital)/Sample Series c001 (2026) (Digital).cbz", Size: int64(len(chapterOne)), IsArchive: true},
		{InfoHash: hash, FileIndex: 1, Path: "Sample Series (2026) (Digital)/Sample Series c002 (2026) (Digital).cbz", Size: int64(len(chapterTwo)), IsArchive: true},
	}); err != nil {
		t.Fatal(err)
	}

	debClient := &stubStreamDebridClient{
		cached: map[string]debrid.CachedTorrent{hash: {Hash: hash, Name: "Sample Series (2026) (Digital)"}},
		cdnURL: "https://cdn.example.test/bundle.zip",
	}

	eng := NewEngine(cfg, st, debrid.NewManager(debClient, st), nil, rangeCDNClient(bundle))
	eng.graceWindow = 100 * time.Millisecond
	defer eng.Close()

	tok, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  hash,
		FileIndex: 1,
		Torrent:   "Sample Series {2026} {Digital}",
	})
	res, err := eng.GetPages(context.Background(), tok, "p2p")
	if err != nil || !res.Ready || res.PageCount != 1 {
		t.Fatalf("expected nested chapter to resolve, got %+v err=%v", res, err)
	}
	rc, _, _, isPlaceholder, err := eng.OpenPage(context.Background(), tok, 0, "p2p")
	if err != nil || isPlaceholder {
		t.Fatalf("unexpected OpenPage result: placeholder=%v err=%v", isPlaceholder, err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "c002-page" {
		t.Fatalf("expected c002 page body, got %q", body)
	}
}

func TestStreamEngineFallsBackToP2PWhenDebridArchiveIsUnreadable(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "unreadable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P

	bundle := buildZIPBytes(t, map[string][]byte{"readme.txt": []byte("no pages here")})
	hash := "cccccccccccccccccccccccccccccccccccccccc"
	debClient := &stubStreamDebridClient{
		cached: map[string]debrid.CachedTorrent{hash: {Hash: hash, Name: "Sample Series"}},
		cdnURL: "https://cdn.example.test/bundle.zip",
	}

	p2pMgr, err := p2p.NewManager(cfg, st, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	eng := NewEngine(cfg, st, debrid.NewManager(debClient, st), p2pMgr, rangeCDNClient(bundle))
	eng.graceWindow = 50 * time.Millisecond
	defer eng.Close()

	tok, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  hash,
		FileIndex: 0,
		Torrent:   "Sample Series c001.cbz",
	})

	res, err := eng.GetPages(context.Background(), tok, "p2p")
	if err != nil {
		t.Fatalf("expected P2P placeholder fallback instead of a debrid error, got %v", err)
	}
	if !res.IsPlaceholder || res.Ready {
		t.Fatalf("expected placeholder pages after unreadable debrid archive, got %+v", res)
	}

	// A debrid-only policy has no P2P escape hatch, so the archive error must surface.
	if _, err := eng.GetPages(context.Background(), tok, "debrid"); err == nil || !strings.Contains(err.Error(), "no readable image pages") {
		t.Fatalf("expected debrid-only policy to surface the archive error, got %v", err)
	}
}

func TestStreamEngineDebridRangeAndP2PPlaceholder(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "stream.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	zipPayload := buildZIPBytes(t, map[string][]byte{
		"001.jpg": []byte("jpeg-page-one"),
		"002.png": []byte("png-page-two"),
	})

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/v1/api/torrents/checkcached":
				return &http.Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewBufferString(`{"success":true,"data":[{"hash":"1111111111111111111111111111111111111111","name":"Sample","size":100,"files":[{"id":1,"name":"v01.cbz","size":100}]}]}`)),
				}, nil
			case "/v1/api/torrents/mylist":
				return &http.Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewBufferString(`{"success":true,"data":[{"id":1,"hash":"1111111111111111111111111111111111111111","download_present":true,"download_state":"cached","progress":1,"files":[{"id":1,"name":"v01.cbz","short_name":"v01.cbz","size":100}]}]}`)),
				}, nil
			case "/v1/api/torrents/requestdl":
				return &http.Response{
					StatusCode: 200,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(bytes.NewBufferString(`{"success":true,"data":"https://cdn.example.test/v01.cbz"}`)),
				}, nil
			case "/v01.cbz":
				if r.Method == http.MethodHead {
					return &http.Response{
						StatusCode:    200,
						ContentLength: int64(len(zipPayload)),
						Body:          io.NopCloser(bytes.NewReader(nil)),
					}, nil
				}
				rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
				parts := strings.SplitN(rng, "-", 2)
				start, _ := strconv.Atoi(parts[0])
				end, _ := strconv.Atoi(parts[1])
				if end >= len(zipPayload) {
					end = len(zipPayload) - 1
				}
				sl := zipPayload[start : end+1]
				return &http.Response{
					StatusCode:    http.StatusPartialContent,
					ContentLength: int64(len(sl)),
					Header:        http.Header{"Content-Range": []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(zipPayload))}},
					Body:          io.NopCloser(bytes.NewReader(sl)),
				}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
		}),
	}

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "cache")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.TorBoxAPIKey = "test-key"

	tb := debrid.NewTorBoxClient("https://api.example.test", "test-key", "komabox-test/0.1", httpClient)
	debMgr := debrid.NewManager(tb, st)
	p2pMgr, err := p2p.NewManager(cfg, st, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	eng := NewEngine(cfg, st, debMgr, p2pMgr, httpClient)
	eng.graceWindow = 100 * time.Millisecond
	defer eng.Close()

	// 1. Cached on TorBox -> resolves pages and streams page 1.
	tokCached, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  "1111111111111111111111111111111111111111",
		FileIndex: 0,
		Torrent:   "Sample Series v01.cbz",
	})
	pagesRes, err := eng.GetPages(context.Background(), tokCached, "")
	if err != nil || !pagesRes.Ready || pagesRes.PageCount != 2 || pagesRes.ReleaseToken != tokCached {
		t.Fatalf("unexpected cached GetPages result: %+v err=%v", pagesRes, err)
	}
	rc, name, ct, isPlaceholder, err := eng.OpenPage(context.Background(), tokCached, 0, "")
	if err != nil || isPlaceholder || name != "001.jpg" || ct != "image/jpeg" {
		t.Fatalf("unexpected cached OpenPage: name=%q ct=%q ph=%v err=%v", name, ct, isPlaceholder, err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "jpeg-page-one" {
		t.Fatalf("unexpected page body: %q", body)
	}

	// Trailing out-of-range page on a canonical ready token still errors,
	// whereas a nonce-tagged placeholder token never serves real pages and prompts reopen on page 0.
	if _, _, _, _, err := eng.OpenPage(context.Background(), tokCached, 2, ""); err == nil {
		t.Fatalf("expected out-of-range error on canonical ready token")
	}
	tokCachedNonce, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  "1111111111111111111111111111111111111111",
		FileIndex: 0,
		Torrent:   "Sample Series v01.cbz",
		Nonce:     "ph-1",
	})
	nonceReadyPages, err := eng.GetPages(context.Background(), tokCachedNonce, "")
	if err != nil || !nonceReadyPages.Ready || nonceReadyPages.ReleaseToken != tokCached {
		t.Fatalf("expected ready GetPages to strip nonce and return canonical token, got %+v err=%v", nonceReadyPages, err)
	}
	readyPhRC, readyPhName, readyPhCT, readyPhFlag, err := eng.OpenPage(context.Background(), tokCachedNonce, 0, "")
	if err != nil || !readyPhFlag || readyPhName != "status.png" || readyPhCT != "image/png" {
		t.Fatalf("expected ready status PNG on nonce token page 0, name=%q ct=%q ph=%v err=%v", readyPhName, readyPhCT, readyPhFlag, err)
	}
	readyPhBytes, _ := io.ReadAll(readyPhRC)
	_ = readyPhRC.Close()
	if _, err := png.Decode(bytes.NewReader(readyPhBytes)); err != nil {
		t.Fatalf("invalid ready status PNG: %v", err)
	}

	// Verify Debrid stream resolution recorded the torrent in recent downloads.
	if err := st.UpsertTorrents(context.Background(), []store.TorrentRecord{{
		InfoHash: "1111111111111111111111111111111111111111",
		NyaaID:   9001,
		Title:    "Sample Series v01.cbz",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	recent, err := st.ListRecentDownloadTorrents(context.Background())
	if err != nil {
		t.Fatalf("ListRecentDownloadTorrents failed: %v", err)
	}
	if len(recent) != 1 || recent[0].InfoHash != "1111111111111111111111111111111111111111" {
		t.Fatalf("expected cached debrid torrent to be recorded in recent downloads, got %+v", recent)
	}
	blankPage1RC, blankPage1Name, blankPage1CT, blankPage1Flag, err := eng.OpenPage(context.Background(), tokCachedNonce, 1, "")
	if err != nil || !blankPage1Flag || blankPage1Name != "blank.png" || blankPage1CT != "image/png" {
		t.Fatalf("expected blank PNG on nonce token page 1, name=%q ct=%q ph=%v err=%v", blankPage1Name, blankPage1CT, blankPage1Flag, err)
	}
	_ = blankPage1RC.Close()
	blankRC, blankName, blankCT, blankFlag, err := eng.OpenPage(context.Background(), tokCachedNonce, 2, "")
	if err != nil || !blankFlag || blankName != "blank.png" || blankCT != "image/png" {
		t.Fatalf("expected trailing blank PNG on nonce token, name=%q ct=%q ph=%v err=%v", blankName, blankCT, blankFlag, err)
	}
	_ = blankRC.Close()

	// 2. Uncached torrent with network disabled -> uses zero-wait probe (not full graceWindow) and serves placeholder PNG with nonce token.
	eng.graceWindow = 5 * time.Second
	tokUncached, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  "2222222222222222222222222222222222222222",
		FileIndex: 0,
		Torrent:   "Sample Series v02.cbz",
	})
	start := time.Now()
	phRes, err := eng.GetPages(context.Background(), tokUncached, "p2p")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("expected quick P2P probe in GetPages, took %v", elapsed)
	}
	if err != nil || phRes.Ready || !phRes.IsPlaceholder || phRes.PageCount != placeholderPageCount || len(phRes.Pages) != placeholderPageCount {
		t.Fatalf("expected placeholder pages response, got %+v err=%v", phRes, err)
	}
	if phRes.ReleaseToken == tokUncached || phRes.Pages[0].Name != "status.png" || phRes.Pages[1].Name != "blank.png" {
		t.Fatalf("unexpected placeholder token/pages: tokenEq=%v first=%+v second=%+v", phRes.ReleaseToken == tokUncached, phRes.Pages[0], phRes.Pages[1])
	}
	phRes2, err := eng.GetPages(context.Background(), tokUncached, "p2p")
	if err != nil || phRes2.ReleaseToken == phRes.ReleaseToken {
		t.Fatalf("expected distinct nonce token on second placeholder GetPages, got %q vs %q err=%v", phRes2.ReleaseToken, phRes.ReleaseToken, err)
	}

	startPage := time.Now()
	phRC, phName, phCT, phFlag, err := eng.OpenPage(context.Background(), phRes.ReleaseToken, 0, "p2p")
	if elapsed := time.Since(startPage); elapsed > time.Second {
		t.Fatalf("expected quick P2P probe on nonce OpenPage, took %v", elapsed)
	}
	if err != nil || !phFlag || phName != "status.png" || phCT != "image/png" {
		t.Fatalf("expected status PNG placeholder, name=%q ct=%q ph=%v err=%v", phName, phCT, phFlag, err)
	}
	phBytes, _ := io.ReadAll(phRC)
	_ = phRC.Close()
	if _, err := png.Decode(bytes.NewReader(phBytes)); err != nil {
		t.Fatalf("invalid placeholder PNG: %v", err)
	}

	phBlankRC, phBlankName, phBlankCT, phBlankFlag, err := eng.OpenPage(context.Background(), phRes.ReleaseToken, 1, "p2p")
	if err != nil || !phBlankFlag || phBlankName != "blank.png" || phBlankCT != "image/png" {
		t.Fatalf("expected blank PNG placeholder for index 1, name=%q ct=%q ph=%v err=%v", phBlankName, phBlankCT, phBlankFlag, err)
	}
	phBlankBytes, _ := io.ReadAll(phBlankRC)
	_ = phBlankRC.Close()
	if _, err := png.Decode(bytes.NewReader(phBlankBytes)); err != nil {
		t.Fatalf("invalid blank PNG: %v", err)
	}
}

type stubStreamDebridClient struct {
	supportsCacheCheck *bool
	cached             map[string]debrid.CachedTorrent
	cdnURL             string
	resolveErr         error
	resolveCalls       int
	lastAllowUncached  bool
	uncachedMode       bool
}

func (s *stubStreamDebridClient) Name() string  { return "stub" }
func (s *stubStreamDebridClient) Enabled() bool { return true }
func (s *stubStreamDebridClient) SupportsCacheCheck() bool {
	if s.supportsCacheCheck != nil {
		return *s.supportsCacheCheck
	}
	return true
}
func (s *stubStreamDebridClient) CheckCached(_ context.Context, hashes []string) (map[string]debrid.CachedTorrent, error) {
	out := make(map[string]debrid.CachedTorrent)
	for _, h := range hashes {
		if item, ok := s.cached[h]; ok {
			out[h] = item
		}
	}
	return out, nil
}
func (s *stubStreamDebridClient) ListUserTorrents(_ context.Context) ([]debrid.UserTorrent, error) {
	return nil, nil
}
func (s *stubStreamDebridClient) ResolveOrQueueFile(_ context.Context, _, _, _ string, allowUncached bool) (debrid.ResolveResult, error) {
	s.resolveCalls++
	s.lastAllowUncached = allowUncached
	if s.resolveErr != nil {
		return debrid.ResolveResult{}, s.resolveErr
	}
	if s.uncachedMode {
		if !allowUncached {
			return debrid.ResolveResult{}, debrid.ErrNotCached
		}
		return debrid.ResolveResult{
			Provider: "stub",
			Ready:    false,
			State:    "downloading",
			Progress: 0.1,
		}, nil
	}
	return debrid.ResolveResult{
		Provider: "stub",
		Ready:    true,
		URL:      s.cdnURL,
		State:    "cached",
		Progress: 1.0,
	}, nil
}

func TestBatchTorrentLocalV1DoesNotTriggerP2PForDebridV2(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "batch-debrid.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.DataDir = tmp
	cfg.TorrentDir = filepath.Join(tmp, "torrents")

	p2pMgr, err := p2p.NewManager(cfg, st, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer p2pMgr.Close()

	ctx := context.Background()
	batchHash := "4444444444444444444444444444444444444444"
	batchDir := filepath.Join(cfg.TorrentDir, "Sample Series Vol 01-02")
	if err := os.MkdirAll(batchDir, 0o755); err != nil {
		t.Fatalf("mkdir batchDir failed: %v", err)
	}

	v1Bytes := buildZIPBytes(t, map[string][]byte{
		"001.jpg": []byte("v1-page-1"),
		"002.png": []byte("v1-page-2"),
	})
	v2Bytes := buildZIPBytes(t, map[string][]byte{
		"001.jpg": []byte("v2-page-1"),
		"002.png": []byte("v2-page-2"),
	})
	v1Path := filepath.Join(batchDir, "v01.cbz")
	if err := os.WriteFile(v1Path, v1Bytes, 0o644); err != nil {
		t.Fatalf("write v01.cbz failed: %v", err)
	}

	// Store batch torrent files: file 0 (v01.cbz) is on disk, file 1 (v02.cbz) is NOT on disk.
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: batchHash,
		NyaaID:   901,
		Title:    "Sample Series Vol. 01-02",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, batchHash, []store.TorrentFileRecord{
		{InfoHash: batchHash, FileIndex: 0, Path: "Sample Series Vol 01-02/v01.cbz", Size: int64(len(v1Bytes)), IsArchive: true},
		{InfoHash: batchHash, FileIndex: 1, Path: "Sample Series Vol 01-02/v02.cbz", Size: int64(len(v2Bytes)), IsArchive: true},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      batchHash,
		State:         "seeding",
		StoragePath:   batchDir,
		SelectedFiles: []int{0},
		BytesDone:     int64(len(v1Bytes)),
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}

	// Configure Debrid client that serves v02.cbz via HTTP Range CDN.
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "cdn.example.test" {
				if r.Method == http.MethodHead {
					return &http.Response{
						StatusCode:    http.StatusOK,
						ContentLength: int64(len(v2Bytes)),
						Header:        http.Header{"Accept-Ranges": []string{"bytes"}},
						Body:          io.NopCloser(bytes.NewReader(nil)),
					}, nil
				}
				rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
				parts := strings.SplitN(rng, "-", 2)
				start, _ := strconv.Atoi(parts[0])
				end, _ := strconv.Atoi(parts[1])
				if end >= len(v2Bytes) {
					end = len(v2Bytes) - 1
				}
				slice := v2Bytes[start : end+1]
				return &http.Response{
					StatusCode:    http.StatusPartialContent,
					ContentLength: int64(len(slice)),
					Header: http.Header{
						"Content-Range": []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(v2Bytes))},
					},
					Body: io.NopCloser(bytes.NewReader(slice)),
				}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewBufferString("not found"))}, nil
		}),
	}
	debClient := &stubStreamDebridClient{
		cached: map[string]debrid.CachedTorrent{
			batchHash: {Hash: batchHash, Name: "Sample Series Vol. 01-02"},
		},
		cdnURL: "https://cdn.example.test/v02.cbz",
	}
	debMgr := debrid.NewManager(debClient, st)

	eng := NewEngine(cfg, st, debMgr, p2pMgr, httpClient)
	defer eng.Close()

	// 1. Opening local v1 resolves from local disk without hitting Debrid.
	tokV1, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  batchHash,
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 01-02",
	})
	resV1, err := eng.GetPages(ctx, tokV1, "p2p")
	if err != nil || !resV1.Ready || resV1.PageCount != 2 {
		t.Fatalf("expected v1 ready from local storage, got %+v err=%v", resV1, err)
	}
	if debClient.resolveCalls != 0 {
		t.Fatalf("expected v1 to serve locally without calling Debrid, got resolveCalls=%d", debClient.resolveCalls)
	}

	// 2. Opening v2 (not on disk) resolves via Debrid without adding file 1 to P2P selected_files.
	tokV2, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  batchHash,
		FileIndex: 1,
		Torrent:   "Sample Series Vol. 01-02",
	})
	resV2, err := eng.GetPages(ctx, tokV2, "p2p")
	if err != nil || !resV2.Ready || resV2.PageCount != 2 {
		t.Fatalf("expected v2 ready from Debrid, got %+v err=%v", resV2, err)
	}
	if debClient.resolveCalls != 1 {
		t.Fatalf("expected v2 to resolve via Debrid, got resolveCalls=%d", debClient.resolveCalls)
	}
	rec, err := st.GetP2PTorrent(ctx, batchHash)
	if err != nil || rec == nil {
		t.Fatalf("GetP2PTorrent failed: %v", err)
	}
	if len(rec.SelectedFiles) != 1 || rec.SelectedFiles[0] != 0 {
		t.Fatalf("expected P2P selected_files to remain [0] (no P2P download triggered for v2), got %+v", rec.SelectedFiles)
	}
}

func TestStreamEngineProbeProviderOnPlay(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "probe-stream.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.DataDir = tmp
	cfg.TorrentDir = filepath.Join(tmp, "torrents")

	v1Bytes := buildZIPBytes(t, map[string][]byte{
		"001.jpg": []byte("page-1"),
		"002.png": []byte("page-2"),
	})
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == "https://cdn.example.test/probe-v01.cbz" {
				if r.Method == http.MethodHead {
					return &http.Response{
						StatusCode:    http.StatusOK,
						ContentLength: int64(len(v1Bytes)),
						Header:        http.Header{"Accept-Ranges": []string{"bytes"}},
						Body:          io.NopCloser(bytes.NewReader(nil)),
					}, nil
				}
				rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
				parts := strings.SplitN(rng, "-", 2)
				start, _ := strconv.Atoi(parts[0])
				end, _ := strconv.Atoi(parts[1])
				if end >= len(v1Bytes) {
					end = len(v1Bytes) - 1
				}
				slice := v1Bytes[start : end+1]
				return &http.Response{
					StatusCode: http.StatusPartialContent,
					Header: http.Header{
						"Content-Range":  []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(v1Bytes))},
						"Content-Length": []string{strconv.Itoa(len(slice))},
					},
					Body: io.NopCloser(bytes.NewReader(slice)),
				}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewBufferString("not found"))}, nil
		}),
	}

	probeDisabled := false
	probeHash := "5555555555555555555555555555555555555555"
	debClient := &stubStreamDebridClient{
		supportsCacheCheck: &probeDisabled,
		cdnURL:             "https://cdn.example.test/probe-v01.cbz",
	}
	eng := NewEngine(cfg, st, debrid.NewManager(debClient, st), nil, httpClient)
	defer eng.Close()

	tok, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  probeHash,
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 01",
	})

	// Under default "p2p" policy, a probe provider (SupportsCacheCheck=false) is still probed on play.
	res, err := eng.GetPages(context.Background(), tok, "p2p")
	if err != nil || !res.Ready || res.PageCount != 2 {
		t.Fatalf("expected probe provider to resolve release, got %+v err=%v", res, err)
	}
	if debClient.resolveCalls != 1 {
		t.Fatalf("expected 1 ResolveOrQueueFile call, got %d", debClient.resolveCalls)
	}

	// When probe returns ErrNotCached, Engine falls through cleanly (here to p2p=nil error, not a debrid crash).
	uncachedHash := "6666666666666666666666666666666666666666"
	debClient.resolveErr = debrid.ErrNotCached
	tokUncached, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  uncachedHash,
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 02",
	})
	if _, err := eng.GetPages(context.Background(), tokUncached, "hide"); err == nil {
		t.Fatalf("expected error when probe returns ErrNotCached under hide policy")
	}
}

func TestStreamEngineProbeRetentionToggle(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "probe-retention.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	probeDisabled := false
	debClient := &stubStreamDebridClient{
		supportsCacheCheck: &probeDisabled,
		uncachedMode:       true,
	}

	// 1. Default (DeleteUncachedProbe=true) under p2p policy: probes with allowUncached=false (deletes probe)
	// and falls through to P2P without recording a debrid download.
	cfg := config.Load()
	cfg.DataDir = tmp
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P
	if !cfg.DeleteUncachedProbe {
		t.Fatalf("expected DeleteUncachedProbe default true")
	}
	eng := NewEngine(cfg, st, debrid.NewManager(debClient, st), nil, &http.Client{})
	defer eng.Close()

	hDelete := "8888888888888888888888888888888888888888"
	tokDelete, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  hDelete,
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 01",
	})
	if _, err := eng.GetPages(context.Background(), tokDelete, "p2p"); err == nil || !strings.Contains(err.Error(), "p2p engine is not available") {
		t.Fatalf("expected fallthrough to p2p after deleting probe, got err=%v", err)
	}
	if debClient.lastAllowUncached {
		t.Fatalf("expected allowUncached=false when DeleteUncachedProbe=true")
	}
	hashes, err := st.ListDebridDownloadHashes(context.Background())
	if err != nil {
		t.Fatalf("ListDebridDownloadHashes: %v", err)
	}
	if _, ok := hashes[hDelete]; ok {
		t.Fatalf("expected deleted probe hash %s not to be recorded in debrid downloads", hDelete)
	}

	// 2. With DeleteUncachedProbe=false under p2p policy: keeps probe queued on debrid,
	// records it in debrid_downloads, and falls through to P2P (here p2p=nil error, not debrid placeholder).
	cfg.DeleteUncachedProbe = false
	eng.UpdateConfig(cfg)
	hKeep := "7777777777777777777777777777777777777777"
	tokKeep, _ := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  hKeep,
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 02",
	})
	if _, err := eng.GetPages(context.Background(), tokKeep, "p2p"); err == nil || !strings.Contains(err.Error(), "p2p engine is not available") {
		t.Fatalf("expected fallthrough to p2p after keeping probe queued, got err=%v", err)
	}
	if !debClient.lastAllowUncached {
		t.Fatalf("expected allowUncached=true when DeleteUncachedProbe=false")
	}
	hashes, err = st.ListDebridDownloadHashes(context.Background())
	if err != nil {
		t.Fatalf("ListDebridDownloadHashes: %v", err)
	}
	if _, ok := hashes[hKeep]; !ok {
		t.Fatalf("expected kept probe hash %s to be recorded in debrid downloads", hKeep)
	}
}
