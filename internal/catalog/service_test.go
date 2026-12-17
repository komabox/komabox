// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type fakeEnricher struct {
	byTitle    map[string]metadata.SeriesMetadata
	byID       map[int]metadata.SeriesMetadata
	matchCalls int
	getCalls   int
}

func (f *fakeEnricher) SearchManga(_ context.Context, _ string, _ int) ([]metadata.SeriesMetadata, error) {
	return nil, nil
}

func (f *fakeEnricher) GetMangaByID(_ context.Context, id int) (metadata.SeriesMetadata, error) {
	f.getCalls++
	m, ok := f.byID[id]
	if !ok {
		return metadata.SeriesMetadata{}, fmt.Errorf("not found: %d", id)
	}
	return m, nil
}

func (f *fakeEnricher) MatchTitle(_ context.Context, title string) (metadata.SeriesMetadata, float64, error) {
	f.matchCalls++
	m, ok := f.byTitle[nyaa.NormalizeTitle(title)]
	if !ok {
		return metadata.SeriesMetadata{}, 0, nil
	}
	return m, 1.0, nil
}

type fakeDebrid struct {
	cached map[string]bool
}

type fakeLocalKey struct {
	hash      string
	fileIndex int
	dirPrefix string
}

type fakeLocalChecker struct {
	states map[fakeLocalKey]LocalReleaseState
}

func (f *fakeLocalChecker) CheckReleaseAvailability(_ context.Context, infoHash string, fileIndex int, dirPrefix string) LocalReleaseState {
	return f.states[fakeLocalKey{hash: infoHash, fileIndex: fileIndex, dirPrefix: dirPrefix}]
}

func (f *fakeDebrid) CheckCached(_ context.Context, hashes []string) (map[string]bool, error) {
	out := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		if f.cached[h] {
			out[h] = true
		}
	}
	return out, nil
}

func bstr(s string) string {
	return fmt.Sprintf("%d:%s", len(s), s)
}

func buildBatchTorrentBytes(files ...string) []byte {
	list := "l"
	for _, name := range files {
		list += "d6:lengthi1024e4:pathl" + bstr(name) + "ee"
	}
	list += "e"
	pieces := "01234567890123456789"
	return []byte("d4:infod5:files" + list + "4:name" + bstr("Sample Series Batch") + "12:piece lengthi262144e6:pieces" + bstr(pieces) + "ee")
}

