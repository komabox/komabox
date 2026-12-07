package p2p

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/eridil3/komabox/internal/catalog"
	"github.com/eridil3/komabox/internal/config"
	"github.com/eridil3/komabox/internal/store"
)

func writeSampleCBZ(t *testing.T, dst string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("001.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("png-data")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPermanentStorageScanAdoptAndCacheQuotaEviction(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	permDir := filepath.Join(tmp, "permanent")
	if err := os.MkdirAll(permDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Place an external series folder in Permanent Storage.
	extFolder := filepath.Join(permDir, "[ScanTeam] Sample Series")
	if err := os.MkdirAll(extFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSampleCBZ(t, filepath.Join(extFolder, "Sample Series v01.cbz"))

	st, err := store.Open(filepath.Join(tmp, "p2p.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = cacheDir
	cfg.PermanentStorageDir = permDir
	cfg.P2PDiskQuotaBytes = 1000

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	scanRes, err := mgr.ScanPermanentStorage(ctx)
	if err != nil {
		t.Fatalf("ScanPermanentStorage failed: %v", err)
	}
	if scanRes.AdoptedEntries != 1 {
		t.Fatalf("expected 1 adopted entry, got %+v", scanRes)
	}

	// Open the adopted permanent release directly without network.
	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 status entry, got %+v err=%v", statuses, err)
	}
	permHash := statuses[0].InfoHash
	arc, _, err := mgr.OpenRelease(ctx, permHash, "", nil, 0, "")
	if err != nil {
		t.Fatalf("OpenRelease on permanent storage failed: %v", err)
	}
	if arc.PageCount() != 1 {
		t.Fatalf("expected 1 page, got %d", arc.PageCount())
	}
	_ = arc.Close()

	// Add two cache-tier torrents exceeding quota (1000 bytes):
	// oldest unpinned cache entry must be evicted, while permanent & pinned entries must remain untouched.
	evictDir := filepath.Join(cacheDir, "Old Cache Release")
	_ = os.MkdirAll(evictDir, 0o755)
	_ = os.WriteFile(filepath.Join(evictDir, "dummy.cbz"), []byte("x"), 0o644)

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		State:        "seeding",
		StorageTier:  config.StorageTierCache,
		StoragePath:  evictDir,
		BytesDone:    800,
		Pinned:       false,
		LastAccessed: 100,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		State:        "seeding",
		StorageTier:  config.StorageTierCache,
		StoragePath:  filepath.Join(cacheDir, "Pinned Cache Release"),
		BytesDone:    800,
		Pinned:       true,
		LastAccessed: 50,
	})

	if err := mgr.EnforceCacheQuota(ctx); err != nil {
		t.Fatalf("EnforceCacheQuota failed: %v", err)
	}

	if got, _ := st.GetP2PTorrent(ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); got != nil {
		t.Fatalf("expected oldest unpinned cache torrent to be evicted")
	}
	if _, statErr := os.Stat(evictDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected evicted cache folder to be deleted, err=%v", statErr)
	}
	if got, _ := st.GetP2PTorrent(ctx, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); got == nil {
		t.Fatalf("pinned cache torrent must not be evicted")
	}
	if got, _ := st.GetP2PTorrent(ctx, permHash); got == nil {
		t.Fatalf("permanent storage torrent must never be evicted")
	}

	permState := mgr.CheckReleaseAvailability(ctx, permHash, 0, "")
	if permState.Availability != catalog.AvailLocal {
		t.Fatalf("expected adopted permanent torrent to report local, got %+v", permState)
	}
}

func bencodeTestStr(s string) string {
	return fmt.Sprintf("%d:%s", len(s), s)
}

func TestOpenReleaseProgressScopedToSelectedFile(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "cache")

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	filesList := "l" +
		"d6:lengthi32e4:pathl" + bencodeTestStr("v01.cbr") + "ee" +
		"d6:lengthi64e4:pathl" + bencodeTestStr("v02.cbr") + "ee" +
		"e"
	pieces := "01234567890123456789" + "01234567890123456789" + "01234567890123456789" // 3 * 20 bytes
	infoDict := "d" +
		"5:files" + filesList +
		"4:name" + bencodeTestStr("Sample Batch") +
		"12:piece lengthi32e" +
		"6:pieces" + bencodeTestStr(pieces) +
		"e"
	rawMetainfo := []byte("d4:info" + infoDict + "e")
	sum := sha1.Sum([]byte(infoDict))
	infoHash := hex.EncodeToString(sum[:])

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, status, err := mgr.OpenRelease(ctx, infoHash, "", rawMetainfo, 0, "")
	if !errors.Is(err, ErrTransferInProgress) {
		t.Fatalf("expected ErrTransferInProgress, got %v", err)
	}
	if status.TotalBytes != 32 || status.BytesDone != 0 || status.Progress != 0 {
		t.Fatalf("expected file-scoped status (total=32, done=0, progress=0), got %+v", status)
	}

	// ListStatus remains torrent-wide for dashboard monitoring.
	statuses, err := mgr.ListStatus(context.Background())
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 torrent status, got %+v err=%v", statuses, err)
	}
	if statuses[0].TotalBytes != 96 {
		t.Fatalf("expected torrent-wide total bytes 96, got %d", statuses[0].TotalBytes)
	}

	// Selected file 0 reports downloading while unselected sibling file 1 remains empty.
	selState := mgr.CheckReleaseAvailability(context.Background(), infoHash, 0, "")
	if selState.Availability != catalog.AvailDownloading {
		t.Fatalf("expected selected file 0 to report downloading, got %+v", selState)
	}
	unselState := mgr.CheckReleaseAvailability(context.Background(), infoHash, 1, "")
	if unselState.Availability != "" {
		t.Fatalf("expected unselected file 1 to have empty local availability, got %+v", unselState)
	}
}

