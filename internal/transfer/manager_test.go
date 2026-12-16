// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transfer

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/p2p"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type stubDebridClient struct {
	name               string
	supportsCacheCheck bool
	cached             map[string]debrid.CachedTorrent
	urls               map[string]string
}

func (s *stubDebridClient) Name() string             { return s.name }
func (s *stubDebridClient) Enabled() bool            { return true }
func (s *stubDebridClient) SupportsCacheCheck() bool { return s.supportsCacheCheck }
func (s *stubDebridClient) CheckCached(_ context.Context, hashes []string) (map[string]debrid.CachedTorrent, error) {
	out := make(map[string]debrid.CachedTorrent)
	for _, h := range hashes {
		if item, ok := s.cached[h]; ok {
			out[h] = item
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
		return debrid.ResolveResult{}, io.EOF
	}
	return debrid.ResolveResult{Provider: s.name, Ready: true, URL: u, Progress: 1, State: "cached"}, nil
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
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer p2pMgr.Close()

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

	unblockVol2 := make(chan struct{})
	vol2Started := make(chan struct{})
	gateVol2 := false
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body []byte
			switch r.URL.Path {
			case "/v01.cbz":
				body = vol1
			case "/v02.cbz":
				if gateVol2 {
					close(vol2Started)
					<-unblockVol2
				}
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

	debClient := &stubDebridClient{
		name:               "torbox",
		supportsCacheCheck: true,
		cached:             map[string]debrid.CachedTorrent{hash: {Hash: hash, Name: "Sample Series"}},
		urls: map[string]string{
			files[0].Path: "https://cdn.example.test/v01.cbz",
			files[1].Path: "https://cdn.example.test/v02.cbz",
		},
	}
	debMgr := debrid.NewManager(debClient, st)

	mgr := NewManager(cfg, st, storageMgr, debMgr, p2pMgr, nil, httpClient)
	storageMgr.SetController(mgr)
	defer mgr.Close()

	// 1. Download only file 0.
	source, _, err := mgr.Start(ctx, StartRequest{
		InfoHash:    hash,
		FileIndices: []int{0},
		Pinned:      true,
	})
	if err != nil || source != "debrid" {
		t.Fatalf("Start(0): source=%q err=%v", source, err)
	}
	waitDebridJobDone(t, mgr, hash)

	if avail := mgr.CheckReleaseAvailability(ctx, hash, 0, ""); avail.Availability != catalog.AvailLocal {
		t.Fatalf("expected file 0 local, got %+v", avail)
	}
	if avail := mgr.CheckReleaseAvailability(ctx, hash, 1, ""); avail.Availability == catalog.AvailLocal {
		t.Fatalf("expected file 1 not yet local, got %+v", avail)
	}

	arc, ok := p2pMgr.TryOpenLocalRelease(ctx, hash, 0, "")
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
	gateVol2 = true
	source, _, err = mgr.Start(ctx, StartRequest{
		InfoHash:    hash,
		FileIndices: []int{1},
		Pinned:      true,
	})
	if err != nil || source != "debrid" {
		t.Fatalf("Start(1): source=%q err=%v", source, err)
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
	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 || statuses[0].State != "downloading" || statuses[0].Source != "debrid" {
		close(unblockVol2)
		t.Fatalf("expected live debrid download overlay in ListStatus, got %+v err=%v", statuses, err)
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

func TestPauseWaitsForActiveDebridJob(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "pause.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	ctx := context.Background()
	hash := "5555555555555555555555555555555555555555"
	vol := sampleCBZBytes(t, "pause")
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: hash, Title: "Pause Series", Size: int64(len(vol))}}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 0, Path: "Pause Series/v01.cbz", Size: int64(len(vol)), IsArchive: true},
	}); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	defer closeRelease()
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			startOnce.Do(func() { close(started) })
			<-release
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(vol)),
				Body:          io.NopCloser(bytes.NewReader(vol)),
			}, nil
		}),
	}
	debMgr := debrid.NewManager(&stubDebridClient{
		name:               "torbox",
		supportsCacheCheck: true,
		cached:             map[string]debrid.CachedTorrent{hash: {Hash: hash}},
		urls:               map[string]string{"Pause Series/v01.cbz": "https://cdn.example.test/pause.cbz"},
	}, st)

	mgr := NewManager(cfg, st, storageMgr, debMgr, p2pMgr, nil, httpClient)
	storageMgr.SetController(mgr)
	defer mgr.Close()

	if source, _, err := mgr.Start(ctx, StartRequest{InfoHash: hash, FileIndices: []int{0}, Pinned: true}); err != nil || source != "debrid" {
		t.Fatalf("Start: source=%q err=%v", source, err)
	}
	<-started

	pauseDone := make(chan error, 1)
	go func() { pauseDone <- mgr.Pause(ctx, hash) }()
	select {
	case err := <-pauseDone:
		t.Fatalf("Pause returned before active Debrid job exited (err=%v)", err)
	case <-time.After(100 * time.Millisecond):
	}
	closeRelease()
	select {
	case err := <-pauseDone:
		if err != nil {
			t.Fatalf("Pause: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Pause to finish")
	}
	if mgr.getDebridJob(hash) != nil {
		t.Fatal("expected Debrid job to be cleared when Pause returns")
	}
}

