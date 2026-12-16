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

func TestDisplayTitleOverrideForFallbackSummaryAndDetail(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-display-title.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "unmatched indie story",
		AniListID:       0,
		ManualOverride:  true,
		DisplayTitle:    "Custom Indie Title",
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	res := svc.newResolver(ctx, resolverOptions{}).resolveTitle(titleSample{
		norm:            "unmatched indie story",
		rawSeriesTitle:  "Unmatched Indie Story",
		rawTorrentTitle: "Unmatched Indie Story Vol. 01",
	})
	if res.Summary.Title != "Custom Indie Title" {
		t.Fatalf("expected display title override in summary, got %q", res.Summary.Title)
	}

	detail, err := svc.GetSeries(ctx, "nyaa:unmatched-indie-story")
	if err != nil {
		t.Fatalf("GetSeries failed: %v", err)
	}
	if detail.Title != "Custom Indie Title" {
		t.Fatalf("expected display title override in detail, got %q", detail.Title)
	}
}

func TestMatchedSeriesDetailUsesManualMappingForAniList(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-matched-mapping.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	meta := metadata.SeriesMetadata{
		AniListID: 555,
		Title:     "Sample Series",
		CoverURL:  "https://img.example.test/555.jpg",
	}
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 555,
		Title:     meta.Title,
		CoverURL:  meta.CoverURL,
		ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample local key",
		AniListID:       555,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/custom.jpg",
		DisplayTitle:    "Ignored Display Title",
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}

	enricher := &fakeEnricher{
		byID: map[int]metadata.SeriesMetadata{555: meta},
	}
	svc := NewService(st, nil, enricher)
	detail, err := svc.GetSeries(ctx, "al:555")
	if err != nil {
		t.Fatalf("GetSeries failed: %v", err)
	}
	if detail.Title != "Sample Series" {
		t.Fatalf("expected canonical AniList title, got %q", detail.Title)
	}
	if !detail.ManualOverride {
		t.Fatalf("expected manual override resolved from mapping for AniList ID, got %+v", detail)
	}
	if detail.CoverURL != "https://img.example.test/custom.jpg" {
		t.Fatalf("expected custom cover from mapping for AniList ID, got %q", detail.CoverURL)
	}
}

func TestMigrateTitleMappingCopiesToNewKey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-migrate-mapping.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample old key",
		AniListID:       555,
		ManualOverride:  true,
		DisplayTitle:    "Old Display",
		CustomCoverURL:  "https://img.example.test/old.jpg",
		UpdatedAt:       123,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping old failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	if err := svc.migrateTitleMapping(ctx, "sample old key", "sample new key"); err != nil {
		t.Fatalf("migrateTitleMapping failed: %v", err)
	}
	got, err := st.GetTitleMapping(ctx, "sample new key")
	if err != nil || got == nil {
		t.Fatalf("expected copied mapping, got %+v err=%v", got, err)
	}
	if got.AniListID != 555 || !got.ManualOverride || got.DisplayTitle != "Old Display" || got.CustomCoverURL != "https://img.example.test/old.jpg" {
		t.Fatalf("unexpected copied mapping: %+v", got)
	}

	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample target key",
		AniListID:       777,
		ManualOverride:  true,
		DisplayTitle:    "Existing Target",
	}); err != nil {
		t.Fatalf("UpsertTitleMapping target failed: %v", err)
	}
	if err := svc.migrateTitleMapping(ctx, "sample old key", "sample target key"); err != nil {
		t.Fatalf("migrateTitleMapping existing target failed: %v", err)
	}
	target, err := st.GetTitleMapping(ctx, "sample target key")
	if err != nil || target == nil || target.AniListID != 777 || target.DisplayTitle != "Existing Target" {
		t.Fatalf("expected existing target mapping preserved, got %+v err=%v", target, err)
	}

	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample auto target",
		AniListID:       0,
		ManualOverride:  false,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping auto target failed: %v", err)
	}
	if err := svc.migrateTitleMapping(ctx, "sample old key", "sample auto target"); err != nil {
		t.Fatalf("migrateTitleMapping auto target failed: %v", err)
	}
	autoTarget, err := st.GetTitleMapping(ctx, "sample auto target")
	if err != nil || autoTarget == nil || autoTarget.AniListID != 555 || !autoTarget.ManualOverride || autoTarget.DisplayTitle != "Old Display" {
		t.Fatalf("expected manual override to replace auto/negative target, got %+v err=%v", autoTarget, err)
	}
}

func TestUpdateTorrentCategoryUpdatesStore(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-category.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "3434343434343434343434343434343434343434"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: h1,
		Title:    "Sample Series Vol. 01",
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	if err := svc.UpdateTorrentCategory(ctx, h1, ""); err != nil {
		t.Fatalf("UpdateTorrentCategory empty failed: %v", err)
	}
	got, err := st.GetTorrentByInfoHash(ctx, h1)
	if err != nil || got == nil || got.Category != "" {
		t.Fatalf("expected empty category, got %+v err=%v", got, err)
	}
	if err := svc.UpdateTorrentCategory(ctx, h1, "bad"); err == nil {
		t.Fatalf("expected invalid category error")
	}
	if err := svc.UpdateTorrentCategory(ctx, "ffffffffffffffffffffffffffffffffffffffff", "3_1"); err == nil {
		t.Fatalf("expected unknown hash error")
	}
}

