// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

func TestIsLargeTorrentSizeBoundary(t *testing.T) {
	if isLargeTorrentSize(largeTorrentMaxBytes) {
		t.Fatalf("expected exactly 100 GiB (%d) to not be large", largeTorrentMaxBytes)
	}
	if !isLargeTorrentSize(largeTorrentMaxBytes + 1) {
		t.Fatalf("expected 100 GiB + 1 byte to be large")
	}
}

func TestBrowseHidesLargeTorrents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-browse.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	var rows strings.Builder
	rows.WriteString(`<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/9001">[GroupA] Huge Collection Vol. 01 (CBZ)</a></td>
		<td><a href="/download/9001.torrent">dl</a><a href="magnet:?xt=urn:btih:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee">m</a></td>
		<td>1.0 TiB</td><td data-timestamp="1700001000">2023-11-14 22:30</td><td>10</td><td>1</td><td>5</td>
	</tr>`)
	for i := 1; i <= 12; i++ {
		hash := fmt.Sprintf("%040x", i)
		fmt.Fprintf(&rows, `<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/%d">[GroupA] Synthetic Series %02d Vol. 01 (CBZ)</a></td>
		<td><a href="/download/%d.torrent">dl</a><a href="magnet:?xt=urn:btih:%s">m</a></td>
		<td>50.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>50</td><td>2</td><td>100</td>
	</tr>`, 100+i, i, 100+i, hash)
	}
	htmlPage := `<!doctype html><html><body><table class="torrent-list"><tbody>` + rows.String() + `</tbody></table></body></html>`

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(htmlPage))}, nil
		}),
	})
	svc := NewService(st, nyaaClient, &fakeEnricher{})
	res, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	if len(res.Items) != 12 || res.HasNextPage {
		t.Fatalf("expected 12 normal series on page 1, got len=%d hasNext=%v items=%+v", len(res.Items), res.HasNextPage, res.Items)
	}
	normalCount := 0
	for _, item := range res.Items {
		if strings.Contains(strings.ToLower(item.Title), "huge collection") {
			t.Fatalf("expected large torrent hidden from browse, got %+v", item)
		}
		if strings.Contains(item.Title, "Synthetic Series") {
			normalCount++
		}
	}
	if normalCount != 12 {
		t.Fatalf("expected all 12 normal series on page 1, got %d: %+v", normalCount, res.Items)
	}
}

func TestBrowseRecentHidesLargeTorrents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-recent.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	normalHash := "1111111111111111111111111111111111111111"
	largeHash := "2222222222222222222222222222222222222222"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: normalHash, NyaaID: 5101, Title: "[GroupA] Small Sample Vol. 01 (CBZ)", Category: "3_1", Size: 100},
		{InfoHash: largeHash, NyaaID: 5102, Title: "[GroupA] Huge Collection Vol. 01 (CBZ)", Category: "3_1", Size: largeTorrentMaxBytes + 1},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	for i, hash := range []string{normalHash, largeHash} {
		if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
			InfoHash: hash, State: "seeding", AddedAt: int64(100 + i), LastAccessed: int64(100 + i),
		}); err != nil {
			t.Fatalf("UpsertP2PTorrent failed: %v", err)
		}
	}

	svc := NewService(st, nil, nil)
	res, err := svc.Browse(ctx, BrowseRequest{Sort: SortRecent, Page: 1})
	if err != nil {
		t.Fatalf("Browse recent failed: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("expected only the normal series in recent browse, got %+v", res.Items)
	}
	if strings.Contains(strings.ToLower(res.Items[0].Title), "huge collection") {
		t.Fatalf("expected large torrent hidden from recent browse, got %+v", res.Items[0])
	}
}

