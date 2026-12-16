// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

func browseHTMLForTorrent(hash, title string) string {
	return `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/101">` + title + `</a></td>
		<td><a href="/download/101.torrent">dl</a><a href="magnet:?xt=urn:btih:` + hash + `">m</a></td>
		<td>20.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>50</td><td>2</td><td>100</td>
	</tr>
</tbody></table></body></html>`
}

func newResolverTestService(t *testing.T, st *store.Store, enricher metadata.MetadataEnricher, page string) *Service {
	t.Helper()
	client := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewBufferString(page))}, nil
		}),
	})
	return NewService(st, client, enricher)
}

func TestBrowsePerTorrentOverrideUsesPreferredCustomCover(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "resolver-override-cover.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "a111111111111111111111111111111111111111"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category: nyaa.CategoryEnglish,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	now := time.Now().UTC()
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 777,
		Title:     "Official Seven",
		CoverURL:  "https://img.example.test/777.jpg",
		Status:    "RELEASING",
		ExpiresAt: now.Add(24 * time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "alternate seven key",
		AniListID:       777,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/custom-777.jpg",
		DisplayTitle:    "Ignored Display Title",
		UpdatedAt:       200,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}
	if err := st.UpsertTorrentMapping(ctx, store.TorrentMappingRecord{
		InfoHash:  hash,
		AniListID: 777,
		UpdatedAt: 100,
	}); err != nil {
		t.Fatalf("UpsertTorrentMapping failed: %v", err)
	}

	svc := newResolverTestService(t, st, nil, browseHTMLForTorrent(hash, "[GroupA] Sample Series Vol. 01 (CBZ)"))
	res, err := svc.Browse(ctx, BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("expected 1 item, got %+v", res.Items)
	}
	item := res.Items[0]
	if item.ID != "al:777" || !item.Matched || item.Title != "Official Seven" {
		t.Fatalf("unexpected matched item: %+v", item)
	}
	if item.CoverURL != "https://img.example.test/custom-777.jpg" {
		t.Fatalf("expected preferred custom cover on per-torrent override, got %q", item.CoverURL)
	}
}

func TestBrowseExplicitUnmatchKeepsMappingPresentation(t *testing.T) {
	for _, tc := range []struct {
		name         string
		mappingID    int
		displayTitle string
		customCover  string
	}{
		{name: "unmatched mapping", mappingID: 0, displayTitle: "Custom Unmatched Title", customCover: "https://img.example.test/unmatched.jpg"},
		{name: "matched key mapping", mappingID: 555, displayTitle: "Series Custom Title", customCover: "https://img.example.test/series-custom.jpg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "resolver-unmatch.db"))
			if err != nil {
				t.Fatalf("Open store failed: %v", err)
			}
			defer st.Close()

			ctx := context.Background()
			hash := "a222222222222222222222222222222222222222"
			if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
				InfoHash: hash,
				Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
				Category: nyaa.CategoryEnglish,
			}}); err != nil {
				t.Fatalf("UpsertTorrents failed: %v", err)
			}
			if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
				NormalizedTitle: "sample series",
				AniListID:       tc.mappingID,
				ManualOverride:  true,
				DisplayTitle:    tc.displayTitle,
				CustomCoverURL:  tc.customCover,
				UpdatedAt:       100,
			}); err != nil {
				t.Fatalf("UpsertTitleMapping failed: %v", err)
			}
			if err := st.UpsertTorrentMapping(ctx, store.TorrentMappingRecord{
				InfoHash:  hash,
				AniListID: 0,
				UpdatedAt: 100,
			}); err != nil {
				t.Fatalf("UpsertTorrentMapping failed: %v", err)
			}

			svc := newResolverTestService(t, st, nil, browseHTMLForTorrent(hash, "[GroupA] Sample Series Vol. 01 (CBZ)"))
			res, err := svc.Browse(ctx, BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
			if err != nil {
				t.Fatalf("Browse failed: %v", err)
			}
			if len(res.Items) != 1 {
				t.Fatalf("expected 1 item, got %+v", res.Items)
			}
			item := res.Items[0]
			if item.ID != FormatNyaaSeriesID("sample series") || item.Matched {
				t.Fatalf("expected explicit unmatched series, got %+v", item)
			}
			if item.Title != tc.displayTitle {
				t.Fatalf("expected display title %q, got %q", tc.displayTitle, item.Title)
			}
			if item.CoverURL != tc.customCover {
				t.Fatalf("expected custom cover %q, got %q", tc.customCover, item.CoverURL)
			}
		})
	}
}

