// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

func statusResp(code int, body string) *http.Response {
	return &http.Response{
		StatusCode: code,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}

func TestHelpers(t *testing.T) {
	hexHash := "1111111111111111111111111111111111111111"
	if got := extractInfoHashFromMagnet("magnet:?xt=urn:btih:" + strings.ToUpper(hexHash) + "&dn=Sample"); got != hexHash {
		t.Fatalf("expected %q, got %q", hexHash, got)
	}
	// Base32 for 20 bytes of 0x11 is "CEIREEYICEIREEYICEIREEYICEIREEYI" -> wait, 0x1111111111 = 0x11 repeated 5 bytes = 40 bits = 8 base32 chars = CEIREEYICEIREEYICEIREEYICEIREEYI? Let's test exact decoded value.
	if got := extractInfoHashFromMagnet("magnet:?xt=urn:btih:CEIREEYICEIREEYICEIREEYICEIREEYI"); got != "1111121308111112130811111213081111121308" {
		t.Fatalf("expected base32 btih to decode to 1111121308111112130811111213081111121308, got %q", got)
	}

	files := []archiveFileCandidate{
		{ID: "1", Path: "/readme.txt", Size: 100, Index: 0},
		{ID: "2", Path: "/Sample Series/Vol 01.cbz", Size: 2048, Index: 1},
		{ID: "3", Path: "/Sample Series/Vol 02.cbz", Size: 4096, Index: 2},
	}
	chosen, err := selectArchiveFile(files, "Vol 01.cbz")
	if err != nil || chosen.ID != "2" {
		t.Fatalf("expected Vol 01.cbz (ID 2), got %+v err=%v", chosen, err)
	}
	largest, err := selectArchiveFile(files, "")
	if err != nil || largest.ID != "3" {
		t.Fatalf("expected largest archive (ID 3), got %+v err=%v", largest, err)
	}

	var vals []flexInt64
	if err := json.Unmarshal([]byte(`[123, "456", "", null, 789.0]`), &vals); err != nil {
		t.Fatalf("flexInt64 unmarshal failed: %v", err)
	}
	want := []flexInt64{123, 456, 0, 0, 789}
	for i := range want {
		if vals[i] != want[i] {
			t.Fatalf("vals[%d] = %d, want %d", i, vals[i], want[i])
		}
	}
}

func TestPremiumizeClient(t *testing.T) {
	h1 := "1111111111111111111111111111111111111111"
	h2 := "2222222222222222222222222222222222222222"
	h3 := "3333333333333333333333333333333333333333"

	var directdlMode atomic.Int32
	var transferListMode atomic.Int32
	var createCalls atomic.Int32

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if got := r.Header.Get("Authorization"); got != "Bearer pm-key" {
				t.Fatalf("unexpected auth header: %q", got)
			}
			switch r.URL.Path {
			case "/api/cache/check":
				return jsonResp(`{"status":"success","response":[true,false],"filename":["Sample Series Vol 01.cbz",null],"filesize":["2048",null]}`), nil
			case "/api/transfer/list":
				switch transferListMode.Load() {
				case 0:
					return jsonResp(`{"status":"success","transfers":[{"id":"tr-1","name":"Sample Series Vol 01","status":"finished","progress":1,"src":"magnet:?xt=urn:btih:` + h1 + `","folder_id":"fld-1"}]}`), nil
				case 1:
					return jsonResp(`{"status":"success","transfers":[]}`), nil
				default:
					return jsonResp(`{"status":"success","transfers":[{"id":"tr-2","name":"Sample Series Folder","status":"finished","progress":1,"src":"magnet:?xt=urn:btih:` + h3 + `","folder_id":"fld-root"}]}`), nil
				}
			case "/api/transfer/directdl":
				switch directdlMode.Load() {
				case 0:
					return jsonResp(`{"status":"success","content":[{"path":"Sample/v01.cbz","size":"1024","link":"https://cdn.example.test/pm-v01.cbz"},{"path":"Sample/v02.cbz","size":2048,"link":"https://cdn.example.test/pm-v02.cbz"}]}`), nil
				case 1:
					return jsonResp(`{"status":"success","location":"https://cdn.example.test/pm-single.cbz"}`), nil
				default:
					return jsonResp(`{"status":"error","message":"not cached"}`), nil
				}
			case "/api/transfer/create":
				createCalls.Add(1)
				return jsonResp(`{"status":"success","id":"tr-new"}`), nil
			case "/api/folder/list":
				if r.URL.Query().Get("id") == "fld-root" {
					return jsonResp(`{"status":"success","content":[{"id":"fld-sub","name":"Sub","type":"folder"}]}`), nil
				}
				return jsonResp(`{"status":"success","content":[{"id":"item-1","name":"Vol 03.cbz","type":"file","size":4096,"link":"https://cdn.example.test/pm-folder-v03.cbz"}]}`), nil
			default:
				return statusResp(http.StatusNotFound, `{"status":"error","message":"unexpected"}`), nil
			}
		}),
	}

	pm := NewPremiumizeClient("https://api.example.test", "pm-key", "komabox-test/0.1", httpClient)
	if !pm.SupportsCacheCheck() || pm.Name() != "premiumize" {
		t.Fatalf("unexpected premiumize metadata")
	}

	cached, err := pm.CheckCached(context.Background(), []string{h1, h2})
	if err != nil {
		t.Fatalf("CheckCached failed: %v", err)
	}
	if len(cached) != 1 || cached[h1].Size != 2048 {
		t.Fatalf("unexpected CheckCached result: %+v", cached)
	}

	ut, err := pm.ListUserTorrents(context.Background())
	if err != nil || len(ut) != 1 || ut[0].ID != "tr-1" || ut[0].Hash != h1 || !ut[0].Ready {
		t.Fatalf("unexpected ListUserTorrents: %+v err=%v", ut, err)
	}

	// directdl multi-file match
	res, err := pm.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+h1, h1, "v02.cbz", false)
	if err != nil || !res.Ready || res.URL != "https://cdn.example.test/pm-v02.cbz" {
		t.Fatalf("unexpected directdl multi-file resolve: %+v err=%v", res, err)
	}

	// directdl single-file location fallback
	directdlMode.Store(1)
	res, err = pm.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+h1, h1, "", false)
	if err != nil || !res.Ready || res.URL != "https://cdn.example.test/pm-single.cbz" {
		t.Fatalf("unexpected directdl location resolve: %+v err=%v", res, err)
	}

	// Uncached with allowUncached=false returns ErrNotCached without creating transfer
	directdlMode.Store(2)
	transferListMode.Store(1)
	if _, err := pm.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+h2, h2, "v01.cbz", false); !errors.Is(err, ErrNotCached) {
		t.Fatalf("expected ErrNotCached, got %v", err)
	}
	if createCalls.Load() != 0 {
		t.Fatalf("expected 0 transfer/create calls when allowUncached=false")
	}

	// Uncached with allowUncached=true queues transfer
	res, err = pm.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+h2, h2, "v01.cbz", true)
	if err != nil || res.Ready || createCalls.Load() != 1 {
		t.Fatalf("expected queued transfer, got %+v err=%v calls=%d", res, err, createCalls.Load())
	}

	// Finished folder transfer via folder/list recursion
	transferListMode.Store(2)
	res, err = pm.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+h3, h3, "Vol 03.cbz", false)
	if err != nil || !res.Ready || res.URL != "https://cdn.example.test/pm-folder-v03.cbz" {
		t.Fatalf("unexpected folder/list resolve: %+v err=%v", res, err)
	}
}

