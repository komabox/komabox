// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

// TorrentFileRecordFromParsed converts a parsed Nyaa torrent file into a persisted file record.
func TorrentFileRecordFromParsed(infoHash string, f nyaa.TorrentFile) store.TorrentFileRecord {
	return store.TorrentFileRecord{
		InfoHash:         infoHash,
		FileIndex:        f.Index,
		Path:             f.Path,
		Size:             f.Size,
		ParsedVolume:     f.Meta.Volume,
		ParsedChapter:    f.Meta.Chapter,
		GroupName:        f.Meta.Group,
		NormalizedSeries: f.Meta.NormalizedTitle,
		IsArchive:        f.IsArchive,
	}
}

// TorrentFileRecordsFromMetainfo converts a decoded metainfo file list into persisted file records.
func TorrentFileRecordsFromMetainfo(infoHash string, files []nyaa.TorrentFile) []store.TorrentFileRecord {
	if len(files) == 0 {
		return nil
	}
	out := make([]store.TorrentFileRecord, 0, len(files))
	for _, f := range files {
		out = append(out, TorrentFileRecordFromParsed(infoHash, f))
	}
	return out
}