func TestMatchedSeriesDetailPrefersManualMappingTieBreak(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "resolver-preferred-mapping.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 888,
		Title:     "Canonical Title",
		CoverURL:  "https://img.example.test/888.jpg",
		ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	// Newer auto mapping with a custom cover must lose to the manual mapping.
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "zzz auto key",
		AniListID:       888,
		ManualOverride:  false,
		CustomCoverURL:  "https://img.example.test/auto-newer.jpg",
		UpdatedAt:       500,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping auto failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "aaa old manual",
		AniListID:       888,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/manual-old.jpg",
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping manual old failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "bbb new manual",
		AniListID:       888,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/manual-new.jpg",
		UpdatedAt:       200,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping manual new failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	detail, err := svc.GetSeries(ctx, "al:888")
	if err != nil {
		t.Fatalf("GetSeries failed: %v", err)
	}
	if detail.Title != "Canonical Title" || !detail.ManualOverride {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if detail.CoverURL != "https://img.example.test/manual-new.jpg" {
		t.Fatalf("expected newest manual mapping custom cover, got %q", detail.CoverURL)
	}
}

func TestMultiKeySeriesPreservesCustomCoverAcrossGetSeriesBrowseAndLibrary(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "resolver-multikey-cover.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "a333333333333333333333333333333333333333"
	title := "[GroupA] Anthology Newer Key Vol. 01 (CBZ)"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		Title:    title,
		Category: nyaa.CategoryEnglish,
		Size:     1234,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID: 889,
		Title:     "Canonical Anthology",
		CoverURL:  "https://img.example.test/889.jpg",
		ExpiresAt: 1<<62 - 1,
	}); err != nil {
		t.Fatalf("UpsertMetadata failed: %v", err)
	}
	// Older manual row carries a custom cover; newer manual alias leaves custom cover blank.
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "anthology older key",
		AniListID:       889,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/older-custom.jpg",
		DisplayTitle:    "Older Alias Display",
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping older failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "anthology newer key",
		AniListID:       889,
		ManualOverride:  true,
		CustomCoverURL:  "",
		DisplayTitle:    "",
		UpdatedAt:       200,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping newer failed: %v", err)
	}

	svc := newResolverTestService(t, st, nil, browseHTMLForTorrent(hash, title))

	detail, err := svc.GetSeries(ctx, "al:889")
	if err != nil {
		t.Fatalf("GetSeries failed: %v", err)
	}
	if !detail.ManualOverride || detail.CoverURL != "https://img.example.test/older-custom.jpg" {
		t.Fatalf("expected custom cover preserved in GetSeries, got %+v", detail)
	}

	browseRes, err := svc.Browse(ctx, BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	if len(browseRes.Items) != 1 || browseRes.Items[0].ID != "al:889" {
		t.Fatalf("unexpected browse items: %+v", browseRes.Items)
	}
	if browseRes.Items[0].CoverURL != "https://img.example.test/older-custom.jpg" {
		t.Fatalf("expected custom cover preserved in Browse, got %q", browseRes.Items[0].CoverURL)
	}

	libPage, err := svc.ListLibrary(ctx, []LibraryEntry{{
		InfoHash: hash,
		Title:    title,
		Category: nyaa.CategoryEnglish,
		Size:     1234,
		State:    "completed",
	}}, LibraryQuery{Scope: "local"})
	if err != nil {
		t.Fatalf("ListLibrary failed: %v", err)
	}
	if len(libPage.Items) != 1 || libPage.Items[0].ID != "al:889" {
		t.Fatalf("unexpected library items: %+v", libPage.Items)
	}
	item := libPage.Items[0]
	if !item.HasMapping || !item.ManualOverride ||
		item.CustomCoverURL != "https://img.example.test/older-custom.jpg" ||
		item.CoverURL != "https://img.example.test/older-custom.jpg" {
		t.Fatalf("expected custom cover and manual flag preserved in ListLibrary, got %+v", item)
	}
}