func TestRealDebridClient(t *testing.T) {
	hCached := "1111111111111111111111111111111111111111"
	hUncached := "2222222222222222222222222222222222222222"

	var infoStage atomic.Int32
	var selectedFilesPayload string
	var deleteCalls atomic.Int32

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/torrents":
				return jsonResp(`[{"id":"RD-OLD","filename":"Sample Series","hash":"` + hCached + `","bytes":2048,"progress":100,"status":"downloaded","links":["https://real-debrid.com/d/L1"]}]`), nil
			case "/torrents/addMagnet":
				bodyBytes, _ := io.ReadAll(r.Body)
				vals, _ := url.ParseQuery(string(bodyBytes))
				if strings.Contains(vals.Get("magnet"), hUncached) {
					infoStage.Store(10)
					return statusResp(http.StatusCreated, `{"id":"RD-UNCACHED","uri":"https://api.example.test/torrents/info/RD-UNCACHED"}`), nil
				}
				infoStage.Store(0)
				return statusResp(http.StatusCreated, `{"id":"RD-NEW","uri":"https://api.example.test/torrents/info/RD-NEW"}`), nil
			case "/torrents/info/RD-NEW":
				if infoStage.Load() == 0 {
					return jsonResp(`{"id":"RD-NEW","filename":"Sample Series","hash":"` + hCached + `","bytes":3000,"progress":0,"status":"waiting_files_selection","files":[{"id":1,"path":"/readme.txt","bytes":100,"selected":0},{"id":2,"path":"/Sample/Vol 01.cbz","bytes":1400,"selected":0},{"id":3,"path":"/Sample/Vol 02.cbz","bytes":1500,"selected":0}]}`), nil
				}
				return jsonResp(`{"id":"RD-NEW","filename":"Sample Series","hash":"` + hCached + `","bytes":3000,"progress":100,"status":"downloaded","files":[{"id":1,"path":"/readme.txt","bytes":100,"selected":0},{"id":2,"path":"/Sample/Vol 01.cbz","bytes":1400,"selected":1},{"id":3,"path":"/Sample/Vol 02.cbz","bytes":1500,"selected":1}],"links":["https://real-debrid.com/d/LINK1","https://real-debrid.com/d/LINK2"]}`), nil
			case "/torrents/info/RD-UNCACHED":
				if infoStage.Load() == 10 {
					return jsonResp(`{"id":"RD-UNCACHED","filename":"Sample Uncached","hash":"` + hUncached + `","bytes":1000,"progress":0,"status":"waiting_files_selection","files":[{"id":1,"path":"/Vol 01.cbz","bytes":1000,"selected":0}]}`), nil
				}
				return jsonResp(`{"id":"RD-UNCACHED","filename":"Sample Uncached","hash":"` + hUncached + `","bytes":1000,"progress":12,"status":"downloading","files":[{"id":1,"path":"/Vol 01.cbz","bytes":1000,"selected":1}]}`), nil
			case "/torrents/selectFiles/RD-NEW":
				bodyBytes, _ := io.ReadAll(r.Body)
				vals, _ := url.ParseQuery(string(bodyBytes))
				selectedFilesPayload = vals.Get("files")
				infoStage.Store(1)
				return statusResp(http.StatusNoContent, ""), nil
			case "/torrents/selectFiles/RD-UNCACHED":
				infoStage.Store(11)
				return statusResp(http.StatusNoContent, ""), nil
			case "/torrents/delete/RD-UNCACHED":
				deleteCalls.Add(1)
				return statusResp(http.StatusNoContent, ""), nil
			case "/unrestrict/link":
				bodyBytes, _ := io.ReadAll(r.Body)
				vals, _ := url.ParseQuery(string(bodyBytes))
				if vals.Get("link") != "https://real-debrid.com/d/LINK2" {
					t.Fatalf("expected positional link LINK2, got %q", vals.Get("link"))
				}
				return jsonResp(`{"id":"U1","filename":"Vol 02.cbz","download":"https://cdn.example.test/rd-v02.cbz"}`), nil
			default:
				return statusResp(http.StatusBadRequest, `{"error":"bad_token","error_code":8}`), nil
			}
		}),
	}

	rd := NewRealDebridClient("https://api.example.test", "rd-token", "komabox-test/0.1", httpClient)
	if rd.SupportsCacheCheck() {
		t.Fatalf("expected RealDebrid SupportsCacheCheck() == false")
	}

	ut, err := rd.ListUserTorrents(context.Background())
	if err != nil || len(ut) != 1 || ut[0].ID != "RD-OLD" || !ut[0].Ready {
		t.Fatalf("unexpected ListUserTorrents: %+v err=%v", ut, err)
	}

	// Test cached probe flow (using a hash not in /torrents by temporarily returning empty /torrents)
	rdFresh := NewRealDebridClient("https://api.example.test", "rd-token", "komabox-test/0.1", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/torrents" {
				return jsonResp(`[]`), nil
			}
			return httpClient.Transport.RoundTrip(r)
		}),
	})
	res, err := rdFresh.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hCached, hCached, "Vol 02.cbz", false)
	if err != nil || !res.Ready || res.URL != "https://cdn.example.test/rd-v02.cbz" {
		t.Fatalf("unexpected cached RD probe resolve: %+v err=%v", res, err)
	}
	if selectedFilesPayload != "2,3" {
		t.Fatalf("expected only archive files selected (2,3), got %q", selectedFilesPayload)
	}

	// Test uncached probe with allowUncached=false -> deletes torrent and returns ErrNotCached
	if _, err := rdFresh.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hUncached, hUncached, "Vol 01.cbz", false); !errors.Is(err, ErrNotCached) {
		t.Fatalf("expected ErrNotCached, got %v", err)
	}
	if deleteCalls.Load() != 1 {
		t.Fatalf("expected 1 delete call after uncached probe, got %d", deleteCalls.Load())
	}

	// Test uncached with allowUncached=true -> keeps torrent queued
	res, err = rdFresh.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hUncached, hUncached, "Vol 01.cbz", true)
	if err != nil || res.Ready || res.State != "downloading" {
		t.Fatalf("expected queued RD result, got %+v err=%v", res, err)
	}
	if deleteCalls.Load() != 1 {
		t.Fatalf("expected no delete when allowUncached=true, got %d", deleteCalls.Load())
	}

	// Test error_code decoding
	if err := rd.deleteTorrent(context.Background(), "UNKNOWN"); err == nil || !strings.Contains(err.Error(), "code 8") {
		t.Fatalf("expected error_code 8 in error, got %v", err)
	}
}

