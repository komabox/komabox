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
