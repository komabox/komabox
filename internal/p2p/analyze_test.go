// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

func setupAnalysisPartialP2P(t *testing.T) (*Manager, string, string, int) {
	t.Helper()
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	st, err := store.Open(filepath.Join(tmp, "p2p-analyze.db"))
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
	partialSum := sha1.Sum(partial)
	pieces := string(partialSum[:])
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
		InfoHash:    infoHash,
		State:       "completed",
		StoragePath: batchDir,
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
	applySelectedFiles(tor, nil)
	target := filepath.Join(batchDir, "001.cbz")
	if err := os.WriteFile(target, partial, 0o644); err != nil {
		t.Fatal(err)
	}
	return mgr, infoHash, target, len(partial)
}

func TestAnalyzeStorageDetectsIncompleteP2PFileAndCleanupRemovesIt(t *testing.T) {
	mgr, infoHash, target, partialSize := setupAnalysisPartialP2P(t)
	ctx := context.Background()
	rec, _ := mgr.store.GetP2PTorrent(ctx, infoHash)
	if rec == nil {
		t.Fatalf("expected p2p record")
	}
	rec.SelectedFiles = []int{0}
	if err := mgr.store.UpsertP2PTorrent(ctx, *rec); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}

	analysis, err := mgr.AnalyzeStorage(ctx)
	if err != nil {
		t.Fatalf("AnalyzeStorage failed: %v", err)
	}
	if analysis.IncompleteCount != 1 || len(analysis.Issues) != 1 {
		t.Fatalf("expected 1 incomplete issue, got %+v", analysis)
	}
	issue := analysis.Issues[0]
	if issue.Kind != StorageIssueIncomplete || issue.InfoHash != infoHash || issue.FileIndex != 0 {
		t.Fatalf("unexpected issue: %+v", issue)
	}
	if issue.SizeBytes != int64(partialSize) || issue.CompletedBytes >= issue.SizeBytes {
		t.Fatalf("expected incomplete progress details, got %+v", issue)
	}
	if !strings.Contains(issue.Detail, "ZIP headers are missing or corrupt") {
		t.Fatalf("expected archive validation summary instead of stale piece progress, got %q", issue.Detail)
	}
	if analysis.ReclaimableBytes != int64(partialSize) {
		t.Fatalf("expected reclaimable bytes %d, got %d", partialSize, analysis.ReclaimableBytes)
	}

	result, err := mgr.CleanupStorageIssues(ctx, analysis.Issues, false)
	if err != nil {
		t.Fatalf("CleanupStorageIssues failed: %v", err)
	}
	if result.CleanedIssues != 1 || result.RemovedFiles != 1 || result.RemovedBytes != int64(partialSize) {
		t.Fatalf("unexpected cleanup result: %+v", result)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("expected incomplete file to be deleted, err=%v", err)
	}
	rec, _ = mgr.store.GetP2PTorrent(ctx, infoHash)
	if rec == nil || len(rec.SelectedFiles) != 0 {
		t.Fatalf("expected removed selected file to be deselected, got %+v", rec)
	}
	after, err := mgr.AnalyzeStorage(ctx)
	if err != nil {
		t.Fatalf("AnalyzeStorage after cleanup failed: %v", err)
	}
	if after.IncompleteCount != 0 || len(after.Issues) != 0 {
		t.Fatalf("expected no remaining issues, got %+v", after)
	}
}

func TestAnalyzeStorageClassifiesCorruptCompleteP2PFileAsIncomplete(t *testing.T) {
	mgr, infoHash, _, _ := setupAnalysisPartialP2P(t)
	ctx := context.Background()
	tor, ready := mgr.liveTorrentForHash(infoHash)
	if !ready || tor == nil {
		t.Fatalf("expected live torrent metadata")
	}
	if err := tor.VerifyDataContext(ctx); err != nil {
		t.Fatalf("VerifyDataContext failed: %v", err)
	}
	files := tor.Files()
	if files[0].BytesCompleted() < files[0].Length() {
		t.Fatalf("expected corrupt fixture piece to verify complete, got %d/%d", files[0].BytesCompleted(), files[0].Length())
	}

	analysis, err := mgr.AnalyzeStorage(ctx)
	if err != nil {
		t.Fatalf("AnalyzeStorage failed: %v", err)
	}
	if analysis.IncompleteCount != 1 || analysis.UnreadableCount != 0 {
		t.Fatalf("expected P2P corrupt file to remain incomplete rather than unreadable, got %+v", analysis)
	}
	if issue := analysis.Issues[0]; issue.Kind != StorageIssueIncomplete || issue.FileIndex != 0 {
		t.Fatalf("unexpected issue: %+v", issue)
	}
}

