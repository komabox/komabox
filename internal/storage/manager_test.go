// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

type fakeTransferController struct {
	activeReaders   map[string]bool
	stopped         []string
	syncedFiles     map[string][]int
	liveProgress    map[string][2]int64
	notifyCount     int
	verifiedBytes   int64
	verifyAvailable bool
}

func (f *fakeTransferController) HasActiveReaders(infoHash string) bool {
	return f.activeReaders[infoHash]
}
func (f *fakeTransferController) StopTransfer(infoHash string) {
	f.stopped = append(f.stopped, infoHash)
}
func (f *fakeTransferController) LiveFileProgress(infoHash string, _ int) (int64, int64, bool) {
	if v, ok := f.liveProgress[infoHash]; ok {
		return v[0], v[1], true
	}
	return 0, 0, false
}
func (f *fakeTransferController) SyncSelectedFiles(infoHash string, selectedFiles []int) {
	if f.syncedFiles == nil {
		f.syncedFiles = make(map[string][]int)
	}
	f.syncedFiles[infoHash] = append([]int(nil), selectedFiles...)
}
func (f *fakeTransferController) VerifyAdoptedTorrent(_ context.Context, _ string, _ []byte) (int64, bool) {
	return f.verifiedBytes, f.verifyAvailable
}
func (f *fakeTransferController) NotifyMaintenance() {
	f.notifyCount++
}

func writeSampleCBZ(t *testing.T, path string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("001.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("sample-image-bytes")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRemovePinnedTorrentDeletesManagedFilesAndStopsTransfer(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "storage-remove.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	ctrl := &fakeTransferController{}
	mgr := NewManager(cfg, st)
	mgr.SetController(ctrl)

	ctx := context.Background()
	infoHash := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	releaseDir := filepath.Join(torrentDir, "Pinned Release")
	if err := os.MkdirAll(releaseDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(releaseDir, "page.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     infoHash,
		State:        "completed",
		StoragePath:  releaseDir,
		Pinned:       true,
		BytesDone:    3,
		LastAccessed: 10,
	})

	if err := mgr.RemoveTorrent(ctx, infoHash, true); err != nil {
		t.Fatalf("RemoveTorrent failed: %v", err)
	}
	if !slices.Contains(ctrl.stopped, infoHash) {
		t.Fatalf("expected StopTransfer called before delete, got %v", ctrl.stopped)
	}
	if _, statErr := os.Stat(releaseDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected pinned files to be deleted after explicit remove, err=%v", statErr)
	}
	if rec, _ := st.GetP2PTorrent(ctx, infoHash); rec != nil {
		t.Fatalf("expected tracking record to be deleted")
	}
}

func TestStorageUsageMeasuresDiskAndUntracked(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "storage-usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	mgr := NewManager(cfg, st)

	ctx := context.Background()
	pinnedDir := filepath.Join(torrentDir, "Pinned")
	unpinnedDir := filepath.Join(torrentDir, "Unpinned")
	untrackedDir := filepath.Join(torrentDir, "Untracked")
	for _, dir := range []string{pinnedDir, unpinnedDir, untrackedDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(pinnedDir, "a.bin"), bytes.Repeat([]byte("a"), 10), 0o644)
	_ = os.WriteFile(filepath.Join(unpinnedDir, "b.bin"), bytes.Repeat([]byte("b"), 20), 0o644)
	_ = os.WriteFile(filepath.Join(untrackedDir, "c.bin"), bytes.Repeat([]byte("c"), 30), 0o644)

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: "1111111111111111111111111111111111111111", State: "seeding",
		StoragePath: pinnedDir, Pinned: true, LastAccessed: 10,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: "2222222222222222222222222222222222222222", State: "seeding",
		StoragePath: unpinnedDir, LastAccessed: 20,
	})

	usage, err := mgr.StorageUsage(ctx)
	if err != nil {
		t.Fatalf("StorageUsage failed: %v", err)
	}
	if usage.PinnedBytes != 10 || usage.UnpinnedBytes != 20 || usage.TotalBytes != 30 || usage.UntrackedBytes != 30 {
		t.Fatalf("unexpected storage usage: %+v", usage)
	}
}