func TestBrowseGroupingAndLazyMultiVolumeExpansion(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/101">[GroupA] Sample Series v01-v02 (Digital) (CBZ)</a></td>
		<td><a href="/download/101.torrent">dl</a><a href="magnet:?xt=urn:btih:1111111111111111111111111111111111111111">m</a></td>
		<td>200.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>50</td><td>2</td><td>100</td>
	</tr>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/102">[GroupB] Sample Series Ch. 010</a></td>
		<td><a href="/download/102.torrent">dl</a><a href="magnet:?xt=urn:btih:2222222222222222222222222222222222222222">m</a></td>
		<td>20.0 MiB</td><td data-timestamp="1700000050">2023-11-14 22:14</td><td>12</td><td>1</td><td>30</td>
	</tr>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/103">[GroupC] Unmatched Indie Story Vol. 01</a></td>
		<td><a href="/download/103.torrent">dl</a><a href="magnet:?xt=urn:btih:3333333333333333333333333333333333333333">m</a></td>
		<td>50.0 MiB</td><td data-timestamp="1700000000">2023-11-14 22:13</td><td>5</td><td>0</td><td>10</td>
	</tr>
</tbody></table></body></html>`

	batchTorrent := buildBatchTorrentBytes("Sample Series v01.cbz", "Sample Series v02.cbz")
	chapterTorrent := buildBatchTorrentBytes("[GroupB] Sample Series Ch. 010.cbz")

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/download/101.torrent":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(batchTorrent))}, nil
			case "/download/102.torrent":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(chapterTorrent))}, nil
			default:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
			}
		}),
	}

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	meta := metadata.SeriesMetadata{
		AniListID: 555,
		Title:     "Sample Series",
		CoverURL:  "https://img.example.test/555.jpg",
		Status:    "RELEASING",
		Genres:    []string{"Action"},
	}
	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{"sample series": meta},
		byID:    map[int]metadata.SeriesMetadata{555: meta},
	}

	svc := NewService(st, nyaaClient, enricher)
	svc.SetDebridChecker(&fakeDebrid{
		cached: map[string]bool{
			"2222222222222222222222222222222222222222": true,
		},
	})

	res, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 grouped series (1 matched + 1 fallback), got %d: %+v", len(res.Items), res.Items)
	}
	if res.Items[0].ID != "al:555" || res.Items[0].ReleaseCount != 2 || !res.Items[0].Matched {
		t.Fatalf("unexpected first grouped series: %+v", res.Items[0])
	}
	if res.Items[1].ID != "nyaa:unmatched-indie-story" || res.Items[1].Matched {
		t.Fatalf("unexpected fallback series: %+v", res.Items[1])
	}

	detail, err := svc.GetSeries(context.Background(), "nyaa:unmatched-indie-story")
	if err != nil || detail.Title != "Unmatched Indie Story" {
		t.Fatalf("unexpected fallback detail: %+v err=%v", detail, err)
	}

	releases, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("GetReleases failed: %v", err)
	}
	if len(releases) != 3 {
		t.Fatalf("expected 3 expanded releases (2 volumes + 1 chapter), got %d: %+v", len(releases), releases)
	}
	// Newest chapter ranks first regardless of availability/seeders; volume-only releases keep
	// ChapterNumber = -1 and follow numbered chapters, newest volume first.
	if releases[0].Availability != AvailDebridCached || releases[0].ChapterNumber != 10 {
		t.Fatalf("unexpected top release: %+v", releases[0])
	}
	if releases[1].Volume != "2" || releases[1].ChapterNumber != -1 || releases[2].Volume != "1" || releases[2].ChapterNumber != -1 {
		t.Fatalf("unexpected volume releases: %+v %+v", releases[1], releases[2])
	}

	tok, err := DecodeReleaseToken(releases[2].ReleaseToken)
	if err != nil || tok.InfoHash != "1111111111111111111111111111111111111111" || tok.FileIndex != 0 {
		t.Fatalf("unexpected decoded token: %+v err=%v", tok, err)
	}

	// Verify hide policy filters out P2P-only releases.
	hiddenRes, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "hide"})
	if err != nil || len(hiddenRes) != 1 || hiddenRes[0].Availability != AvailDebridCached {
		t.Fatalf("unexpected hide-policy releases: %+v err=%v", hiddenRes, err)
	}

	// Verify per-file local & downloading overrides on a multi-file torrent.
	_ = st.UpsertP2PTorrent(context.Background(), store.P2PTorrentRecord{
		InfoHash: "1111111111111111111111111111111111111111",
		State:    "downloading",
	})
	svc.SetLocalChecker(&fakeLocalChecker{
		states: map[fakeLocalKey]LocalReleaseState{
			{hash: "1111111111111111111111111111111111111111", fileIndex: 0}: {
				Availability: AvailLocal,
				Progress:     1,
			},
			{hash: "1111111111111111111111111111111111111111", fileIndex: 1}: {
				Availability: AvailDownloading,
				Progress:     0.45,
			},
		},
	})

	perFileReleases, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil || len(perFileReleases) != 3 {
		t.Fatalf("unexpected per-file releases: %+v err=%v", perFileReleases, err)
	}
	if perFileReleases[0].Availability != AvailDebridCached || perFileReleases[0].ChapterNumber != 10 {
		t.Fatalf("expected chapter release first, got %+v", perFileReleases[0])
	}
	if perFileReleases[1].Availability != AvailDownloading || perFileReleases[1].Volume != "2" || perFileReleases[1].DownloadProgress != 0.45 {
		t.Fatalf("expected volume 2 second as downloading at 0.45, got %+v", perFileReleases[1])
	}
	if perFileReleases[2].Availability != AvailLocal || perFileReleases[2].Volume != "1" || perFileReleases[2].FileIndex != 0 {
		t.Fatalf("expected volume 1 last as local, got %+v", perFileReleases[2])
	}

	// Hide policy keeps the completed local file from the downloading batch torrent, but hides incomplete file 1.
	hiddenWithLocal, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "hide"})
	if err != nil || len(hiddenWithLocal) != 2 {
		t.Fatalf("expected local + debrid releases under hide policy, got %+v err=%v", hiddenWithLocal, err)
	}

	// Partial seeding batch torrent: only file 0 is local; sibling file 1 must fall back to p2p_seeded, never local.
	_ = st.UpsertP2PTorrent(context.Background(), store.P2PTorrentRecord{
		InfoHash:      "1111111111111111111111111111111111111111",
		State:         "seeding",
		SelectedFiles: []int{0},
	})
	svc.SetLocalChecker(&fakeLocalChecker{
		states: map[fakeLocalKey]LocalReleaseState{
			{hash: "1111111111111111111111111111111111111111", fileIndex: 0}: {
				Availability: AvailLocal,
				Progress:     1,
			},
		},
	})
	partialSeedingReleases, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil || len(partialSeedingReleases) != 3 {
		t.Fatalf("unexpected partial seeding releases: %+v err=%v", partialSeedingReleases, err)
	}
	if partialSeedingReleases[0].Availability != AvailDebridCached {
		t.Fatalf("expected chapter release first, got %+v", partialSeedingReleases[0])
	}
	if partialSeedingReleases[1].Availability != AvailP2PSeeded || partialSeedingReleases[1].FileIndex != 1 {
		t.Fatalf("expected unselected file 1 to remain p2p_seeded, got %+v", partialSeedingReleases[1])
	}
	if partialSeedingReleases[2].Availability != AvailLocal || partialSeedingReleases[2].FileIndex != 0 {
		t.Fatalf("expected file 0 local, got %+v", partialSeedingReleases[2])
	}
}

func TestSortReleasesCanonicalOrder(t *testing.T) {
	items := []ReleaseItem{
		{ReleaseToken: "v1", InfoHash: "hash-a", Volume: "1", VolumeNumber: 1, ChapterNumber: -1, Availability: AvailLocal, Seeders: 50, PublishedAt: 100},
		{ReleaseToken: "ch2-uncached", InfoHash: "hash-b", Chapter: "2", VolumeNumber: -1, ChapterNumber: 2, Availability: AvailUncached, Seeders: 5, PublishedAt: 300},
		{ReleaseToken: "ch3-uncached-newer", InfoHash: "hash-c", Chapter: "3", VolumeNumber: -1, ChapterNumber: 3, Availability: AvailUncached, Seeders: 99, PublishedAt: 400},
		{ReleaseToken: "ch3-recent-avail", InfoHash: "hash-d", Chapter: "3", VolumeNumber: -1, ChapterNumber: 3, Availability: AvailP2PSeeded, Seeders: 1, PublishedAt: 250},
		{ReleaseToken: "ch3-local", InfoHash: "hash-e", Chapter: "3", VolumeNumber: -1, ChapterNumber: 3, Availability: AvailLocal, Seeders: 0, PublishedAt: 100},
		{ReleaseToken: "ch3-p2p-high", InfoHash: "hash-f", Chapter: "3", VolumeNumber: -1, ChapterNumber: 3, Availability: AvailP2PSeeded, Seeders: 90, PublishedAt: 100},
		{ReleaseToken: "ch3-p2p-low", InfoHash: "hash-g", Chapter: "3", VolumeNumber: -1, ChapterNumber: 3, Availability: AvailP2PSeeded, Seeders: 10, PublishedAt: 100},
		{ReleaseToken: "v2", InfoHash: "hash-h", Volume: "2", VolumeNumber: 2, ChapterNumber: -1, Availability: AvailDebridCached, Seeders: 90, PublishedAt: 500},
		{ReleaseToken: "batch-1", InfoHash: "hash-i", FileIndex: 1, Chapter: "4", VolumeNumber: -1, ChapterNumber: 4, Availability: AvailP2PSeeded, Seeders: 5, PublishedAt: 600},
		{ReleaseToken: "batch-0", InfoHash: "hash-i", FileIndex: 0, Chapter: "4", VolumeNumber: -1, ChapterNumber: 4, Availability: AvailP2PSeeded, Seeders: 5, PublishedAt: 600},
	}

	sortReleases(items)

	want := []string{
		"batch-0", "batch-1", // available chapters first, newest chapter first, same torrent fileIndex asc
		"ch3-recent-avail", // publishedAt desc beats availability
		"ch3-local",        // same publishedAt: availability rank local before p2p
		"ch3-p2p-high",     // same publishedAt/availability: seeders desc
		"ch3-p2p-low",
		"v2", "v1", // volume-only after chapters, newest volume first
		"ch3-uncached-newer", // uncached bucket last, still chapter desc/publishedAt desc
		"ch2-uncached",
	}
	if len(items) != len(want) {
		t.Fatalf("unexpected release count: %d", len(items))
	}
	for i, token := range want {
		if items[i].ReleaseToken != token {
			got := make([]string, len(items))
			for j := range items {
				got[j] = items[j].ReleaseToken
			}
			t.Fatalf("unexpected release order at %d: want %v, got %v", i, want, got)
		}
	}
}

func TestSingleSeriesBatchWithSubtitleFilenamesUsesChapterOrder(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "subtitle-batch.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()
	svc := NewService(st, nil, nil)

	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	files := []store.TorrentFileRecord{
		{InfoHash: hash, FileIndex: 0, Path: "Sample Series c001 - First Subtitle (2022) (Digital) (GroupA).cbz", Size: 100, IsArchive: true},
		{InfoHash: hash, FileIndex: 1, Path: "Sample Series c002 - Second Subtitle (2022) (Digital) (GroupA).cbz", Size: 100, IsArchive: true},
	}
	torrent := store.TorrentRecord{
		InfoHash: hash,
		Title:    "Sample Series 001-002 (2022) (Digital) (GroupA) [Completed]",
		Category: nyaa.CategoryEnglish,
	}
	items := svc.expandFilesToReleases(context.Background(), torrent, files, AvailLocal, nil)
	if len(items) != 2 {
		t.Fatalf("expected 2 releases, got %d: %+v", len(items), items)
	}
	sortReleases(items)
	if items[0].ChapterNumber != 2 || items[1].ChapterNumber != 1 {
		t.Fatalf("expected chapter order 2 then 1, got %+v", items)
	}
	if items[0].SeriesTitle != "" || items[1].SeriesTitle != "" {
		t.Fatalf("expected single-series batch to omit per-chapter series titles, got %q and %q", items[0].SeriesTitle, items[1].SeriesTitle)
	}
}

func TestBrowseInternalPaginationOf12(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "catalog-pagination.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	type rowSpec struct {
		nyaaID int
		title  string
	}
	buildPage := func(rows []rowSpec, hasNext bool) string {
		var b strings.Builder
		b.WriteString(`<!doctype html><html><body><table class="table torrent-list"><tbody>`)
		for _, r := range rows {
			fmt.Fprintf(&b, `<tr>
				<td><a href="/?c=3_1"></a></td>
				<td colspan="2"><a href="/view/%d">%s</a></td>
				<td><a href="/download/%d.torrent">dl</a><a href="magnet:?xt=urn:btih:%040x">m</a></td>
				<td>20.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>10</td><td>1</td><td>20</td>
			</tr>`, r.nyaaID, r.title, r.nyaaID, r.nyaaID)
		}
		b.WriteString(`</tbody></table>`)
		if hasNext {
			b.WriteString(`<ul class="pagination"><li class="next"><a href="/?p=2">»</a></li></ul>`)
		}
		b.WriteString(`</body></html>`)
		return b.String()
	}

	// Nyaa page 1: 15 unique series (A..O) with a duplicate release for series A (16 torrents).
	var page1Rows []rowSpec
	page1Rows = append(page1Rows, rowSpec{nyaaID: 1, title: "[GroupA] Sample Series A Vol. 01"})
	page1Rows = append(page1Rows, rowSpec{nyaaID: 2, title: "[GroupB] Sample Series A Vol. 02"})
	for i := 1; i < 15; i++ {
		letter := string(rune('A' + i))
		page1Rows = append(page1Rows, rowSpec{
			nyaaID: i + 2,
			title:  fmt.Sprintf("[GroupA] Sample Series %s Vol. 01", letter),
		})
	}
	// Nyaa page 2: 10 unique series (P..Y).
	var page2Rows []rowSpec
	for i := 0; i < 10; i++ {
		letter := string(rune('P' + i))
		page2Rows = append(page2Rows, rowSpec{
			nyaaID: 100 + i,
			title:  fmt.Sprintf("[GroupA] Sample Series %s Vol. 01", letter),
		})
	}

	nyaaPage1HTML := buildPage(page1Rows, true)
	nyaaPage2HTML := buildPage(page2Rows, false)
	nyaaHits := map[string]int{}

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			p := r.URL.Query().Get("p")
			nyaaHits[p]++
			body := nyaaPage1HTML
			if p == "2" {
				body = nyaaPage2HTML
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(body))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)

	byTitle := make(map[string]metadata.SeriesMetadata, 25)
	byID := make(map[int]metadata.SeriesMetadata, 25)
	for i := 0; i < 25; i++ {
		letter := string(rune('A' + i))
		title := fmt.Sprintf("Sample Series %s", letter)
		id := 1000 + i
		m := metadata.SeriesMetadata{AniListID: id, Title: title}
		byTitle[nyaa.NormalizeTitle(title)] = m
		byID[id] = m
	}
	enricher := &fakeEnricher{byTitle: byTitle, byID: byID}
	svc := NewService(st, nyaaClient, enricher)

	// Page 1: first 12 distinct series (A..L), only 12 AniList lookups, Nyaa page 2 untouched.
	res1, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("Browse page 1 failed: %v", err)
	}
	if len(res1.Items) != 12 || !res1.HasNextPage || res1.Page != 1 || res1.Source != "html" {
		t.Fatalf("unexpected page 1 result: len=%d hasNext=%v page=%d source=%q", len(res1.Items), res1.HasNextPage, res1.Page, res1.Source)
	}
	if res1.Items[0].ID != "al:1000" || res1.Items[0].ReleaseCount != 2 {
		t.Fatalf("expected series A grouped with 2 releases, got %+v", res1.Items[0])
	}
	if enricher.matchCalls != 12 {
		t.Fatalf("expected 12 AniList MatchTitle calls on page 1, got %d", enricher.matchCalls)
	}
	if nyaaHits["1"] != 1 || nyaaHits["2"] != 0 {
		t.Fatalf("unexpected Nyaa hits after page 1: %+v", nyaaHits)
	}

	// Page 2: remaining 3 from Nyaa page 1 (M..O, cached) + 9 from Nyaa page 2 (P..X) = 12 series.
	res2, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 2})
	if err != nil {
		t.Fatalf("Browse page 2 failed: %v", err)
	}
	if len(res2.Items) != 12 || !res2.HasNextPage || res2.Page != 2 {
		t.Fatalf("unexpected page 2 result: len=%d hasNext=%v page=%d", len(res2.Items), res2.HasNextPage, res2.Page)
	}
	if res2.Items[0].ID != "al:1012" || res2.Items[11].ID != "al:1023" {
		t.Fatalf("unexpected page 2 boundaries: first=%s last=%s", res2.Items[0].ID, res2.Items[11].ID)
	}
	if enricher.matchCalls != 24 {
		t.Fatalf("expected 24 total MatchTitle calls after page 2, got %d", enricher.matchCalls)
	}
	if nyaaHits["1"] != 1 || nyaaHits["2"] != 1 {
		t.Fatalf("expected cached Nyaa page 1 and single fetch of Nyaa page 2, got %+v", nyaaHits)
	}

	// Page 3: final 1 series (Y) served entirely from cached Nyaa pages.
	res3, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 3})
	if err != nil {
		t.Fatalf("Browse page 3 failed: %v", err)
	}
	if len(res3.Items) != 1 || res3.HasNextPage || res3.Source != "cache" || res3.Items[0].ID != "al:1024" {
		t.Fatalf("unexpected page 3 result: %+v", res3)
	}
	if enricher.matchCalls != 25 || nyaaHits["1"] != 1 || nyaaHits["2"] != 1 {
		t.Fatalf("unexpected counts after page 3: matchCalls=%d nyaaHits=%+v", enricher.matchCalls, nyaaHits)
	}

	// Page 4: out of range returns empty slice with HasNextPage=false.
	res4, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 4})
	if err != nil {
		t.Fatalf("Browse page 4 failed: %v", err)
	}
	if len(res4.Items) != 0 || res4.HasNextPage {
		t.Fatalf("expected empty page 4, got %+v", res4)
	}
}

func TestFormatReleaseTitleWithEdition(t *testing.T) {
	if got := formatReleaseTitle("fallback", "1", "", "Grimoire Edition", "ScanTeam"); got != "Vol. 1 (Grimoire Edition) [ScanTeam]" {
		t.Fatalf("unexpected volume+edition title: %q", got)
	}
	if got := formatReleaseTitle("fallback", "", "", "Grimoire Edition", "ScanTeam"); got != "Grimoire Edition [ScanTeam]" {
		t.Fatalf("unexpected edition-only title: %q", got)
	}
	if got := formatReleaseTitle("fallback", "2", "", "", ""); got != "Vol. 2" {
		t.Fatalf("unexpected plain volume title: %q", got)
	}
}

func TestBrowseBypassCacheIgnoresQueryAndNegativeCaches(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "bypass.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/901">[GroupA] Sample Series v01</a></td>
		<td><a href="/download/901.torrent">dl</a><a href="magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa">m</a></td>
		<td>40.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>15</td><td>1</td><td>40</td>
	</tr>
</tbody></table></body></html>`

	nyaaFetches := 0
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			nyaaFetches++
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(htmlPage)),
			}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{},
		byID:    map[int]metadata.SeriesMetadata{},
	}
	svc := NewService(st, nyaaClient, enricher)

	// Initial call misses AniList and caches Nyaa query + negative title mapping.
	res1, err := svc.Browse(context.Background(), BrowseRequest{Query: "Sample", Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil || len(res1.Items) != 1 || res1.Items[0].Matched {
		t.Fatalf("unexpected initial browse result: %+v err=%v", res1, err)
	}
	if nyaaFetches != 1 || enricher.matchCalls != 1 {
		t.Fatalf("expected 1 nyaa fetch and 1 match call, got %d / %d", nyaaFetches, enricher.matchCalls)
	}

	// Normal call uses cached Nyaa query and cached negative mapping.
	res2, err := svc.Browse(context.Background(), BrowseRequest{Query: "Sample", Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil || res2.Source != "cache" {
		t.Fatalf("expected cached browse result, got %+v err=%v", res2, err)
	}
	if nyaaFetches != 1 || enricher.matchCalls != 1 {
		t.Fatalf("expected cached counts unchanged, got %d / %d", nyaaFetches, enricher.matchCalls)
	}

	// Now enricher can match "sample series", and BypassCache forces fresh Nyaa + fresh AniList lookup.
	enricher.byTitle["sample series"] = metadata.SeriesMetadata{
		AniListID: 555,
		Title:     "Sample Series",
		CoverURL:  "https://img.example.test/sample.jpg",
	}
	res3, err := svc.Browse(context.Background(), BrowseRequest{Query: "Sample", Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1, BypassCache: true})
	if err != nil || len(res3.Items) != 1 || !res3.Items[0].Matched || res3.Items[0].ID != "al:555" {
		t.Fatalf("expected BypassCache to resolve al:555, got %+v err=%v", res3, err)
	}
	if nyaaFetches != 2 || enricher.matchCalls != 2 {
		t.Fatalf("expected fresh nyaa fetch and fresh match call, got %d / %d", nyaaFetches, enricher.matchCalls)
	}
}

func TestFiltersEPUBAndNonComicTorrents(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "epub-filter.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/201">[NovelGroup] Sample Series Vol. 01-05 (EPUB)</a></td>
		<td><a href="/download/201.torrent">dl</a><a href="magnet:?xt=urn:btih:1111111111111111111111111111111111111111">m</a></td>
		<td>12.0 MiB</td><td data-timestamp="1700000300">2023-11-14 22:18</td><td>80</td><td>1</td><td>200</td>
	</tr>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/202">[NovelGroup] Light Novel Only v01 [EPUB]</a></td>
		<td><a href="/download/202.torrent">dl</a><a href="magnet:?xt=urn:btih:2222222222222222222222222222222222222222">m</a></td>
		<td>5.0 MiB</td><td data-timestamp="1700000250">2023-11-14 22:17</td><td>40</td><td>1</td><td>100</td>
	</tr>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/203">[NovelGroup] Sample Series Vol. 01-03</a></td>
		<td><a href="/download/203.torrent">dl</a><a href="magnet:?xt=urn:btih:3333333333333333333333333333333333333333">m</a></td>
		<td>10.0 MiB</td><td data-timestamp="1700000200">2023-11-14 22:16</td><td>30</td><td>1</td><td>80</td>
	</tr>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/204">[ScanTeam] Sample Series Vol. 01</a></td>
		<td><a href="/download/204.torrent">dl</a><a href="magnet:?xt=urn:btih:4444444444444444444444444444444444444444">m</a></td>
		<td>80.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>20</td><td>1</td><td>50</td>
	</tr>
</tbody></table></body></html>`

	epubOnlyTorrent := buildBatchTorrentBytes("Sample Series Vol. 01.epub", "Sample Series Vol. 02.epub")
	mixedTorrent := buildBatchTorrentBytes("Sample Series Vol. 01.cbz", "Sample Series Vol. 01.epub")
	var epubTaggedFetched bool

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/download/201.torrent":
				epubTaggedFetched = true
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found"))}, nil
			case "/download/203.torrent":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(epubOnlyTorrent))}, nil
			case "/download/204.torrent":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(mixedTorrent))}, nil
			default:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
			}
		}),
	}

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	meta := metadata.SeriesMetadata{AniListID: 999, Title: "Sample Series"}
	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{"sample series": meta},
		byID:    map[int]metadata.SeriesMetadata{999: meta},
	}
	svc := NewService(st, nyaaClient, enricher)

	browseRes, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortSeeders, Page: 1})
	if err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	// Light Novel Only [EPUB] must be excluded, and Sample Series (EPUB) must not increment ReleaseCount.
	if len(browseRes.Items) != 1 || browseRes.Items[0].ID != "al:999" || browseRes.Items[0].ReleaseCount != 2 {
		t.Fatalf("expected only al:999 with ReleaseCount=2, got %+v", browseRes.Items)
	}

	releases, err := svc.GetReleases(context.Background(), "al:999", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("GetReleases failed: %v", err)
	}
	if epubTaggedFetched {
		t.Fatalf("expected title-tagged (EPUB) torrent 201 to be skipped before metainfo fetch")
	}
	if len(releases) != 1 {
		t.Fatalf("expected exactly 1 readable CBZ release, got %d: %+v", len(releases), releases)
	}
	if releases[0].Format != "cbz" || releases[0].InfoHash != "4444444444444444444444444444444444444444" {
		t.Fatalf("unexpected release returned: %+v", releases[0])
	}
}

func TestGetReleasesDiscoverUsesAniListTitleAndSort(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "discover.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	// Seed one torrent in SQLite (simulating a series clicked from Latest/Popular).
	if err := st.UpsertTorrents(context.Background(), []store.TorrentRecord{{
		InfoHash:    "1111111111111111111111111111111111111111",
		NyaaID:      101,
		Title:       "[GroupA] Sample Series Ch. 10 (CBZ)",
		Category:    nyaa.CategoryEnglish,
		Seeders:     5,
		PublishedAt: 1700000100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	const discoverHTML = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/102">[GroupB] Sample Series Vol. 01-03 (CBZ)</a></td>
		<td><a href="/download/102.torrent">dl</a><a href="magnet:?xt=urn:btih:2222222222222222222222222222222222222222">m</a></td>
		<td>120.0 MiB</td><td data-timestamp="1699000000">2023-11-03 10:00</td><td>80</td><td>2</td><td>400</td>
	</tr>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/103">[GroupC] Unrelated Title Vol. 01 (CBZ)</a></td>
		<td><a href="/download/103.torrent">dl</a><a href="magnet:?xt=urn:btih:3333333333333333333333333333333333333333">m</a></td>
		<td>50.0 MiB</td><td data-timestamp="1700000200">2023-11-14 22:16</td><td>99</td><td>1</td><td>100</td>
	</tr>
</tbody></table></body></html>`

	type searchCall struct {
		query string
		sort  string
		cat   string
	}
	var calls []searchCall
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasPrefix(r.URL.Path, "/download/") {
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("not found"))}, nil
			}
			q := r.URL.Query()
			calls = append(calls, searchCall{
				query: q.Get("q"),
				sort:  q.Get("s"),
				cat:   q.Get("c"),
			})
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(discoverHTML))}, nil
		}),
	}

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	meta := metadata.SeriesMetadata{AniListID: 555, Title: "Sample Series"}
	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{"sample series": meta},
		byID:    map[int]metadata.SeriesMetadata{555: meta},
	}
	svc := NewService(st, nyaaClient, enricher)
	now := time.Unix(1700001000, 0).UTC()
	svc.nowFn = func() time.Time { return now }

	// Without DiscoverSort, GetReleases auto-discovers by latest and merges results.
	initial, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("initial GetReleases failed: %v", err)
	}
	if len(calls) != 1 || calls[0].query != "Sample Series" || calls[0].sort != nyaa.SortLatest || calls[0].cat != nyaa.CategoryAllLiterature {
		t.Fatalf("unexpected auto-discover query: %+v", calls)
	}
	if len(initial) != 2 {
		t.Fatalf("expected 2 merged releases (unrelated excluded), got %d: %+v", len(initial), initial)
	}

	// Repeated GetReleases within nyaaQueryCacheTTL reuses the 10-minute query cache without hitting Nyaa again.
	cachedAgain, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("cached GetReleases failed: %v", err)
	}
	if len(calls) != 1 || len(cachedAgain) != 2 {
		t.Fatalf("expected 1 total Nyaa search (cache hit) and 2 releases, got calls=%d releases=%d", len(calls), len(cachedAgain))
	}

	// After nyaaQueryCacheTTL expires, auto-discover queries Nyaa latest again.
	now = now.Add(nyaaQueryCacheTTL + time.Minute)
	if _, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p"}); err != nil {
		t.Fatalf("post-TTL GetReleases failed: %v", err)
	}
	if len(calls) != 2 || calls[1].sort != nyaa.SortLatest {
		t.Fatalf("expected post-TTL auto-discover latest query, got %+v", calls)
	}

	// Explicit Discover by seeders searches Nyaa live using AniList title and merges results.
	bySeeders, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{
		UncachedPolicy: "p2p",
		DiscoverSort:   "seeders",
	})
	if err != nil {
		t.Fatalf("discover seeders GetReleases failed: %v", err)
	}
	if len(calls) != 3 || calls[2].query != "Sample Series" || calls[2].sort != nyaa.SortSeeders || calls[2].cat != nyaa.CategoryAllLiterature {
		t.Fatalf("unexpected discover seeders query: %+v", calls)
	}
	if len(bySeeders) != 2 {
		t.Fatalf("expected 2 merged releases (unrelated excluded), got %d: %+v", len(bySeeders), bySeeders)
	}

	// Explicit Discover by latest maps to Nyaa sort s=id, respects category filter, and bypasses query cache.
	_, err = svc.GetReleases(context.Background(), "al:555", ReleasesOptions{
		UncachedPolicy: "p2p",
		Category:       nyaa.CategoryEnglish,
		DiscoverSort:   "latest",
	})
	if err != nil {
		t.Fatalf("discover latest GetReleases failed: %v", err)
	}
	if len(calls) != 4 || calls[3].query != "Sample Series" || calls[3].sort != nyaa.SortLatest || calls[3].cat != nyaa.CategoryEnglish {
		t.Fatalf("unexpected discover latest query: %+v", calls)
	}
}