func TestAllDebridClient(t *testing.T) {
	hCached := "1111111111111111111111111111111111111111"
	hUncached := "2222222222222222222222222222222222222222"

	var statusMode atomic.Int32
	var deleteCalls atomic.Int32

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("agent") != "komabox" {
				t.Fatalf("expected agent=komabox query param, got %q", r.URL.RawQuery)
			}
			switch r.URL.Path {
			case "/v4.1/magnet/status":
				switch statusMode.Load() {
				case 0:
					// Array form
					return jsonResp(`{"status":"success","data":{"magnets":[{"id":10,"filename":"Sample","hash":"` + hCached + `","size":1000,"status":"Ready","statusCode":4,"downloaded":1000}]}}`), nil
				case 1:
					// Single-object form
					return jsonResp(`{"status":"success","data":{"magnets":{"id":11,"filename":"Single","hash":"` + hCached + `","size":2000,"status":"Downloading","statusCode":1,"downloaded":500}}}`), nil
				default:
					return jsonResp(`{"status":"success","data":{"magnets":[]}}`), nil
				}
			case "/v4/magnet/upload":
				bodyBytes, _ := io.ReadAll(r.Body)
				vals, _ := url.ParseQuery(string(bodyBytes))
				if strings.Contains(vals.Get("magnets[]"), hUncached) {
					return jsonResp(`{"status":"success","data":{"magnets":[{"id":99,"hash":"` + hUncached + `","name":"Uncached","size":1000,"ready":false}]}}`), nil
				}
				return jsonResp(`{"status":"success","data":{"magnets":[{"id":42,"hash":"` + hCached + `","name":"Cached","size":1000,"ready":true}]}}`), nil
			case "/v4/magnet/files":
				return jsonResp(`{"status":"success","data":{"magnets":[{"id":42,"files":[{"n":"Sample Series","e":[{"n":"Vol 01.cbz","s":1000,"l":"https://alldebrid.com/f/F1"},{"n":"Vol 02.cbz","s":2000,"l":"https://alldebrid.com/f/F2"}]}]}]}}`), nil
			case "/v4/link/unlock":
				return jsonResp(`{"status":"success","data":{"link":"https://cdn.example.test/ad-v02.cbz","delayed":0}}`), nil
			case "/v4/magnet/delete":
				deleteCalls.Add(1)
				return jsonResp(`{"status":"success","data":{"message":"deleted"}}`), nil
			default:
				return statusResp(http.StatusNotFound, `{"status":"error","error":{"code":"NOT_FOUND","message":"not found"}}`), nil
			}
		}),
	}

	ad := NewAllDebridClient("https://api.example.test", "ad-key", "komabox-test/0.1", httpClient)
	if ad.SupportsCacheCheck() {
		t.Fatalf("expected AllDebrid SupportsCacheCheck() == false")
	}

	// Array status
	ut, err := ad.ListUserTorrents(context.Background())
	if err != nil || len(ut) != 1 || ut[0].ID != "10" || !ut[0].Ready {
		t.Fatalf("unexpected AllDebrid array status: %+v err=%v", ut, err)
	}
	// Single-object status
	statusMode.Store(1)
	ut, err = ad.ListUserTorrents(context.Background())
	if err != nil || len(ut) != 1 || ut[0].ID != "11" || ut[0].Ready || ut[0].Progress != 0.25 {
		t.Fatalf("unexpected AllDebrid object status: %+v err=%v", ut, err)
	}

	// Cached upload -> files -> unlock
	statusMode.Store(2)
	res, err := ad.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hCached, hCached, "Vol 02.cbz", false)
	if err != nil || !res.Ready || res.URL != "https://cdn.example.test/ad-v02.cbz" {
		t.Fatalf("unexpected AllDebrid cached resolve: %+v err=%v", res, err)
	}

	// Uncached probe -> delete + ErrNotCached
	if _, err := ad.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hUncached, hUncached, "Vol 01.cbz", false); !errors.Is(err, ErrNotCached) {
		t.Fatalf("expected ErrNotCached, got %v", err)
	}
	if deleteCalls.Load() != 1 {
		t.Fatalf("expected 1 magnet/delete call, got %d", deleteCalls.Load())
	}

	// Uncached with allowUncached=true -> Ready: false
	res, err = ad.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hUncached, hUncached, "Vol 01.cbz", true)
	if err != nil || res.Ready || deleteCalls.Load() != 1 {
		t.Fatalf("expected queued AllDebrid result, got %+v err=%v", res, err)
	}
}