func TestTransferWriterExclusivityAndPolicyRouting(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	ctx := context.Background()
	hash := "3333333333333333333333333333333333333333"
	vol1 := sampleCBZBytes(t, "v01")
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: hash, Title: "Test Anthology", Size: int64(len(vol1))}}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 0, Path: "Test Anthology/v01.cbz", Size: int64(len(vol1)), IsArchive: true},
	}); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	var startOnce sync.Once
	release := make(chan struct{})
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			startOnce.Do(func() { close(started) })
			select {
			case <-release:
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(vol1)),
					Body:          io.NopCloser(bytes.NewReader(vol1)),
				}, nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}),
	}
	debClient := &stubDebridClient{
		name:               "torbox",
		supportsCacheCheck: true,
		cached:             map[string]debrid.CachedTorrent{hash: {Hash: hash}},
		urls:               map[string]string{"Test Anthology/v01.cbz": "https://cdn.example.test/v01.cbz"},
	}
	debMgr := debrid.NewManager(debClient, st)

	mgr := NewManager(cfg, st, storageMgr, debMgr, p2pMgr, nil, httpClient)
	storageMgr.SetController(mgr)
	defer mgr.Close()

	source, _, err := mgr.Start(ctx, StartRequest{InfoHash: hash, FileIndices: []int{0}, Pinned: true})
	if err != nil || source != "debrid" {
		t.Fatalf("expected debrid start, got source=%q err=%v", source, err)
	}
	<-started

	// StopDebridJob must cleanly abort the active Debrid writer so P2P cannot race it.
	if stopped := mgr.StopDebridJob(hash); !stopped {
		t.Fatalf("expected StopDebridJob to cancel active job")
	}
	if mgr.getDebridJob(hash) != nil {
		t.Fatalf("expected debrid job cleared after StopDebridJob")
	}
	close(release)

	// Uncached hash under hide policy is rejected.
	uncachedHash := "4444444444444444444444444444444444444444"
	cfgHide := cfg
	cfgHide.DefaultUncachedPolicy = config.UncachedPolicyHide
	mgr.UpdateConfig(cfgHide)
	if _, _, err := mgr.Start(ctx, StartRequest{InfoHash: uncachedHash, AllFiles: true}); err == nil {
		t.Fatalf("expected hide policy to reject uncached torrent")
	}

	// Pause, SetSelectedFiles (empty -> paused), Resume (follows policy -> debrid), and Remove.
	mgr.UpdateConfig(cfg)
	if _, _, err := mgr.Start(ctx, StartRequest{InfoHash: hash, FileIndices: []int{0}, Pinned: true}); err != nil {
		t.Fatalf("Start for lifecycle test: %v", err)
	}
	waitDebridJobDone(t, mgr, hash)

	if err := mgr.Pause(ctx, hash); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, stSel, err := mgr.SetSelectedFiles(ctx, hash, []int{}); err != nil || len(stSel.SelectedFiles) != 0 {
		t.Fatalf("SetSelectedFiles(empty): st=%+v err=%v", stSel, err)
	}
	src, _, err := mgr.Resume(ctx, hash)
	if err != nil || src != "debrid" {
		t.Fatalf("Resume should follow active policy to debrid, got src=%q err=%v", src, err)
	}
	waitDebridJobDone(t, mgr, hash)

	if err := mgr.Remove(ctx, hash, true); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if rec, _ := st.GetP2PTorrent(ctx, hash); rec != nil {
		t.Fatalf("expected removed torrent record deleted from store")
	}
}

