package catalog

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/eridil3/komabox/internal/metadata"
	"github.com/eridil3/komabox/internal/nyaa"
	"github.com/eridil3/komabox/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type fakeEnricher struct {
	byTitle map[string]metadata.SeriesMetadata
	byID    map[int]metadata.SeriesMetadata
}

func (f *fakeEnricher) SearchManga(_ context.Context, _ string, _ int) ([]metadata.SeriesMetadata, error) {
	return nil, nil
}

func (f *fakeEnricher) GetMangaByID(_ context.Context, id int) (metadata.SeriesMetadata, error) {
	m, ok := f.byID[id]
	if !ok {
		return metadata.SeriesMetadata{}, fmt.Errorf("not found: %d", id)
	}
	return m, nil
}

func (f *fakeEnricher) MatchTitle(_ context.Context, title string) (metadata.SeriesMetadata, float64, error) {
	m, ok := f.byTitle[nyaa.NormalizeTitle(title)]
	if !ok {
		return metadata.SeriesMetadata{}, 0, nil
	}
	return m, 1.0, nil
}

type fakeDebrid struct {
	cached map[string]bool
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
	// Debrid cached release ranks ahead of p2p_seeded; volume-only releases keep ChapterNumber = -1.
	if releases[0].Availability != AvailDebridCached || releases[0].ChapterNumber != 10 {
		t.Fatalf("unexpected top release: %+v", releases[0])
	}
	if releases[1].Volume != "1" || releases[1].ChapterNumber != -1 || releases[2].Volume != "2" || releases[2].ChapterNumber != -1 {
		t.Fatalf("unexpected volume releases: %+v %+v", releases[1], releases[2])
	}

	tok, err := DecodeReleaseToken(releases[1].ReleaseToken)
	if err != nil || tok.InfoHash != "1111111111111111111111111111111111111111" || tok.FileIndex != 0 {
		t.Fatalf("unexpected decoded token: %+v err=%v", tok, err)
	}

	// Verify hide policy filters out P2P-only releases.
	hiddenRes, err := svc.GetReleases(context.Background(), "al:555", ReleasesOptions{UncachedPolicy: "hide"})
	if err != nil || len(hiddenRes) != 1 || hiddenRes[0].Availability != AvailDebridCached {
		t.Fatalf("unexpected hide-policy releases: %+v err=%v", hiddenRes, err)
	}
}
