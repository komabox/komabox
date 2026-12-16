// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

func buildVerifiedLocalMetainfo(t *testing.T, rootDir string, pieceLen int64) (string, []byte) {
	t.Helper()
	info := metainfo.Info{PieceLength: pieceLen}
	if err := info.BuildFromFilePath(rootDir); err != nil {
		t.Fatalf("BuildFromFilePath: %v", err)
	}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatalf("bencode.Marshal(info): %v", err)
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes}
	var out bytes.Buffer
	if err := mi.Write(&out); err != nil {
		t.Fatalf("Write metainfo: %v", err)
	}
	return mi.HashInfoBytes().HexString(), out.Bytes()
}

func TestTorrentFileReaderAtAndTailPrioritization(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	rootDir := filepath.Join(torrentDir, "ReaderAt Series")
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}

	payload := bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB across 4 pieces of 16 KiB
	cbzPath := filepath.Join(rootDir, "v01.cbz")
	if err := os.WriteFile(cbzPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	infoHash, raw := buildVerifiedLocalMetainfo(t, rootDir, 16384)

	st, err := store.Open(filepath.Join(tmp, "reader-at.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	storageMgr := storage.NewManager(cfg, st)
	mgr, err := NewManager(cfg, st, storageMgr, Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	ctx := context.Background()
	tor, err := mgr.addOrGetTorrent(ctx, infoHash, "", raw)
	if err != nil {
		t.Fatalf("addOrGetTorrent: %v", err)
	}
	<-tor.GotInfo()
	if err := tor.VerifyDataContext(ctx); err != nil {
		t.Fatalf("VerifyDataContext: %v", err)
	}
	tf := tor.Files()[0]

	// Tail piece range and completion check.
	begin, end, ok := zipTailPieceRange(tor, tf)
	if !ok || begin > end || end != tor.NumPieces()-1 {
		t.Fatalf("unexpected tail piece range: begin=%d end=%d ok=%v numPieces=%d", begin, end, ok, tor.NumPieces())
	}
	if !zipTailPiecesComplete(tor, tf) {
		t.Fatalf("expected verified tail pieces to report complete")
	}

	rdr := newTorrentFileReaderAt(ctx, tor, tf)
	defer rdr.Close()

	// Negative offset and EOF boundaries.
	if _, err := rdr.ReadAt(make([]byte, 4), -1); err == nil {
		t.Fatalf("expected error for negative offset")
	}
	if n, err := rdr.ReadAt(make([]byte, 4), int64(len(payload))); n != 0 || err != io.EOF {
		t.Fatalf("expected (0, EOF) at file end, got (%d, %v)", n, err)
	}
	if n, err := rdr.ReadAt(nil, 0); n != 0 || err != nil {
		t.Fatalf("expected (0, nil) for empty buffer, got (%d, %v)", n, err)
	}

	// Sequential & concurrent ReadAt across multiple offsets + trailing partial read.
	var wg sync.WaitGroup
	offsets := []int64{0, 123, 16380, 32768, int64(len(payload)) - 10}
	for _, off := range offsets {
		wg.Add(1)
		go func(offset int64) {
			defer wg.Done()
			buf := make([]byte, 32)
			n, readErr := rdr.ReadAt(buf, offset)
			wantLen := min(len(buf), len(payload)-int(offset))
			if n != wantLen {
				t.Errorf("offset %d: expected %d bytes, got %d (err=%v)", offset, wantLen, n, readErr)
				return
			}
			if offset+int64(len(buf)) > int64(len(payload)) {
				if readErr != io.EOF {
					t.Errorf("offset %d: expected io.EOF on trailing short read, got %v", offset, readErr)
				}
			} else if readErr != nil {
				t.Errorf("offset %d: unexpected err %v", offset, readErr)
			}
			if !bytes.Equal(buf[:n], payload[offset:offset+int64(n)]) {
				t.Errorf("offset %d: payload mismatch", offset)
			}
		}(off)
	}
	wg.Wait()

	// SetContext + Close idempotency + post-close rejection.
	rdr.SetContext(context.Background())
	if err := rdr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := rdr.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := rdr.ReadAt(make([]byte, 8), 0); err == nil {
		t.Fatalf("expected ReadAt after Close to fail")
	}
}

func TestTorrentDirArchiveReadsSortedImages(t *testing.T) {
	if _, err := newTorrentDirArchive(nil); err == nil {
		t.Fatalf("expected error on empty files")
	}

	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	rootDir := filepath.Join(torrentDir, "Loose Images")
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(rootDir, "002.png"), []byte("page-two"), 0o644)
	_ = os.WriteFile(filepath.Join(rootDir, "001.jpg"), []byte("page-one"), 0o644)

	infoHash, raw := buildVerifiedLocalMetainfo(t, rootDir, 16384)

	st, err := store.Open(filepath.Join(tmp, "dir-archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	storageMgr := storage.NewManager(cfg, st)
	mgr, err := NewManager(cfg, st, storageMgr, Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	ctx := context.Background()
	tor, err := mgr.addOrGetTorrent(ctx, infoHash, "", raw)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()
	if err := tor.VerifyDataContext(ctx); err != nil {
		t.Fatal(err)
	}

	arc, err := newTorrentDirArchive(tor.Files())
	if err != nil {
		t.Fatalf("newTorrentDirArchive: %v", err)
	}
	defer arc.Close()

	if arc.PageCount() != 2 {
		t.Fatalf("expected 2 pages, got %d", arc.PageCount())
	}
	name0, err := arc.PageName(0)
	if err != nil || name0 != "001.jpg" {
		t.Fatalf("expected first page 001.jpg, got %q err=%v", name0, err)
	}
	if _, err := arc.PageName(5); err == nil {
		t.Fatalf("expected out-of-range PageName error")
	}
	if _, _, _, err := arc.OpenPage(ctx, -1); err == nil {
		t.Fatalf("expected out-of-range OpenPage error")
	}

	rc, name, ct, err := arc.OpenPage(ctx, 1)
	if err != nil || name != "002.png" || ct != "image/png" {
		t.Fatalf("unexpected OpenPage(1): name=%q ct=%q err=%v", name, ct, err)
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "page-two" {
		t.Fatalf("unexpected page 1 body: %q", body)
	}
}

func TestTorrentDirArchiveNaturalSortOrder(t *testing.T) {
	tmp := t.TempDir()
	torrentDir := filepath.Join(tmp, "torrents")
	rootDir := filepath.Join(torrentDir, "Natural Sort Series")
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"page10.png", "page2.png", "page1.png", "page20.png"} {
		if err := os.WriteFile(filepath.Join(rootDir, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	infoHash, raw := buildVerifiedLocalMetainfo(t, rootDir, 16384)

	st, err := store.Open(filepath.Join(tmp, "dir-natural.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = torrentDir
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, storage.NewManager(cfg, st), Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	ctx := context.Background()
	tor, err := mgr.addOrGetTorrent(ctx, infoHash, "", raw)
	if err != nil {
		t.Fatal(err)
	}
	<-tor.GotInfo()

	arc, err := newTorrentDirArchive(tor.Files())
	if err != nil {
		t.Fatalf("newTorrentDirArchive: %v", err)
	}
	defer arc.Close()

	want := []string{"page1.png", "page2.png", "page10.png", "page20.png"}
	if arc.PageCount() != len(want) {
		t.Fatalf("expected %d pages, got %d", len(want), arc.PageCount())
	}
	for i, w := range want {
		got, err := arc.PageName(i)
		if err != nil || got != w {
			t.Fatalf("page %d: want %q, got %q (err=%v)", i, w, got, err)
		}
	}
}

func TestTorrentFileReaderAtCloseCancelsBlockedRead(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "reader-cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cfg := config.Load()
	cfg.TorrentDir = filepath.Join(tmp, "torrents")
	cfg.DataDir = filepath.Join(tmp, "data")
	mgr, err := NewManager(cfg, st, storage.NewManager(cfg, st), Options{DisableNetwork: true})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	infoHash, raw := makeTestBatchMetainfo()
	ctx := context.Background()
	tor, err := mgr.addOrGetTorrent(ctx, infoHash, "", raw)
	if err != nil {
		t.Fatalf("addOrGetTorrent: %v", err)
	}
	<-tor.GotInfo()

	rdr := newTorrentFileReaderAt(context.Background(), tor, tor.Files()[0])
	// Simulate detaching from an initial grace window context.
	rdr.SetContext(context.Background())

	readDone := make(chan error, 1)
	go func() {
		buf := make([]byte, 16)
		_, readErr := rdr.ReadAt(buf, 0)
		readDone <- readErr
	}()

	time.Sleep(50 * time.Millisecond)
	if err := rdr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case readErr := <-readDone:
		if readErr == nil {
			t.Fatalf("expected blocked ReadAt to fail after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("ReadAt remained blocked after Close()")
	}
}