func TestDebridDownloadRejectsTraversalAndTruncatedResponse(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if _, err := resolveDebridDestPath(torrentDir, filepath.Join(torrentDir, "SeriesA"), "SeriesA", false, "../SeriesB/vol1.cbz"); err == nil {
		t.Fatalf("expected cross-torrent path traversal to be rejected")
	}

	st, err := store.Open(filepath.Join(tmp, "trunc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	ctx := context.Background()
	hash := "6666666666666666666666666666666666666666"
	fullVol := sampleCBZBytes(t, "full")
	truncated := fullVol[:len(fullVol)/2]

	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: hash, Title: "Trunc Series", Size: int64(len(fullVol))}})
	_ = st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 0, Path: "Trunc Series/v01.cbz", Size: int64(len(fullVol)), IsArchive: true},
	})

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(fullVol)),
				Body:          io.NopCloser(bytes.NewReader(truncated)),
			}, nil
		}),
	}
	debMgr := debrid.NewManager(&stubDebridClient{
		name:               "torbox",
		supportsCacheCheck: true,
		cached:             map[string]debrid.CachedTorrent{hash: {Hash: hash}},
		urls:               map[string]string{"Trunc Series/v01.cbz": "https://cdn.example.test/trunc.cbz"},
	}, st)

	mgr := NewManager(cfg, st, storageMgr, debMgr, p2pMgr, nil, httpClient)
	storageMgr.SetController(mgr)
	defer mgr.Close()

	if _, _, err := mgr.Start(ctx, StartRequest{InfoHash: hash, FileIndices: []int{0}, Pinned: true}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitDebridJobDone(t, mgr, hash)

	if avail := mgr.CheckReleaseAvailability(ctx, hash, 0, ""); avail.Availability == catalog.AvailLocal {
		t.Fatalf("truncated download must not be marked local")
	}
	if rec, _ := st.GetP2PTorrent(ctx, hash); rec == nil || rec.State != "paused" {
		t.Fatalf("expected truncated download to finish in paused state, got %+v", rec)
	}
}

func TestDebridConcurrentAdditiveStartPreservesAllSelectedFiles(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "concurrent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.DefaultUncachedPolicy = config.UncachedPolicyP2P

	storageMgr := storage.NewManager(cfg, st)
	p2pMgr, err := p2p.NewManager(cfg, st, storageMgr, p2p.Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p2pMgr.Close()

	ctx := context.Background()
	hash := "7777777777777777777777777777777777777777"
	v0 := sampleCBZBytes(t, "c0")
	v1 := sampleCBZBytes(t, "c1")
	v2 := sampleCBZBytes(t, "c2")
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: hash, Title: "Conc Series", Size: int64(len(v0) + len(v1) + len(v2))}})
	_ = st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 0, Path: "Conc Series/v01.cbz", Size: int64(len(v0)), IsArchive: true},
		{InfoHash: hash, FileIndex: 1, Path: "Conc Series/v02.cbz", Size: int64(len(v1)), IsArchive: true},
		{InfoHash: hash, FileIndex: 2, Path: "Conc Series/v03.cbz", Size: int64(len(v2)), IsArchive: true},
	})

	bodies := map[string][]byte{"/0": v0, "/1": v1, "/2": v2}
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			b := bodies[r.URL.Path]
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(b)),
				Body:          io.NopCloser(bytes.NewReader(b)),
			}, nil
		}),
	}
	debMgr := debrid.NewManager(&stubDebridClient{
		name:               "torbox",
		supportsCacheCheck: true,
		cached:             map[string]debrid.CachedTorrent{hash: {Hash: hash}},
		urls: map[string]string{
			"Conc Series/v01.cbz": "https://cdn.example.test/0",
			"Conc Series/v02.cbz": "https://cdn.example.test/1",
			"Conc Series/v03.cbz": "https://cdn.example.test/2",
		},
	}, st)

	mgr := NewManager(cfg, st, storageMgr, debMgr, p2pMgr, nil, httpClient)
	storageMgr.SetController(mgr)
	defer mgr.Close()

	var wg sync.WaitGroup
	for _, idx := range []int{0, 1, 2} {
		wg.Add(1)
		go func(fileIdx int) {
			defer wg.Done()
			if _, _, err := mgr.Start(ctx, StartRequest{InfoHash: hash, FileIndices: []int{fileIdx}, Pinned: true}); err != nil {
				t.Errorf("Start(%d): %v", fileIdx, err)
			}
		}(idx)
	}
	wg.Wait()
	waitDebridJobDone(t, mgr, hash)

	rec, err := st.GetP2PTorrent(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetP2PTorrent: %v", err)
	}
	if !slices.Equal(rec.SelectedFiles, []int{0, 1, 2}) {
		t.Fatalf("expected all concurrently added files [0 1 2], got %v", rec.SelectedFiles)
	}
}