func TestGetReleasesAutoDiscoverFailsSoft(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "discover-failsoft.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	if err := st.UpsertTorrents(context.Background(), []store.TorrentRecord{{
		InfoHash:    "1111111111111111111111111111111111111111",
		NyaaID:      101,
		Title:       "[GroupA] Sample Series Ch. 10 (CBZ)",
		Category:    nyaa.CategoryEnglish,
		Seeders:     5,
		PublishedAt: 1700000100,
	}}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 502, Body: io.NopCloser(strings.NewReader("bad gateway"))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	meta := metadata.SeriesMetadata{AniListID: 555, Title: "Sample Series"}
	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{"sample series": meta},
		byID:    map[int]metadata.SeriesMetadata{555: meta},
	}
	svc := NewService(st, nyaaClient, enricher)

	// Automatic discovery fails soft and falls back to cached SQLite releases.
	releases, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("expected auto-discover to fail soft, got err: %v", err)
	}
	if len(releases) != 1 {
		t.Fatalf("expected 1 cached release on soft fallback, got %d", len(releases))
	}

	// Explicit discover still returns an error when the indexer fails.
	if _, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{
		UncachedPolicy: "p2p",
		DiscoverSort:   "latest",
	}); err == nil {
		t.Fatalf("expected explicit discover to return error on indexer failure")
	}
}

