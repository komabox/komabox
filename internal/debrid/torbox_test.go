// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResp(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}

func TestTorBoxManagerCheckCachedAndResolve(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "debrid.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	var checkCalls atomic.Int32
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/v1/api/torrents/checkcached":
				checkCalls.Add(1)
				return jsonResp(`{"success":true,"data":[{"hash":"1111111111111111111111111111111111111111","name":"Sample","size":1024,"files":[{"id":1,"name":"Sample/v01.cbz","size":1024}]}]}`), nil
			case "/v1/api/torrents/mylist":
				return jsonResp(`{"success":true,"data":[{"id":77,"hash":"1111111111111111111111111111111111111111","name":"Sample","download_present":true,"download_state":"cached","progress":1,"files":[{"id":1,"name":"Sample/v01.cbz","short_name":"v01.cbz","size":1024}]}]}`), nil
			case "/v1/api/torrents/requestdl":
				return jsonResp(`{"success":true,"data":"https://cdn.example.test/sample-v01.cbz"}`), nil
			default:
				return jsonResp(`{"success":false,"detail":"unexpected endpoint"}`), nil
			}
		}),
	}

	tb := NewTorBoxClient("https://api.example.test", "tb-test-key", "komabox-test/0.1", httpClient)
	mgr := NewManager(tb, st)

	// First CheckCached hits upstream; second CheckCached hits SQLite debrid_cache.
	res1, err := mgr.CheckCached(context.Background(), []string{"1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"})
	if err != nil {
		t.Fatalf("CheckCached failed: %v", err)
	}
	if !res1["1111111111111111111111111111111111111111"] || res1["2222222222222222222222222222222222222222"] {
		t.Fatalf("unexpected cached map: %+v", res1)
	}
	res2, err := mgr.CheckCached(context.Background(), []string{"1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"})
	if err != nil {
		t.Fatalf("CheckCached cached call failed: %v", err)
	}
	if !res2["1111111111111111111111111111111111111111"] || checkCalls.Load() != 1 {
		t.Fatalf("expected SQLite cache hit (1 upstream call), got calls=%d res=%+v", checkCalls.Load(), res2)
	}

	resolved, err := mgr.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:1111111111111111111111111111111111111111", "1111111111111111111111111111111111111111", "v01.cbz", false)
	if err != nil || !resolved.Ready || resolved.URL != "https://cdn.example.test/sample-v01.cbz" || resolved.Provider != "torbox" {
		t.Fatalf("unexpected resolved result: %+v err=%v", resolved, err)
	}
}

func TestTorBoxResolveFetchesFilesInSingleMylistCall(t *testing.T) {
	hash := "3333333333333333333333333333333333333333"
	var mylistCalls int
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/v1/api/torrents/mylist":
				mylistCalls++
				withFiles := r.URL.Query().Get("files") == "true"
				if r.URL.Query().Get("id") != "" {
					if withFiles {
						return jsonResp(`{"success":true,"data":{"id":77,"hash":"3333333333333333333333333333333333333333","name":"Sample","download_present":true,"download_state":"cached","progress":1,"files":[{"id":1,"name":"Sample/v01.cbz","short_name":"v01.cbz","size":1024}]}}`), nil
					}
					return jsonResp(`{"success":true,"data":{"id":77,"hash":"3333333333333333333333333333333333333333","name":"Sample","download_present":true,"download_state":"cached","progress":1}}`), nil
				}
				if withFiles {
					return jsonResp(`{"success":true,"data":[{"id":77,"hash":"3333333333333333333333333333333333333333","name":"Sample","download_present":true,"download_state":"cached","progress":1,"files":[{"id":1,"name":"Sample/v01.cbz","short_name":"v01.cbz","size":1024}]}]}`), nil
				}
				return jsonResp(`{"success":true,"data":[{"id":77,"hash":"3333333333333333333333333333333333333333","name":"Sample","download_present":true,"download_state":"cached","progress":1}]}`), nil
			case "/v1/api/torrents/requestdl":
				return jsonResp(`{"success":true,"data":"https://cdn.example.test/sample-v01.cbz"}`), nil
			default:
				return jsonResp(`{"success":false,"detail":"unexpected endpoint"}`), nil
			}
		}),
	}

	tb := NewTorBoxClient("https://api.example.test", "tb-test-key", "komabox-test/0.1", httpClient)
	res, err := tb.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hash, hash, "Sample/v01.cbz", false)
	if err != nil || !res.Ready || res.URL != "https://cdn.example.test/sample-v01.cbz" {
		t.Fatalf("unexpected resolve result: %+v err=%v", res, err)
	}
	if mylistCalls != 1 {
		t.Fatalf("expected a single mylist call including files, got %d", mylistCalls)
	}
}

