// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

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

	"github.com/komabox/komabox/internal/catalog"
	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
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

func TestStorageScanAdoptAndLimitEviction(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Place an external series folder in the managed torrent directory.
	extFolder := filepath.Join(torrentDir, "[ScanTeam] Sample Series")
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
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.StorageLimitBytes = 1000

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	scanRes, err := mgr.ScanStorage(ctx)
	if err != nil {
		t.Fatalf("ScanStorage failed: %v", err)
	}
	if scanRes.AdoptedEntries != 1 {
		t.Fatalf("expected 1 adopted entry, got %+v", scanRes)
	}

	// Open the adopted release directly without network.
	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 status entry, got %+v err=%v", statuses, err)
	}
	adoptedHash := statuses[0].InfoHash
	arc, _, err := mgr.OpenRelease(ctx, adoptedHash, "", nil, 0, "")
	if err != nil {
		t.Fatalf("OpenRelease on adopted storage failed: %v", err)
	}
	if arc.PageCount() != 1 {
		t.Fatalf("expected 1 page, got %d", arc.PageCount())
	}
	_ = arc.Close()

	// Over-limit usage is measured from actual disk size: the oldest unpinned torrent must be
	// evicted, while pinned and adopted entries must remain untouched.
	evictDir := filepath.Join(torrentDir, "Old Unpinned Release")
	_ = os.MkdirAll(evictDir, 0o755)
	_ = os.WriteFile(filepath.Join(evictDir, "dummy.cbz"), bytes.Repeat([]byte("x"), 2000), 0o644)

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		State:        "seeding",
		StoragePath:  evictDir,
		BytesDone:    2000,
		Pinned:       false,
		LastAccessed: 100,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		State:        "seeding",
		StoragePath:  filepath.Join(torrentDir, "Pinned Release"),
		BytesDone:    2000,
		Pinned:       true,
		LastAccessed: 50,
	})

	if err := mgr.EnforceStorageLimit(ctx); err != nil {
		t.Fatalf("EnforceStorageLimit failed: %v", err)
	}

	if got, _ := st.GetP2PTorrent(ctx, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); got != nil {
		t.Fatalf("expected oldest unpinned torrent to be evicted")
	}
	if _, statErr := os.Stat(evictDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected evicted torrent folder to be deleted, err=%v", statErr)
	}
	if got, _ := st.GetP2PTorrent(ctx, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"); got == nil {
		t.Fatalf("pinned torrent must not be evicted")
	}
	if got, _ := st.GetP2PTorrent(ctx, adoptedHash); got == nil {
		t.Fatalf("adopted torrent must never be evicted while pinned")
	}

	adoptedState := mgr.CheckReleaseAvailability(ctx, adoptedHash, 0, "")
	if adoptedState.Availability != catalog.AvailLocal {
		t.Fatalf("expected adopted torrent to report local, got %+v", adoptedState)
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
	cfg.DataDir = filepath.Join(tmp, "data")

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
	cfg.DataDir = filepath.Join(tmp, "data")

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
	cfg.DataDir = filepath.Join(tmp, "data")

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
	cfg.DataDir = filepath.Join(tmp, "data")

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
	_ = os.WriteFile(filepath.Join(batchDir, "Vol 01.cbz"), bytes.Repeat([]byte("x"), 32), 0o644)

	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "seeding",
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

func TestPruneMissingKeepsRecoverablePinnedRecords(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "p2p-prune.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	pinnedHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cacheHash := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	syntheticHash := "cccccccccccccccccccccccccccccccccccccccc"

	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: pinnedHash,
		NyaaID:   42,
		Title:    "Sample Series",
		Size:     100,
	}})
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: syntheticHash,
		Title:    "Local Only",
		Size:     10,
	}})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     pinnedHash,
		State:        "completed",
		StoragePath:  filepath.Join(torrentDir, "Gone Pinned"),
		Pinned:       true,
		BytesDone:    100,
		LastAccessed: 10,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     cacheHash,
		State:        "completed",
		StoragePath:  filepath.Join(torrentDir, "Gone Cache"),
		BytesDone:    100,
		LastAccessed: 20,
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     syntheticHash,
		State:        "completed",
		StoragePath:  filepath.Join(torrentDir, "Gone Synthetic"),
		External:     true,
		Pinned:       true,
		BytesDone:    10,
		LastAccessed: 30,
	})

	pruned, err := mgr.PruneMissing(ctx)
	if err != nil {
		t.Fatalf("PruneMissing failed: %v", err)
	}
	if pruned != 2 {
		t.Fatalf("expected cache and synthetic records to be pruned, got %d", pruned)
	}
	if rec, _ := st.GetP2PTorrent(ctx, pinnedHash); rec == nil {
		t.Fatalf("expected recoverable pinned record to be kept")
	}
	if rec, _ := st.GetP2PTorrent(ctx, cacheHash); rec != nil {
		t.Fatalf("expected missing unpinned record to be pruned")
	}
	if rec, _ := st.GetP2PTorrent(ctx, syntheticHash); rec != nil {
		t.Fatalf("expected missing synthetic record to be pruned")
	}

	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected one remaining status, got %+v err=%v", statuses, err)
	}
	if !statuses[0].Missing {
		t.Fatalf("expected kept pinned record to report missing, got %+v", statuses[0])
	}
}