func TestAniListMetadataCacheTTLByStatus(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "metadata-ttl.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	enricher := &fakeEnricher{
		byID: map[int]metadata.SeriesMetadata{
			1: {AniListID: 1, Title: "Ongoing Sample", Status: "RELEASING"},
			2: {AniListID: 2, Title: "Finished Sample", Status: "FINISHED"},
			3: {AniListID: 3, Title: "Cancelled Sample", Status: "CANCELLED"},
		},
	}
	svc := NewService(st, nil, enricher)
	now := time.Unix(1700000000, 0).UTC()
	svc.nowFn = func() time.Time { return now }

	// Populate cache for all three statuses.
	for _, id := range []string{"al:1", "al:2", "al:3"} {
		if _, err := svc.GetSeries(context.Background(), id); err != nil {
			t.Fatalf("initial GetSeries(%s) failed: %v", id, err)
		}
	}
	if enricher.getCalls != 3 {
		t.Fatalf("expected 3 initial AniList fetches, got %d", enricher.getCalls)
	}

	// After 6 days: all three should still be cached.
	now = now.Add(6 * 24 * time.Hour)
	for _, id := range []string{"al:1", "al:2", "al:3"} {
		if _, err := svc.GetSeries(context.Background(), id); err != nil {
			t.Fatalf("day-6 GetSeries(%s) failed: %v", id, err)
		}
	}
	if enricher.getCalls != 3 {
		t.Fatalf("expected all 3 entries cached at day 6, got %d fetches", enricher.getCalls)
	}

	// After 8 days total: RELEASING (7d TTL) expires and refetches; FINISHED & CANCELLED (30d TTL) stay cached.
	now = now.Add(2 * 24 * time.Hour)
	for _, id := range []string{"al:1", "al:2", "al:3"} {
		if _, err := svc.GetSeries(context.Background(), id); err != nil {
			t.Fatalf("day-8 GetSeries(%s) failed: %v", id, err)
		}
	}
	if enricher.getCalls != 4 {
		t.Fatalf("expected only RELEASING to refetch at day 8 (4 total), got %d", enricher.getCalls)
	}

	// After 29 days total: FINISHED & CANCELLED are still cached.
	now = time.Unix(1700000000, 0).UTC().Add(29 * 24 * time.Hour)
	for _, id := range []string{"al:2", "al:3"} {
		if _, err := svc.GetSeries(context.Background(), id); err != nil {
			t.Fatalf("day-29 GetSeries(%s) failed: %v", id, err)
		}
	}
	if enricher.getCalls != 4 {
		t.Fatalf("expected FINISHED and CANCELLED still cached at day 29, got %d fetches", enricher.getCalls)
	}

	// After 31 days total: FINISHED & CANCELLED both expire and refetch.
	now = time.Unix(1700000000, 0).UTC().Add(31 * 24 * time.Hour)
	for _, id := range []string{"al:2", "al:3"} {
		if _, err := svc.GetSeries(context.Background(), id); err != nil {
			t.Fatalf("day-31 GetSeries(%s) failed: %v", id, err)
		}
	}
	if enricher.getCalls != 6 {
		t.Fatalf("expected FINISHED and CANCELLED to refetch at day 31 (6 total), got %d", enricher.getCalls)
	}
}