func TestAnalyzeStorageDetectsUnreadableExternalFileAndRespectsProtection(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	st, err := store.Open(filepath.Join(tmp, "p2p-analyze-external.db"))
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

	externalDir := filepath.Join(torrentDir, "Sample External")
	if err := os.MkdirAll(externalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	broken := makePartialTestCBZ(t)
	brokenPath := filepath.Join(externalDir, "Sample Chapter c001.cbz")
	if err := os.WriteFile(brokenPath, broken, 0o644); err != nil {
		t.Fatal(err)
	}
	infoHash := "abababababababababababababababababababab"
	ctx := context.Background()
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: infoHash,
		Title:    "Sample External",
		Size:     int64(len(broken)),
	}})
	_ = st.ReplaceTorrentFiles(ctx, infoHash, []store.TorrentFileRecord{{
		InfoHash:  infoHash,
		FileIndex: 0,
		Path:      "Sample External/Sample Chapter c001.cbz",
		Size:      int64(len(broken)),
		IsArchive: true,
	}})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "completed",
		StoragePath:   externalDir,
		External:      true,
		Pinned:        true,
		SelectedFiles: []int{0},
	})

	analysis, err := mgr.AnalyzeStorage(ctx)
	if err != nil {
		t.Fatalf("AnalyzeStorage failed: %v", err)
	}
	if analysis.UnreadableCount != 1 || len(analysis.Issues) != 1 {
		t.Fatalf("expected 1 unreadable issue, got %+v", analysis)
	}
	issue := analysis.Issues[0]
	if issue.Kind != StorageIssueUnreadable || !issue.External || !issue.Pinned {
		t.Fatalf("unexpected issue: %+v", issue)
	}

	result, err := mgr.CleanupStorageIssues(ctx, analysis.Issues, false)
	if err != nil {
		t.Fatalf("CleanupStorageIssues failed: %v", err)
	}
	if result.SkippedProtected != 1 || result.RemovedFiles != 0 {
		t.Fatalf("expected protected issue to be skipped, got %+v", result)
	}
	if _, err := os.Stat(brokenPath); err != nil {
		t.Fatalf("expected protected file to remain on disk, err=%v", err)
	}

	result, err = mgr.CleanupStorageIssues(ctx, analysis.Issues, true)
	if err != nil {
		t.Fatalf("CleanupStorageIssues includeProtected failed: %v", err)
	}
	if result.CleanedIssues != 1 || result.RemovedFiles != 1 {
		t.Fatalf("expected protected issue to be removed when explicitly allowed, got %+v", result)
	}
	if _, err := os.Stat(brokenPath); !os.IsNotExist(err) {
		t.Fatalf("expected broken file to be deleted, err=%v", err)
	}
}

func TestAnalyzeStorageSelectedFileWithPartFileIsNotMissing(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	st, err := store.Open(filepath.Join(tmp, "p2p-analyze-part.db"))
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

	infoHash := "dedededededededededededededededededededede"
	batchDir := filepath.Join(torrentDir, "Sample Part")
	if err := os.MkdirAll(batchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(batchDir, "001.cbz.part"), makePartialTestCBZ(t), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: infoHash, Title: "Sample Part", Size: 64}})
	_ = st.ReplaceTorrentFiles(ctx, infoHash, []store.TorrentFileRecord{
		{InfoHash: infoHash, FileIndex: 0, Path: "Sample Part/001.cbz", Size: 426, IsArchive: true},
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "downloading",
		StoragePath:   batchDir,
		SelectedFiles: []int{0},
	})

	analysis, err := mgr.AnalyzeStorage(ctx)
	if err != nil {
		t.Fatalf("AnalyzeStorage failed: %v", err)
	}
	if analysis.MissingCount != 0 {
		t.Fatalf("expected selected .part download not to be reported missing, got %+v", analysis)
	}
}

func TestAnalyzeStorageDetectsMissingSelectedFile(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	st, err := store.Open(filepath.Join(tmp, "p2p-analyze-missing.db"))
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

	infoHash := "cdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcdcd"
	batchDir := filepath.Join(torrentDir, "Sample Missing")
	if err := os.MkdirAll(batchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_ = st.UpsertTorrents(ctx, []store.TorrentRecord{{InfoHash: infoHash, Title: "Sample Missing", Size: 128}})
	_ = st.ReplaceTorrentFiles(ctx, infoHash, []store.TorrentFileRecord{
		{InfoHash: infoHash, FileIndex: 0, Path: "Sample Missing/001.cbz", Size: 64, IsArchive: true},
		{InfoHash: infoHash, FileIndex: 1, Path: "Sample Missing/002.cbz", Size: 64, IsArchive: true},
	})
	_ = st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:      infoHash,
		State:         "completed",
		StoragePath:   batchDir,
		External:      true,
		SelectedFiles: []int{1},
	})

	analysis, err := mgr.AnalyzeStorage(ctx)
	if err != nil {
		t.Fatalf("AnalyzeStorage failed: %v", err)
	}
	if analysis.MissingCount != 1 || len(analysis.Issues) != 1 {
		t.Fatalf("expected 1 missing issue, got %+v", analysis)
	}
	if issue := analysis.Issues[0]; issue.Kind != StorageIssueMissing || issue.FileIndex != 1 {
		t.Fatalf("unexpected issue: %+v", issue)
	}

	result, err := mgr.CleanupStorageIssues(ctx, analysis.Issues, true)
	if err != nil {
		t.Fatalf("CleanupStorageIssues failed: %v", err)
	}
	if result.CleanedIssues != 1 || result.RemovedFiles != 0 {
		t.Fatalf("expected missing selection cleanup, got %+v", result)
	}
	rec, _ := st.GetP2PTorrent(ctx, infoHash)
	if rec == nil || len(rec.SelectedFiles) != 0 {
		t.Fatalf("expected missing file to be deselected, got %+v", rec)
	}
}