func TestGetReleasesHidesLargeTorrentsWithoutInspection(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-releases.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "3333333333333333333333333333333333333333"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		NyaaID:   5201,
		Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category: "3_1",
		Size:     largeTorrentMaxBytes + 1,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	releases, err := svc.GetReleases(ctx, "nyaa:sample-series", ReleasesOptions{})
	if err != nil {
		t.Fatalf("GetReleases failed: %v", err)
	}
	if len(releases) != 0 {
		t.Fatalf("expected large torrent hidden from series releases, got %+v", releases)
	}
}

func tooManyFileNames() []string {
	names := make([]string, 0, largeTorrentMaxFiles+1)
	for i := 0; i < largeTorrentMaxFiles+1; i++ {
		names = append(names, fmt.Sprintf("f%05d.cbz", i))
	}
	return names
}

func TestEnsureTorrentFilesRejectsTooManyFiles(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-files.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "4444444444444444444444444444444444444444"
	metaBytes := buildBatchTorrentBytes(tooManyFileNames()...)
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		NyaaID:   7101,
		Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category: "3_1",
		Size:     100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(metaBytes))}, nil
		}),
	})
	svc := NewService(st, nyaaClient, nil)
	if _, err := svc.ListReleaseUnits(ctx, hash); !errors.Is(err, ErrTorrentTooLarge) {
		t.Fatalf("expected ErrTorrentTooLarge, got %v", err)
	}
	has, err := st.HasTorrentFiles(ctx, hash)
	if err != nil || has {
		t.Fatalf("expected oversized file list not persisted, has=%v err=%v", has, err)
	}
	rec, err := st.GetTorrentByInfoHash(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetTorrentByInfoHash failed: %+v err=%v", rec, err)
	}
	if len(rec.RawMetainfo) != 0 {
		t.Fatalf("expected oversized metainfo not persisted, got %d bytes", len(rec.RawMetainfo))
	}
}

func TestReleaseUnitCapRejectsTooManyUnits(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-units.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "5555555555555555555555555555555555555555"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		NyaaID:   7201,
		Title:    "[GroupA] Sample Series (CBZ)",
		Category: "3_1",
		Size:     100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	files := make([]store.TorrentFileRecord, 0, largeTorrentMaxUnits+1)
	for i := 0; i < largeTorrentMaxUnits+1; i++ {
		files = append(files, store.TorrentFileRecord{
			InfoHash:  hash,
			FileIndex: i,
			Path:      fmt.Sprintf("Sample Series Ch. %03d/page.jpg", i),
			Size:      10,
		})
	}
	if err := st.ReplaceTorrentFiles(ctx, hash, files); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	if _, err := svc.ListReleaseUnits(ctx, hash); !errors.Is(err, ErrTorrentTooLarge) {
		t.Fatalf("expected ErrTorrentTooLarge, got %v", err)
	}
	rec, err := st.GetTorrentByInfoHash(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetTorrentByInfoHash failed: %+v err=%v", rec, err)
	}
	if expanded := svc.expandFilesToReleases(ctx, *rec, files, AvailP2PSeeded, nil); len(expanded) != 0 {
		t.Fatalf("expected release expansion skipped for too many units, got %d", len(expanded))
	}
}

func TestGetReleasesSkipsTooManyFilesWithoutFallback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-releases-files.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "6666666666666666666666666666666666666666"
	metaBytes := buildBatchTorrentBytes(tooManyFileNames()...)
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash:    hash,
		NyaaID:      7301,
		Title:       "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category:    "3_1",
		Size:        100,
		RawMetainfo: metaBytes,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	releases, err := svc.GetReleases(ctx, "nyaa:sample-series", ReleasesOptions{})
	if err != nil {
		t.Fatalf("GetReleases failed: %v", err)
	}
	if len(releases) != 0 {
		t.Fatalf("expected no release/fallback for too many files, got %+v", releases)
	}
}

