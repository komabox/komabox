// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenAndMigrations(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "komabox.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	if err := s.Ping(context.Background()); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	expectedTables := []string{
		"torrents",
		"torrent_files",
		"nyaa_query_cache",
		"metadata_cache",
		"title_mappings",
		"debrid_cache",
		"p2p_torrents",
		"settings",
		"series_discovery",
	}
	for _, table := range expectedTables {
		var name string
		err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("expected table %s to exist: %v", table, err)
		}
	}
}

func TestTorrentMetainfoImmutabilityAndFiles(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	hash := "0123456789abcdef0123456789abcdef01234567"
	initialMeta := []byte("d4:infod4:name4:teste")

	if err := s.UpsertTorrents(ctx, []TorrentRecord{{
		NyaaID:      1001,
		InfoHash:    hash,
		Title:       "[Group] Sample Series Vol. 01",
		RawMetainfo: initialMeta,
		Category:    "3_1",
		Size:        1024,
		SizeLabel:   "1.0 KiB",
		Seeders:     10,
		Leechers:    2,
		Completed:   50,
		PublishedAt: 1700000000,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	// Second scrape updates counts, must NOT overwrite immutable raw_metainfo.
	if err := s.UpsertTorrents(ctx, []TorrentRecord{{
		NyaaID:      1001,
		InfoHash:    hash,
		Title:       "[Group] Sample Series Vol. 01",
		RawMetainfo: []byte("mutated-bytes"),
		Seeders:     25,
		Leechers:    1,
		Completed:   75,
	}}); err != nil {
		t.Fatalf("UpsertTorrents refresh failed: %v", err)
	}

	got, err := s.GetTorrentByInfoHash(ctx, hash)
	if err != nil || got == nil {
		t.Fatalf("GetTorrentByInfoHash failed: rec=%v err=%v", got, err)
	}
	if !bytes.Equal(got.RawMetainfo, initialMeta) {
		t.Fatalf("expected immutable metainfo %q, got %q", initialMeta, got.RawMetainfo)
	}
	if got.Seeders != 25 || got.Completed != 75 {
		t.Fatalf("expected updated stats (25/75), got (%d/%d)", got.Seeders, got.Completed)
	}

	files := []TorrentFileRecord{
		{
			InfoHash:     hash,
			FileIndex:    0,
			Path:         "Sample Series v01.cbz",
			Size:         512,
			ParsedVolume: "1",
			GroupName:    "Group",
			IsArchive:    true,
		},
		{
			InfoHash:      hash,
			FileIndex:     1,
			Path:          "Sample Series Ch. 002.cbz",
			Size:          512,
			ParsedChapter: "2",
			GroupName:     "Group",
			IsArchive:     true,
		},
	}
	if err := s.ReplaceTorrentFiles(ctx, hash, files); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}

	has, err := s.HasTorrentFiles(ctx, hash)
	if err != nil || !has {
		t.Fatalf("expected HasTorrentFiles true, got %v err=%v", has, err)
	}
	gotFiles, err := s.GetTorrentFiles(ctx, hash)
	if err != nil || len(gotFiles) != 2 {
		t.Fatalf("expected 2 torrent files, got %d err=%v", len(gotFiles), err)
	}
	if gotFiles[0].ParsedVolume != "1" || !gotFiles[0].IsArchive {
		t.Fatalf("unexpected first file record: %+v", gotFiles[0])
	}
}

func TestQueryCacheAndSettings(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	now := time.Unix(1700000000, 0).UTC()
	if err := s.SetNyaaQueryCache(ctx, "sample|3_1|seeders|1", []int64{101, 102}, true, now.Add(10*time.Minute)); err != nil {
		t.Fatalf("SetNyaaQueryCache failed: %v", err)
	}

	hit, err := s.GetNyaaQueryCache(ctx, "sample|3_1|seeders|1", now.Add(5*time.Minute))
	if err != nil || hit == nil || !hit.HasNext || len(hit.NyaaIDs) != 2 {
		t.Fatalf("expected valid cache hit, got %+v err=%v", hit, err)
	}

	expired, err := s.GetNyaaQueryCache(ctx, "sample|3_1|seeders|1", now.Add(11*time.Minute))
	if err != nil || expired != nil {
		t.Fatalf("expected expired cache miss, got %+v err=%v", expired, err)
	}

	if err := s.SetSettings(ctx, map[string]any{"default_uncached_policy": "debrid"}, nil); err != nil {
		t.Fatalf("SetSettings failed: %v", err)
	}
	all, err := s.GetAllSettings(ctx)
	if err != nil || string(all["default_uncached_policy"]) != `"debrid"` {
		t.Fatalf("unexpected settings map: %+v err=%v", all, err)
	}
	if err := s.SetSettings(ctx, nil, []string{"default_uncached_policy"}); err != nil {
		t.Fatalf("SetSettings delete failed: %v", err)
	}
	all, err = s.GetAllSettings(ctx)
	if err != nil {
		t.Fatalf("GetAllSettings after delete failed: %v", err)
	}
	if _, ok := all["default_uncached_policy"]; ok {
		t.Fatalf("expected deleted setting, got %v", all)
	}
}

func TestP2PTorrentsRetentionAndEviction(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	records := []P2PTorrentRecord{
		{
			InfoHash:      "1111111111111111111111111111111111111111",
			State:         "seeding",
			StoragePath:   "./torrents/Sample Series",
			External:      true,
			Pinned:        true,
			SelectedFiles: []int{0, 1},
			BytesDone:     1000,
			LastAccessed:  100,
		},
		{
			InfoHash:     "2222222222222222222222222222222222222222",
			State:        "seeding",
			StoragePath:  "./torrents",
			Pinned:       true,
			BytesDone:    500,
			LastAccessed: 200,
		},
		{
			InfoHash:     "3333333333333333333333333333333333333333",
			State:        "seeding",
			StoragePath:  "./torrents",
			Pinned:       false,
			BytesDone:    400,
			LastAccessed: 300,
		},
		{
			InfoHash:     "4444444444444444444444444444444444444444",
			State:        "seeding",
			StoragePath:  "./torrents/Adopted Unpinned",
			External:     true,
			Pinned:       false,
			BytesDone:    200,
			LastAccessed: 50,
		},
	}
	for _, r := range records {
		if err := s.UpsertP2PTorrent(ctx, r); err != nil {
			t.Fatalf("UpsertP2PTorrent failed: %v", err)
		}
	}

	evictable, err := s.ListEvictableTorrents(ctx)
	if err != nil {
		t.Fatalf("ListEvictableTorrents failed: %v", err)
	}
	if len(evictable) != 2 {
		t.Fatalf("expected two unpinned torrents to be evictable, got %+v", evictable)
	}
	if evictable[0].InfoHash != "4444444444444444444444444444444444444444" ||
		evictable[1].InfoHash != "3333333333333333333333333333333333333333" {
		t.Fatalf("expected oldest-accessed unpinned torrents first, got %+v", evictable)
	}

	ext, err := s.GetP2PTorrent(ctx, "1111111111111111111111111111111111111111")
	if err != nil || ext == nil {
		t.Fatalf("GetP2PTorrent failed: %v", err)
	}
	if !ext.External || !ext.Pinned || ext.StoragePath != "./torrents/Sample Series" || len(ext.SelectedFiles) != 2 {
		t.Fatalf("unexpected external record: %+v", ext)
	}
}

func TestMetadataAndTitleMappings(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	now := time.Unix(1700000000, 0).UTC()
	if err := s.UpsertMetadata(ctx, MetadataRecord{
		AniListID:   4242,
		Title:       "Sample Series",
		AltTitles:   []string{"Sample Series Alt"},
		CoverURL:    "https://img.example.test/cover.jpg",
		Description: "Synthetic description",
		Genres:      []string{"Action", "Adventure"},
		Status:      "RELEASING",
		ExpiresAt:   now.Add(24 * time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}

	meta, expired, err := s.GetMetadata(ctx, 4242, now.Add(time.Hour))
	if err != nil || meta == nil || expired {
		t.Fatalf("expected fresh metadata, got meta=%+v expired=%v err=%v", meta, expired, err)
	}
	_, expiredAfter, err := s.GetMetadata(ctx, 4242, now.Add(25*time.Hour))
	if err != nil || !expiredAfter {
		t.Fatalf("expected expired metadata after 25h, expired=%v err=%v", expiredAfter, err)
	}

	// Manual override must not be overwritten by auto mapping.
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "sample series",
		AniListID:       4242,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/custom.jpg",
	}); err != nil {
		t.Fatalf("UpsertTitleMapping manual failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "sample series",
		AniListID:       9999,
		ManualOverride:  false,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping auto failed: %v", err)
	}

	gotMap, err := s.GetTitleMapping(ctx, "sample series")
	if err != nil || gotMap == nil {
		t.Fatalf("GetTitleMapping failed: %v", err)
	}
	if gotMap.AniListID != 4242 || !gotMap.ManualOverride || gotMap.CustomCoverURL != "https://img.example.test/custom.jpg" {
		t.Fatalf("manual override was overwritten: %+v", gotMap)
	}

	// PurgeCache("metadata") clears metadata_cache and negative auto-matches while preserving valid/manual mappings.
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "unmatched sample",
		AniListID:       0,
		ManualOverride:  false,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping negative failed: %v", err)
	}
	if err := s.PurgeCache(ctx, "metadata"); err != nil {
		t.Fatalf("PurgeCache(metadata) failed: %v", err)
	}
	if neg, err := s.GetTitleMapping(ctx, "unmatched sample"); err != nil || neg != nil {
		t.Fatalf("expected negative mapping cleared on metadata purge, got %+v err=%v", neg, err)
	}
	if kept, err := s.GetTitleMapping(ctx, "sample series"); err != nil || kept == nil || kept.AniListID != 4242 {
		t.Fatalf("expected valid/manual mapping preserved, got %+v err=%v", kept, err)
	}
}

func TestSeriesDiscoveryTracking(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "discovery.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	t1 := time.Unix(1700000000, 0).UTC()
	t2 := t1.Add(10 * time.Minute)

	if err := s.MarkSeriesBrowsed(ctx, []string{"al:101", "nyaa:sample-series", "al:101"}, t1); err != nil {
		t.Fatalf("MarkSeriesBrowsed failed: %v", err)
	}
	rec, err := s.GetSeriesDiscovery(ctx, "al:101")
	if err != nil || rec == nil {
		t.Fatalf("GetSeriesDiscovery failed: rec=%+v err=%v", rec, err)
	}
	if rec.LastBrowsedAt != t1.Unix() || rec.LastSearchedAt != 0 {
		t.Fatalf("unexpected browse record: %+v", rec)
	}

	if err := s.MarkSeriesSearched(ctx, []string{"al:101"}, t2); err != nil {
		t.Fatalf("MarkSeriesSearched failed: %v", err)
	}
	rec, err = s.GetSeriesDiscovery(ctx, "al:101")
	if err != nil || rec == nil {
		t.Fatalf("GetSeriesDiscovery after search failed: rec=%+v err=%v", rec, err)
	}
	if rec.LastBrowsedAt != t1.Unix() || rec.LastSearchedAt != t2.Unix() {
		t.Fatalf("expected LastBrowsedAt preserved and LastSearchedAt updated, got %+v", rec)
	}

	if err := s.PurgeCache(ctx, "nyaa"); err != nil {
		t.Fatalf("PurgeCache(nyaa) failed: %v", err)
	}
	rec, err = s.GetSeriesDiscovery(ctx, "al:101")
	if err != nil || rec != nil {
		t.Fatalf("expected series_discovery cleared on nyaa purge, got rec=%+v err=%v", rec, err)
	}
}

func TestListTorrentsByFileNormalizedSeries(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "file-series.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	packHash := "aaaa1111aaaa1111aaaa1111aaaa1111aaaa1111"
	otherHash := "bbbb2222bbbb2222bbbb2222bbbb2222bbbb2222"
	if err := s.UpsertTorrents(ctx, []TorrentRecord{
		{InfoHash: packHash, NyaaID: 2101, Title: "Weekly Sample Chapter Updates Week 49 2026", PublishedAt: 200},
		{InfoHash: otherHash, NyaaID: 2102, Title: "Other Story Vol. 01", PublishedAt: 300},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := s.ReplaceTorrentFiles(ctx, packHash, []TorrentFileRecord{
		{InfoHash: packHash, FileIndex: 0, Path: "Alpha Story/c010.cbz", Size: 1024, ParsedChapter: "10", NormalizedSeries: "alpha story", IsArchive: true},
		{InfoHash: packHash, FileIndex: 1, Path: "Beta Tale/c042.cbz", Size: 2048, ParsedChapter: "42", NormalizedSeries: "beta tale", IsArchive: true},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}

	gotFiles, err := s.GetTorrentFiles(ctx, packHash)
	if err != nil || len(gotFiles) != 2 || gotFiles[1].NormalizedSeries != "beta tale" {
		t.Fatalf("unexpected GetTorrentFiles: %+v err=%v", gotFiles, err)
	}

	matched, err := s.ListTorrentsByFileNormalizedSeries(ctx, []string{"beta tale"}, 10)
	if err != nil || len(matched) != 1 || matched[0].InfoHash != packHash {
		t.Fatalf("unexpected ListTorrentsByFileNormalizedSeries: %+v err=%v", matched, err)
	}
}

func TestRecentDownloadTorrentsOrderingAndAddedAt(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "recent-downloads.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	hP2POld := "1111111111111111111111111111111111111111"
	hDebrid := "2222222222222222222222222222222222222222"
	hP2PNew := "3333333333333333333333333333333333333333"
	hMissing := "4444444444444444444444444444444444444444"
	hUntouched := "5555555555555555555555555555555555555555"

	if err := s.UpsertTorrents(ctx, []TorrentRecord{
		{InfoHash: hP2POld, NyaaID: 3001, Title: "[GroupA] Alpha Tale Vol. 01"},
		{InfoHash: hDebrid, NyaaID: 3002, Title: "[GroupA] Beta Tale Vol. 01"},
		{InfoHash: hP2PNew, NyaaID: 3003, Title: "[GroupA] Gamma Tale Vol. 01"},
		{InfoHash: hMissing, NyaaID: 3004, Title: "[GroupA] Missing Tale Vol. 01"},
		{InfoHash: hUntouched, NyaaID: 3005, Title: "[GroupA] Untouched Tale Vol. 01"},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	// Insert oldest P2P torrent, then update it later with a newer LastAccessed; AddedAt must stay 100.
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{
		InfoHash:     hP2POld,
		State:        "downloading",
		AddedAt:      100,
		LastAccessed: 100,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent old failed: %v", err)
	}
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{
		InfoHash:     hP2POld,
		State:        "seeding",
		LastAccessed: 999,
		CompletedAt:  500,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent update failed: %v", err)
	}
	gotOld, err := s.GetP2PTorrent(ctx, hP2POld)
	if err != nil || gotOld == nil || gotOld.AddedAt != 100 {
		t.Fatalf("expected AddedAt=100 preserved on update, got %+v err=%v", gotOld, err)
	}

	// Record a Debrid download at t=200; a second call at t=900 must keep the original t=200.
	if err := s.RecordDebridDownload(ctx, hDebrid, time.Unix(200, 0).UTC()); err != nil {
		t.Fatalf("RecordDebridDownload failed: %v", err)
	}
	if err := s.RecordDebridDownload(ctx, hDebrid, time.Unix(900, 0).UTC()); err != nil {
		t.Fatalf("RecordDebridDownload second call failed: %v", err)
	}

	debridHashes, err := s.ListDebridDownloadHashes(ctx)
	if err != nil {
		t.Fatalf("ListDebridDownloadHashes failed: %v", err)
	}
	if len(debridHashes) != 1 {
		t.Fatalf("expected 1 debrid download hash, got %+v", debridHashes)
	}
	if _, ok := debridHashes[hDebrid]; !ok {
		t.Fatalf("expected %s in debrid download hashes, got %+v", hDebrid, debridHashes)
	}

	// Insert newest P2P torrent without explicit AddedAt (falls back to LastAccessed=300).
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{
		InfoHash:     hP2PNew,
		State:        "downloading",
		LastAccessed: 300,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent new failed: %v", err)
	}

	// Missing P2P torrent should be excluded.
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{
		InfoHash:     hMissing,
		State:        "missing",
		AddedAt:      400,
		LastAccessed: 400,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent missing failed: %v", err)
	}

	recent, err := s.ListRecentDownloadTorrents(ctx)
	if err != nil {
		t.Fatalf("ListRecentDownloadTorrents failed: %v", err)
	}
	if len(recent) != 3 {
		t.Fatalf("expected 3 recent download torrents, got %d: %+v", len(recent), recent)
	}
	if recent[0].InfoHash != hP2PNew || recent[1].InfoHash != hDebrid || recent[2].InfoHash != hP2POld {
		t.Fatalf("unexpected order: got [%s, %s, %s]", recent[0].InfoHash, recent[1].InfoHash, recent[2].InfoHash)
	}
}

func TestQueryTitleMappings(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "query-mappings.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	if err := s.UpsertMetadata(ctx, MetadataRecord{
		AniListID: 101,
		Title:     "Sample Alpha Official",
		CoverURL:  "https://mirror.example.test/cover101.jpg",
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("UpsertMetadata 101 failed: %v", err)
	}
	if err := s.UpsertMetadata(ctx, MetadataRecord{
		AniListID: 202,
		Title:     "Sample Beta Official",
		CoverURL:  "https://mirror.example.test/cover202.jpg",
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("UpsertMetadata 202 failed: %v", err)
	}

	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "sample alpha",
		AniListID:       101,
		ManualOverride:  false,
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping alpha failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "sample beta",
		AniListID:       202,
		ManualOverride:  true,
		UpdatedAt:       200,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping beta failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "sample gamma",
		AniListID:       0,
		ManualOverride:  false,
		UpdatedAt:       300,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping gamma failed: %v", err)
	}

	// Page 1 (limit 2): gamma (300), beta (200)
	p1, err := s.QueryTitleMappings(ctx, TitleMappingQuery{Page: 1, Limit: 2})
	if err != nil {
		t.Fatalf("QueryTitleMappings page 1 failed: %v", err)
	}
	if p1.Total != 3 || !p1.HasNextPage || len(p1.Items) != 2 {
		t.Fatalf("unexpected page 1: %+v", p1)
	}
	if p1.Items[0].NormalizedTitle != "sample gamma" || p1.Items[1].NormalizedTitle != "sample beta" {
		t.Fatalf("unexpected page 1 order: %+v", p1.Items)
	}
	if p1.Items[1].MatchedTitle != "Sample Beta Official" {
		t.Fatalf("expected joined matched title, got %q", p1.Items[1].MatchedTitle)
	}

	// Page 2 (limit 2): alpha (100)
	p2, err := s.QueryTitleMappings(ctx, TitleMappingQuery{Page: 2, Limit: 2})
	if err != nil {
		t.Fatalf("QueryTitleMappings page 2 failed: %v", err)
	}
	if p2.Total != 3 || p2.HasNextPage || len(p2.Items) != 1 || p2.Items[0].NormalizedTitle != "sample alpha" {
		t.Fatalf("unexpected page 2: %+v", p2)
	}

	// Filter: manual, auto, unmatched
	for _, tc := range []struct {
		filter string
		want   string
	}{
		{"manual", "sample beta"},
		{"auto", "sample alpha"},
		{"unmatched", "sample gamma"},
	} {
		res, err := s.QueryTitleMappings(ctx, TitleMappingQuery{Filter: tc.filter})
		if err != nil || res.Total != 1 || len(res.Items) != 1 || res.Items[0].NormalizedTitle != tc.want {
			t.Fatalf("filter %q: got %+v err=%v", tc.filter, res, err)
		}
	}

	// Search by joined AniList title and by numeric AniList ID
	byTitle, err := s.QueryTitleMappings(ctx, TitleMappingQuery{Query: "Alpha Official"})
	if err != nil || byTitle.Total != 1 || byTitle.Items[0].NormalizedTitle != "sample alpha" {
		t.Fatalf("search by joined title: got %+v err=%v", byTitle, err)
	}
	byID, err := s.QueryTitleMappings(ctx, TitleMappingQuery{Query: "202"})
	if err != nil || byID.Total != 1 || byID.Items[0].NormalizedTitle != "sample beta" {
		t.Fatalf("search by anilist id: got %+v err=%v", byID, err)
	}
}

func TestSearchTorrentsByNormsAndCatalogStatus(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "search-norms.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	hOldBatch := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hNewOther := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hUnderscore := "cccccccccccccccccccccccccccccccccccccccc"
	hMissing := "dddddddddddddddddddddddddddddddddddddddd"

	if err := s.UpsertTorrents(ctx, []TorrentRecord{
		{
			InfoHash:    hOldBatch,
			NyaaID:      1001,
			Title:       "[GroupA] Long Adventure Vol. 01-50 (CBZ)",
			Category:    "3_1",
			Seeders:     250,
			PublishedAt: 1500000000,
		},
		{
			InfoHash:    hUnderscore,
			NyaaID:      1002,
			Title:       "[GroupB] Long_Adventure_-_Vol._51.cbz",
			Category:    "3_1",
			Seeders:     80,
			PublishedAt: 1600000000,
		},
		{
			InfoHash:    hNewOther,
			NyaaID:      1003,
			Title:       "[GroupC] Unrelated Anthology Vol. 01 (CBZ)",
			Category:    "3_1",
			Seeders:     500,
			PublishedAt: 1750000000,
		},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	if err := s.ReplaceTorrentFiles(ctx, hOldBatch, []TorrentFileRecord{
		{InfoHash: hOldBatch, FileIndex: 0, Path: "Long Adventure Vol. 01.cbz", Size: 1024, IsArchive: true},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{
		InfoHash: hUnderscore,
		State:    "seeding",
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}

	found, err := s.SearchTorrentsByNorms(ctx, []string{"long adventure"}, 10)
	if err != nil {
		t.Fatalf("SearchTorrentsByNorms failed: %v", err)
	}
	if len(found) != 2 {
		t.Fatalf("expected 2 matching torrents, got %d: %+v", len(found), found)
	}
	if found[0].InfoHash != hOldBatch || found[1].InfoHash != hUnderscore {
		t.Fatalf("expected seeders-desc ordering [oldBatch, underscore], got %+v", found)
	}

	status, err := s.GetTorrentCatalogStatus(ctx, []string{hOldBatch, hUnderscore, hMissing})
	if err != nil {
		t.Fatalf("GetTorrentCatalogStatus failed: %v", err)
	}
	if !status.InCatalog[hOldBatch] || !status.Inspected[hOldBatch] || status.P2PStates[hOldBatch] != "" {
		t.Fatalf("unexpected status for hOldBatch: %+v", status)
	}
	if !status.InCatalog[hUnderscore] || status.Inspected[hUnderscore] || status.P2PStates[hUnderscore] != "seeding" {
		t.Fatalf("unexpected status for hUnderscore: %+v", status)
	}
	if status.InCatalog[hMissing] || status.Inspected[hMissing] {
		t.Fatalf("expected hMissing absent from catalog status: %+v", status)
	}
}

func TestPruneUnusedTorrents(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "prune-unused.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	hP2P := "1111aaaa1111aaaa1111aaaa1111aaaa1111aaaa"
	hDebrid := "2222bbbb2222bbbb2222bbbb2222bbbb2222bbbb"
	hUnused := "3333cccc3333cccc3333cccc3333cccc3333cccc"

	if err := s.UpsertTorrents(ctx, []TorrentRecord{
		{InfoHash: hP2P, NyaaID: 4001, Title: "Sample Series Vol. 01", RawMetainfo: []byte("p2p-meta")},
		{InfoHash: hDebrid, NyaaID: 4002, Title: "Sample Series Vol. 02", RawMetainfo: []byte("deb-meta")},
		{InfoHash: hUnused, NyaaID: 4003, Title: "Unused Anthology Vol. 01", RawMetainfo: []byte("unused-meta")},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := s.ReplaceTorrentFiles(ctx, hP2P, []TorrentFileRecord{
		{InfoHash: hP2P, FileIndex: 0, Path: "Sample Vol 01.cbz", Size: 100, IsArchive: true},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles(hP2P) failed: %v", err)
	}
	if err := s.ReplaceTorrentFiles(ctx, hUnused, []TorrentFileRecord{
		{InfoHash: hUnused, FileIndex: 0, Path: "Unused Vol 01.cbz", Size: 200, IsArchive: true},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles(hUnused) failed: %v", err)
	}
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{InfoHash: hP2P, State: "seeding"}); err != nil {
		t.Fatalf("UpsertP2PTorrent failed: %v", err)
	}
	if err := s.RecordDebridDownload(ctx, hDebrid, time.Now()); err != nil {
		t.Fatalf("RecordDebridDownload failed: %v", err)
	}
	now := time.Now()
	if err := s.SetNyaaQueryCache(ctx, "browse:3_1:seeders:1", []int64{4001, 4002, 4003}, false, now.Add(10*time.Minute)); err != nil {
		t.Fatalf("SetNyaaQueryCache failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "unused anthology",
		AniListID:       999,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}

	pruned, err := s.PruneUnusedTorrents(ctx)
	if err != nil {
		t.Fatalf("PruneUnusedTorrents failed: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("expected 1 pruned torrent, got %d", pruned)
	}

	if got, err := s.GetTorrentByInfoHash(ctx, hUnused); err != nil || got != nil {
		t.Fatalf("expected unused torrent deleted, got %+v err=%v", got, err)
	}
	if files, err := s.GetTorrentFiles(ctx, hUnused); err != nil || len(files) != 0 {
		t.Fatalf("expected unused torrent_files cascaded, got %+v err=%v", files, err)
	}
	if got, err := s.GetTorrentByInfoHash(ctx, hP2P); err != nil || got == nil {
		t.Fatalf("expected P2P torrent preserved, got %+v err=%v", got, err)
	}
	if got, err := s.GetTorrentByInfoHash(ctx, hDebrid); err != nil || got == nil {
		t.Fatalf("expected Debrid torrent preserved, got %+v err=%v", got, err)
	}
	if qc, err := s.GetNyaaQueryCache(ctx, "browse:3_1:seeders:1", now); err != nil || qc != nil {
		t.Fatalf("expected nyaa_query_cache cleared, got qc=%+v err=%v", qc, err)
	}
	if m, err := s.GetTitleMapping(ctx, "unused anthology"); err != nil || m == nil || m.AniListID != 999 {
		t.Fatalf("expected title_mappings preserved, got %+v err=%v", m, err)
	}
}

func TestTitleMappingDisplayTitlePersistence(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "display-title.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "sample series",
		AniListID:       4242,
		ManualOverride:  true,
		DisplayTitle:    "Custom Sample",
		CustomCoverURL:  "https://img.example.test/custom.jpg",
	}); err != nil {
		t.Fatalf("manual UpsertTitleMapping failed: %v", err)
	}
	got, err := s.GetTitleMapping(ctx, "sample series")
	if err != nil || got == nil {
		t.Fatalf("GetTitleMapping failed: %+v err=%v", got, err)
	}
	if got.DisplayTitle != "Custom Sample" || got.CustomCoverURL != "https://img.example.test/custom.jpg" {
		t.Fatalf("unexpected manual mapping: %+v", got)
	}

	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "auto series",
		AniListID:       5151,
		ManualOverride:  false,
		DisplayTitle:    "Auto Display",
	}); err != nil {
		t.Fatalf("auto UpsertTitleMapping failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "auto series",
		AniListID:       5151,
		ManualOverride:  false,
		DisplayTitle:    "",
	}); err != nil {
		t.Fatalf("auto UpsertTitleMapping refresh failed: %v", err)
	}
	autoGot, err := s.GetTitleMapping(ctx, "auto series")
	if err != nil || autoGot == nil || autoGot.DisplayTitle != "Auto Display" {
		t.Fatalf("expected auto display title preserved, got %+v err=%v", autoGot, err)
	}

	listed, err := s.ListTitleMappings(ctx)
	if err != nil {
		t.Fatalf("ListTitleMappings failed: %v", err)
	}
	seen := map[string]string{}
	for _, m := range listed {
		seen[m.NormalizedTitle] = m.DisplayTitle
	}
	if seen["sample series"] != "Custom Sample" || seen["auto series"] != "Auto Display" {
		t.Fatalf("ListTitleMappings missing display titles: %+v", seen)
	}

	queried, err := s.QueryTitleMappings(ctx, TitleMappingQuery{})
	if err != nil {
		t.Fatalf("QueryTitleMappings failed: %v", err)
	}
	qSeen := map[string]string{}
	for _, m := range queried.Items {
		qSeen[m.NormalizedTitle] = m.DisplayTitle
	}
	if qSeen["sample series"] != "Custom Sample" || qSeen["auto series"] != "Auto Display" {
		t.Fatalf("QueryTitleMappings missing display titles: %+v", qSeen)
	}

	rows, err := s.db.Query(`PRAGMA table_info(title_mappings)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info failed: %v", err)
	}
	defer rows.Close()
	hasDisplayTitle := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info failed: %v", err)
		}
		if name == "display_title" {
			hasDisplayTitle = true
		}
	}
	if !hasDisplayTitle {
		t.Fatalf("expected title_mappings.display_title column")
	}
}

func TestTorrentMappingsPersistenceAndCascade(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "torrent-mappings.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	h1 := "7171717171717171717171717171717171717171"
	h2 := "7272727272727272727272727272727272727272"
	if err := s.UpsertTorrents(ctx, []TorrentRecord{
		{InfoHash: h1, Title: "Sample Series Vol. 01", Category: "3_1"},
		{InfoHash: h2, Title: "Sample Series Vol. 02", Category: "3_1"},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := s.UpsertTorrentMapping(ctx, TorrentMappingRecord{InfoHash: h1, AniListID: 777, UpdatedAt: 123}); err != nil {
		t.Fatalf("UpsertTorrentMapping failed: %v", err)
	}
	got, err := s.GetTorrentMapping(ctx, h1)
	if err != nil || got == nil || got.AniListID != 777 || got.UpdatedAt != 123 {
		t.Fatalf("unexpected torrent mapping: %+v err=%v", got, err)
	}
	if none, err := s.GetTorrentMapping(ctx, h2); err != nil || none != nil {
		t.Fatalf("expected nil mapping for h2, got %+v err=%v", none, err)
	}
	all, err := s.ListTorrentMappings(ctx)
	if err != nil || len(all) != 1 || all[h1].AniListID != 777 {
		t.Fatalf("unexpected all mappings: %+v err=%v", all, err)
	}
	mappedTorrents, err := s.ListTorrentsByMappingAniList(ctx, 777, 10)
	if err != nil || len(mappedTorrents) != 1 || mappedTorrents[0].InfoHash != h1 {
		t.Fatalf("unexpected mapped torrents: %+v err=%v", mappedTorrents, err)
	}
	if err := s.UpsertTorrentMapping(ctx, TorrentMappingRecord{InfoHash: h1, AniListID: 888}); err != nil {
		t.Fatalf("UpsertTorrentMapping update failed: %v", err)
	}
	if got, err := s.GetTorrentMapping(ctx, h1); err != nil || got == nil || got.AniListID != 888 {
		t.Fatalf("expected updated mapping, got %+v err=%v", got, err)
	}
	if err := s.DeleteTorrentMapping(ctx, h1); err != nil {
		t.Fatalf("DeleteTorrentMapping failed: %v", err)
	}
	if none, err := s.GetTorrentMapping(ctx, h1); err != nil || none != nil {
		t.Fatalf("expected mapping deleted, got %+v err=%v", none, err)
	}
	if err := s.UpsertTorrentMapping(ctx, TorrentMappingRecord{InfoHash: h1, AniListID: 777}); err != nil {
		t.Fatalf("UpsertTorrentMapping for cascade failed: %v", err)
	}
	if err := s.DeleteTorrent(ctx, h1); err != nil {
		t.Fatalf("DeleteTorrent failed: %v", err)
	}
	if none, err := s.GetTorrentMapping(ctx, h1); err != nil || none != nil {
		t.Fatalf("expected mapping cascaded with torrent, got %+v err=%v", none, err)
	}
}

func TestReleaseOverridesSurviveTorrentFileReplacement(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "release-overrides.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	hash := "3131313131313131313131313131313131313131"
	if err := s.UpsertTorrents(ctx, []TorrentRecord{{
		InfoHash: hash,
		Title:    "[GroupA] Sample Series v01 (CBZ)",
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	files := []TorrentFileRecord{{
		InfoHash:     hash,
		FileIndex:    0,
		Path:         "Sample Series v01.cbz",
		Size:         100,
		ParsedVolume: "1",
		IsArchive:    true,
	}}
	if err := s.ReplaceTorrentFiles(ctx, hash, files); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	if err := s.UpsertReleaseOverride(ctx, ReleaseOverrideRecord{
		InfoHash:        hash,
		ReleaseKey:      "file:0",
		VolumeOverride:  "2",
		ChapterOverride: "5.5",
		VolumeSet:       true,
		ChapterSet:      true,
		UpdatedAt:       123,
	}); err != nil {
		t.Fatalf("UpsertReleaseOverride failed: %v", err)
	}

	// Reinspection replaces parser-derived rows; explicit overrides must remain.
	if err := s.ReplaceTorrentFiles(ctx, hash, files); err != nil {
		t.Fatalf("ReplaceTorrentFiles second failed: %v", err)
	}
	overrides, err := s.ListReleaseOverrides(ctx, hash)
	if err != nil {
		t.Fatalf("ListReleaseOverrides failed: %v", err)
	}
	got, ok := overrides["file:0"]
	if !ok || got.VolumeOverride != "2" || got.ChapterOverride != "5.5" || !got.VolumeSet || !got.ChapterSet || got.UpdatedAt != 123 {
		t.Fatalf("unexpected release override: %+v", overrides)
	}
	if err := s.DeleteReleaseOverride(ctx, hash, "file:0"); err != nil {
		t.Fatalf("DeleteReleaseOverride failed: %v", err)
	}
	overrides, err = s.ListReleaseOverrides(ctx, hash)
	if err != nil || len(overrides) != 0 {
		t.Fatalf("expected deleted override, got %+v err=%v", overrides, err)
	}
}

func TestGetManualMappingForAniListAndCategoryUpdate(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "manual-mapping.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()

	ctx := context.Background()
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "auto key",
		AniListID:       500,
		ManualOverride:  false,
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("auto mapping upsert failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{
		NormalizedTitle: "manual key",
		AniListID:       500,
		ManualOverride:  true,
		UpdatedAt:       50,
	}); err != nil {
		t.Fatalf("manual mapping upsert failed: %v", err)
	}
	rows, err := s.ListTitleMappingsForAniList(ctx, 500)
	if err != nil || len(rows) != 2 || rows[0].NormalizedTitle != "manual key" {
		t.Fatalf("expected manual key first among 2 rows, got %+v err=%v", rows, err)
	}
	if none, err := s.ListTitleMappingsForAniList(ctx, 999); err != nil || len(none) != 0 {
		t.Fatalf("expected empty slice for unknown AniList, got %+v err=%v", none, err)
	}

	h1 := "1212121212121212121212121212121212121212"
	if err := s.UpsertTorrents(ctx, []TorrentRecord{{
		InfoHash: h1,
		Title:    "Sample Series Vol. 01",
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := s.UpdateTorrentCategory(ctx, h1, ""); err != nil {
		t.Fatalf("UpdateTorrentCategory empty failed: %v", err)
	}
	if got, err := s.GetTorrentByInfoHash(ctx, h1); err != nil || got == nil || got.Category != "" {
		t.Fatalf("expected empty category, got %+v err=%v", got, err)
	}
	if err := s.UpdateTorrentCategory(ctx, h1, "3_3"); err != nil {
		t.Fatalf("UpdateTorrentCategory raw failed: %v", err)
	}
	if got, err := s.GetTorrentByInfoHash(ctx, h1); err != nil || got == nil || got.Category != "3_3" {
		t.Fatalf("expected raw category, got %+v err=%v", got, err)
	}
	if err := s.UpdateTorrentCategory(ctx, h1, "3_0"); err == nil {
		t.Fatalf("expected invalid category 3_0 to fail")
	}
	if err := s.UpdateTorrentCategory(ctx, h1, "bad"); err == nil {
		t.Fatalf("expected invalid category bad to fail")
	}
	if err := s.UpdateTorrentCategory(ctx, "ffffffffffffffffffffffffffffffffffffffff", "3_1"); err == nil {
		t.Fatalf("expected unknown hash to fail")
	}
}

func TestListMetadataByIDsReturnsBatchResults(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Unix(1700000000, 0).UTC()
	for _, rec := range []MetadataRecord{
		{AniListID: 11, Title: "Sample Eleven", AltTitles: []string{"Alt Eleven"}, CoverURL: "https://img.example.test/11.jpg", Genres: []string{"Action"}, Status: "RELEASING", ExpiresAt: now.Add(7 * 24 * time.Hour).Unix()},
		{AniListID: 22, Title: "Sample Twenty-Two", CoverURL: "https://img.example.test/22.jpg", Status: "FINISHED", ExpiresAt: now.Add(30 * 24 * time.Hour).Unix()},
	} {
		if err := s.UpsertMetadata(ctx, rec); err != nil {
			t.Fatalf("UpsertMetadata(%d) failed: %v", rec.AniListID, err)
		}
	}
	got, err := s.ListMetadataByIDs(ctx, []int{11, 22, 999, 11, -1})
	if err != nil {
		t.Fatalf("ListMetadataByIDs failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 records, got %+v", got)
	}
	if rec, ok := got[11]; !ok || rec.Title != "Sample Eleven" || len(rec.AltTitles) != 1 || rec.AltTitles[0] != "Alt Eleven" || rec.Status != "RELEASING" {
		t.Fatalf("unexpected record 11: %+v ok=%v", rec, ok)
	}
	if rec, ok := got[22]; !ok || rec.Title != "Sample Twenty-Two" || len(rec.Genres) != 0 {
		t.Fatalf("unexpected record 22: %+v ok=%v", rec, ok)
	}
	empty, err := s.ListMetadataByIDs(ctx, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty result for no IDs, got %+v err=%v", empty, err)
	}
}

func TestSetSettingsAppliesSetAndDeleteAtomically(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()
	ctx := context.Background()

	if err := s.SetSettings(ctx, map[string]any{"stale_key": "old"}, nil); err != nil {
		t.Fatalf("SetSettings seed failed: %v", err)
	}
	if err := s.SetSettings(ctx, map[string]any{"a": 1, "b": "two"}, []string{"stale_key", "missing_key"}); err != nil {
		t.Fatalf("SetSettings failed: %v", err)
	}
	all, err := s.GetAllSettings(ctx)
	if err != nil {
		t.Fatalf("GetAllSettings failed: %v", err)
	}
	if len(all) != 2 || string(all["a"]) != "1" || string(all["b"]) != `"two"` {
		t.Fatalf("unexpected settings after SetSettings: %v", all)
	}

	// An unmarshalable value must abort before anything is written.
	if err := s.SetSettings(ctx, map[string]any{"c": 3, "bad": make(chan int)}, []string{"a"}); err == nil {
		t.Fatalf("expected marshal error")
	}
	all, _ = s.GetAllSettings(ctx)
	if len(all) != 2 || string(all["a"]) != "1" {
		t.Fatalf("failed SetSettings must not change anything, got %v", all)
	}
}

func TestEscapeLikeEscapesWildcards(t *testing.T) {
	if got, want := escapeLike(`100%_a\b`), `100\%\_a\\b`; got != want {
		t.Fatalf("escapeLike = %q, want %q", got, want)
	}
}

func TestQueryTitleMappingsTreatsWildcardsLiterally(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{NormalizedTitle: "sample 100% series", AniListID: 1, ManualOverride: true}); err != nil {
		t.Fatalf("UpsertTitleMapping literal failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{NormalizedTitle: "sample 1000 series", AniListID: 2, ManualOverride: true}); err != nil {
		t.Fatalf("UpsertTitleMapping other failed: %v", err)
	}
	page, err := s.QueryTitleMappings(ctx, TitleMappingQuery{Query: "100%", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("QueryTitleMappings failed: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].NormalizedTitle != "sample 100% series" {
		t.Fatalf("expected only literal percent match, got %+v", page)
	}
}

func TestGetCacheStatsAggregatesCountsAndP2PBytes(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()
	ctx := context.Background()
	h1 := "a111111111111111111111111111111111111111"
	h2 := "a222222222222222222222222222222222222222"
	if err := s.UpsertTorrents(ctx, []TorrentRecord{{InfoHash: h1, Title: "Sample Series", RawMetainfo: []byte("d4:infod4:name6:Sampleee"), Category: "3_1", Size: 100}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := s.ReplaceTorrentFiles(ctx, h1, []TorrentFileRecord{{InfoHash: h1, FileIndex: 0, Path: "sample.cbz", Size: 100, IsArchive: true}}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	if err := s.UpsertMetadata(ctx, MetadataRecord{AniListID: 55, Title: "Sample Series", ExpiresAt: 1<<62 - 1}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	if err := s.UpsertTitleMapping(ctx, TitleMappingRecord{NormalizedTitle: "sample series", AniListID: 55, ManualOverride: true}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	if err := s.SetNyaaQueryCache(ctx, "key", []int64{1}, false, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("SetNyaaQueryCache failed: %v", err)
	}
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{InfoHash: h1, State: "downloading", BytesDone: 100, Pinned: false}); err != nil {
		t.Fatalf("UpsertP2PTorrent unpinned failed: %v", err)
	}
	if err := s.UpsertP2PTorrent(ctx, P2PTorrentRecord{InfoHash: h2, State: "completed", BytesDone: 200, Pinned: true}); err != nil {
		t.Fatalf("UpsertP2PTorrent pinned failed: %v", err)
	}
	if err := s.UpsertDebridCache(ctx, []DebridCacheRecord{{Provider: "torbox", InfoHash: h1, Cached: true, ExpiresAt: time.Now().Add(time.Hour).Unix()}}); err != nil {
		t.Fatalf("UpsertDebridCache failed: %v", err)
	}

	stats, err := s.GetCacheStats(ctx)
	if err != nil {
		t.Fatalf("GetCacheStats failed: %v", err)
	}
	if stats.TorrentsCount != 1 || stats.MetainfoCount != 1 || stats.TorrentFilesCount != 1 ||
		stats.NyaaQueryCache != 1 || stats.MetadataCacheCount != 1 || stats.DebridCacheCount != 1 ||
		stats.TitleMappingsCount != 1 || stats.P2PUnpinnedCount != 1 || stats.P2PUnpinnedBytes != 100 ||
		stats.P2PPinnedCount != 1 || stats.P2PPinnedBytes != 200 {
		t.Fatalf("unexpected cache stats: %+v", stats)
	}
}

func TestPruneUnusedTorrentsPreservesManualOverrides(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "prune-overrides.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer s.Close()
	ctx := context.Background()

	hUnused := "b111111111111111111111111111111111111111"
	hMapped := "b222222222222222222222222222222222222222"
	hRelease := "b333333333333333333333333333333333333333"
	if err := s.UpsertTorrents(ctx, []TorrentRecord{
		{InfoHash: hUnused, Title: "Unused Sample", Category: "3_1"},
		{InfoHash: hMapped, Title: "Mapped Sample", Category: "3_1"},
		{InfoHash: hRelease, Title: "Release Override Sample", Category: "3_1"},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := s.UpsertTorrentMapping(ctx, TorrentMappingRecord{InfoHash: hMapped, AniListID: 777}); err != nil {
		t.Fatalf("UpsertTorrentMapping failed: %v", err)
	}
	if err := s.UpsertReleaseOverride(ctx, ReleaseOverrideRecord{
		InfoHash:       hRelease,
		ReleaseKey:     "file:0",
		VolumeOverride: "2",
		VolumeSet:      true,
	}); err != nil {
		t.Fatalf("UpsertReleaseOverride failed: %v", err)
	}

	pruned, err := s.PruneUnusedTorrents(ctx)
	if err != nil {
		t.Fatalf("PruneUnusedTorrents failed: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("expected 1 unused torrent pruned, got %d", pruned)
	}
	if got, _ := s.GetTorrentByInfoHash(ctx, hUnused); got != nil {
		t.Fatalf("expected unused torrent deleted")
	}
	if got, _ := s.GetTorrentByInfoHash(ctx, hMapped); got == nil {
		t.Fatalf("expected torrent with torrent_mappings preserved")
	}
	if got, _ := s.GetTorrentByInfoHash(ctx, hRelease); got == nil {
		t.Fatalf("expected torrent with release_overrides preserved")
	}
	if tm, _ := s.GetTorrentMapping(ctx, hMapped); tm == nil || tm.AniListID != 777 {
		t.Fatalf("expected torrent mapping preserved, got %+v", tm)
	}
	if ov, _ := s.ListReleaseOverrides(ctx, hRelease); len(ov) != 1 {
		t.Fatalf("expected release override preserved, got %+v", ov)
	}
}