func TestCheckReleaseAvailabilityRejectsWrongSize(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "p2p-size.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	infoHash := "dddddddddddddddddddddddddddddddddddddddd"
	batchDir := filepath.Join(torrentDir, "Sample Batch")
	if err := os.MkdirAll(batchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(batchDir, "Vol 01.cbz"), []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: infoHash,
		NyaaID:   43,
		Title:    "Sample Batch",
		Size:     32,
	}})
	_ = st.ReplaceTorrentFiles(ctx, infoHash, []store.TorrentFileRecord{{
		InfoHash:  infoHash,
		FileIndex: 0,
		Path:      "Sample Batch/Vol 01.cbz",
		Size:      32,
		IsArchive: true,
	}})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "completed",
		StoragePath:   batchDir,
		Pinned:        true,
		SelectedFiles: []int{0},
		BytesDone:     32,
		LastAccessed:  10,
	})

	if state := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); state.Availability == catalog.AvailLocal {
		t.Fatalf("expected wrong-sized archive to be rejected as local, got %+v", state)
	}
}

func makePartialTestCBZ(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"001.png", "002.png"} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(bytes.Repeat([]byte("png"), 32)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	data := append([]byte(nil), buf.Bytes()...)
	firstLocal := bytes.Index(data, []byte("PK\x03\x04"))
	secondLocal := bytes.Index(data[firstLocal+1:], []byte("PK\x03\x04"))
	if firstLocal < 0 || secondLocal < 0 {
		t.Fatalf("expected two local headers in sample zip")
	}
	secondLocal += firstLocal + 1
	centralDir := bytes.Index(data, []byte("PK\x01\x02"))
	if centralDir < 0 || centralDir <= secondLocal {
		t.Fatalf("expected central directory after local headers")
	}
	// Simulate a partial P2P download: the second page's local header/data were
	// never fetched, while the tail central directory is present.
	clear(data[secondLocal:centralDir])
	return data
}