func TestListReleaseUnitsRejectsLargeTorrent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-units-size.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "7777777777777777777777777777777777777777"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		NyaaID:   7401,
		Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category: "3_1",
		Size:     largeTorrentMaxBytes + 1,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	if _, err := svc.ListReleaseUnits(ctx, hash); !errors.Is(err, ErrTorrentTooLarge) {
		t.Fatalf("expected ErrTorrentTooLarge, got %v", err)
	}
}

func TestSearchIndexerFlagsLargeTorrentAndSkipsImportInspection(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-indexer.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "e222222222222222222222222222222222222222"
	htmlPage := `<!doctype html><html><body><table class="torrent-list"><tbody>
<tr>
  <td><a href="/?c=3_1"></a></td>
  <td><a href="/view/8801">[GroupA] Huge Collection Vol. 01 (CBZ)</a></td>
  <td><a href="/download/8801.torrent">dl</a><a href="magnet:?xt=urn:btih:` + hash + `">m</a></td>
  <td>1.0 TiB</td>
  <td data-timestamp="1700000000">2023-11-14</td>
  <td>10</td><td>1</td><td>5</td>
</tr>
</tbody></table></body></html>`
	torrentRequests := 0
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, ".torrent") {
				torrentRequests++
				return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("unexpected"))}, nil
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(htmlPage))}, nil
		}),
	})
	svc := NewService(st, nyaaClient, &fakeEnricher{})
	res, err := svc.SearchIndexer(ctx, IndexerSearchRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("SearchIndexer failed: %v", err)
	}
	if len(res.Items) != 1 || !res.Items[0].Large {
		t.Fatalf("expected one large indexer item, got %+v", res.Items)
	}
	item := res.Items[0]
	imp, err := svc.ImportIndexerTorrent(ctx, store.TorrentRecord{
		InfoHash: item.InfoHash, NyaaID: item.NyaaID, Title: item.Title, Category: item.Category,
		Size: item.Size, SizeLabel: item.SizeLabel, Seeders: item.Seeders, Leechers: item.Leechers,
		Completed: item.Completed, PublishedAt: item.PublishedAt,
	}, true)
	if err != nil {
		t.Fatalf("ImportIndexerTorrent failed: %v", err)
	}
	if !imp.Large || imp.FileCount != 0 || len(imp.Releases) != 0 {
		t.Fatalf("expected metadata-only large import, got %+v", imp)
	}
	if torrentRequests != 0 {
		t.Fatalf("expected no .torrent fetch for large import, got %d requests", torrentRequests)
	}
	if _, err := svc.ListReleaseUnits(ctx, item.InfoHash); !errors.Is(err, ErrTorrentTooLarge) {
		t.Fatalf("expected ErrTorrentTooLarge for large release units, got %v", err)
	}
}

func TestListLibraryFlagsLargeTorrents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-library.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hSmall := "8888888888888888888888888888888888888888"
	hLarge := "9999999999999999999999999999999999999999"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: hSmall, NyaaID: 8901, Title: "Small Sample Vol. 01", Category: "3_1", Size: 100},
		{InfoHash: hLarge, NyaaID: 8902, Title: "Huge Collection Vol. 01", Category: "3_1", Size: largeTorrentMaxBytes + 1},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	svc := NewService(st, nil, nil)
	page, err := svc.ListLibrary(ctx, []LibraryEntry{
		{InfoHash: hSmall, Title: "Small Sample Vol. 01", Category: "3_1", Size: 100, State: "completed"},
		{InfoHash: hLarge, Title: "Huge Collection Vol. 01", Category: "3_1", Size: largeTorrentMaxBytes + 1, State: "completed"},
	}, LibraryQuery{Scope: "local"})
	if err != nil {
		t.Fatalf("ListLibrary failed: %v", err)
	}
	flags := map[string]bool{}
	for _, series := range page.Items {
		for _, torrent := range series.Torrents {
			flags[torrent.InfoHash] = torrent.Large
		}
	}
	if flags[hSmall] || !flags[hLarge] {
		t.Fatalf("expected only large torrent flagged, got %+v", flags)
	}
}