func TestSeriesNeedsDiscoveryLifecycle(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "needs-discovery.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/401">[GroupA] Sample Series Ch. 01 (CBZ)</a></td>
		<td><a href="/download/401.torrent">dl</a><a href="magnet:?xt=urn:btih:4444444444444444444444444444444444444444">m</a></td>
		<td>25.0 MiB</td><td data-timestamp="1700000100">2023-11-14 22:15</td><td>12</td><td>1</td><td>30</td>
	</tr>
</tbody></table></body></html>`

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	meta := metadata.SeriesMetadata{AniListID: 555, Title: "Sample Series"}
	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{"sample series": meta},
		byID:    map[int]metadata.SeriesMetadata{555: meta},
	}
	svc := NewService(st, nyaaClient, enricher)

	now := time.Unix(1700000500, 0).UTC()
	svc.nowFn = func() time.Time { return now }

	// Before any browse/search, NeedsDiscovery is false.
	detail, err := svc.GetSeries(context.Background(), "al:555")
	if err != nil {
		t.Fatalf("initial GetSeries failed: %v", err)
	}
	if detail.NeedsDiscovery {
		t.Fatalf("expected NeedsDiscovery=false before browse")
	}

	// Popular/Latest browse marks NeedsDiscovery=true.
	if _, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortLatest, Page: 1}); err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	detail, err = svc.GetSeries(context.Background(), "al:555")
	if err != nil || !detail.NeedsDiscovery {
		t.Fatalf("expected NeedsDiscovery=true after browse, got %+v err=%v", detail, err)
	}

	// Explicit Discover clears NeedsDiscovery even if Browse runs again within seriesSearchTTL.
	if _, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "p2p", DiscoverSort: "seeders"}); err != nil {
		t.Fatalf("GetReleases discover failed: %v", err)
	}
	detail, err = svc.GetSeries(context.Background(), "al:555")
	if err != nil || detail.NeedsDiscovery {
		t.Fatalf("expected NeedsDiscovery=false after discover, got %+v err=%v", detail, err)
	}

	now = now.Add(5 * time.Minute)
	if _, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortLatest, Page: 1}); err != nil {
		t.Fatalf("cached Browse failed: %v", err)
	}
	detail, err = svc.GetSeries(context.Background(), "al:555")
	if err != nil || detail.NeedsDiscovery {
		t.Fatalf("expected NeedsDiscovery to remain false within search TTL, got %+v err=%v", detail, err)
	}

	// After search TTL expires and another Browse runs, NeedsDiscovery becomes true again.
	now = now.Add(seriesSearchTTL + time.Minute)
	if _, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortLatest, Page: 1}); err != nil {
		t.Fatalf("post-TTL Browse failed: %v", err)
	}
	detail, err = svc.GetSeries(context.Background(), "al:555")
	if err != nil || !detail.NeedsDiscovery {
		t.Fatalf("expected NeedsDiscovery=true after search TTL expiry + browse, got %+v err=%v", detail, err)
	}
}

func buildNestedBatchTorrentBytes(rootName string, paths ...[]string) []byte {
	list := "l"
	for _, parts := range paths {
		pathList := "l"
		for _, p := range parts {
			pathList += bstr(p)
		}
		pathList += "e"
		list += "d6:lengthi1024e4:path" + pathList + "e"
	}
	list += "e"
	pieces := "01234567890123456789"
	return []byte("d4:infod5:files" + list + "4:name" + bstr(rootName) + "12:piece lengthi262144e6:pieces" + bstr(pieces) + "ee")
}

func TestMultiSeriesWeeklyPackExpansionAndCrossSeriesMatching(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "weekly-pack.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const packTitle = "Weekly Sample Chapter Updates Week 49 2026"
	const packHash = "abcdef0123456789abcdef0123456789abcdef01"
	const htmlPage = `<!doctype html><html><body>
<table class="table torrent-list"><tbody>
	<tr>
		<td><a href="/?c=3_1"></a></td>
		<td colspan="2"><a href="/view/2194">` + packTitle + `</a></td>
		<td><a href="/download/2194.torrent">dl</a><a href="magnet:?xt=urn:btih:` + packHash + `">m</a></td>
		<td>40.0 MiB</td><td data-timestamp="1700001000">2026-12-07 12:00</td><td>25</td><td>3</td><td>100</td>
	</tr>
</tbody></table></body></html>`

	packTorrent := buildNestedBatchTorrentBytes(
		packTitle,
		[]string{"Beta Tale", "Ch. 042.cbz"},
		[]string{"Alpha Story", "Alpha Story c010.cbz"},
		[]string{"Gamma Saga", "Vol. 01", "c005.cbz"},
	)

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/download/2194.torrent":
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(packTorrent))}, nil
			default:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(htmlPage))}, nil
			}
		}),
	}

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	betaMeta := metadata.SeriesMetadata{AniListID: 777, Title: "Beta Tale"}
	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{"beta tale": betaMeta},
		byID:    map[int]metadata.SeriesMetadata{777: betaMeta},
	}

	svc := NewService(st, nyaaClient, enricher)

	// 1. Browse produces the nyaa:weekly-... series entry with its full display title.
	browseRes, err := svc.Browse(context.Background(), BrowseRequest{Category: nyaa.CategoryEnglish, Sort: nyaa.SortLatest, Page: 1})
	if err != nil {
		t.Fatalf("Browse failed: %v", err)
	}
	const wantPackID = "nyaa:weekly-sample-chapter-updates-week-49-2026"
	if len(browseRes.Items) != 1 || browseRes.Items[0].ID != wantPackID || browseRes.Items[0].Title != packTitle {
		t.Fatalf("unexpected browse items: %+v", browseRes.Items)
	}

	// 2. GetSeries on the weekly pack returns its full title cleanly.
	packDetail, err := svc.GetSeries(context.Background(), wantPackID)
	if err != nil || packDetail.Title != packTitle {
		t.Fatalf("unexpected pack detail: %+v err=%v", packDetail, err)
	}

	// 3. GetReleases on the weekly pack expands all nested .cbz files with series names and alphabetical grouping.
	packReleases, err := svc.GetReleases(context.Background(), wantPackID, ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("GetReleases on pack failed: %v", err)
	}
	if len(packReleases) != 3 {
		t.Fatalf("expected 3 expanded releases, got %d: %+v", len(packReleases), packReleases)
	}
	if packReleases[0].SeriesTitle != "Alpha Story" || packReleases[0].Title != "Alpha Story — Ch. 10" {
		t.Fatalf("unexpected release[0]: %+v", packReleases[0])
	}
	if packReleases[1].SeriesTitle != "Beta Tale" || packReleases[1].Title != "Beta Tale — Ch. 42" {
		t.Fatalf("unexpected release[1]: %+v", packReleases[1])
	}
	if packReleases[2].SeriesTitle != "Gamma Saga" || packReleases[2].Title != "Gamma Saga — Ch. 5" {
		t.Fatalf("unexpected release[2]: %+v", packReleases[2])
	}

	// 4. Individual manga page surfaces only its own chapter from the inspected pack without repeating its own series name.
	betaReleases, err := svc.GetReleases(context.Background(), "al:777", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("GetReleases for al:777 failed: %v", err)
	}
	if len(betaReleases) != 1 || betaReleases[0].Chapter != "42" || betaReleases[0].Title != "Ch. 42" || betaReleases[0].SeriesTitle != "" {
		t.Fatalf("unexpected al:777 releases from pack: %+v", betaReleases)
	}
}

func TestBrowseRecentDownloads(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "recent-browse.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	nyaaCalls := 0
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			nyaaCalls++
			return &http.Response{StatusCode: 500, Body: io.NopCloser(bytes.NewBufferString("unexpected"))}, nil
		}),
	}
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)
	svc := NewService(st, nyaaClient, nil)

	// Seed 14 distinct series + 1 older duplicate volume of the newest series.
	var torrents []store.TorrentRecord
	for i := 1; i <= 14; i++ {
		hash := fmt.Sprintf("%040x", i)
		torrents = append(torrents, store.TorrentRecord{
			InfoHash: hash,
			NyaaID:   int64(4000 + i),
			Title:    fmt.Sprintf("[GroupA] Synthetic Series %02d Vol. 01 (CBZ)", i),
			Category: nyaa.CategoryEnglish,
		})
	}
	dupHash := fmt.Sprintf("%040x", 99)
	torrents = append(torrents, store.TorrentRecord{
		InfoHash: dupHash,
		NyaaID:   4099,
		Title:    "[GroupA] Synthetic Series 14 Vol. 01-05 (CBZ)",
		Category: nyaa.CategoryEnglish,
	})
	if err := st.UpsertTorrents(ctx, torrents); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	// Series 1..13 added via P2P at t=10..130; Series 14 Vol. 01 added via Debrid at t=5, Vol. 02 via P2P at t=200.
	for i := 1; i <= 13; i++ {
		if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
			InfoHash:     fmt.Sprintf("%040x", i),
			State:        "seeding",
			AddedAt:      int64(i * 10),
			LastAccessed: int64(i * 10),
		}); err != nil {
			t.Fatalf("UpsertP2PTorrent %d failed: %v", i, err)
		}
	}
	if err := st.RecordDebridDownload(ctx, fmt.Sprintf("%040x", 14), time.Unix(5, 0).UTC()); err != nil {
		t.Fatalf("RecordDebridDownload failed: %v", err)
	}
	if err := st.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
		InfoHash:     dupHash,
		State:        "downloading",
		AddedAt:      200,
		LastAccessed: 200,
	}); err != nil {
		t.Fatalf("UpsertP2PTorrent dup failed: %v", err)
	}

	p1, err := svc.Browse(ctx, BrowseRequest{Sort: SortRecent, Page: 1})
	if err != nil {
		t.Fatalf("Browse recent page 1 failed: %v", err)
	}
	if nyaaCalls != 0 {
		t.Fatalf("expected zero Nyaa calls for recent browse, got %d", nyaaCalls)
	}
	if p1.Source != "local" || !p1.HasNextPage || len(p1.Items) != browsePageSize {
		t.Fatalf("unexpected page 1 result: source=%q hasNext=%v len=%d", p1.Source, p1.HasNextPage, len(p1.Items))
	}
	// Newest first: Series 14 (t=200), then Series 13 (t=130) .. Series 3 (t=30).
	if p1.Items[0].Title != "Synthetic Series 14" || p1.Items[0].LatestTitle != "Vol. 1-5" || p1.Items[1].Title != "Synthetic Series 13" {
		t.Fatalf("unexpected page 1 ordering: [0]=%+v [1]=%+v", p1.Items[0], p1.Items[1])
	}

	// Page 2 should have Series 2 (t=20) and Series 1 (t=10), without duplicating Series 14 (t=5).
	p2, err := svc.Browse(ctx, BrowseRequest{Sort: SortRecent, Page: 2})
	if err != nil {
		t.Fatalf("Browse recent page 2 failed: %v", err)
	}
	if p2.HasNextPage || len(p2.Items) != 2 {
		t.Fatalf("unexpected page 2 result: hasNext=%v len=%d items=%+v", p2.HasNextPage, len(p2.Items), p2.Items)
	}
	if p2.Items[0].Title != "Synthetic Series 02" || p2.Items[1].Title != "Synthetic Series 01" {
		t.Fatalf("unexpected page 2 ordering: [0]=%q [1]=%q", p2.Items[0].Title, p2.Items[1].Title)
	}
}

func TestGetReleasesFilteringAndVolumeDedup(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "filter-dedup.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hVol1HighSeeded := "1111111111111111111111111111111111111111"
	hVol1LowSeeded := "2222222222222222222222222222222222222222"
	hVol2ZeroSeedCached := "3333333333333333333333333333333333333333"
	hVol3ZeroSeedUncached := "6666666666666666666666666666666666666666"
	hChap1Seeded := "4444444444444444444444444444444444444444"
	hVolChapSeeded := "5555555555555555555555555555555555555555"

	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{
			InfoHash:    hVol1HighSeeded,
			NyaaID:      701,
			Title:       "[GroupA] Sample Series Vol. 01 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     100,
			PublishedAt: 1700000100,
		},
		{
			InfoHash:    hVol1LowSeeded,
			NyaaID:      702,
			Title:       "[GroupB] Sample Series Vol. 01 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     25,
			PublishedAt: 1700000200,
		},
		{
			InfoHash:    hVol2ZeroSeedCached,
			NyaaID:      703,
			Title:       "[GroupB] Sample Series Vol. 02 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     0,
			PublishedAt: 1700000300,
		},
		{
			InfoHash:    hVol3ZeroSeedUncached,
			NyaaID:      706,
			Title:       "[GroupD] Sample Series Vol. 03 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     0,
			PublishedAt: 1700000600,
		},
		{
			InfoHash:    hChap1Seeded,
			NyaaID:      704,
			Title:       "[GroupC] Sample Series Ch. 15 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     60,
			PublishedAt: 1700000400,
		},
		{
			InfoHash:    hVolChapSeeded,
			NyaaID:      705,
			Title:       "[GroupC] Sample Series Vol. 01 Ch. 03 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     55,
			PublishedAt: 1700000500,
		},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "sample series",
		AniListID:       500,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	svc.SetDebridChecker(&fakeDebrid{
		cached: map[string]bool{
			hVol2ZeroSeedCached: true,
		},
	})

	// 1. No filters on matched series (al:500): all 6 releases returned.
	all, err := svc.GetReleases(ctx, "al:500", ReleasesOptions{UncachedPolicy: "p2p"})
	if err != nil {
		t.Fatalf("GetReleases(all) failed: %v", err)
	}
	if len(all) != 6 {
		t.Fatalf("expected 6 releases without filters, got %d: %+v", len(all), all)
	}

	// 2. DedupReleases only on matched series: Vol. 1 keeps highest seeders (100), Vol. 2, Vol. 3, and both chapters remain.
	deduped, err := svc.GetReleases(ctx, "al:500", ReleasesOptions{
		UncachedPolicy: "p2p",
		DedupReleases:  true,
	})
	if err != nil {
		t.Fatalf("GetReleases(dedup) failed: %v", err)
	}
	if len(deduped) != 5 {
		t.Fatalf("expected 5 releases with dedupVolumes, got %d: %+v", len(deduped), deduped)
	}
	foundVol1High := false
	for _, r := range deduped {
		if r.InfoHash == hVol1LowSeeded {
			t.Fatalf("expected lower-seeded Vol. 1 to be deduplicated out")
		}
		if r.InfoHash == hVol1HighSeeded {
			foundVol1High = true
		}
	}
	if !foundVol1High {
		t.Fatalf("expected highest-seeded Vol. 1 to be kept")
	}

	// 3. HideChapters only on matched series: hides Ch. 15 and Vol. 01 Ch. 03, keeps all 4 volume-only releases.
	noChaps, err := svc.GetReleases(ctx, "al:500", ReleasesOptions{
		UncachedPolicy: "p2p",
		HideChapters:   true,
	})
	if err != nil {
		t.Fatalf("GetReleases(hideChapters) failed: %v", err)
	}
	if len(noChaps) != 4 {
		t.Fatalf("expected 4 volume releases with hideChapters, got %d: %+v", len(noChaps), noChaps)
	}
	for _, r := range noChaps {
		if r.Chapter != "" || r.ChapterNumber >= 0 {
			t.Fatalf("expected chapter release to be hidden, got %+v", r)
		}
	}

	// 4. All three enabled on matched series (HideUncached + DedupReleases + HideChapters):
	// Zero-seed uncached Vol. 3 is hidden; zero-seed Debrid-cached Vol. 2 and seeded Vol. 1 (100 seeds) remain; chapters are hidden.
	combined, err := svc.GetReleases(ctx, "al:500", ReleasesOptions{
		UncachedPolicy: "p2p",
		HideUncached:   true,
		DedupReleases:  true,
		HideChapters:   true,
	})
	if err != nil {
		t.Fatalf("GetReleases(combined) failed: %v", err)
	}
	if len(combined) != 2 {
		t.Fatalf("expected 2 releases (Vol. 2 debrid-cached + Vol. 1 highest-seeded), got %d: %+v", len(combined), combined)
	}
	if combined[0].InfoHash != hVol2ZeroSeedCached || combined[1].InfoHash != hVol1HighSeeded {
		t.Fatalf("unexpected combined releases order/selection: %+v", combined)
	}

	// 5. Indexer fallback (nyaa:sample-series) ignores HideChapters and DedupReleases so everything is presented as-is,
	// while still honoring HideUncached (hiding 0-seed uncached Vol. 3).
	fallbackRes, err := svc.GetReleases(ctx, "nyaa:sample-series", ReleasesOptions{
		UncachedPolicy: "p2p",
		HideUncached:   true,
		DedupReleases:  true,
		HideChapters:   true,
	})
	if err != nil {
		t.Fatalf("GetReleases(fallback) failed: %v", err)
	}
	if len(fallbackRes) != 5 {
		t.Fatalf("expected 5 releases on indexer fallback (all except 0-seed uncached Vol. 3), got %d: %+v", len(fallbackRes), fallbackRes)
	}
	for _, r := range fallbackRes {
		if r.InfoHash == hVol3ZeroSeedUncached {
			t.Fatalf("expected 0-seed uncached torrent to still be hidden on indexer fallback")
		}
	}
}

func TestBrowseKeywordSearchCapsNyaaPages(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "search-cap.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	nyaaHits := make(map[string]int)
	nyaaClient := nyaa.NewClient("https://mirror.example.test", "test-agent", &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			p := req.URL.Query().Get("p")
			nyaaHits[p]++
			pageNum := 1
			_, _ = fmt.Sscanf(p, "%d", &pageNum)
			hash := fmt.Sprintf("%040x", pageNum)
			nextHTML := `<ul class="pagination"><li class="next"><a href="/?p=next">»</a></li></ul>`
			if pageNum >= 6 {
				nextHTML = `<ul class="pagination"><li class="next disabled"><span>»</span></li></ul>`
			}
			body := fmt.Sprintf(`<!doctype html><html><body><table class="torrent-list"><tbody>
<tr>
  <td><a href="/?c=3_1"></a></td>
  <td><a href="/view/%d">[ScanTeam] Sample Epic Vol. %02d (CBZ)</a></td>
  <td><a href="/download/%d.torrent">dl</a><a href="magnet:?xt=urn:btih:%s">m</a></td>
  <td>100.0 MiB</td>
  <td data-timestamp="%d">2026-01-01</td>
  <td>50</td><td>1</td><td>100</td>
</tr>
</tbody></table>%s</body></html>`, 9000+pageNum, pageNum, 9000+pageNum, hash, 1700000000+pageNum*100, nextHTML)
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	})

	svc := NewService(st, nyaaClient, nil)

	// Client page 1 for a keyword search should stop after maxSearchNyaaPages (3) instead of crawling all 6+ pages.
	res1, err := svc.Browse(context.Background(), BrowseRequest{
		Query:    "Sample Epic",
		Category: nyaa.CategoryEnglish,
		Sort:     nyaa.SortSeeders,
		Page:     1,
	})
	if err != nil {
		t.Fatalf("Browse search page 1 failed: %v", err)
	}
	if len(res1.Items) != 1 || !res1.HasNextPage {
		t.Fatalf("expected 1 grouped series with hasNextPage=true, got len=%d hasNext=%v", len(res1.Items), res1.HasNextPage)
	}
	if len(nyaaHits) != maxSearchNyaaPages {
		t.Fatalf("expected exactly %d Nyaa page hits on search page 1, got %d: %+v", maxSearchNyaaPages, len(nyaaHits), nyaaHits)
	}

	// Client page 2 reuses cached Nyaa pages 1..3 and fetches pages 4..6.
	res2, err := svc.Browse(context.Background(), BrowseRequest{
		Query:    "Sample Epic",
		Category: nyaa.CategoryEnglish,
		Sort:     nyaa.SortSeeders,
		Page:     2,
	})
	if err != nil {
		t.Fatalf("Browse search page 2 failed: %v", err)
	}
	if len(res2.Items) != 1 || res2.HasNextPage {
		t.Fatalf("expected 1 grouped series with hasNextPage=false on page 2, got len=%d hasNext=%v", len(res2.Items), res2.HasNextPage)
	}
	if nyaaHits["1"] != 1 || nyaaHits["2"] != 1 || nyaaHits["3"] != 1 || nyaaHits["4"] != 1 || nyaaHits["5"] != 1 || nyaaHits["6"] != 1 {
		t.Fatalf("unexpected Nyaa page hit counts across pages 1..6: %+v", nyaaHits)
	}
}

func TestGetReleasesPreCapChapterFilterAndInspectedRetention(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "precap.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "epic saga",
		AniListID:       888,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}

	var recs []store.TorrentRecord
	// 30 newer single-chapter torrents (more than maxReleaseTorrents = 25).
	for i := 1; i <= 30; i++ {
		recs = append(recs, store.TorrentRecord{
			InfoHash:    fmt.Sprintf("a%039x", i),
			NyaaID:      int64(2000 + i),
			Title:       fmt.Sprintf("[WeeklyTeam] Epic Saga Ch. %03d (CBZ)", 100+i),
			Category:    nyaa.CategoryEnglish,
			Seeders:     20,
			PublishedAt: int64(1750000000 + i*100),
		})
	}
	// 1 older volume torrent that would have been pushed past maxReleaseTorrents by the 30 chapters.
	hOlderVol := "b000000000000000000000000000000000000001"
	recs = append(recs, store.TorrentRecord{
		InfoHash:    hOlderVol,
		NyaaID:      1500,
		Title:       "[VolTeam] Epic Saga Vol. 10 (CBZ)",
		Category:    nyaa.CategoryEnglish,
		Seeders:     45,
		PublishedAt: 1700000000,
	})
	// 1 very old batch torrent that was explicitly imported & inspected from deep Nyaa pages.
	hOldInspectedBatch := "c000000000000000000000000000000000000001"
	recs = append(recs, store.TorrentRecord{
		InfoHash:    hOldInspectedBatch,
		NyaaID:      1100,
		Title:       "[BatchTeam] Epic Saga Vol. 01-09 (CBZ)",
		Category:    nyaa.CategoryEnglish,
		Seeders:     180,
		PublishedAt: 1550000000,
	})
	if err := st.UpsertTorrents(ctx, recs); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, hOldInspectedBatch, []store.TorrentFileRecord{
		{
			InfoHash:         hOldInspectedBatch,
			FileIndex:        0,
			Path:             "Epic Saga Vol. 01.cbz",
			Size:             2048,
			ParsedVolume:     "1",
			NormalizedSeries: "epic saga",
			IsArchive:        true,
		},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	releases, err := svc.GetReleases(ctx, "al:888", ReleasesOptions{
		UncachedPolicy: "p2p",
		HideChapters:   true,
	})
	if err != nil {
		t.Fatalf("GetReleases failed: %v", err)
	}
	if len(releases) != 2 {
		t.Fatalf("expected 2 volume releases (Vol. 10 + old inspected batch Vol. 01), got %d: %+v", len(releases), releases)
	}
	seenHashes := map[string]bool{}
	for _, r := range releases {
		seenHashes[r.InfoHash] = true
	}
	if !seenHashes[hOlderVol] || !seenHashes[hOldInspectedBatch] {
		t.Fatalf("expected both older volume and inspected batch to survive cap, got %+v", releases)
	}
}

func TestSearchIndexerAndImport(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "indexer-search.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	hBatch := "f111111111111111111111111111111111111111"
	hOther := "f222222222222222222222222222222222222222"

	metaBytes := buildBatchTorrentBytes(
		"Deep Quest Vol. 01.cbz",
		"Deep Quest Vol. 02.cbz",
	)

	htmlPage := fmt.Sprintf(`<!doctype html><html><body><table class="torrent-list"><tbody>
<tr>
  <td><a href="/?c=3_1"></a></td>
  <td><a href="/view/4401">[BatchGroup] Deep Quest Vol. 01-02 (CBZ)</a></td>
  <td><a href="/download/4401.torrent">dl</a><a href="magnet:?xt=urn:btih:%s">m</a></td>
  <td>420.0 MiB</td>
  <td data-timestamp="1600000000">2020-09-13</td>
  <td>120</td><td>5</td><td>900</td>
</tr>
<tr>
  <td><a href="/?c=3_1"></a></td>
  <td><a href="/view/4402">[NovelGroup] Deep Quest Vol. 01 (EPUB)</a></td>
  <td><a href="/download/4402.torrent">dl</a><a href="magnet:?xt=urn:btih:%s">m</a></td>
  <td>12.0 MiB</td>
  <td data-timestamp="1600000100">2020-09-13</td>
  <td>15</td><td>1</td><td>50</td>
</tr>
</tbody></table><ul class="pagination"><li class="next"><a href="/?p=3">»</a></li></ul></body></html>`, hBatch, hOther)

	nyaaClient := nyaa.NewClient("https://mirror.example.test", "test-agent", &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/download/4401.torrent") {
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader(metaBytes)),
				}, nil
			}
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(htmlPage)),
			}, nil
		}),
	})

	enricher := &fakeEnricher{
		byTitle: map[string]metadata.SeriesMetadata{
			"deep quest": {
				AniListID: 7777,
				Title:     "Deep Quest Official",
				Status:    "RELEASING",
			},
		},
		byID: map[int]metadata.SeriesMetadata{
			7777: {
				AniListID: 7777,
				Title:     "Deep Quest Official",
				Status:    "RELEASING",
			},
		},
	}

	svc := NewService(st, nyaaClient, enricher)
	svc.SetDebridChecker(&fakeDebrid{cached: map[string]bool{hBatch: true}})

	// 1. Raw indexer search does NOT call AniList and does NOT auto-insert into SQLite.
	res, err := svc.SearchIndexer(ctx, IndexerSearchRequest{
		Query:       "Deep Quest",
		Category:    nyaa.CategoryEnglish,
		Sort:        nyaa.SortSeeders,
		Page:        2,
		CheckDebrid: true,
	})
	if err != nil {
		t.Fatalf("SearchIndexer failed: %v", err)
	}
	if res.Page != 2 || !res.HasNextPage || len(res.Items) != 2 {
		t.Fatalf("unexpected SearchIndexer result: %+v", res)
	}
	if enricher.matchCalls != 0 {
		t.Fatalf("expected 0 AniList calls during raw SearchIndexer, got %d", enricher.matchCalls)
	}
	if res.Items[0].InCatalog || res.Items[0].Inspected {
		t.Fatalf("expected batch torrent not in catalog before import: %+v", res.Items[0])
	}
	if res.Items[0].DebridCached == nil || !*res.Items[0].DebridCached {
		t.Fatalf("expected DebridCached=true for hBatch: %+v", res.Items[0])
	}
	if !res.Items[1].Disregarded {
		t.Fatalf("expected EPUB item flagged as disregarded: %+v", res.Items[1])
	}

	// 2. Import & inspect persists the torrent, expands its files, and resolves AniList series.
	imp, err := svc.ImportIndexerTorrent(ctx, store.TorrentRecord{
		InfoHash:    res.Items[0].InfoHash,
		NyaaID:      res.Items[0].NyaaID,
		Title:       res.Items[0].Title,
		Category:    res.Items[0].Category,
		Size:        res.Items[0].Size,
		SizeLabel:   res.Items[0].SizeLabel,
		Seeders:     res.Items[0].Seeders,
		Leechers:    res.Items[0].Leechers,
		Completed:   res.Items[0].Completed,
		PublishedAt: res.Items[0].PublishedAt,
	}, true)
	if err != nil {
		t.Fatalf("ImportIndexerTorrent failed: %v", err)
	}
	if imp.SeriesID != "al:7777" || !imp.Matched || imp.FileCount != 2 || len(imp.Releases) != 2 {
		t.Fatalf("unexpected import result: %+v", imp)
	}

	// 3. Subsequent SearchIndexer reports the torrent as InCatalog, Inspected, and Mapped.
	resAfter, err := svc.SearchIndexer(ctx, IndexerSearchRequest{
		Query:    "Deep Quest",
		Category: nyaa.CategoryEnglish,
		Sort:     nyaa.SortSeeders,
		Page:     2,
	})
	if err != nil {
		t.Fatalf("SearchIndexer after import failed: %v", err)
	}
	if !resAfter.Items[0].InCatalog || !resAfter.Items[0].Inspected || !resAfter.Items[0].Matched || resAfter.Items[0].SeriesID != "al:7777" {
		t.Fatalf("expected imported status reflected in SearchIndexer: %+v", resAfter.Items[0])
	}
}

func TestImportIndexerTorrentReturnsEmptyReleasesArray(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "import-empty.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	const hash = "e111111111111111111111111111111111111111"
	rec := store.TorrentRecord{
		InfoHash: hash,
		NyaaID:   5501,
		Title:    "[NovelGroup] Sample Anthology Vol. 01 (EPUB)",
		Category: nyaa.CategoryEnglish,
		Size:     1024,
	}
	if err := st.UpsertTorrents(context.Background(), []store.TorrentRecord{rec}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(context.Background(), hash, []store.TorrentFileRecord{{
		InfoHash:  hash,
		FileIndex: 0,
		Path:      "Sample Anthology Vol. 01.epub",
		Size:      1024,
	}}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}

	svc := NewService(st, nil, nil)
	imp, err := svc.ImportIndexerTorrent(context.Background(), rec, false)
	if err != nil {
		t.Fatalf("ImportIndexerTorrent failed: %v", err)
	}
	if imp.Releases == nil {
		t.Fatal("expected non-nil empty releases slice so JSON encodes [] instead of null")
	}
	if len(imp.Releases) != 0 {
		t.Fatalf("expected 0 releases for EPUB-only torrent, got %d", len(imp.Releases))
	}
}

func TestDedupVolumeReleasesPrefersRegularOverCompilation(t *testing.T) {
	items := []ReleaseItem{
		{
			InfoHash:      "compilation00000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Title:         "Sample Series — Vol. 11 (Compilation)",
			Edition:       "Compilation",
			VolumeNumber:  11,
			ChapterNumber: -1,
			Seeders:       99,
			Availability:  AvailLocal,
		},
		{
			// Single-series torrents have no per-file series title.
			InfoHash:      "regular000000000000000000000000000000000",
			Title:         "Vol. 11 [GroupA]",
			VolumeNumber:  11,
			ChapterNumber: -1,
			Seeders:       10,
			Availability:  AvailDebridCached,
		},
		{
			InfoHash:      "booklet000000000000000000000000000000000",
			SeriesTitle:   "Sample Series - Booklet",
			Edition:       "Special Edition",
			VolumeNumber:  11.5,
			ChapterNumber: -1,
			Seeders:       5,
			Availability:  AvailP2PSeeded,
		},
	}

	deduped := dedupReleases(items)
	if len(deduped) != 2 {
		t.Fatalf("expected compilation to be removed and booklet kept, got %d: %+v", len(deduped), deduped)
	}
	for _, r := range deduped {
		if isCompilationRelease(r) {
			t.Fatalf("expected compilation release to be deduplicated out, got %+v", r)
		}
	}
	if deduped[0].InfoHash != "regular000000000000000000000000000000000" {
		t.Fatalf("expected regular Vol. 11 to win over compilation, got %+v", deduped[0])
	}
	if deduped[1].VolumeNumber != 11.5 {
		t.Fatalf("expected unique booklet volume to remain, got %+v", deduped[1])
	}
}

func TestDedupVolumeReleasesKeepsCompilationWhenNoRegularRelease(t *testing.T) {
	items := []ReleaseItem{
		{
			InfoHash:      "compilation00000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Edition:       "Compilation",
			VolumeNumber:  12,
			ChapterNumber: -1,
			Seeders:       7,
			Availability:  AvailP2PSeeded,
		},
	}
	deduped := dedupReleases(items)
	if len(deduped) != 1 || !isCompilationRelease(deduped[0]) {
		t.Fatalf("expected lone compilation release to be kept, got %+v", deduped)
	}
}

func TestDedupVolumeReleasesPrefersLocalOverSeededDebrid(t *testing.T) {
	items := []ReleaseItem{
		{
			InfoHash:      "debrid0000000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			VolumeNumber:  1,
			ChapterNumber: -1,
			Seeders:       42,
			Availability:  AvailDebridCached,
		},
		{
			InfoHash:      "local00000000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			VolumeNumber:  1,
			ChapterNumber: -1,
			Seeders:       0,
			Availability:  AvailLocal,
		},
	}
	deduped := dedupReleases(items)
	if len(deduped) != 1 {
		t.Fatalf("expected 1 deduped volume, got %d", len(deduped))
	}
	if deduped[0].Availability != AvailLocal {
		t.Fatalf("expected local volume to win over seeded debrid, got %+v", deduped[0])
	}
}

func TestDedupReleasesDeduplicatesChaptersWithoutCollidingWithVolumes(t *testing.T) {
	items := []ReleaseItem{
		{
			InfoHash:      "vol1000000000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Volume:        "1",
			VolumeNumber:  1,
			ChapterNumber: -1,
			Seeders:       10,
			Availability:  AvailP2PSeeded,
		},
		{
			InfoHash:      "ch1low0000000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Chapter:       "1",
			VolumeNumber:  -1,
			ChapterNumber: 1,
			Seeders:       5,
			Availability:  AvailP2PSeeded,
		},
		{
			InfoHash:      "ch1high000000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Chapter:       "1",
			VolumeNumber:  -1,
			ChapterNumber: 1,
			Seeders:       40,
			Availability:  AvailP2PSeeded,
		},
		{
			InfoHash:      "ch2local00000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Chapter:       "2",
			VolumeNumber:  -1,
			ChapterNumber: 2,
			Seeders:       0,
			Availability:  AvailLocal,
		},
		{
			InfoHash:      "ch2debrid0000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Chapter:       "2",
			VolumeNumber:  -1,
			ChapterNumber: 2,
			Seeders:       30,
			Availability:  AvailDebridCached,
		},
		{
			InfoHash:      "ch3debridlow0000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Chapter:       "3",
			VolumeNumber:  -1,
			ChapterNumber: 3,
			Seeders:       8,
			Availability:  AvailDebridCached,
		},
		{
			InfoHash:      "ch3p2phigh000000000000000000000000000000",
			SeriesTitle:   "Sample Series",
			Chapter:       "3",
			VolumeNumber:  -1,
			ChapterNumber: 3,
			Seeders:       24,
			Availability:  AvailP2PSeeded,
		},
	}

	deduped := dedupReleases(items)
	if len(deduped) != 4 {
		t.Fatalf("expected 4 deduped releases (Vol. 1, Ch. 1, Ch. 2, Ch. 3), got %d: %+v", len(deduped), deduped)
	}
	if deduped[0].InfoHash != "vol1000000000000000000000000000000000000" {
		t.Fatalf("expected Vol. 1 to remain separate from Ch. 1, got %+v", deduped[0])
	}
	if deduped[1].InfoHash != "ch1high000000000000000000000000000000000" {
		t.Fatalf("expected highest-seeded Ch. 1 to win, got %+v", deduped[1])
	}
	if deduped[2].InfoHash != "ch2local00000000000000000000000000000000" {
		t.Fatalf("expected local Ch. 2 to win over seeded debrid, got %+v", deduped[2])
	}
	if deduped[3].InfoHash != "ch3debridlow0000000000000000000000000000" {
		t.Fatalf("expected debrid-cached Ch. 3 to win over higher-seeded uncached P2P, got %+v", deduped[3])
	}
}

func TestGetReleasesHideChaptersShowsAllWhenNoVolumes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "chapters-only.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if err := st.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: "chapter only series",
		AniListID:       901,
		ManualOverride:  true,
	}); err != nil {
		t.Fatalf("UpsertTitleMapping failed: %v", err)
	}

	hCh1 := "d000000000000000000000000000000000000001"
	hCh2 := "d000000000000000000000000000000000000002"
	hVolCh3 := "d000000000000000000000000000000000000003"
	hBatchCh := "d000000000000000000000000000000000000004"

	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{
			InfoHash:    hCh1,
			NyaaID:      3001,
			Title:       "[Group] Chapter Only Series Ch. 01 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     10,
			PublishedAt: 1700000001,
		},
		{
			InfoHash:    hCh2,
			NyaaID:      3002,
			Title:       "[Group] Chapter Only Series Ch. 02 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     12,
			PublishedAt: 1700000002,
		},
		{
			InfoHash:    hVolCh3,
			NyaaID:      3003,
			Title:       "[Group] Chapter Only Series Vol. 01 Ch. 03 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     15,
			PublishedAt: 1700000003,
		},
	}); err != nil {
		t.Fatalf("UpsertTorrents failed: %v", err)
	}

	svc := NewService(st, nil, nil)

	// 1. Only single-chapter torrents exist (including Vol. 01 Ch. 03): no volume-only release exists,
	// so HideChapters: true must show all 3 chapters.
	releases, err := svc.GetReleases(ctx, "al:901", ReleasesOptions{
		UncachedPolicy: "p2p",
		HideChapters:   true,
	})
	if err != nil {
		t.Fatalf("GetReleases failed: %v", err)
	}
	if len(releases) != 3 {
		t.Fatalf("expected all 3 chapters when no volume releases exist, got %d: %+v", len(releases), releases)
	}

	// 2. Add an inspected batch torrent whose files are also only chapters (Ch. 04, Ch. 05).
	// Still no volume releases exist, so all 5 chapters (batch + single-chapter torrents) must be shown.
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{
			InfoHash:    hBatchCh,
			NyaaID:      3004,
			Title:       "[Group] Chapter Only Series Ch. 04-05 (Batch)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     20,
			PublishedAt: 1700000004,
		},
	}); err != nil {
		t.Fatalf("UpsertTorrents(batch) failed: %v", err)
	}
	if err := st.ReplaceTorrentFiles(ctx, hBatchCh, []store.TorrentFileRecord{
		{
			InfoHash:         hBatchCh,
			FileIndex:        0,
			Path:             "Chapter Only Series Ch. 04.cbz",
			Size:             1024,
			ParsedChapter:    "4",
			NormalizedSeries: "chapter only series",
			IsArchive:        true,
		},
		{
			InfoHash:         hBatchCh,
			FileIndex:        1,
			Path:             "Chapter Only Series Ch. 05.cbz",
			Size:             1024,
			ParsedChapter:    "5",
			NormalizedSeries: "chapter only series",
			IsArchive:        true,
		},
	}); err != nil {
		t.Fatalf("ReplaceTorrentFiles failed: %v", err)
	}

	releasesWithBatch, err := svc.GetReleases(ctx, "al:901", ReleasesOptions{
		UncachedPolicy: "p2p",
		HideChapters:   true,
	})
	if err != nil {
		t.Fatalf("GetReleases(with batch) failed: %v", err)
	}
	if len(releasesWithBatch) != 5 {
		t.Fatalf("expected all 5 chapters when batch only contains chapters, got %d: %+v", len(releasesWithBatch), releasesWithBatch)
	}

	// 3. Once a volume release is added, HideChapters: true hides all 5 chapters and shows only the volume.
	hVol1 := "d000000000000000000000000000000000000005"
	if err := st.UpsertTorrents(ctx, []store.TorrentRecord{
		{
			InfoHash:    hVol1,
			NyaaID:      3005,
			Title:       "[Group] Chapter Only Series Vol. 01 (CBZ)",
			Category:    nyaa.CategoryEnglish,
			Seeders:     25,
			PublishedAt: 1700000005,
		},
	}); err != nil {
		t.Fatalf("UpsertTorrents(vol1) failed: %v", err)
	}

	releasesWithVol, err := svc.GetReleases(ctx, "al:901", ReleasesOptions{
		UncachedPolicy: "p2p",
		HideChapters:   true,
	})
	if err != nil {
		t.Fatalf("GetReleases(with vol) failed: %v", err)
	}
	if len(releasesWithVol) != 1 || releasesWithVol[0].InfoHash != hVol1 {
		t.Fatalf("expected only Vol. 01 once a volume release exists, got %+v", releasesWithVol)
	}
}
