// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/store"
)

func TestTorrentMatchOverrideSeparatesTorrentFromSeries(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-torrent-match.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "4141414141414141414141414141414141414141"
	h2 := "4242424242424242424242424242424242424242"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: h1, Title: "[GroupA] Sample Series Vol. 01 (CBZ)", Category: "3_1", Size: 100},
		{InfoHash: h2, Title: "[GroupA] Sample Series Vol. 02 (CBZ)", Category: "3_1", Size: 100},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, h1, []store.TorrentFileRecord{{
		InfoHash: h1, FileIndex: 0, Path: "Sample Series Vol. 01.cbz", Size: 100, ParsedVolume: "1", IsArchive: true,
	}}); err != nil {
		t.Fatalf("ReplaceTorrentFiles h1 failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, h2, []store.TorrentFileRecord{{
		InfoHash: h2, FileIndex: 0, Path: "Sample Series Vol. 02.cbz", Size: 100, ParsedVolume: "2", IsArchive: true,
	}}); err != nil {
		t.Fatalf("ReplaceTorrentFiles h2 failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample series", AniListID: 555, ManualOverride: true, UpdatedAt: 100,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 555, Title: "Sample Series", CoverURL: "https://img.example.test/555.jpg", ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata 555 failed: %v", err)
	}
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 777, Title: "Other Series", CoverURL: "https://img.example.test/777.jpg", ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata 777 failed: %v", err)
	}
	enricher := &fakeEnricher{byID: map[int]metadata.SeriesMetadata{
		555: {AniListID: 555, Title: "Sample Series", CoverURL: "https://img.example.test/555.jpg"},
		777: {AniListID: 777, Title: "Other Series", CoverURL: "https://img.example.test/777.jpg"},
	}}
	svc := NewService(st, nil, enricher)

	entries := []LibraryEntry{
		{InfoHash: h1, Title: "[GroupA] Sample Series Vol. 01 (CBZ)", Category: "3_1", Size: 100, State: "completed"},
		{InfoHash: h2, Title: "[GroupA] Sample Series Vol. 02 (CBZ)", Category: "3_1", Size: 100, State: "completed"},
	}
	before, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local"})
	if err != nil || before.Total != 1 || before.Items[0].ID != "al:555" || len(before.Items[0].Torrents) != 2 {
		t.Fatalf("unexpected library before override: %+v err=%v", before, err)
	}

	if err := svc.UpdateTorrentMatch(ctx, h1, 777); err != nil {
		t.Fatalf("UpdateTorrentMatch failed: %v", err)
	}
	if got := svc.ResolveSeriesForTorrent(ctx, h1, ""); got != "al:777" {
		t.Fatalf("expected h1 resolved to al:777, got %q", got)
	}
	if got := svc.ResolveSeriesForTorrent(ctx, h2, ""); got != "al:555" {
		t.Fatalf("expected h2 resolved to al:555, got %q", got)
	}

	after, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local"})
	if err != nil || after.Total != 2 {
		t.Fatalf("expected two series groups after override, got %+v err=%v", after, err)
	}
	byID := map[string]LibrarySeries{}
	for _, item := range after.Items {
		byID[item.ID] = item
	}
	other, ok := byID["al:777"]
	if !ok || other.TorrentCount != 1 || len(other.Torrents) != 1 || other.HasMapping || other.ManualOverride {
		t.Fatalf("unexpected al:777 group: %+v", other)
	}
	if other.Torrents[0].InfoHash != h1 || other.Torrents[0].AniListID != 777 || !other.Torrents[0].HasTorrentOverride {
		t.Fatalf("expected h1 override metadata, got %+v", other.Torrents[0])
	}
	original, ok := byID["al:555"]
	if !ok || original.TorrentCount != 1 || len(original.Torrents) != 1 || original.Torrents[0].InfoHash != h2 || original.Torrents[0].HasTorrentOverride {
		t.Fatalf("unexpected al:555 group: %+v", original)
	}

	originalReleases, err := svc.GetReleases(ctx, "al:555", ReleasesOptions{})
	if err != nil {
		t.Fatalf("GetReleases al:555 failed: %v", err)
	}
	for _, r := range originalReleases {
		if r.InfoHash == h1 {
			t.Fatalf("expected h1 excluded from al:555 releases, got %+v", r)
		}
	}
	if len(originalReleases) != 1 || originalReleases[0].InfoHash != h2 {
		t.Fatalf("expected only h2 release under al:555, got %+v", originalReleases)
	}
	otherReleases, err := svc.GetReleases(ctx, "al:777", ReleasesOptions{})
	if err != nil {
		t.Fatalf("GetReleases al:777 failed: %v", err)
	}
	if len(otherReleases) != 1 || otherReleases[0].InfoHash != h1 {
		t.Fatalf("expected h1 release under al:777, got %+v", otherReleases)
	}

	if err := svc.UpdateTorrentMatch(ctx, h1, 0); err != nil {
		t.Fatalf("UpdateTorrentMatch unmatched failed: %v", err)
	}
	if got := svc.ResolveSeriesForTorrent(ctx, h1, ""); got != FormatNyaaSeriesID("sample series") {
		t.Fatalf("expected h1 explicit unmatched series, got %q", got)
	}
	unmatched, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local"})
	if err != nil || unmatched.Total != 2 {
		t.Fatalf("expected matched and unmatched groups, got %+v err=%v", unmatched, err)
	}
	byID = map[string]LibrarySeries{}
	for _, item := range unmatched.Items {
		byID[item.ID] = item
	}
	unmatchedGroup, ok := byID[FormatNyaaSeriesID("sample series")]
	if !ok || unmatchedGroup.TorrentCount != 1 || len(unmatchedGroup.Torrents) != 1 {
		t.Fatalf("unexpected unmatched group: %+v", unmatchedGroup)
	}
	if unmatchedGroup.Torrents[0].InfoHash != h1 || unmatchedGroup.Torrents[0].AniListID != 0 || !unmatchedGroup.Torrents[0].HasTorrentOverride {
		t.Fatalf("expected explicit unmatched torrent metadata, got %+v", unmatchedGroup.Torrents[0])
	}
	otherReleases, err = svc.GetReleases(ctx, "al:777", ReleasesOptions{})
	if err != nil || len(otherReleases) != 0 {
		t.Fatalf("expected no releases under al:777 after unmatch, got %+v err=%v", otherReleases, err)
	}
	originalReleases, err = svc.GetReleases(ctx, "al:555", ReleasesOptions{})
	if err != nil || len(originalReleases) != 1 || originalReleases[0].InfoHash != h2 {
		t.Fatalf("expected only h2 under al:555 after unmatch, got %+v err=%v", originalReleases, err)
	}
	if err := svc.UpdateTorrentMatch(ctx, h1, 777); err != nil {
		t.Fatalf("UpdateTorrentMatch restore failed: %v", err)
	}

	if err := svc.UpdateTorrentCategory(ctx, h1, "3_2"); err != nil {
		t.Fatalf("UpdateTorrentCategory failed: %v", err)
	}
	if mapping, err := st.GetTorrentMapping(ctx, h1); err != nil || mapping == nil || mapping.AniListID != 777 {
		t.Fatalf("expected torrent match preserved across category change, got %+v err=%v", mapping, err)
	}

	if err := svc.ResetTorrentMatch(ctx, h1); err != nil {
		t.Fatalf("ResetTorrentMatch failed: %v", err)
	}
	if got := svc.ResolveSeriesForTorrent(ctx, h1, ""); got != "al:555" {
		t.Fatalf("expected h1 to fall back to al:555 after reset, got %q", got)
	}
	afterReset, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local"})
	if err != nil || afterReset.Total != 1 || afterReset.Items[0].ID != "al:555" || len(afterReset.Items[0].Torrents) != 2 {
		t.Fatalf("unexpected library after reset: %+v err=%v", afterReset, err)
	}
	for _, torrent := range afterReset.Items[0].Torrents {
		if torrent.HasTorrentOverride {
			t.Fatalf("expected no torrent overrides after reset: %+v", torrent)
		}
	}

	if err := svc.UpdateTorrentMatch(ctx, "ffffffffffffffffffffffffffffffffffffffff", 555); err == nil {
		t.Fatalf("expected unknown torrent to fail")
	}
	if err := svc.UpdateTorrentMatch(ctx, h1, -1); err == nil {
		t.Fatalf("expected negative anilistId to fail")
	}
	if err := svc.ResetTorrentMatch(ctx, "ffffffffffffffffffffffffffffffffffffffff"); err == nil {
		t.Fatalf("expected reset unknown torrent to fail")
	}
}