func TestDebridLinkClient(t *testing.T) {
	hCached := "1111111111111111111111111111111111111111"
	hUncached := "2222222222222222222222222222222222222222"

	var listEmpty atomic.Bool
	var removeCalls atomic.Int32

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/seedbox/list":
				if listEmpty.Load() {
					return jsonResp(`{"success":true,"value":[],"pagination":{"next":-1}}`), nil
				}
				return jsonResp(`{"success":true,"value":[{"id":"dl-1","name":"Sample Series","hashString":"` + hCached + `","totalSize":2048,"downloadPercent":100,"wait":false,"files":[{"id":"f1","name":"Vol 01.cbz","downloadUrl":"https://cdn.example.test/dl-v01.cbz","size":2048,"downloadPercent":100}]}],"pagination":{"next":-1}}`), nil
			case "/seedbox/add":
				bodyBytes, _ := io.ReadAll(r.Body)
				if strings.Contains(string(bodyBytes), hUncached) {
					return jsonResp(`{"success":true,"value":{"id":"dl-uncached","name":"Uncached","hashString":"` + hUncached + `","totalSize":1000,"downloadPercent":0,"wait":true,"files":[]}}`), nil
				}
				return jsonResp(`{"success":true,"value":{"id":"dl-cached","name":"Cached","hashString":"` + hCached + `","totalSize":2048,"downloadPercent":100,"wait":false,"files":[{"id":"f1","name":"Vol 01.cbz","downloadUrl":"https://cdn.example.test/dl-v01.cbz","size":2048,"downloadPercent":100}]}}`), nil
			case "/seedbox/dl-uncached/remove":
				if r.Method != http.MethodDelete {
					t.Fatalf("expected DELETE, got %s", r.Method)
				}
				removeCalls.Add(1)
				return jsonResp(`{"success":true,"value":["dl-uncached"]}`), nil
			default:
				return statusResp(http.StatusNotFound, `{"success":false,"error":"not found"}`), nil
			}
		}),
	}

	dl := NewDebridLinkClient("https://api.example.test", "dl-key", "komabox-test/0.1", httpClient)
	if dl.SupportsCacheCheck() {
		t.Fatalf("expected DebridLink SupportsCacheCheck() == false")
	}

	ut, err := dl.ListUserTorrents(context.Background())
	if err != nil || len(ut) != 1 || ut[0].ID != "dl-1" || !ut[0].Ready {
		t.Fatalf("unexpected DebridLink ListUserTorrents: %+v err=%v", ut, err)
	}

	listEmpty.Store(true)
	res, err := dl.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hCached, hCached, "Vol 01.cbz", false)
	if err != nil || !res.Ready || res.URL != "https://cdn.example.test/dl-v01.cbz" {
		t.Fatalf("unexpected DebridLink cached resolve: %+v err=%v", res, err)
	}

	if _, err := dl.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hUncached, hUncached, "Vol 01.cbz", false); !errors.Is(err, ErrNotCached) {
		t.Fatalf("expected ErrNotCached, got %v", err)
	}
	if removeCalls.Load() != 1 {
		t.Fatalf("expected 1 DELETE remove call, got %d", removeCalls.Load())
	}

	res, err = dl.ResolveOrQueueFile(context.Background(), "magnet:?xt=urn:btih:"+hUncached, hUncached, "Vol 01.cbz", true)
	if err != nil || res.Ready || res.State != "queued" || removeCalls.Load() != 1 {
		t.Fatalf("expected queued DebridLink result, got %+v err=%v", res, err)
	}
}

