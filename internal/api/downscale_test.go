// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kolesa-team/go-webp/v2/decoder"
	"github.com/kolesa-team/go-webp/v2/webp"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
	"github.com/komabox/komabox/internal/stream"
)

func makeWideJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1200, 1600))
	state := uint32(0x9e3779b9)
	for y := 0; y < 1600; y++ {
		for x := 0; x < 1200; x++ {
			state = state*1664525 + 1013904223
			i := y*img.Stride + x*4
			img.Pix[i] = uint8(state >> 24)
			img.Pix[i+1] = uint8(state >> 16)
			img.Pix[i+2] = uint8(state >> 8)
			img.Pix[i+3] = 255
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode JPEG: %v", err)
	}
	return buf.Bytes()
}

func newDownscaleStreamRouter(t *testing.T, pageBytes []byte) (http.Handler, string) {
	t.Helper()
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, err := zw.Create("01.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(pageBytes); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(torrentDir, "Sample Series Vol. 01.cbz"), zbuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "downscale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p2pMgr.Close() })
	if _, err := storageMgr.ScanStorage(context.Background()); err != nil {
		t.Fatal(err)
	}
	statuses, err := p2pMgr.ListStatus(context.Background())
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 adopted torrent, got %+v err=%v", statuses, err)
	}

	eng := stream.NewEngine(cfg, st, storageMgr, debrid.NewManager(nil, st), p2pMgr, nil)
	t.Cleanup(eng.Close)

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", nil)
	cat := catalog.NewService(st, nyaaClient, nil)
	router := NewRouter(testRuntime(t, cfg), st, cat, eng)

	tok, err := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  statuses[0].InfoHash,
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 01",
	})
	if err != nil {
		t.Fatal(err)
	}
	return router, tok
}

func TestRequestDownscaleParsing(t *testing.T) {
	tests := []struct {
		query string
		want  bool
	}{
		{"", false},
		{"downscale=0", false},
		{"downscale=1", true},
		{"downscale=true", true},
		{"downscale=YES", true},
		{"downscale=yes", true},
		{"downscale=%20true%20", true},
		{"downscale=false", false},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stream/tok/pages/0?"+tc.query, nil)
		if got := requestDownscale(req); got != tc.want {
			t.Errorf("requestDownscale(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestStreamPageDownscaleFlag(t *testing.T) {
	page := makeWideJPEG(t)
	router, tok := newDownscaleStreamRouter(t, page)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tok+"/pages/0", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("raw page status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("raw content type = %q, want image/jpeg", ct)
	}
	if !bytes.Equal(rec.Body.Bytes(), page) {
		t.Fatal("raw page bytes changed without downscale flag")
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tok+"/pages/0?downscale=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("downscaled page status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/webp" {
		t.Fatalf("downscaled content type = %q, want image/webp", ct)
	}
	if cl := rec.Header().Get("Content-Length"); cl != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, want %d", cl, rec.Body.Len())
	}
	img, err := webp.Decode(bytes.NewReader(rec.Body.Bytes()), &decoder.Options{})
	if err != nil {
		t.Fatalf("decode downscaled WebP: %v", err)
	}
	if img.Bounds().Dx() != 1080 {
		t.Fatalf("downscaled width = %d, want 1080", img.Bounds().Dx())
	}
}

func TestStreamPageDownscaleCorruptPassesThrough(t *testing.T) {
	page := []byte("not-an-image")
	router, tok := newDownscaleStreamRouter(t, page)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tok+"/pages/0?downscale=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("corrupt page status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/jpeg" {
		t.Fatalf("corrupt page content type = %q, want image/jpeg", ct)
	}
	if !bytes.Equal(rec.Body.Bytes(), page) {
		t.Fatalf("corrupt page bytes changed: %q", rec.Body.String())
	}
}

func TestStreamPageDownscalePlaceholderUntouched(t *testing.T) {
	router, _ := newDownscaleStreamRouter(t, makeWideJPEG(t))
	tokUncached, err := catalog.EncodeReleaseToken(catalog.ReleaseTokenPayload{
		InfoHash:  "3333333333333333333333333333333333333333",
		FileIndex: 0,
		Torrent:   "Sample Series Vol. 02",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stream/"+tokUncached+"/pages/0?uncached=p2p&downscale=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("placeholder page status = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("placeholder content type = %q, want image/png", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("placeholder Cache-Control = %q, want no-store", cc)
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("placeholder body is not a PNG")
	}
}
