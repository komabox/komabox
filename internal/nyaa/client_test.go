// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/hex"
	"io"
	"net/http"
	"testing"
)

const sampleHTML = `<!doctype html>
<html>
<body>
<table class="table table-bordered table-hover table-striped torrent-list">
	<tbody>
		<tr class="default">
			<td><a href="/?c=3_1" title="Literature - English-translated"></a></td>
			<td colspan="2">
				<a href="/view/9001#comments" class="comments" title="2 comments">2</a>
				<a href="/view/9001" title="[ExampleGroup] Sample Series Vol. 01 (Digital) (CBZ)">[ExampleGroup] Sample Series Vol. 01 (Digital) (CBZ)</a>
			</td>
			<td class="text-center">
				<a href="/download/9001.torrent">dl</a>
				<a href="magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&amp;dn=Sample">mag</a>
			</td>
			<td class="text-center">128.0 MiB</td>
			<td class="text-center" data-timestamp="1700000000">2023-11-14 22:13</td>
			<td class="text-center">42</td>
			<td class="text-center">3</td>
			<td class="text-center">150</td>
		</tr>
	</tbody>
</table>
<ul class="pagination">
	<li class="previous disabled"><a href="#">«</a></li>
	<li class="active"><a href="/?p=1">1</a></li>
	<li class="next"><a href="/?p=2">»</a></li>
</ul>
</body>
</html>`

const sampleRSS = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:nyaa="https://example.test/xmlns/nyaa">
	<channel>
		<item>
			<title>[ScanTeam] Fallback Anthology Ch. 003</title>
			<link>https://mirror.example.test/download/9002.torrent</link>
			<guid isPermaLink="true">https://mirror.example.test/view/9002</guid>
			<pubDate>Tue, 14 Nov 2023 22:13:20 -0000</pubDate>
			<nyaa:seeders>17</nyaa:seeders>
			<nyaa:leechers>2</nyaa:leechers>
			<nyaa:downloads>88</nyaa:downloads>
			<nyaa:infoHash>fedcba9876543210fedcba9876543210fedcba98</nyaa:infoHash>
			<nyaa:categoryId>3_1</nyaa:categoryId>
			<nyaa:size>64.0 MiB</nyaa:size>
		</item>
	</channel>
</rss>`

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func makeResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}

func TestSearchHTMLAndRSSFallback(t *testing.T) {
	var returnBrokenHTML bool
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("page") == "rss" {
				return makeResponse(http.StatusOK, "application/rss+xml", sampleRSS), nil
			}
			if returnBrokenHTML {
				return makeResponse(http.StatusOK, "text/html", "<html><body>Unexpected challenge page</body></html>"), nil
			}
			return makeResponse(http.StatusOK, "text/html", sampleHTML), nil
		}),
	}

	client := NewClient("https://mirror.example.test", "komabox-test/0.1", httpClient)

	res, err := client.Search(context.Background(), SearchQuery{
		Query:    "Sample",
		Category: CategoryEnglish,
		Sort:     SortSeeders,
		Page:     1,
	})
	if err != nil {
		t.Fatalf("Search HTML failed: %v", err)
	}
	if res.Source != "html" || !res.HasNextPage || len(res.Torrents) != 1 {
		t.Fatalf("unexpected HTML search result: %+v", res)
	}
	got := res.Torrents[0]
	if got.NyaaID != 9001 || got.Seeders != 42 || got.Leechers != 3 || got.Completed != 150 {
		t.Fatalf("unexpected torrent fields: %+v", got)
	}
	if got.Meta.SeriesTitle != "Sample Series" || got.Meta.Volume != "1" || got.Meta.Group != "ExampleGroup" {
		t.Fatalf("unexpected parsed meta: %+v", got.Meta)
	}

	// Trigger RSS fallback when HTML layout is unexpected.
	returnBrokenHTML = true
	rssRes, err := client.Search(context.Background(), SearchQuery{Query: "Fallback"})
	if err != nil {
		t.Fatalf("Search RSS fallback failed: %v", err)
	}
	if rssRes.Source != "rss" || len(rssRes.Torrents) != 1 {
		t.Fatalf("unexpected RSS fallback result: %+v", rssRes)
	}
	if rssRes.Torrents[0].NyaaID != 9002 || rssRes.Torrents[0].Meta.Chapter != "3" {
		t.Fatalf("unexpected RSS torrent: %+v", rssRes.Torrents[0])
	}
}

func TestExtractInfoHashFromMagnetBase32(t *testing.T) {
	rawHex := "0123456789abcdef0123456789abcdef01234567"
	rawBytes, _ := hex.DecodeString(rawHex)
	b32 := base32.StdEncoding.EncodeToString(rawBytes)
	got := ExtractInfoHashFromMagnet("magnet:?xt=urn:btih:" + b32 + "&dn=Sample")
	if got != rawHex {
		t.Fatalf("ExtractInfoHashFromMagnet = %q, want %q", got, rawHex)
	}
}
