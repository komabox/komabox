// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/komabox/komabox/internal/store"
)

func TestReleaseUnitOverridesPersistAndExpand(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-release-overrides.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "1111111111111111111111111111111111111111"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		Title:    "[GroupA] Sample Series v01-v02 (Digital) (CBZ)",
		Category: "3_1",
		Size:     200,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	files := []store.TorrentFileRecord{
		{
			InfoHash:     hash,
			FileIndex:    0,
			Path:         "Sample Series v01.cbz",
			Size:         100,
			ParsedVolume: "1",
			GroupName:    "GroupA",
			IsArchive:    true,
		},
		{
			InfoHash:     hash,
			FileIndex:    1,
			Path:         "Sample Series v02.cbz",
			Size:         100,
			ParsedVolume: "2",
			GroupName:    "GroupA",
			IsArchive:    true,
		},
		{
			InfoHash:  hash,
			FileIndex: 2,
			Path:      "Sample Series Ch. 03/001.jpg",
			Size:      50,
		},
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, files); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	svc := NewService(st, nil, nil)

	units, err := svc.ListReleaseUnits(ctx, hash)
	if err != nil {
		t.Fatalf("ListReleaseUnits failed: %v", err)
	}
	if len(units) != 3 {
		t.Fatalf("expected 3 release units, got %d: %+v", len(units), units)
	}
	if units[0].ReleaseKey != "file:0" || units[0].ParsedVolume != "1" || units[0].Volume != "1" || units[0].Kind != "archive" {
		t.Fatalf("unexpected first archive unit: %+v", units[0])
	}
	dirUnit := units[2]
	if dirUnit.ReleaseKey != "dir:Sample Series Ch. 03" || dirUnit.Kind != "folder" || dirUnit.Path != "Sample Series Ch. 03" {
		t.Fatalf("unexpected folder unit: %+v", dirUnit)
	}
	if dirUnit.ParsedChapter == "" {
		t.Fatalf("expected parsed chapter for folder unit, got %+v", dirUnit)
	}

	if err := svc.UpdateReleaseUnitOverride(ctx, hash, "file:0", releaseNumberPtr("09"), nil); err != nil {
		t.Fatalf("UpdateReleaseUnitOverride volume failed: %v", err)
	}
	if err := svc.UpdateReleaseUnitOverride(ctx, hash, dirUnit.ReleaseKey, nil, releaseNumberPtr("7.5")); err != nil {
		t.Fatalf("UpdateReleaseUnitOverride folder chapter failed: %v", err)
	}

	// Simulate reinspection replacing parser-derived file rows.
	if err := st.ReplaceTorrentFiles(ctx, hash, files); err != nil {
		t.Fatalf("ReplaceTorrentFiles reinspection failed: %v", err)
	}

	units, err = svc.ListReleaseUnits(ctx, hash)
	if err != nil {
		t.Fatalf("ListReleaseUnits after update failed: %v", err)
	}
	if units[0].VolumeOverride != "09" || !units[0].VolumeOverrideSet || units[0].Volume != "09" || units[0].ChapterOverrideSet {
		t.Fatalf("unexpected overridden archive unit: %+v", units[0])
	}
	if units[2].ChapterOverride != "7.5" || !units[2].ChapterOverrideSet || units[2].Chapter != "7.5" || units[2].VolumeOverrideSet {
		t.Fatalf("unexpected overridden folder unit: %+v", units[2])
	}

	torrent, err := st.GetTorrentByInfoHash(ctx, hash)
	if err != nil || torrent == nil {
		t.Fatalf("GetTorrentByInfoHash failed: %+v err=%v", torrent, err)
	}
	expanded := svc.expandFilesToReleases(ctx, *torrent, files, AvailLocal, nil)
	var gotArchive, gotFolder *ReleaseItem
	for i := range expanded {
		switch expanded[i].FilePath {
		case "Sample Series v01.cbz":
			gotArchive = &expanded[i]
		case "Sample Series Ch. 03":
			gotFolder = &expanded[i]
		}
	}
	if gotArchive == nil || gotArchive.Volume != "09" || gotArchive.Chapter != "" || gotArchive.ChapterNumber != -1 {
		t.Fatalf("expected archive override with volume-only chapterNumber=-1, got %+v", gotArchive)
	}
	if gotFolder == nil || gotFolder.Chapter != "7.5" || gotFolder.ChapterNumber != 7.5 || gotFolder.Volume != dirUnit.ParsedVolume {
		t.Fatalf("expected folder chapter override, got %+v", gotFolder)
	}

	// Explicit empty chapter clears parsed chapter while keeping volume.
	parsedFolderVolume := units[2].ParsedVolume
	if err := svc.UpdateReleaseUnitOverride(ctx, hash, dirUnit.ReleaseKey, nil, releaseNumberPtr("")); err != nil {
		t.Fatalf("explicit empty chapter failed: %v", err)
	}
	units, err = svc.ListReleaseUnits(ctx, hash)
	if err != nil {
		t.Fatalf("ListReleaseUnits after empty chapter failed: %v", err)
	}
	if !units[2].ChapterOverrideSet || units[2].Chapter != "" || units[2].Volume != parsedFolderVolume {
		t.Fatalf("expected explicit empty chapter with parsed volume, got %+v", units[2])
	}
	expanded = svc.expandFilesToReleases(ctx, *torrent, files, AvailLocal, nil)
	for i := range expanded {
		if expanded[i].FilePath == "Sample Series Ch. 03" {
			if expanded[i].Chapter != "" || expanded[i].ChapterNumber != -1 || expanded[i].Volume != parsedFolderVolume {
				t.Fatalf("expected explicit empty chapter expansion, got %+v", expanded[i])
			}
		}
	}

	// Clearing overrides falls back to parsed metadata.
	if err := svc.UpdateReleaseUnitOverride(ctx, hash, "file:0", nil, nil); err != nil {
		t.Fatalf("clearing override failed: %v", err)
	}
	units, err = svc.ListReleaseUnits(ctx, hash)
	if err != nil {
		t.Fatalf("ListReleaseUnits after clear failed: %v", err)
	}
	if units[0].VolumeOverrideSet || units[0].Volume != "1" {
		t.Fatalf("expected parsed fallback after clear, got %+v", units[0])
	}
}