func TestUpdateTorrentCategoryCarriesMappingAndDeletesUnusedOldKey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-category-migrate.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "3535353535353535353535353535353535353535"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: h1,
		Title:    "[Group] 01-02 v01-v02",
		Category: "3_1",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "group",
		AniListID:       555,
		ManualOverride:  true,
		DisplayTitle:    "Old Display",
		CustomCoverURL:  "https://img.example.test/old.jpg",
		UpdatedAt:       123,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	if err := svc.UpdateTorrentCategory(ctx, h1, "3_3"); err != nil {
		t.Fatalf("UpdateTorrentCategory failed: %v", err)
	}
	newMapping, err := st.GetTitleMapping(ctx, "01 02")
	if err != nil || newMapping == nil || newMapping.AniListID != 555 || !newMapping.ManualOverride || newMapping.DisplayTitle != "Old Display" || newMapping.CustomCoverURL != "https://img.example.test/old.jpg" {
		t.Fatalf("expected mapping copied to new key, got %+v err=%v", newMapping, err)
	}
	oldMapping, err := st.GetTitleMapping(ctx, "group")
	if err != nil || oldMapping != nil {
		t.Fatalf("expected unused old mapping deleted, got %+v err=%v", oldMapping, err)
	}
}

func TestUpdateTorrentCategoryKeepsOldMappingUsedByAnotherTorrent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-category-shared.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "3636363636363636363636363636363636363636"
	h2 := "3737373737373737373737373737373737373737"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: h1, Title: "[Group] 01-02 v01-v02", Category: "3_1"},
		{InfoHash: h2, Title: "[Group] 01-02 v01-v02", Category: "3_1"},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "group",
		AniListID:       555,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	if err := svc.UpdateTorrentCategory(ctx, h1, "3_3"); err != nil {
		t.Fatalf("UpdateTorrentCategory failed: %v", err)
	}
	oldMapping, err := st.GetTitleMapping(ctx, "group")
	if err != nil || oldMapping == nil || oldMapping.AniListID != 555 {
		t.Fatalf("expected old mapping kept for other torrent, got %+v err=%v", oldMapping, err)
	}
	if newMapping, err := st.GetTitleMapping(ctx, "01 02"); err != nil || newMapping == nil || newMapping.AniListID != 555 {
		t.Fatalf("expected mapping copied to new key, got %+v err=%v", newMapping, err)
	}
}

func TestResolveSeriesForTorrentUsesCategory(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-resolve-category.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	h1 := "3838383838383838383838383838383838383838"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: h1,
		Title:    "[Group] 01-02 v01-v02",
		Category: "3_3",
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "01 02",
		AniListID:       777,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	if got := svc.ResolveSeriesForTorrent(ctx, h1, ""); got != "al:777" {
		t.Fatalf("expected al:777 resolved using stored category, got %q", got)
	}
}