func TestResolveTitlePreservesExistingMatchOnTransientGetMangaError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		manual bool
	}{
		{name: "auto mapping", manual: false},
		{name: "manual mapping", manual: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := store.Open(filepath.Join(t.TempDir(), "resolver-transient-err.db"))
			if err != nil {
				t.Fatalf("Open store failed: %v", err)
			}
			defer st.Close()

			ctx := context.Background()
			hash := "a444444444444444444444444444444444444444"
			title := "[GroupA] Sample Series Vol. 01 (CBZ)"
			if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
				NormalizedTitle: "sample series",
				AniListID:       910,
				ManualOverride:  tc.manual,
				UpdatedAt:       100,
			}); err != nil {
				t.Fatalf("UpsertTitleMapping failed: %v", err)
			}

			// Enricher has no entry for 910 so GetMangaByID fails transiently, and MatchTitle misses.
			enricher := &fakeEnricher{
				byID:    map[int]metadata.SeriesMetadata{},
				byTitle: map[string]metadata.SeriesMetadata{},
			}
			svc := newResolverTestService(t, st, enricher, browseHTMLForTorrent(hash, title))

			res, err := svc.Browse(ctx, BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
			if err != nil {
				t.Fatalf("Browse failed: %v", err)
			}
			if len(res.Items) != 1 {
				t.Fatalf("expected 1 item, got %+v", res.Items)
			}
			if res.Items[0].ID != "al:910" || !res.Items[0].Matched {
				t.Fatalf("expected existing match al:910 preserved on transient metadata error, got %+v", res.Items[0])
			}
			if enricher.matchCalls != 0 {
				t.Fatalf("expected MatchTitle not called when mapping already matched, got %d", enricher.matchCalls)
			}

			got, err := st.GetTitleMapping(ctx, "sample series")
			if err != nil || got == nil || got.AniListID != 910 || got.ManualOverride != tc.manual {
				t.Fatalf("expected stored title mapping preserved, got %+v err=%v", got, err)
			}
		})
	}
}

func TestBrowseSkipsMatchTitleWhenNormFullyOverriddenByTorrentMappings(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "resolver-skip-match.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "a555555555555555555555555555555555555555"
	title := "[GroupA] Overridden Series Vol. 01 (CBZ)"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		Title:    title,
		Category: nyaa.CategoryEnglish,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertTorrentMapping(ctx, store.TorrentMappingRecord{
		InfoHash:  hash,
		AniListID: 777,
		UpdatedAt: 100,
	}); err != nil {
		t.Fatalf("UpsertTorrentMapping failed: %v", err)
	}
	enricher := &fakeEnricher{
		byID: map[int]metadata.SeriesMetadata{
			777: {AniListID: 777, Title: "Target Seven", CoverURL: "https://img.example.test/777.jpg"},
		},
		byTitle: map[string]metadata.SeriesMetadata{},
	}
	svc := newResolverTestService(t, st, enricher, browseHTMLForTorrent(hash, title))

	res, err := svc.Browse(ctx, BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != "al:777" {
		t.Fatalf("expected al:777 from torrent override, got %+v", res.Items)
	}
	if enricher.matchCalls != 0 {
		t.Fatalf("expected 0 MatchTitle calls when all torrents for norm have overrides, got %d", enricher.matchCalls)
	}
}

func TestCacheMappingUpdatesInPlaceAndPreservesAutoFields(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "resolver-cache-mapping.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "auto series",
		AniListID:       500,
		ManualOverride:  false,
		CustomCoverURL:  "https://img.example.test/keep.jpg",
		DisplayTitle:    "Keep Display",
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping auto failed: %v", err)
	}
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "locked series",
		AniListID:       600,
		ManualOverride:  true,
		CustomCoverURL:  "https://img.example.test/locked.jpg",
		UpdatedAt:       100,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping locked failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	r := svc.newResolver(ctx, resolverOptions{prefetchMappings: true})
	if r.loadErr != nil {
		t.Fatalf("unexpected loadErr: %v", r.loadErr)
	}

	// Automatic update for auto series must update in-place and preserve existing cover & display title.
	r.cacheMapping(store.TitleMappingRecord{
		NormalizedTitle: "auto series",
		AniListID:       501,
		ManualOverride:  false,
		UpdatedAt:       200,
	})
	if len(r.mappings) != 2 {
		t.Fatalf("expected in-place update without duplicates, got %d mappings", len(r.mappings))
	}
	gotAuto := r.mappingForNorm("auto series")
	if gotAuto == nil || gotAuto.AniListID != 501 ||
		gotAuto.CustomCoverURL != "https://img.example.test/keep.jpg" ||
		gotAuto.DisplayTitle != "Keep Display" {
		t.Fatalf("expected preserved custom cover/display title on auto update, got %+v", gotAuto)
	}
	if len(r.mappingsForAniList(500)) != 0 || len(r.mappingsForAniList(501)) != 1 {
		t.Fatalf("expected AniList index updated from 500 to 501: old=%+v new=%+v", r.mappingsForAniList(500), r.mappingsForAniList(501))
	}

	// Automatic update must never overwrite a manual override.
	r.cacheMapping(store.TitleMappingRecord{
		NormalizedTitle: "locked series",
		AniListID:       0,
		ManualOverride:  false,
		UpdatedAt:       300,
	})
	gotLocked := r.mappingForNorm("locked series")
	if gotLocked == nil || gotLocked.AniListID != 600 || !gotLocked.ManualOverride {
		t.Fatalf("expected manual override protected from automatic cache update, got %+v", gotLocked)
	}
}

