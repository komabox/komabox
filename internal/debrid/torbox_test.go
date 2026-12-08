// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/eridil3/komabox/internal/store"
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
	if err != nil || !resolved.Ready || resolved.URL != "https://cdn.example.test/sample-v01.cbz" {
		t.Fatalf("unexpected resolved result: %+v err=%v", resolved, err)
	}
}