func TestListLibraryGroupsByMappedAniListAndFallback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-library.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 555,
		Title:     "Sample Series",
		CoverURL:  "https://img.example.test/555.jpg",
		ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample series",
		AniListID:       555,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/custom.jpg",
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping manual failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample series alt",
		AniListID:       555,
		ManualOverride:  false,
		UpdatedAt:       90,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping auto failed: %v", err)
	}

	h1 := "4545454545454545454545454545454545454545"
	h2 := "4646464646464646464646464646464646464646"
	hAlt := "4747474747474747474747474747474747474747"
	h3 := "4848484848484848484848484848484848484848"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: h1, Title: "Sample Series Vol. 01", Category: "3_1", Size: 100},
		{InfoHash: h2, Title: "Sample Series Vol. 02", Category: "3_1", Size: 200},
		{InfoHash: hAlt, Title: "Sample Series Alt Vol. 01", Category: "3_1", Size: 30},
		{InfoHash: h3, Title: "Unmatched Indie Story Vol. 01", Category: "", Size: 50},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	entries := []LibraryEntry{
		{InfoHash: h1, Title: "Sample Series Vol. 01", Category: "3_1", Size: 100, Pinned: true, State: "completed"},
		{InfoHash: h2, Title: "Sample Series Vol. 02", Category: "3_1", Size: 200, State: "completed"},
		{InfoHash: hAlt, Title: "Sample Series Alt Vol. 01", Category: "3_1", Size: 30, State: "seeding"},
		{InfoHash: h3, Title: "Unmatched Indie Story Vol. 01", Category: "", Size: 50, State: "completed"},
	}
	svc := NewService(st, nil, nil)
	page, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local"})
	if err != nil {
		t.Fatalf("ListLibrary failed: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 || page.UncategorizedCount != 1 {
		t.Fatalf("expected 2 groups and 1 uncategorized torrent, got %+v", page)
	}
	matched := page.Items[0]
	if matched.ID != "al:555" || !matched.Matched || !matched.ManualOverride || !matched.HasMapping {
		t.Fatalf("unexpected matched group: %+v", matched)
	}
	if matched.Title != "Sample Series" || matched.AniListTitle != "Sample Series" {
		t.Fatalf("unexpected matched titles: %+v", matched)
	}
	if matched.CoverURL != "https://img.example.test/custom.jpg" {
		t.Fatalf("expected custom cover, got %q", matched.CoverURL)
	}
	if matched.TorrentCount != 3 || matched.TotalBytes != 330 {
		t.Fatalf("unexpected matched counts: %+v", matched)
	}
	keys := map[string]bool{}
	for _, k := range matched.NormalizedKeys {
		keys[k] = true
	}
	if !keys["sample series"] || !keys["sample series alt"] {
		t.Fatalf("expected both normalized keys, got %v", matched.NormalizedKeys)
	}

	fallback := page.Items[1]
	if fallback.ID != "nyaa:unmatched-indie-story" || fallback.Matched || fallback.TorrentCount != 1 || fallback.HasMapping {
		t.Fatalf("unexpected fallback group: %+v", fallback)
	}
	if len(fallback.Torrents) != 1 || fallback.Torrents[0].Category != "" {
		t.Fatalf("expected uncategorized torrent, got %+v", fallback.Torrents)
	}

	byQuery, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local", Query: "indie"})
	if err != nil || byQuery.Total != 1 || byQuery.Items[0].ID != fallback.ID {
		t.Fatalf("unexpected query result: %+v err=%v", byQuery, err)
	}
	for _, filter := range []string{"unmatched", "uncategorized"} {
		res, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local", Filter: filter})
		if err != nil || res.Total != 1 || res.Items[0].ID != fallback.ID {
			t.Fatalf("filter %s unexpected: %+v err=%v", filter, res, err)
		}
	}
	manual, err := svc.ListLibrary(ctx, entries, LibraryQuery{Scope: "local", Filter: "manual"})
	if err != nil || manual.Total != 1 || manual.Items[0].ID != "al:555" {
		t.Fatalf("filter manual unexpected: %+v err=%v", manual, err)
	}
}

func TestListLibraryAllScopeIncludesMappingOnlyEntriesWithoutDuplicates(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-library-all.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 777,
		Title:     "Browse Only Sample",
		CoverURL:  "https://img.example.test/777.jpg",
		ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "browse only sample",
		AniListID:       777,
		ManualOverride:  false,
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("auto mapping failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "browse sample alt",
		AniListID:       777,
		ManualOverride:  false,
		UpdatedAt:       90,
	}); err != nil {
		t.Fatalf("alt mapping failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "custom unmatched",
		AniListID:       0,
		ManualOverride:  true,
		DisplayTitle:    "Nice Custom Name",
		UpdatedAt:       200,
	}); err != nil {
		t.Fatalf("unmatched mapping failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	local, err := svc.ListLibrary(ctx, nil, LibraryQuery{Scope: "local"})
	if err != nil || local.Total != 0 {
		t.Fatalf("expected empty local list, got %+v err=%v", local, err)
	}
	all, err := svc.ListLibrary(ctx, nil, LibraryQuery{Scope: "all"})
	if err != nil || all.Total != 2 {
		t.Fatalf("expected 2 mapping-only groups, got %+v err=%v", all, err)
	}
	byID := map[string]LibrarySeries{}
	for _, item := range all.Items {
		byID[item.ID] = item
	}
	matched, ok := byID["al:777"]
	if !ok || !matched.Matched || !matched.HasMapping || matched.TorrentCount != 0 || matched.Title != "Browse Only Sample" {
		t.Fatalf("unexpected mapping-only matched group: %+v", matched)
	}
	unmatched, ok := byID["nyaa:custom-unmatched"]
	if !ok || unmatched.Matched || !unmatched.HasMapping || !unmatched.ManualOverride || unmatched.Title != "Nice Custom Name" || unmatched.TorrentCount != 0 {
		t.Fatalf("unexpected mapping-only unmatched group: %+v", unmatched)
	}

	entry := LibraryEntry{InfoHash: "4949494949494949494949494949494949494949", Title: "Browse Only Sample Vol. 01", Category: "3_1", Size: 10, State: "completed"}
	withLocal, err := svc.ListLibrary(ctx, []LibraryEntry{entry}, LibraryQuery{Scope: "all"})
	if err != nil || withLocal.Total != 2 {
		t.Fatalf("expected 2 groups with local entry, got %+v err=%v", withLocal, err)
	}
	var merged *LibrarySeries
	for i := range withLocal.Items {
		if withLocal.Items[i].ID == "al:777" {
			merged = &withLocal.Items[i]
		}
	}
	if merged == nil || merged.TorrentCount != 1 {
		t.Fatalf("expected merged al:777 torrent group, got %+v", merged)
	}
	mergedKeys := map[string]bool{}
	for _, k := range merged.NormalizedKeys {
		mergedKeys[k] = true
	}
	if !mergedKeys["browse only sample"] || !mergedKeys["browse sample alt"] {
		t.Fatalf("expected merged normalized keys, got %v", merged.NormalizedKeys)
	}
}