func TestEnforceStorageLimitRespectsActiveReadersAndPins(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "storage-evict.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.StorageLimitBytes = 100
	ctrl := &fakeTransferController{
		activeReaders: map[string]bool{
			"1111111111111111111111111111111111111111": true,
		},
	}
	mgr := NewManager(cfg, st)
	mgr.SetController(ctrl)

	ctx := context.Background()
	activeDir := filepath.Join(torrentDir, "Active Reader")
	evictDir := filepath.Join(torrentDir, "Idle Evictable")
	for _, dir := range []string{activeDir, evictDir} {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "vol.cbz"), bytes.Repeat([]byte("z"), 80), 0o644)
	}

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: "1111111111111111111111111111111111111111", State: "completed",
		StoragePath: activeDir, Pinned: false, LastAccessed: 10,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: "2222222222222222222222222222222222222222", State: "completed",
		StoragePath: evictDir, Pinned: false, LastAccessed: 20,
	})

	if err := mgr.EnforceStorageLimit(ctx); err != nil {
		t.Fatalf("EnforceStorageLimit: %v", err)
	}
	if rec, _ := st.GetP2PTorrent(ctx, "1111111111111111111111111111111111111111"); rec == nil {
		t.Fatalf("torrent with active reader must not be evicted")
	}
	if rec, _ := st.GetP2PTorrent(ctx, "2222222222222222222222222222222222222222"); rec != nil {
		t.Fatalf("expected idle unpinned torrent to be evicted")
	}
	if !slices.Contains(ctrl.stopped, "2222222222222222222222222222222222222222") {
		t.Fatalf("expected StopTransfer called for evicted torrent")
	}
}

func TestScanStorageMatchedFolderBackfillAndSynthetic(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(tmp, "storage-scan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	matchedHash := "f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1"
	folderName := "Sample Series v01-v02"
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: matchedHash,
		Title:    folderName,
		Category: "3_1",
	}})
	matchedPath := filepath.Join(torrentDir, folderName)
	_ = os.MkdirAll(matchedPath, 0o755)
	writeSampleCBZ(t, filepath.Join(matchedPath, "Sample Series v01.cbz"))
	writeSampleCBZ(t, filepath.Join(matchedPath, "Sample Series v02.cbz"))

	synthPath := filepath.Join(torrentDir, "Unmatched Anthology")
	_ = os.MkdirAll(synthPath, 0o755)
	writeSampleCBZ(t, filepath.Join(synthPath, "Unmatched Anthology v01.cbz"))

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	ctrl := &fakeTransferController{}
	mgr := NewManager(cfg, st)
	mgr.SetController(ctrl)

	res, err := mgr.ScanStorage(ctx)
	if err != nil {
		t.Fatalf("ScanStorage failed: %v", err)
	}
	if res.AdoptedEntries != 2 {
		t.Fatalf("expected 2 adopted entries, got %+v", res)
	}
	if ctrl.notifyCount != 1 {
		t.Fatalf("expected NotifyMaintenance once, got %d", ctrl.notifyCount)
	}

	files, _ := st.GetTorrentFiles(ctx, matchedHash)
	if len(files) != 2 {
		t.Fatalf("expected 2 scanned files for matched folder, got %d", len(files))
	}
	if tor, _ := st.GetTorrentByInfoHash(ctx, matchedHash); tor == nil || tor.PublishedAt <= 0 {
		t.Fatalf("expected PublishedAt backfilled from folder modTime, got %+v", tor)
	}

	synthHash := SyntheticInfoHash(synthPath)
	if tor, _ := st.GetTorrentByInfoHash(ctx, synthHash); tor == nil || tor.Category != "" {
		t.Fatalf("expected synthetic adopted entry to be uncategorized, got %+v", tor)
	}

	// Verify ListP2PTorrentsWithMeta returns joined title/category/size in one query.
	joined, err := st.ListP2PTorrentsWithMeta(ctx)
	if err != nil || len(joined) != 2 {
		t.Fatalf("ListP2PTorrentsWithMeta: len=%d err=%v", len(joined), err)
	}
	byHash := map[string]store.P2PTorrentWithMeta{}
	for _, item := range joined {
		byHash[item.InfoHash] = item
	}
	if byHash[matchedHash].Title != folderName || byHash[matchedHash].Category != "3_1" {
		t.Fatalf("unexpected joined matched metadata: %+v", byHash[matchedHash])
	}
}