func makeTestBatchMetainfo() (string, []byte) {
	filesList := "l" +
		"d6:lengthi32e4:pathl" + bencodeTestStr("v01.cbr") + "ee" +
		"d6:lengthi64e4:pathl" + bencodeTestStr("v02.cbr") + "ee" +
		"e"
	pieces := "01234567890123456789" + "01234567890123456789" + "01234567890123456789"
	infoDict := "d" +
		"5:files" + filesList +
		"4:name" + bencodeTestStr("Sample Batch") +
		"12:piece lengthi32e" +
		"6:pieces" + bencodeTestStr(pieces) +
		"e"
	rawMetainfo := []byte("d4:info" + infoDict + "e")
	sum := sha1.Sum([]byte(infoDict))
	return hex.EncodeToString(sum[:]), rawMetainfo
}

func TestOpenMultipleChaptersPreservesSelectionAndPause(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "cache")

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	infoHash, rawMetainfo := makeTestBatchMetainfo()
	ctx := context.Background()

	// Open chapter 1 (file 0).
	c1, cancel1 := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = mgr.OpenRelease(c1, infoHash, "", rawMetainfo, 0, "")
	cancel1()
	if !errors.Is(err, ErrTransferInProgress) {
		t.Fatalf("expected ErrTransferInProgress for chapter 1, got %v", err)
	}

	// Pin torrent, then open chapter 2 (file 1): file 0 and pin must remain preserved.
	if err := mgr.SetPinned(ctx, infoHash, true); err != nil {
		t.Fatalf("SetPinned failed: %v", err)
	}
	c2, cancel2 := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = mgr.OpenRelease(c2, infoHash, "", rawMetainfo, 1, "")
	cancel2()
	if !errors.Is(err, ErrTransferInProgress) {
		t.Fatalf("expected ErrTransferInProgress for chapter 2, got %v", err)
	}

	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 status, got %+v err=%v", statuses, err)
	}
	if !slices.Equal(statuses[0].SelectedFiles, []int{0, 1}) {
		t.Fatalf("expected both [0, 1] selected, got %v", statuses[0].SelectedFiles)
	}
	if !statuses[0].Pinned {
		t.Fatalf("expected pinned=true to be preserved across OpenRelease")
	}
	if s0 := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); s0.Availability != catalog.AvailDownloading {
		t.Fatalf("expected file 0 to remain downloading, got %+v", s0)
	}
	if s1 := mgr.CheckReleaseAvailability(ctx, infoHash, 1, ""); s1.Availability != catalog.AvailDownloading {
		t.Fatalf("expected file 1 to report downloading, got %+v", s1)
	}

	// Pause must persist across ListStatus and SyncAndEnforcePolicies.
	if err := mgr.PauseTorrent(ctx, infoHash); err != nil {
		t.Fatalf("PauseTorrent failed: %v", err)
	}
	mgr.SyncAndEnforcePolicies(ctx)
	statuses, _ = mgr.ListStatus(ctx)
	if len(statuses) != 1 || statuses[0].State != "paused" {
		t.Fatalf("expected paused state to persist, got %+v", statuses)
	}
	if s0 := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); s0.Availability != "" {
		t.Fatalf("expected paused torrent availability empty, got %+v", s0)
	}

	// Resume restores downloading state.
	if err := mgr.ResumeTorrent(ctx, infoHash); err != nil {
		t.Fatalf("ResumeTorrent failed: %v", err)
	}
	statuses, _ = mgr.ListStatus(ctx)
	if len(statuses) != 1 || statuses[0].State != "downloading" {
		t.Fatalf("expected downloading state after resume, got %+v", statuses)
	}

	// SetSelectedFiles updates priorities and selected metrics.
	if err := mgr.SetSelectedFiles(ctx, infoHash, []int{1}); err != nil {
		t.Fatalf("SetSelectedFiles failed: %v", err)
	}
	statuses, _ = mgr.ListStatus(ctx)
	if !slices.Equal(statuses[0].SelectedFiles, []int{1}) || statuses[0].SelectedTotalBytes != 64 {
		t.Fatalf("expected selected [1] with 64 bytes, got %+v", statuses[0])
	}
	if s0 := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); s0.Availability != "" {
		t.Fatalf("expected deselected file 0 to have empty availability, got %+v", s0)
	}
}