func TestEnsureTorrentFilesRejectsTooManyUnitsBeforePersist(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-units-persist.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hash := "a1234567890abcdef1234567890abcdef1234567"
	names := make([]string, 0, largeTorrentMaxUnits+1)
	for i := 0; i < largeTorrentMaxUnits+1; i++ {
		names = append(names, fmt.Sprintf("f%05d.cbz", i))
	}
	metaBytes := buildBatchTorrentBytes(names...)
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{{
		InfoHash: hash,
		NyaaID:   7501,
		Title:    "[GroupA] Sample Series Vol. 01 (CBZ)",
		Category: "3_1",
		Size:     100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(metaBytes))}, nil
		}),
	})
	svc := NewService(st, nyaaClient, nil)
	if _, err := svc.ListReleaseUnits(ctx, hash); !errors.Is(err, ErrTorrentTooLarge) {
		t.Fatalf("expected ErrTorrentTooLarge, got %v", err)
	}
	has, err := st.HasTorrentFiles(ctx, hash)
	if err != nil || has {
		t.Fatalf("expected too-many-units file list not persisted, has=%v err=%v", has, err)
	}
	rec, err := st.GetTorrentByInfoHash(ctx, hash)
	if err != nil || rec == nil {
		t.Fatalf("GetTorrentByInfoHash failed: %+v err=%v", rec, err)
	}
	if len(rec.RawMetainfo) != 0 {
		t.Fatalf("expected too-many-units metainfo not persisted, got %d bytes", len(rec.RawMetainfo))
	}
	imp, err := svc.ImportIndexerTorrent(ctx, *rec, true)
	if err != nil {
		t.Fatalf("ImportIndexerTorrent failed: %v", err)
	}
	if !imp.Large || imp.FileCount != 0 || len(imp.Releases) != 0 {
		t.Fatalf("expected metadata-only large import for too many units, got %+v", imp)
	}
}

func TestGetReleasesInspectsOversizedTorrentOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "large-once.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hLarge := strings.Repeat("a", 40)
	hNormal := strings.Repeat("b", 40)
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{InfoHash: hLarge, NyaaID: 7601, Title: "[GroupA] Sample Series Ch. 002 (CBZ)", Category: "3_1", Size: 100},
		{InfoHash: hNormal, NyaaID: 7602, Title: "[GroupA] Sample Series Vol. 01 (CBZ)", Category: "3_1", Size: 100},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	hugeMeta := buildBatchTorrentBytes(tooManyFileNames()...)
	normalMeta := buildBatchTorrentBytes("Sample Series Vol. 01.cbz")
	var mu sync.Mutex
	torrentRequests := map[string]int{}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, ".torrent") {
				mu.Lock()
				torrentRequests[r.URL.Path]++
				mu.Unlock()
				var body []byte
				switch r.URL.Path {
				case "/download/7601.torrent":
					body = hugeMeta
				case "/download/7602.torrent":
					body = normalMeta
				default:
					return &http.Response{StatusCode: 404, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("not found"))}, nil
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(body))}, nil
			}
			emptyPage := `<!doctype html><html><body><table class="torrent-list"><tbody></tbody></table></body></html>`
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(emptyPage))}, nil
		}),
	})
	svc := NewService(st, nyaaClient, nil)
	releases, err := svc.GetReleases(ctx, "nyaa:sample-series", ReleasesOptions{})
	if err != nil {
		t.Fatalf("GetReleases failed: %v", err)
	}
	if len(releases) == 0 || releases[0].InfoHash != hNormal {
		t.Fatalf("expected normal torrent release, got %+v", releases)
	}
	mu.Lock()
	hugeFetches := torrentRequests["/download/7601.torrent"]
	mu.Unlock()
	if hugeFetches != 1 {
		t.Fatalf("expected oversized torrent inspected once per GetReleases, got %d fetches", hugeFetches)
	}
}