func TestManagerProbeOnPlayCachingAndFailover(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "probe-mgr.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	hOnRD := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hUncached := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	checkFalse := false
	var rdCheckCalls atomic.Int32
	var rdResolveCalls atomic.Int32

	tb := &stubDebridClient{
		name:    "torbox",
		enabled: true,
		cached:  map[string]CachedTorrent{},
		resolve: func(_ string, _ bool) (ResolveResult, error) {
			return ResolveResult{}, ErrNotCached
		},
	}
	rd := &stubDebridClient{
		name:               "realdebrid",
		enabled:            true,
		supportsCacheCheck: &checkFalse,
		resolve: func(hash string, _ bool) (ResolveResult, error) {
			rdResolveCalls.Add(1)
			if hash == hOnRD {
				return ResolveResult{Ready: true, URL: "https://cdn.example.test/rd/" + hash}, nil
			}
			return ResolveResult{}, ErrNotCached
		},
	}
	// Wrap rd in a thin wrapper to count CheckCached calls if Manager mistakenly called it.
	rdWrapper := &checkCountingClient{DebridClient: rd, calls: &rdCheckCalls}

	mgr := NewMultiManager([]DebridClient{tb, rdWrapper}, st)
	if !mgr.HasCacheCheckProvider() || !mgr.HasProbeProvider() {
		t.Fatalf("expected both cache-check and probe providers reported")
	}

	// CheckCached must not hit RD upstream.
	cached, err := mgr.CheckCached(context.Background(), []string{hOnRD, hUncached})
	if err != nil {
		t.Fatalf("CheckCached failed: %v", err)
	}
	if rdCheckCalls.Load() != 0 {
		t.Fatalf("expected 0 RD CheckCached calls, got %d", rdCheckCalls.Load())
	}
	if cached[hOnRD] || cached[hUncached] {
		t.Fatalf("expected uncached before probe, got %+v", cached)
	}

	// ResolveOrQueueFile probes RD for hOnRD and caches positive result in debrid_cache.
	res, err := mgr.ResolveOrQueueFile(context.Background(), "", hOnRD, "v01.cbz", false)
	if err != nil || !res.Ready || res.Provider != "realdebrid" {
		t.Fatalf("expected RD failover resolution, got %+v err=%v", res, err)
	}
	cachedAfter, err := mgr.CheckCached(context.Background(), []string{hOnRD})
	if err != nil || !cachedAfter[hOnRD] {
		t.Fatalf("expected hOnRD cached in SQLite after positive probe, got %+v err=%v", cachedAfter, err)
	}

	// ResolveOrQueueFile probes RD once for hUncached, caches negative 5m, and skips RD on second call.
	beforeCalls := rdResolveCalls.Load()
	if _, err := mgr.ResolveOrQueueFile(context.Background(), "", hUncached, "v01.cbz", false); !errors.Is(err, ErrNotCached) {
		t.Fatalf("expected ErrNotCached for hUncached, got %v", err)
	}
	if _, err := mgr.ResolveOrQueueFile(context.Background(), "", hUncached, "v01.cbz", false); !errors.Is(err, ErrNotCached) {
		t.Fatalf("expected ErrNotCached on cached negative probe, got %v", err)
	}
	if rdResolveCalls.Load()-beforeCalls != 1 {
		t.Fatalf("expected negative probe cache to prevent second RD probe, calls=%d", rdResolveCalls.Load()-beforeCalls)
	}
}