func TestResolveSeriesForTorrentsBatch(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "resolver-batch-torrents.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hOverride := "b111111111111111111111111111111111111111"
	hUnmatch := "b222222222222222222222222222222222222222"
	hCategory := "b333333333333333333333333333333333333333"
	hFallback := "b444444444444444444444444444444444444444"

	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: hOverride, Title: "Overridden Series Vol. 01", Category: nyaa.CategoryEnglish},
		{InfoHash: hUnmatch, Title: "Sample Series Vol. 01", Category: nyaa.CategoryEnglish},
		{InfoHash: hCategory, Title: "[Group] 01-02 v01-v02", Category: nyaa.CategoryRaw},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.UpsertTitleMappings(ctx, []store.TitleMappingRecord{
		{NormalizedTitle: "sample series", AniListID: 555, ManualOverride: true, UpdatedAt: 100},
		{NormalizedTitle: "01 02", AniListID: 888, ManualOverride: true, UpdatedAt: 100},
	}); err != nil {
		t.Fatalf("UpsertTitleMappings failed: %v", err)
	}
	if err := st.UpsertTorrentMapping(ctx, store.TorrentMappingRecord{
		InfoHash:  hOverride,
		AniListID: 777,
		UpdatedAt: 100,
	}); err != nil {
		t.Fatalf("UpsertTorrentMapping override failed: %v", err)
	}
	if err := st.UpsertTorrentMapping(ctx, store.TorrentMappingRecord{
		InfoHash:  hUnmatch,
		AniListID: 0,
		UpdatedAt: 100,
	}); err != nil {
		t.Fatalf("UpsertTorrentMapping unmatch failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	got := svc.ResolveSeriesForTorrents(ctx, []TorrentSeriesLookup{
		{InfoHash: "B111111111111111111111111111111111111111", FallbackTitle: "Ignored"},
		{InfoHash: hOverride, FallbackTitle: "Duplicate"},
		{InfoHash: hUnmatch, FallbackTitle: ""},
		{InfoHash: hCategory, FallbackTitle: ""},
		{InfoHash: hFallback, FallbackTitle: "Standalone Indie Vol. 01"},
		{InfoHash: "   ", FallbackTitle: "No Hash"},
	})

	want := map[string]string{
		hOverride: "al:777",
		hUnmatch:  FormatNyaaSeriesID("sample series"),
		hCategory: "al:888",
		hFallback: FormatNyaaSeriesID("standalone indie"),
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected batch result size: got %+v, want %+v", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Fatalf("batch[%s] = %q, want %q", k, got[k], w)
		}
	}
}
