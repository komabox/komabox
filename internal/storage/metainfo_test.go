// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"testing"

	"github.com/komabox/komabox/internal/nyaa"
)

func TestTorrentFileRecordsFromMetainfoPreservesParsedMetadata(t *testing.T) {
	const hash = "1111111111111111111111111111111111111111"
	files := TorrentFileRecordsFromMetainfo(hash, []nyaa.TorrentFile{{
		Index:     2,
		Path:      "Sample Series/Sample Series v03.cbz",
		Size:      2048,
		Meta:      nyaa.ReleaseMeta{Volume: "v03", Chapter: "12", Group: "Sample Group", NormalizedTitle: "sample series"},
		IsArchive: true,
	}})
	if len(files) != 1 {
		t.Fatalf("expected 1 file record, got %d", len(files))
	}
	got := files[0]
	if got.InfoHash != hash || got.FileIndex != 2 || got.Path != "Sample Series/Sample Series v03.cbz" || got.Size != 2048 {
		t.Fatalf("unexpected base record: %+v", got)
	}
	if got.ParsedVolume != "v03" || got.ParsedChapter != "12" || got.GroupName != "Sample Group" ||
		got.NormalizedSeries != "sample series" || !got.IsArchive {
		t.Fatalf("expected parsed metadata to be preserved: %+v", got)
	}
}