func makePartialP2PTestSetup(t *testing.T) (*Manager, string, []byte) {
	t.Helper()
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	st, err := store.Open(filepath.Join(tmp, "p2p-partial-file.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	partial := makePartialTestCBZ(t)
	batchDir := filepath.Join(torrentDir, "Sample Batch")
	if err := os.MkdirAll(batchDir, 0o755); err != nil {
		t.Fatal(err)
	}

	filesList := "l" +
		"d6:lengthi" + fmt.Sprintf("%d", len(partial)) + "e4:pathl7:001.cbzee" +
		"d6:lengthi64e4:pathl7:002.cbzee" +
		"e"
	pieces := "01234567890123456789"
	infoDict := "d" +
		"5:files" + filesList +
		"4:name" + bencodeTestStr("Sample Batch") +
		"12:piece lengthi16384e" +
		"6:pieces" + bencodeTestStr(pieces) +
		"e"
	rawMetainfo := []byte("d4:info" + infoDict + "e")
	sum := sha1.Sum([]byte(infoDict))
	infoHash := hex.EncodeToString(sum[:])

	ctx := context.Background()
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash:    infoHash,
		Title:       "Sample Batch",
		RawMetainfo: rawMetainfo,
		Size:        int64(len(partial) + 64),
	}})
	_ = st.ReplaceTorrentFiles(ctx, infoHash, []store.TorrentFileRecord{
		{InfoHash: infoHash, FileIndex: 0, Path: "Sample Batch/001.cbz", Size: int64(len(partial)), IsArchive: true},
		{InfoHash: infoHash, FileIndex: 1, Path: "Sample Batch/002.cbz", Size: 64, IsArchive: true},
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "completed",
		StoragePath:   batchDir,
		SelectedFiles: []int{1},
	})
	tor, err := mgr.addOrGetTorrent(ctx, infoHash, "", rawMetainfo)
	if err != nil {
		t.Fatalf("addOrGetTorrent failed: %v", err)
	}
	select {
	case <-tor.GotInfo():
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for torrent info")
	}
	_ = tor.VerifyDataContext(ctx)
	applySelectedFiles(tor, []int{1})
	if err := os.WriteFile(filepath.Join(batchDir, "001.cbz"), partial, 0o644); err != nil {
		t.Fatal(err)
	}
	return mgr, infoHash, rawMetainfo
}

func TestCheckReleaseAvailabilityRejectsFullSizePartialP2PFile(t *testing.T) {
	mgr, infoHash, _ := makePartialP2PTestSetup(t)
	ctx := context.Background()

	if state := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); state.Availability == catalog.AvailLocal {
		t.Fatalf("expected incomplete full-size p2p file not to report local, got %+v", state)
	}
	if arc, ok := mgr.TryOpenLocalRelease(ctx, infoHash, 0, ""); ok || arc != nil {
		t.Fatalf("expected TryOpenLocalRelease to reject incomplete full-size p2p file, ok=%v arc=%v", ok, arc)
	}
}

func TestTryOpenReleaseDoesNotOpenFullSizePartialP2PFile(t *testing.T) {
	mgr, infoHash, rawMetainfo := makePartialP2PTestSetup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	arc, _, err := mgr.TryOpenRelease(ctx, infoHash, "", rawMetainfo, 0, "")
	if arc != nil {
		_ = arc.Close()
	}
	if !errors.Is(err, ErrTransferInProgress) {
		t.Fatalf("expected ErrTransferInProgress for incomplete full-size p2p file, got arc=%v err=%v", arc, err)
	}
}