func TestGetReleasesHidesUncategorizedTorrents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-uncategorized.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "2323232323232323232323232323232323232323"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category: "",
		Size:     100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{{
		InfoHash:     hash,
		FileIndex:    0,
		Path:         "Sample Series Vol. 01.cbz",
		Size:         100,
		ParsedVolume: "1",
		IsArchive:    true,
	}}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample series",
		AniListID:       555,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 555,
		Title:     "Sample Series",
		ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	releases, err := svc.GetReleases(ctx, "al:555", ReleasesOptions{})
	if err != nil || len(releases) != 0 {
		t.Fatalf("expected uncategorized torrent hidden from series releases, got %+v err=%v", releases, err)
	}
}

func releaseNumberPtr(v string) *string {
	return &v
}

func TestUpdateReleaseUnitOverrideValidation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-release-override-invalid.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "2222222222222222222222222222222222222222"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		Title:    "[GroupB] Sample Series Ch. 002 (CBZ)",
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, []store.TorrentFileRecord{{
		InfoHash:      hash,
		FileIndex:     0,
		Path:          "Sample Series Ch. 002.cbz",
		Size:          100,
		ParsedChapter: "2",
		IsArchive:     true,
	}}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	svc := NewService(st, nil, nil)

	for _, tc := range []struct{ volume, chapter string }{
		{"-1", ""},
		{"abc", ""},
		{"1.234", ""},
		{"10000", ""},
		{"", "x"},
		{"", "1-2"},
		{"", "-2"},
	} {
		if err := svc.UpdateReleaseUnitOverride(ctx, hash, "file:0", releaseNumberPtr(tc.volume), releaseNumberPtr(tc.chapter)); err == nil {
			t.Fatalf("expected validation error for volume=%q chapter=%q", tc.volume, tc.chapter)
		}
	}
	if err := svc.UpdateReleaseUnitOverride(ctx, hash, "file:9", releaseNumberPtr("1"), nil); err == nil {
		t.Fatalf("expected unknown release key to fail")
	}
	if err := svc.UpdateReleaseUnitOverride(ctx, "ffffffffffffffffffffffffffffffffffffffff", "file:0", releaseNumberPtr("1"), nil); err == nil {
		t.Fatalf("expected unknown torrent to fail")
	}
}