func TestPurgeCachePinTouchMissingAndPathConfinement(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(outsideDir, "secret.txt")
	_ = os.WriteFile(secretFile, []byte("secret"), 0o644)

	// Symlink escape must be rejected by ResolveContainedPath.
	escapeLink := filepath.Join(torrentDir, "escape")
	if err := os.Symlink(outsideDir, escapeLink); err == nil {
		if _, ok := ResolveContainedPath(torrentDir, escapeLink, false); ok {
			t.Fatalf("expected symlink escaping TorrentDir to be rejected")
		}
	}

	// RecoverCompletedPartialInRoot promotes a matching .part file.
	partRoot := filepath.Join(torrentDir, "PartialSeries")
	_ = os.MkdirAll(partRoot, 0o755)
	_ = os.WriteFile(filepath.Join(partRoot, "v01.cbz.part"), []byte("123456"), 0o644)
	RecoverCompletedPartialInRoot(partRoot, "v01.cbz", 6)
	if !FileMatchesSize(filepath.Join(partRoot, "v01.cbz"), 6) {
		t.Fatalf("expected completed .part file to be promoted")
	}

	st, err := store.Open(filepath.Join(tmp, "purge-pin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	ctrl := &fakeTransferController{}
	mgr := NewManager(cfg, st)
	mgr.SetController(ctrl)

	ctx := context.Background()
	hPinned := "1111111111111111111111111111111111111111"
	hCache := "2222222222222222222222222222222222222222"
	cacheDir := filepath.Join(torrentDir, "CacheRelease")
	_ = os.MkdirAll(cacheDir, 0o755)
	_ = os.WriteFile(filepath.Join(cacheDir, "v01.cbz"), []byte("abc"), 0o644)

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: hPinned, State: "completed", StoragePath: filepath.Join(torrentDir, "MissingPinned"), Pinned: false, LastAccessed: 10,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash: hCache, State: "completed", StoragePath: cacheDir, Pinned: false, LastAccessed: 20,
	})

	if err := mgr.SetPinned(ctx, hPinned, true); err != nil {
		t.Fatalf("SetPinned: %v", err)
	}
	if !mgr.StorageRootMissing(ctx, hPinned) {
		t.Fatalf("expected MissingPinned to report StorageRootMissing=true")
	}
	mgr.TouchRelease(ctx, hPinned)
	if rec, _ := st.GetP2PTorrent(ctx, hPinned); rec == nil || !rec.Pinned || rec.LastAccessed <= 10 {
		t.Fatalf("expected TouchRelease + SetPinned persisted, got %+v", rec)
	}

	removed, err := mgr.PurgeCacheTorrents(ctx)
	if err != nil || removed != 1 {
		t.Fatalf("expected 1 unpinned cache torrent purged, got removed=%d err=%v", removed, err)
	}
	if rec, _ := st.GetP2PTorrent(ctx, hPinned); rec == nil {
		t.Fatalf("pinned torrent must survive PurgeCacheTorrents")
	}
	if rec, _ := st.GetP2PTorrent(ctx, hCache); rec != nil {
		t.Fatalf("unpinned cache torrent should be purged")
	}
}

func TestResolveContainedSubpathRejectsCrossTorrentTraversalAndSparseFileIndex(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	rootA := filepath.Join(torrentDir, "SeriesA")
	rootB := filepath.Join(torrentDir, "SeriesB")
	if err := os.MkdirAll(rootA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rootB, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, ok := ResolveContainedSubpath(rootA, "SeriesA", "../SeriesB/vol1.cbz"); ok {
		t.Fatalf("expected cross-torrent traversal to be rejected")
	}
	if got, ok := ResolveContainedSubpath(rootA, "SeriesA", "SeriesA/vol1.cbz"); !ok || filepath.Base(got) != "vol1.cbz" {
		t.Fatalf("expected normal subpath to resolve, got %q ok=%v", got, ok)
	}

	// Sparse FileIndex (FileIndex=5 at slice position 0) must open via FindTorrentFile.
	st, err := store.Open(filepath.Join(tmp, "sparse.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	hash := "3333333333333333333333333333333333333333"
	cbzPath := filepath.Join(rootA, "v05.cbz")
	writeSampleCBZ(t, cbzPath)
	cbzInfo, err := os.Stat(cbzPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: hash, Title: "SeriesA", Size: cbzInfo.Size()}}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 5, Path: "SeriesA/v05.cbz", Size: cbzInfo.Size(), IsArchive: true},
	}); err != nil {
		t.Fatal(err)
	}
	arc, ok := OpenFromKnownPath(torrentDir, rootA, 5, "", st, ctx, hash)
	if !ok || arc == nil {
		t.Fatalf("expected sparse FileIndex=5 to open cleanly")
	}
	_ = arc.Close()
}
