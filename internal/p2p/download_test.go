// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func sampleCBZBytes(t *testing.T, label string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("001.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("png-" + label)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func waitDebridJobDone(t *testing.T, mgr *Manager, hash string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.getDebridJob(hash) == nil {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for debrid download job %s to finish", hash)
}

func TestStartDebridDownloadSingleAndAdditiveFiles(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")

	st, err := store.Open(filepath.Join(tmp, "dl.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	hash := "1111111111111111111111111111111111111111"
	vol1 := sampleCBZBytes(t, "v01")
	vol2 := sampleCBZBytes(t, "v02")

	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: hash, Title: "Sample Series", Size: int64(len(vol1) + len(vol2))},
	}); err != nil {
		t.Fatalf("UpsertTorrents: %v", err)
	}
	files := []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 0, Path: "Sample Series/Sample Series v01.cbz", Size: int64(len(vol1)), IsArchive: true},
		{InfoHash: hash, FileIndex: 1, Path: "Sample Series/Sample Series v02.cbz", Size: int64(len(vol2)), IsArchive: true},
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, files); err != nil {
		t.Fatalf("ReplaceTorrentFiles: %v", err)
	}

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body []byte
			switch r.URL.Path {
			case "/v01.cbz":
				body = vol1
			case "/v02.cbz":
				body = vol2
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(bytes.NewReader(nil)),
				}, nil
			}
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(body)),
				Body:          io.NopCloser(bytes.NewReader(body)),
			}, nil
		}),
	}

	resolver := func(_ context.Context, _, _, filePath string, _ bool) (DebridFileResult, error) {
		switch filePath {
		case files[0].Path:
			return DebridFileResult{Provider: "torbox", Ready: true, URL: "https://cdn.example.test/v01.cbz"}, nil
		case files[1].Path:
			return DebridFileResult{Provider: "torbox", Ready: true, URL: "https://cdn.example.test/v02.cbz"}, nil
		default:
			return DebridFileResult{}, io.EOF
		}
	}

	// 1. Download only file 0.
	_, err = mgr.StartDebridDownload(ctx, DebridDownloadRequest{
		InfoHash:      hash,
		Title:         "Sample Series",
		Files:         files,
		TargetIndices: []int{0},
		Pinned:        true,
		Resolver:      resolver,
		HTTPClient:    httpClient,
	})
	if err != nil {
		t.Fatalf("StartDebridDownload(0): %v", err)
	}
	waitDebridJobDone(t, mgr, hash)

	if avail := mgr.CheckReleaseAvailability(ctx, hash, 0, ""); avail.Availability != catalog.AvailLocal {
		t.Fatalf("expected file 0 local, got %+v", avail)
	}
	if avail := mgr.CheckReleaseAvailability(ctx, hash, 1, ""); avail.Availability == catalog.AvailLocal {
		t.Fatalf("expected file 1 not yet local, got %+v", avail)
	}

	arc, ok := mgr.TryOpenLocalRelease(ctx, hash, 0, "")
	if !ok || arc == nil || arc.PageCount() != 1 {
		t.Fatalf("expected local archive for file 0, ok=%v arc=%v", ok, arc)
	}
	_ = arc.Close()

	rec, err := st.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetP2PTorrent: %v rec=%v", err, rec)
	}
	if !rec.Pinned || rec.State != "completed" || !slices.Equal(rec.SelectedFiles, []int{0}) {
		t.Fatalf("unexpected record after file 0: %+v", rec)
	}

	// 2. Download file 1 additively — while file 1 is actively downloading, file 0 must remain AvailLocal!
	unblockVol2 := make(chan struct{})
	vol2Started := make(chan struct{})
	blockingClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/v02.cbz" {
				close(vol2Started)
				<-unblockVol2
			}
			return httpClient.Transport.RoundTrip(r)
		}),
	}

	_, err = mgr.StartDebridDownload(ctx, DebridDownloadRequest{
		InfoHash:      hash,
		Title:         "Sample Series",
		Files:         files,
		TargetIndices: []int{1},
		Pinned:        true,
		Resolver:      resolver,
		HTTPClient:    blockingClient,
	})
	if err != nil {
		t.Fatalf("StartDebridDownload(1): %v", err)
	}
	<-vol2Started

	if avail := mgr.CheckReleaseAvailability(ctx, hash, 0, ""); avail.Availability != catalog.AvailLocal {
		close(unblockVol2)
		t.Fatalf("expected file 0 to stay local while file 1 is downloading, got %+v", avail)
	}
	if avail := mgr.CheckReleaseAvailability(ctx, hash, 1, ""); avail.Availability != catalog.AvailDownloading {
		close(unblockVol2)
		t.Fatalf("expected file 1 to report downloading while in progress, got %+v", avail)
	}
	close(unblockVol2)
	waitDebridJobDone(t, mgr, hash)

	if avail := mgr.CheckReleaseAvailability(ctx, hash, 0, ""); avail.Availability != catalog.AvailLocal {
		t.Fatalf("expected file 0 still local, got %+v", avail)
	}
	if avail := mgr.CheckReleaseAvailability(ctx, hash, 1, ""); avail.Availability != catalog.AvailLocal {
		t.Fatalf("expected file 1 local, got %+v", avail)
	}

	rec, err = st.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetP2PTorrent after file 1: %v", err)
	}
	if !slices.Equal(rec.SelectedFiles, []int{0, 1}) {
		t.Fatalf("expected additive SelectedFiles [0 1], got %v", rec.SelectedFiles)
	}
}

func TestStartP2PDownloadPinsAndPersists(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p_dl.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	hash := "2222222222222222222222222222222222222222"
	stOut, err := mgr.StartP2PDownload(ctx, P2PDownloadRequest{
		InfoHash: hash,
		Magnet:   "magnet:?xt=urn:btih:" + hash,
		AllFiles: true,
		Pinned:   true,
	})
	if err != nil {
		t.Fatalf("StartP2PDownload: %v", err)
	}
	if !stOut.Pinned {
		t.Fatalf("expected pinned status, got %+v", stOut)
	}

	rec, err := st.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetP2PTorrent: %v", err)
	}
	if !rec.Pinned || rec.State != "downloading" {
		t.Fatalf("expected pinned downloading record, got %+v", rec)
	}
}