func TestCheckReleaseAvailabilityRecoversCompletedPartialDownload(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	st, err := store.Open(filepath.Join(tmp, "p2p-partial.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	infoHash := "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	batchDir := filepath.Join(torrentDir, "Sample Batch")
	if err := os.MkdirAll(batchDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Interrupted debrid downloads: every byte was written but the process died
	// before the ".part" rename. Only chapter 0 was ever a selected file.
	selected := filepath.Join(batchDir, "Sample Chapter c001.cbz")
	selectedPart := selected + ".part"
	writeSampleCBZ(t, selectedPart)
	selectedInfo, err := os.Stat(selectedPart)
	if err != nil {
		t.Fatal(err)
	}

	unselected := filepath.Join(batchDir, "Sample Chapter c002.cbz")
	unselectedPart := unselected + ".part"
	writeSampleCBZ(t, unselectedPart)
	unselectedInfo, err := os.Stat(unselectedPart)
	if err != nil {
		t.Fatal(err)
	}

	// A truncated partial must never be promoted.
	truncated := filepath.Join(batchDir, "Sample Chapter c003.cbz")
	if err := os.WriteFile(truncated+".part", []byte("short"), 0o644); err != nil {
		t.Fatal(err)
	}

	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: infoHash,
		NyaaID:   44,
		Title:    "Sample Batch",
		Size:     selectedInfo.Size() + unselectedInfo.Size() + 4096,
	}})
	_ = st.ReplaceTorrentFiles(ctx, infoHash, []store.TorrentFileRecord{
		{InfoHash: infoHash, FileIndex: 0, Path: "Sample Batch/Sample Chapter c001.cbz", Size: selectedInfo.Size(), IsArchive: true},
		{InfoHash: infoHash, FileIndex: 1, Path: "Sample Batch/Sample Chapter c002.cbz", Size: unselectedInfo.Size(), IsArchive: true},
		{InfoHash: infoHash, FileIndex: 2, Path: "Sample Batch/Sample Chapter c003.cbz", Size: 4096, IsArchive: true},
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "completed",
		StoragePath:   batchDir,
		SelectedFiles: []int{0},
		BytesDone:     selectedInfo.Size(),
		LastAccessed:  10,
	})

	if state := mgr.CheckReleaseAvailability(ctx, infoHash, 1, ""); state.Availability != catalog.AvailLocal {
		t.Fatalf("expected completed partial of an unselected chapter to report local, got %+v", state)
	}
	if _, err := os.Stat(unselected); err != nil {
		t.Fatalf("expected completed partial to be finalized at %s: %v", unselected, err)
	}
	if _, err := os.Stat(unselectedPart); !os.IsNotExist(err) {
		t.Fatalf("expected .part sidecar to be renamed away, err=%v", err)
	}

	arc, ok := mgr.TryOpenLocalRelease(ctx, infoHash, 1, "")
	if !ok || arc == nil || arc.PageCount() != 1 {
		t.Fatalf("expected recovered chapter to open from local storage, ok=%v arc=%v", ok, arc)
	}
	_ = arc.Close()

	if state := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); state.Availability != catalog.AvailLocal {
		t.Fatalf("expected selected chapter partial to report local, got %+v", state)
	}
	if _, err := os.Stat(selected); err != nil {
		t.Fatalf("expected selected chapter partial to be finalized too: %v", err)
	}

	if state := mgr.CheckReleaseAvailability(ctx, infoHash, 2, ""); state.Availability == catalog.AvailLocal {
		t.Fatalf("expected truncated partial to stay unavailable, got %+v", state)
	}
	if _, err := os.Stat(truncated + ".part"); err != nil {
		t.Fatalf("expected truncated partial to be left untouched: %v", err)
	}
}

func TestRemovePinnedTorrentDeletesManagedFiles(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "p2p-remove.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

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
	if _, statErr := os.Stat(releaseDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected pinned files to be deleted after explicit remove, err=%v", statErr)
	}
	if rec, _ := st.GetP2PTorrent(ctx, infoHash); rec != nil {
		t.Fatalf("expected tracking record to be deleted")
	}
}