type stubDebridClient struct {
	name               string
	enabled            bool
	supportsCacheCheck *bool
	cached             map[string]CachedTorrent
	resolve            func(hash string, allowUncached bool) (ResolveResult, error)
	torrents           []UserTorrent
	listCalls          atomic.Int32
}

func (s *stubDebridClient) Name() string  { return s.name }
func (s *stubDebridClient) Enabled() bool { return s.enabled }
func (s *stubDebridClient) SupportsCacheCheck() bool {
	if s.supportsCacheCheck != nil {
		return *s.supportsCacheCheck
	}
	return true
}
func (s *stubDebridClient) CheckCached(_ context.Context, hashes []string) (map[string]CachedTorrent, error) {
	out := make(map[string]CachedTorrent)
	for _, h := range hashes {
		if item, ok := s.cached[h]; ok {
			out[h] = item
		}
	}
	return out, nil
}
func (s *stubDebridClient) ListUserTorrents(_ context.Context) ([]UserTorrent, error) {
	s.listCalls.Add(1)
	return append([]UserTorrent(nil), s.torrents...), nil
}
func (s *stubDebridClient) ResolveOrQueueFile(_ context.Context, _, infoHash, _ string, allowUncached bool) (ResolveResult, error) {
	return s.resolve(infoHash, allowUncached)
}

func TestMultiProviderPriorityAndScopedCache(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "multi-debrid.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	hBoth := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hOnlyB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	pA := &stubDebridClient{
		name:    "ProviderA",
		enabled: true,
		cached: map[string]CachedTorrent{
			hBoth: {Hash: hBoth, Name: "Shared"},
		},
		resolve: func(hash string, _ bool) (ResolveResult, error) {
			return ResolveResult{Ready: true, URL: "https://a.example.test/" + hash}, nil
		},
		torrents: []UserTorrent{{ID: "1", Hash: hBoth, Name: "FromA", Ready: true}},
	}
	pB := &stubDebridClient{
		name:    "ProviderB",
		enabled: true,
		cached: map[string]CachedTorrent{
			hBoth:  {Hash: hBoth, Name: "Shared"},
			hOnlyB: {Hash: hOnlyB, Name: "OnlyB"},
		},
		resolve: func(hash string, _ bool) (ResolveResult, error) {
			return ResolveResult{Ready: true, URL: "https://b.example.test/" + hash}, nil
		},
		torrents: []UserTorrent{{ID: "2", Hash: hOnlyB, Name: "FromB", Ready: true}},
	}

	mgr := NewMultiManager([]DebridClient{pA, pB}, st)
	if names := mgr.ProviderNames(); len(names) != 2 || names[0] != "ProviderA" || names[1] != "ProviderB" {
		t.Fatalf("unexpected provider names: %+v", names)
	}

	// CheckCached aggregates across both providers without cache collisions.
	cached, err := mgr.CheckCached(context.Background(), []string{hBoth, hOnlyB})
	if err != nil {
		t.Fatalf("CheckCached failed: %v", err)
	}
	if !cached[hBoth] || !cached[hOnlyB] {
		t.Fatalf("expected both hashes cached across providers, got %+v", cached)
	}

	// hBoth resolves from higher-priority ProviderA.
	resBoth, err := mgr.ResolveOrQueueFile(context.Background(), "", hBoth, "v01.cbz", false)
	if err != nil || resBoth.Provider != "ProviderA" || resBoth.URL != "https://a.example.test/"+hBoth {
		t.Fatalf("expected ProviderA for hBoth, got %+v err=%v", resBoth, err)
	}

	// hOnlyB resolves from ProviderB because ProviderA does not have it cached.
	resOnlyB, err := mgr.ResolveOrQueueFile(context.Background(), "", hOnlyB, "v01.cbz", false)
	if err != nil || resOnlyB.Provider != "ProviderB" || resOnlyB.URL != "https://b.example.test/"+hOnlyB {
		t.Fatalf("expected ProviderB for hOnlyB, got %+v err=%v", resOnlyB, err)
	}

	// ListUserTorrents aggregates and tags each item with its provider name.
	list, err := mgr.ListUserTorrents(context.Background())
	if err != nil || len(list) != 2 || list[0].Provider != "ProviderA" || list[1].Provider != "ProviderB" {
		t.Fatalf("unexpected aggregated user torrents: %+v err=%v", list, err)
	}
}