type checkCountingClient struct {
	DebridClient
	calls *atomic.Int32
}

func (c *checkCountingClient) CheckCached(ctx context.Context, hashes []string) (map[string]CachedTorrent, error) {
	c.calls.Add(1)
	return c.DebridClient.CheckCached(ctx, hashes)
}

func TestRegistryProvidersAndBuildClients(t *testing.T) {
	providers := ListProviders()
	if len(providers) != 5 {
		t.Fatalf("expected 5 registered providers, got %d", len(providers))
	}
	if providers[0].ID != "torbox" {
		t.Fatalf("expected torbox first, got %q", providers[0].ID)
	}
	for _, p := range providers {
		wantUntested := p.ID != "torbox"
		if p.Untested != wantUntested {
			t.Fatalf("provider %q Untested = %v, want %v", p.ID, p.Untested, wantUntested)
		}
	}

	cfg := config.Load()
	cfg.DebridServices = []config.DebridServiceConfig{
		{ID: "realdebrid", Enabled: true, Credentials: map[string]string{"apiKey": "rd-k"}},
		{ID: "alldebrid", Enabled: true, Credentials: map[string]string{"apiKey": "ad-k"}},
		{ID: "premiumize", Enabled: true, Credentials: map[string]string{"apiKey": "pm-k"}},
		{ID: "debridlink", Enabled: true, Credentials: map[string]string{"apiKey": "dl-k"}},
		{ID: "torbox", Enabled: true, Credentials: map[string]string{"apiKey": "tb-k"}},
	}

	clients := BuildClients(cfg, &http.Client{Timeout: 5 * time.Second})
	if len(clients) != 5 {
		t.Fatalf("expected 5 built clients, got %d", len(clients))
	}
	wantOrder := []string{"realdebrid", "alldebrid", "premiumize", "debridlink", "torbox"}
	for i, want := range wantOrder {
		if clients[i].Name() != want {
			t.Fatalf("clients[%d].Name() = %q, want %q", i, clients[i].Name(), want)
		}
	}
}