func TestEnforceDebridCacheLimitEvictsOldest(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p-debrid.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.DebridCacheLimitBytes = 10
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	cacheDir := cfg.DebridCacheDir()
	if err := os.MkdirAll(filepath.Join(cacheDir, "hash"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(cacheDir, "hash", "old.cbr")
	newPath := filepath.Join(cacheDir, "hash", "new.cbr")
	if err := os.WriteFile(oldPath, bytes.Repeat([]byte("x"), 20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, bytes.Repeat([]byte("y"), 20), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	_ = os.Chtimes(oldPath, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	_ = os.Chtimes(newPath, now.Add(-time.Hour), now.Add(-time.Hour))

	if err := mgr.EnforceDebridCacheLimit(context.Background()); err != nil {
		t.Fatalf("EnforceDebridCacheLimit failed: %v", err)
	}
	if _, statErr := os.Stat(oldPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected oldest debrid cache file to be evicted, err=%v", statErr)
	}
	if _, statErr := os.Stat(newPath); statErr != nil {
		t.Fatalf("expected newest debrid cache file to remain, err=%v", statErr)
	}
}

func TestStorageUsageMeasuresDiskAndUntracked(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "p2p-usage.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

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

func TestEventDrivenMaintenanceScheduling(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "p2p-maint.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	cfg.P2PSeedRatio = 0
	cfg.P2PSeedMaxDuration = 1 * time.Second

	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()

	// Idle manager with no loaded torrents schedules no timer.
	if delay, hasNext := mgr.syncActiveTorrents(ctx); hasNext {
		t.Fatalf("expected no timer when idle, got delay=%v", delay)
	}

	// Build a single-file torrent with a valid piece hash and add it as downloading (payload not on disk yet).
	payload := bytes.Repeat([]byte("m"), 64)
	pieceSum := sha1.Sum(payload)
	infoDict := "d" +
		"6:lengthi64e" +
		"4:name" + bencodeTestStr("Sample Maintenance.cbz") +
		"12:piece lengthi64e" +
		"6:pieces" + bencodeTestStr(string(pieceSum[:])) +
		"e"
	rawMetainfo := []byte("d4:info" + infoDict + "e")
	infoSum := sha1.Sum([]byte(infoDict))
	infoHash := hex.EncodeToString(infoSum[:])

	if _, err := mgr.addOrGetTorrent(ctx, infoHash, "", rawMetainfo); err != nil {
		t.Fatalf("addOrGetTorrent failed: %v", err)
	}
	if delay, hasNext := mgr.syncActiveTorrents(ctx); !hasNext || delay != activeMaintenanceInterval {
		t.Fatalf("expected activeMaintenanceInterval for downloading torrent, got delay=%v hasNext=%v", delay, hasNext)
	}

	// Pausing the torrent stops scheduling timers.
	if err := mgr.PauseTorrent(ctx, infoHash); err != nil {
		t.Fatalf("PauseTorrent failed: %v", err)
	}
	if delay, hasNext := mgr.syncActiveTorrents(ctx); hasNext {
		t.Fatalf("expected no timer when torrent is paused, got delay=%v", delay)
	}

	// Write payload on disk, verify data, and resume so it enters seeding with a 1s max duration.
	if err := os.WriteFile(filepath.Join(cfg.TorrentDir, "Sample Maintenance.cbz"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tor := range mgr.client.Torrents() {
		if err := tor.VerifyDataContext(ctx); err != nil {
			t.Fatalf("VerifyDataContext failed: %v", err)
		}
	}
	if err := mgr.ResumeTorrent(ctx, infoHash); err != nil {
		t.Fatalf("ResumeTorrent failed: %v", err)
	}

	// With ratio=0 and maxDur=1s, syncActiveTorrents should schedule a one-shot timer <= 1s (not 30s).
	delay, hasNext := mgr.syncActiveTorrents(ctx)
	if !hasNext || delay > 2*time.Second {
		t.Fatalf("expected one-shot seed duration timer <= 2s, got delay=%v hasNext=%v", delay, hasNext)
	}

	// RunMaintenance should wake on the scheduled deadline and transition the torrent to completed.
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		mgr.RunMaintenance(runCtx)
		close(done)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rec, _ := st.GetP2PTorrent(ctx, infoHash)
		if rec != nil && rec.State == "completed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done

	rec, err := st.GetP2PTorrent(ctx, infoHash)
	if err != nil || rec == nil || rec.State != "completed" {
		t.Fatalf("expected torrent to transition to completed after seed duration, got rec=%+v err=%v", rec, err)
	}
	if delay, hasNext := mgr.syncActiveTorrents(ctx); hasNext {
		t.Fatalf("expected no timer after torrent completed, got delay=%v", delay)
	}
}

func TestScanStoragePopulatesFilesForMatchedExternalFolder(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "p2p-matched-folder.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	infoHash := "f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1"
	folderName := "Sample Series v01-v02"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: infoHash,
		Title:    folderName,
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	folderPath := filepath.Join(torrentDir, folderName)
	if err := os.MkdirAll(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSampleCBZ(t, filepath.Join(folderPath, "Sample Series v01.cbz"))
	writeSampleCBZ(t, filepath.Join(folderPath, "Sample Series v02.cbz"))

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	res, err := mgr.ScanStorage(ctx)
	if err != nil {
		t.Fatalf("ScanStorage failed: %v", err)
	}
	if res.AdoptedEntries != 1 {
		t.Fatalf("expected 1 adopted entry, got %+v", res)
	}

	files := mgr.ListTorrentFiles(ctx, infoHash)
	if len(files) != 2 {
		t.Fatalf("expected 2 scanned files for matched external folder, got %d: %+v", len(files), files)
	}
	if files[0].ModTime <= 0 {
		t.Fatalf("expected ModTime to be populated from disk, got %+v", files[0])
	}
	if avail := mgr.CheckReleaseAvailability(ctx, infoHash, 0, ""); avail.Availability != catalog.AvailLocal {
		t.Fatalf("expected file 0 to be local, got %+v", avail)
	}
	if tor, err := st.GetTorrentByInfoHash(ctx, infoHash); err != nil || tor == nil || tor.PublishedAt <= 0 {
		t.Fatalf("expected PublishedAt to be backfilled from folder modTime, got tor=%+v err=%v", tor, err)
	}
}

func TestScanStorageBackfillsAlreadyAdoptedExternalEntry(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(tmp, "p2p-backfill.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	infoHash := "f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2"
	folderName := "Already Adopted Series"
	folderPath := filepath.Join(torrentDir, folderName)
	if err := os.MkdirAll(folderPath, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSampleCBZ(t, filepath.Join(folderPath, "Already Adopted Series v01.cbz"))

	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash:    infoHash,
		Title:       folderName,
		Category:    "3_1",
		PublishedAt: 0,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:    infoHash,
		State:       "completed",
		StoragePath: folderPath,
		External:    true,
		Pinned:      true,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	if _, err := mgr.ScanStorage(ctx); err != nil {
		t.Fatalf("ScanStorage failed: %v", err)
	}
	if tor, err := st.GetTorrentByInfoHash(ctx, infoHash); err != nil || tor == nil || tor.PublishedAt <= 0 {
		t.Fatalf("expected PublishedAt to be backfilled for already-adopted entry, got tor=%+v err=%v", tor, err)
	}
	if files := mgr.ListTorrentFiles(ctx, infoHash); len(files) != 1 {
		t.Fatalf("expected 1 scanned file backfilled for already-adopted entry, got %d", len(files))
	}
}

func TestScanStorageAdoptsSyntheticEntryUncategorized(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	if err := os.MkdirAll(torrentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(torrentDir, "Sample Series")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSampleCBZ(t, filepath.Join(folder, "Sample Series v01.cbz"))

	st, err := store.Open(filepath.Join(tmp, "p2p-uncategorized.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, Options{DisableNetwork: true})
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer mgr.Close()

	ctx := context.Background()
	res, err := mgr.ScanStorage(ctx)
	if err != nil || res.AdoptedEntries != 1 {
		t.Fatalf("ScanStorage failed: res=%+v err=%v", res, err)
	}
	statuses, err := mgr.ListStatus(ctx)
	if err != nil || len(statuses) != 1 {
		t.Fatalf("expected 1 status, got %+v err=%v", statuses, err)
	}
	rec, err := st.GetTorrentByInfoHash(ctx, statuses[0].InfoHash)
	if err != nil || rec == nil {
		t.Fatalf("expected adopted torrent record, got %+v err=%v", rec, err)
	}
	if rec.Category != "" {
		t.Fatalf("expected uncategorized category, got %q", rec.Category)
	}
}