func TestListUserTorrentsCacheAndStaleWhileRevalidate(t *testing.T) {
	var nowMu sync.Mutex
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}
	client := &stubDebridClient{
		name:     "ProviderA",
		enabled:  true,
		torrents: []UserTorrent{{ID: "1", Hash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Name: "Sample Vol. 1", Ready: true, Progress: 1}},
	}
	mgr := NewManager(client, nil)
	mgr.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}

	// 1. Cold call hits provider.
	items, err := mgr.ListUserTorrents(context.Background())
	if err != nil || len(items) != 1 || client.listCalls.Load() != 1 {
		t.Fatalf("expected 1 upstream call, got calls=%d len=%d err=%v", client.listCalls.Load(), len(items), err)
	}

	// 2. When all torrents are ready (idle), cache stays fresh for userTorrentsIdleFreshTTL (30s).
	advance(userTorrentsIdleFreshTTL - time.Second)
	items, err = mgr.ListUserTorrents(context.Background())
	if err != nil || len(items) != 1 || client.listCalls.Load() != 1 {
		t.Fatalf("expected idle cache hit, got calls=%d len=%d err=%v", client.listCalls.Load(), len(items), err)
	}

	// 3. Past idle fresh TTL (within stale window), returns cached result immediately and refreshes in background.
	client.torrents = []UserTorrent{{ID: "2", Hash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Name: "Sample Vol. 2", Ready: false, Progress: 0.4}}
	advance(2 * time.Second)
	items, err = mgr.ListUserTorrents(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("expected stale cache return, got len=%d err=%v", len(items), err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for client.listCalls.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if client.listCalls.Load() != 2 {
		t.Fatalf("expected background refresh call, got calls=%d", client.listCalls.Load())
	}

	// 4. Now that an active (!Ready) torrent is cached, fresh TTL drops to userTorrentsActiveFreshTTL (5s).
	advance(userTorrentsActiveFreshTTL - time.Second)
	items, err = mgr.ListUserTorrents(context.Background())
	if err != nil || len(items) != 1 || items[0].ID != "2" || client.listCalls.Load() != 2 {
		t.Fatalf("expected active cache hit, got calls=%d items=%+v err=%v", client.listCalls.Load(), items, err)
	}
	advance(2 * time.Second)
	if _, err := mgr.ListUserTorrents(context.Background()); err != nil {
		t.Fatalf("ListUserTorrents failed: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for client.listCalls.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if client.listCalls.Load() != 3 {
		t.Fatalf("expected active background refresh call, got calls=%d", client.listCalls.Load())
	}

	// 5. ListUserTorrentsFresh bypasses fresh cache.
	items, err = mgr.ListUserTorrentsFresh(context.Background())
	if err != nil || len(items) != 1 || client.listCalls.Load() != 4 {
		t.Fatalf("expected fresh call, got calls=%d len=%d err=%v", client.listCalls.Load(), len(items), err)
	}
}

func TestTorBoxListUserTorrentsOmitsBypassCache(t *testing.T) {
	var seenQuery string
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seenQuery = r.URL.RawQuery
			return jsonResp(`{"success":true,"data":[]}`), nil
		}),
	}
	tb := NewTorBoxClient("https://api.example.test", "tb-test-key", "komabox-test/0.1", httpClient)
	if _, err := tb.ListUserTorrents(context.Background()); err != nil {
		t.Fatalf("ListUserTorrents failed: %v", err)
	}
	if seenQuery != "files=true" {
		t.Fatalf("expected query files=true without bypass_cache, got %q", seenQuery)
	}
	if _, err := tb.ListUserTorrentsFresh(context.Background()); err != nil {
		t.Fatalf("ListUserTorrentsFresh failed: %v", err)
	}
	if seenQuery != "bypass_cache=true&files=true" {
		t.Fatalf("expected query bypass_cache=true&files=true, got %q", seenQuery)
	}
}
