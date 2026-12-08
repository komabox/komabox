// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"testing"
)

func bencodeStr(s string) string {
	return fmt.Sprintf("%d:%s", len(s), s)
}

func TestDecodeMetainfoMultiFile(t *testing.T) {
	// Build a minimal valid multi-file torrent dictionary (sorted keys inside info).
	filesList := "l" +
		"d6:lengthi1024e4:pathl" + bencodeStr("Sample Series v01.cbz") + "ee" +
		"d6:lengthi2048e4:pathl" + bencodeStr("Sample Series v02.cbz") + "ee" +
		"d4:attr1:p6:lengthi64e4:pathl" + bencodeStr(".pad") + bencodeStr("64") + "ee" +
		"e"

	pieces := "01234567890123456789" + "abcdefghijklmnopqrst" // 2 * 20 bytes
	infoDict := "d" +
		"5:files" + filesList +
		"4:name" + bencodeStr("Sample Series [Group]") +
		"12:piece lengthi262144e" +
		"6:pieces" + bencodeStr(pieces) +
		"e"
	torrentBytes := []byte("d8:announce" + bencodeStr("http://tracker.example.test/announce") + "4:info" + infoDict + "e")

	sum := sha1.Sum([]byte(infoDict))
	wantHash := hex.EncodeToString(sum[:])

	meta, err := DecodeMetainfo(torrentBytes)
	if err != nil {
		t.Fatalf("DecodeMetainfo failed: %v", err)
	}
	if meta.InfoHash != wantHash {
		t.Fatalf("InfoHash = %q, want %q", meta.InfoHash, wantHash)
	}
	if meta.PieceLength != 262144 || meta.PieceCount != 2 {
		t.Fatalf("unexpected piece stats: len=%d count=%d", meta.PieceLength, meta.PieceCount)
	}
	if meta.TotalSize != 3072 {
		t.Fatalf("TotalSize = %d, want 3072", meta.TotalSize)
	}
	if len(meta.Files) != 2 {
		t.Fatalf("expected 2 non-padding files, got %d", len(meta.Files))
	}
	if meta.Files[0].Meta.Volume != "1" || !meta.Files[0].IsArchive {
		t.Fatalf("unexpected file[0]: %+v", meta.Files[0])
	}
	if meta.Files[1].Meta.Volume != "2" {
		t.Fatalf("unexpected file[1]: %+v", meta.Files[1])
	}
}

func TestDecodeMetainfoSingleFile(t *testing.T) {
	pieces := "01234567890123456789"
	infoDict := "d" +
		"6:lengthi4096e" +
		"4:name" + bencodeStr("[Group] Example Story Ch. 05.cbr") +
		"12:piece lengthi131072e" +
		"6:pieces" + bencodeStr(pieces) +
		"e"
	torrentBytes := []byte("d4:info" + infoDict + "e")

	meta, err := DecodeMetainfo(torrentBytes)
	if err != nil {
		t.Fatalf("DecodeMetainfo failed: %v", err)
	}
	if len(meta.Files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(meta.Files))
	}
	f := meta.Files[0]
	if f.Size != 4096 || !f.IsArchive || f.Meta.Chapter != "5" || f.Meta.Group != "Group" {
		t.Fatalf("unexpected single file meta: %+v", f)
	}
}

func TestDecodeMetainfoMultiSeriesNestedDirectories(t *testing.T) {
	filesList := "l" +
		"d6:lengthi1024e4:pathl" + bencodeStr("Alpha Story") + bencodeStr("Alpha Story c010.cbz") + "ee" +
		"d6:lengthi2048e4:pathl" + bencodeStr("Beta Tale") + bencodeStr("Vol. 01") + bencodeStr("Ch. 042.cbz") + "ee" +
		"e"

	pieces := "01234567890123456789"
	infoDict := "d" +
		"5:files" + filesList +
		"4:name" + bencodeStr("Weekly Sample Chapter Updates Week 49 2026") +
		"12:piece lengthi262144e" +
		"6:pieces" + bencodeStr(pieces) +
		"e"
	torrentBytes := []byte("d4:info" + infoDict + "e")

	meta, err := DecodeMetainfo(torrentBytes)
	if err != nil {
		t.Fatalf("DecodeMetainfo failed: %v", err)
	}
	if len(meta.Files) != 2 {
		t.Fatalf("expected 2 files, got %d", len(meta.Files))
	}
	if meta.Files[0].Meta.SeriesTitle != "Alpha Story" || meta.Files[0].Meta.NormalizedTitle != "alpha story" || meta.Files[0].Meta.Chapter != "10" {
		t.Fatalf("unexpected file[0] meta: %+v", meta.Files[0].Meta)
	}
	if meta.Files[1].Meta.SeriesTitle != "Beta Tale" || meta.Files[1].Meta.NormalizedTitle != "beta tale" || meta.Files[1].Meta.Chapter != "42" {
		t.Fatalf("unexpected file[1] meta: %+v", meta.Files[1].Meta)
	}
}
