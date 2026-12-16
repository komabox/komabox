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
	"path/filepath"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/transfer"
)

type stubDebridClient struct {
	name    string
	cached  map[string]debrid.CachedTorrent
	urls    map[string]string
	deleted []string
}

func (s *stubDebridClient) Name() string             { return s.name }
func (s *stubDebridClient) Enabled() bool            { return true }
func (s *stubDebridClient) SupportsCacheCheck() bool { return true }
func (s *stubDebridClient) CheckCached(_ context.Context, hashes []string) (map[string]debrid.CachedTorrent, error) {
	out := make(map[string]debrid.CachedTorrent)
	for _, h := range hashes {
		if ct, ok := s.cached[h]; ok {
			out[h] = ct
		}
	}
	return out, nil
}
func (s *stubDebridClient) ListUserTorrents(_ context.Context) ([]debrid.UserTorrent, error) {
	return nil, nil
}
func (s *stubDebridClient) ResolveOrQueueFile(_ context.Context, _, infoHash, filePath string, allowUncached bool) (debrid.ResolveResult, error) {
	if _, ok := s.cached[infoHash]; !ok && !allowUncached {
		return debrid.ResolveResult{}, debrid.ErrNotCached
	}
	u := s.urls[filePath]
	if u == "" {
		u = "https://cdn.example.test/default.cbz"
	}
	return debrid.ResolveResult{Provider: s.name, Ready: true, URL: u, Progress: 1, State: "completed"}, nil
}
func (s *stubDebridClient) DeleteTorrent(_ context.Context, torrentID string) error {
	s.deleted = append(s.deleted, torrentID)
	return nil
}

type apiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f apiRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func makeTestCBZ(t *testing.T, label string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("001.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("img-" + label)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAdminStartDownloadFollowsServerPolicy(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "api_dl.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer p2pMgr.Close()

	ctx := context.Background()
	cachedHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	uncachedHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	cbzData := makeTestCBZ(t, "v01")

	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: cachedHash, Title: "Cached Anthology", Size: int64(len(cbzData))},
		{InfoHash: uncachedHash, Title: "Uncached Anthology", Size: int64(len(cbzData))},
	}); err != nil {
		t.Fatalf("UpsertTorrents: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, cachedHash, []store.TorrentFileRecord{
		{InfoHash: cachedHash, FileIndex: 0, Path: "Cached Anthology/v01.cbz", Size: int64(len(cbzData)), IsArchive: true},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles: %v", err)
	}

	debClient := &stubDebridClient{
		name: "torbox",
		cached: map[string]debrid.CachedTorrent{
			cachedHash: {Hash: cachedHash, Name: "Cached Anthology"},
		},
		urls: map[string]string{
			"Cached Anthology/v01.cbz": "https://cdn.example.test/cached-v01.cbz",
		},
	}
	debMgr := debrid.NewManager(debClient, st)

	httpClient := &http.Client{
		Transport: apiRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(cbzData)),
				Body:          io.NopCloser(bytes.NewReader(cbzData)),
			}, nil
		}),
	}

	cfg.AdminKey = testAdminKey
	transferMgr := transfer.NewManager(cfg, st, storageMgr, debMgr, p2pMgr, nil, httpClient)
	storageMgr.SetController(transferMgr)
	defer transferMgr.Close()
	router := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:    testRuntime(t, cfg),
		Store:      st,
		Storage:    storageMgr,
		Transfers:  transferMgr,
		Debrid:     debMgr,
		HTTPClient: httpClient,
	}))

	// 1. Cached on Debrid -> downloads directly from Debrid via releaseToken.
	tok, err := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  cachedHash,
		FileIndex: 0,
		Torrent:   "Cached Anthology",
	})
	if err != nil {
		t.Fatalf("EncodeReleaseToken: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/api/downloads", bytes.NewBufferString(`{"releaseToken":"`+tok+`"}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for cached debrid download, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Status   string             `json:"status"`
		Source   string             `json:"source"`
		Download p2p.TransferStatus `json:"download"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Source != "debrid" || !resp.Download.Pinned {
		t.Fatalf("expected source=debrid pinned=true, got %+v", resp)
	}

	// Wait briefly for the in-memory HTTPS download to complete and verify local availability.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if p2pMgr.CheckReleaseAvailability(ctx, cachedHash, 0, "").Availability == catalog.AvailLocal {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if avail := p2pMgr.CheckReleaseAvailability(ctx, cachedHash, 0, ""); avail.Availability != catalog.AvailLocal {
		t.Fatalf("expected cached debrid file to become local, got %+v", avail)
	}

	// 2. Uncached on Debrid with policy=p2p -> falls back to P2P.
	req2 := httptest.NewRequest(http.MethodPost, "/admin/api/downloads", bytes.NewBufferString(`{"infoHash":"`+uncachedHash+`","allFiles":true}`))
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for uncached p2p fallback, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var resp2 struct {
		Source   string             `json:"source"`
		Download p2p.TransferStatus `json:"download"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("decode response2: %v", err)
	}
	if resp2.Source != "p2p" || !resp2.Download.Pinned {
		t.Fatalf("expected source=p2p pinned=true, got %+v", resp2)
	}

	// 3. Uncached on Debrid with policy=hide -> rejected with 400.
	cfgHide := cfg
	cfgHide.DefaultUncachedPolicy = config.UncachedPolicyHide
	transferHide := transfer.NewManager(cfgHide, st, storageMgr, debMgr, p2pMgr, nil, httpClient)
	defer transferHide.Close()
	routerHide := withTestAdmin(NewRouterWithDeps(Dependencies{
		Runtime:    testRuntime(t, cfgHide),
		Store:      st,
		Storage:    storageMgr,
		Transfers:  transferHide,
		Debrid:     debMgr,
		HTTPClient: httpClient,
	}))
	req3 := httptest.NewRequest(http.MethodPost, "/admin/api/downloads", bytes.NewBufferString(`{"infoHash":"`+uncachedHash+`","allFiles":true}`))
	rec3 := httptest.NewRecorder()
	routerHide.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when uncached and policy=hide, got %d: %s", rec3.Code, rec3.Body.String())
	}

	// 4. Apply File Selection (PUT /admin/api/downloads/{infoHash}/files) follows server policy too:
	// add a second file to the cached torrent, select [0, 1], and verify file 1 downloads via Debrid.
	cbzData2 := makeTestCBZ(t, "v02")
	if err := st.ReplaceTorrentFiles(ctx, cachedHash, []store.TorrentFileRecord{
		{InfoHash: cachedHash, FileIndex: 0, Path: "Cached Anthology/v01.cbz", Size: int64(len(cbzData)), IsArchive: true},
		{InfoHash: cachedHash, FileIndex: 1, Path: "Cached Anthology/v02.cbz", Size: int64(len(cbzData2)), IsArchive: true},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles(2): %v", err)
	}
	debClient.urls["Cached Anthology/v02.cbz"] = "https://cdn.example.test/cached-v02.cbz"

	req4 := httptest.NewRequest(http.MethodPut, "/admin/api/downloads/"+cachedHash+"/files", bytes.NewBufferString(`{"selectedFiles":[0,1]}`))
	rec4 := httptest.NewRecorder()
	router.ServeHTTP(rec4, req4)
	if rec4.Code != http.StatusOK {
		t.Fatalf("expected 200 for PUT files, got %d: %s", rec4.Code, rec4.Body.String())
	}
	var resp4 struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal(rec4.Body.Bytes(), &resp4); err != nil {
		t.Fatalf("decode response4: %v", err)
	}
	if resp4.Source != "debrid" {
		t.Fatalf("expected PUT files to route via debrid, got %+v", resp4)
	}

	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if p2pMgr.CheckReleaseAvailability(ctx, cachedHash, 1, "").Availability == catalog.AvailLocal {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if avail := p2pMgr.CheckReleaseAvailability(ctx, cachedHash, 1, ""); avail.Availability != catalog.AvailLocal {
		t.Fatalf("expected file 1 to become local after PUT files, got %+v", avail)
	}

	// Verify persisted source & provider in p2p_torrents survive without heuristics.
	p2pRec, err := st.GetP2PTorrent(ctx, cachedHash)
	if err != nil || p2pRec == nil {
		t.Fatalf("GetP2PTorrent: %v rec=%v", err, p2pRec)
	}
	if p2pRec.Source != "debrid" || p2pRec.Provider != "torbox" {
		t.Fatalf("expected persisted source=debrid provider=torbox, got %+v", p2pRec)
	}

	// 5. Pause & Resume on cached torrent resumes via Debrid (not P2P).
	reqPause := httptest.NewRequest(http.MethodPost, "/admin/api/downloads/"+cachedHash+"/pause", nil)
	recPause := httptest.NewRecorder()
	router.ServeHTTP(recPause, reqPause)
	if recPause.Code != http.StatusOK {
		t.Fatalf("expected 200 for pause, got %d: %s", recPause.Code, recPause.Body.String())
	}
	reqResume := httptest.NewRequest(http.MethodPost, "/admin/api/downloads/"+cachedHash+"/resume", nil)
	recResume := httptest.NewRecorder()
	router.ServeHTTP(recResume, reqResume)
	if recResume.Code != http.StatusOK {
		t.Fatalf("expected 200 for resume, got %d: %s", recResume.Code, recResume.Body.String())
	}
	var respResume struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal(recResume.Body.Bytes(), &respResume); err != nil {
		t.Fatalf("decode resume response: %v", err)
	}
	if respResume.Source != "debrid" {
		t.Fatalf("expected resume to follow policy and use debrid, got %+v", respResume)
	}

	// 6. Remove from Debrid Cloud Queue deletes remotely and clears debrid_downloads tracking.
	if err := st.RecordDebridDownload(ctx, cachedHash, time.Now().UTC()); err != nil {
		t.Fatalf("RecordDebridDownload: %v", err)
	}
	reqDelDeb := httptest.NewRequest(http.MethodDelete, "/admin/api/downloads/debrid/torbox/42?hash="+cachedHash, nil)
	recDelDeb := httptest.NewRecorder()
	router.ServeHTTP(recDelDeb, reqDelDeb)
	if recDelDeb.Code != http.StatusOK {
		t.Fatalf("expected 200 for debrid delete, got %d: %s", recDelDeb.Code, recDelDeb.Body.String())
	}
	if len(debClient.deleted) != 1 || debClient.deleted[0] != "42" {
		t.Fatalf("expected torbox DeleteTorrent(42), got %v", debClient.deleted)
	}
	hashes, err := st.ListDebridDownloadHashes(ctx)
	if err != nil {
		t.Fatalf("ListDebridDownloadHashes: %v", err)
	}
	if _, exists := hashes[cachedHash]; exists {
		t.Fatalf("expected %s removed from debrid_downloads", cachedHash)
	}
}