func TestRestoreTorrentsPreservesStateAndSelection(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p-restore.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "cache")

	infoHash, rawMetainfo := makeTestBatchMetainfo()
	ctx := context.Background()
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash:    infoHash,
		Title:       "Sample Batch",
		RawMetainfo: rawMetainfo,
		Size:        96,
	}})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "paused",
		StorageTier:   config.StorageTierCache,
		StoragePath:   filepath.Join(cfg.TorrentDir, "Sample Batch"),
		SelectedFiles: []int{0},
	})

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	if err := mgr.RestoreTorrents(ctx); err != nil {
		t.Fatalf("RestoreTorrents failed: %v", err)
	}

	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 restored status, got %+v err=%v", statuses, err)
	}
	if statuses[0].State != "paused" || !slices.Equal(statuses[0].SelectedFiles, []int{0}) {
		t.Fatalf("unexpected restored status: %+v", statuses[0])
	}
	if statuses[0].TotalBytes != 96 || statuses[0].SelectedTotalBytes != 32 {
		t.Fatalf("unexpected restored sizes: total=%d selected=%d", statuses[0].TotalBytes, statuses[0].SelectedTotalBytes)
	}
	if files := mgr.ListTorrentFiles(ctx, infoHash); len(files) != 2 {
		t.Fatalf("expected 2 live torrent files after restore, got %d", len(files))
	}
}

func TestPartialSeedingAvailabilityScopedToSelectedFiles(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p-partial.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "cache")

	infoHash, rawMetainfo := makeTestBatchMetainfo()
	ctx := context.Background()
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash:    infoHash,
		Title:       "Sample Batch",
		RawMetainfo: rawMetainfo,
		Size:        96,
	}})
	_ = st.ReplaceTorrentFiles(ctx, infoHash, []store.TorrentFileRecord{
		{InfoHash: infoHash, FileIndex: 0, Path: "Sample Batch/Vol 01.cbz", Size: 32, IsArchive: true},
		{InfoHash: infoHash, FileIndex: 1, Path: "Sample Batch/Vol 02.cbz", Size: 64, IsArchive: true},
	})
	batchDir := filepath.Join(cfg.TorrentDir, "Sample Batch")
	_ = os.MkdirAll(batchDir, 0o755)
	_ = os.WriteFile(filepath.Join(batchDir, "Vol 01.cbz"), []byte("zip-bytes"), 0o644)

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "seeding",
		StorageTier:   config.StorageTierCache,
		StoragePath:   batchDir,
		SelectedFiles: []int{0},
	})

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	if s0 := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); s0.Availability != catalog.AvailLocal {
		t.Fatalf("expected selected file 0 local, got %+v", s0)
	}
	if s1 := mgr.CheckReleaseAvailability(ctx, infoHash, 1, ""); s1.Availability != "" {
		t.Fatalf("expected unselected missing file 1 empty availability, got %+v", s1)
	}
}
