// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package nyaa

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"github.com/komabox/komabox/internal/logging"
)

var logger = logging.Module("nyaa")

const (
	maxHTMLBodyBytes    = 8 * 1024 * 1024
	maxTorrentFileBytes = 16 * 1024 * 1024
)

var errIndexerNotConfigured = errors.New("indexer URL is not configured; set it in Settings")

// Client queries Nyaa HTML/RSS endpoints and fetches .torrent metainfo files.
type Client struct {
	mu        sync.RWMutex
	baseURL   string
	userAgent string
	http      *http.Client
}

// NewClient constructs a Nyaa client targeting baseURL. The mirror must be
// configured before searching; an empty baseURL fails with a clear error.
func NewClient(baseURL, userAgent string, httpClient *http.Client) *Client {
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "komabox/0.1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		baseURL:   strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		userAgent: userAgent,
		http:      httpClient,
	}
}

// SetBaseURL updates the configured Nyaa mirror URL at runtime.
func (c *Client) SetBaseURL(baseURL string) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.mu.Lock()
	c.baseURL = trimmed
	c.mu.Unlock()
}

func (c *Client) getBaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL
}

// Search queries Nyaa via HTML first and automatically falls back to RSS if HTML scraping fails.
func (c *Client) Search(ctx context.Context, q SearchQuery) (SearchResult, error) {
	res, htmlErr := c.SearchHTML(ctx, q)
	if htmlErr == nil {
		return res, nil
	}
	logger.WarnContext(ctx, "html search failed, falling back to rss", "query", q.Query, "category", q.Category, "sort", q.Sort, "page", q.Page, "err", htmlErr)
	rssRes, rssErr := c.SearchRSS(ctx, q)
	if rssErr != nil {
		logger.ErrorContext(ctx, "search failed on both html and rss", "query", q.Query, "category", q.Category, "sort", q.Sort, "page", q.Page, "htmlErr", htmlErr, "rssErr", rssErr)
		return SearchResult{}, fmt.Errorf("indexer html (%v) and rss (%w) both failed", htmlErr, rssErr)
	}
	return rssRes, nil
}

// SearchHTML scrapes Nyaa's HTML search/browse table for releases and pagination state.
func (c *Client) SearchHTML(ctx context.Context, q SearchQuery) (SearchResult, error) {
	page := q.Page
	if page < 1 {
		page = 1
	}
	cat := NormalizeCategory(q.Category)
	sortKey := NormalizeSort(q.Sort)

	params := url.Values{}
	params.Set("f", "0")
	params.Set("c", cat)
	params.Set("q", strings.TrimSpace(q.Query))
	params.Set("s", sortKey)
	params.Set("o", "desc")
	params.Set("p", strconv.Itoa(page))

	base := c.getBaseURL()
	if base == "" {
		return SearchResult{}, errIndexerNotConfigured
	}
	endpoint := base + "/?" + params.Encode()
	body, err := c.fetchBytes(ctx, endpoint, "text/html,application/xhtml+xml", maxHTMLBodyBytes)
	if err != nil {
		return SearchResult{}, err
	}

	torrents, hasNext, err := ParseHTML(body, base)
	if err != nil {
		return SearchResult{}, err
	}
	logger.DebugContext(ctx, "html search completed", "query", strings.TrimSpace(q.Query), "category", cat, "sort", sortKey, "page", page, "results", len(torrents), "hasNext", hasNext)
	return SearchResult{
		Torrents:    torrents,
		Page:        page,
		HasNextPage: hasNext,
		Source:      "html",
	}, nil
}

// SearchRSS queries Nyaa's RSS endpoint as a structured fallback.
func (c *Client) SearchRSS(ctx context.Context, q SearchQuery) (SearchResult, error) {
	cat := NormalizeCategory(q.Category)
	sortKey := NormalizeSort(q.Sort)

	params := url.Values{}
	params.Set("page", "rss")
	params.Set("c", cat)
	params.Set("q", strings.TrimSpace(q.Query))
	params.Set("s", sortKey)
	params.Set("o", "desc")

	base := c.getBaseURL()
	if base == "" {
		return SearchResult{}, errIndexerNotConfigured
	}
	endpoint := base + "/?" + params.Encode()
	body, err := c.fetchBytes(ctx, endpoint, "application/rss+xml, application/xml, text/xml", maxHTMLBodyBytes)
	if err != nil {
		return SearchResult{}, err
	}

	torrents, err := ParseRSS(body, base, cat)
	if err != nil {
		return SearchResult{}, err
	}
	logger.DebugContext(ctx, "rss search completed", "query", strings.TrimSpace(q.Query), "category", cat, "sort", sortKey, "results", len(torrents))
	return SearchResult{
		Torrents:    torrents,
		Page:        1,
		HasNextPage: false,
		Source:      "rss",
	}, nil
}

// FetchMetainfo downloads a .torrent file and decodes its bencode metainfo and file list.
func (c *Client) FetchMetainfo(ctx context.Context, torrentURL string) (*Metainfo, []byte, error) {
	resolved := c.resolveURL(torrentURL)
	if resolved == "" {
		return nil, nil, errors.New("torrentURL is required")
	}
	raw, err := c.fetchBytes(ctx, resolved, "application/x-bittorrent, */*", maxTorrentFileBytes)
	if err != nil {
		return nil, nil, err
	}
	meta, err := DecodeMetainfo(raw)
	if err != nil {
		return nil, nil, err
	}
	return meta, raw, nil
}

func (c *Client) fetchBytes(ctx context.Context, endpoint, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http get %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("unexpected status %d from %s", resp.StatusCode, endpoint)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read response %s: %w", endpoint, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response from %s exceeded %d bytes", endpoint, limit)
	}
	return data, nil
}

func (c *Client) resolveURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	if strings.HasPrefix(trimmed, "/") {
		return c.getBaseURL() + trimmed
	}
	return c.getBaseURL() + "/" + trimmed
}

// ParseHTML parses a Nyaa HTML search/browse page into torrents and pagination info.
func ParseHTML(body []byte, baseURL string) ([]Torrent, bool, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, false, fmt.Errorf("parse indexer html: %w", err)
	}

	table := findFirstElement(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "table" && hasClass(n, "torrent-list")
	})
	if table == nil {
		if bytes.Contains(bytes.ToLower(body), []byte("no results found")) {
			return nil, false, nil
		}
		return nil, false, errors.New("indexer torrent-list table not found in html")
	}

	tbody := findFirstElement(table, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "tbody"
	})
	rowParent := table
	if tbody != nil {
		rowParent = tbody
	}

	var torrents []Torrent
	for child := rowParent.FirstChild; child != nil; child = child.NextSibling {
		if child.Type != html.ElementNode || child.Data != "tr" {
			continue
		}
		if t, ok := parseHTMLRow(child, strings.TrimRight(baseURL, "/")); ok {
			torrents = append(torrents, t)
		}
	}

	hasNext := parseHasNextPage(doc)
	return torrents, hasNext, nil
}

func parseHTMLRow(tr *html.Node, baseURL string) (Torrent, bool) {
	var cells []*html.Node
	for child := tr.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.ElementNode && child.Data == "td" {
			cells = append(cells, child)
		}
	}
	if len(cells) < 8 {
		return Torrent{}, false
	}

	var t Torrent

	// Cell 0: Category link (e.g. /?c=3_1).
	if catLink := findFirstElement(cells[0], func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "a"
	}); catLink != nil {
		if u, err := url.Parse(getAttr(catLink, "href")); err == nil {
			if c := u.Query().Get("c"); c != "" {
				t.Category = c
			}
		}
	}

	// Cell 1: Title link (/view/{id}), skipping comments anchor.
	for _, a := range findAllElements(cells[1], "a") {
		href := getAttr(a, "href")
		if strings.Contains(href, "#comments") {
			continue
		}
		if id := parseNyaaIDFromPath(href); id > 0 {
			t.NyaaID = id
		}
		title := strings.TrimSpace(getAttr(a, "title"))
		if title == "" {
			title = strings.TrimSpace(nodeText(a))
		}
		if title != "" {
			t.Title = title
		}
	}
	if t.Title == "" {
		return Torrent{}, false
	}

	// Cell 2: Download .torrent + magnet link.
	for _, a := range findAllElements(cells[2], "a") {
		href := strings.TrimSpace(getAttr(a, "href"))
		switch {
		case strings.HasPrefix(href, "magnet:"):
			t.Magnet = href
			t.InfoHash = ExtractInfoHashFromMagnet(href)
		case strings.HasSuffix(strings.ToLower(href), ".torrent") || strings.Contains(href, "/download/"):
			if strings.HasPrefix(href, "/") && baseURL != "" {
				t.TorrentURL = baseURL + href
			} else {
				t.TorrentURL = href
			}
			if t.NyaaID == 0 {
				t.NyaaID = parseNyaaIDFromPath(href)
			}
		}
	}

	if t.InfoHash == "" {
		return Torrent{}, false
	}
	if t.Magnet == "" {
		t.Magnet = BuildMagnet(t.InfoHash, t.Title)
	}
	if t.TorrentURL == "" && t.NyaaID > 0 && baseURL != "" {
		t.TorrentURL = fmt.Sprintf("%s/download/%d.torrent", baseURL, t.NyaaID)
	}

	// Cell 3: Size.
	t.SizeLabel = strings.TrimSpace(nodeText(cells[3]))
	t.SizeBytes = ParseSize(t.SizeLabel)

	// Cell 4: PublishedAt (Unix timestamp attribute or UTC date string).
	if ts := strings.TrimSpace(getAttr(cells[4], "data-timestamp")); ts != "" {
		if sec, err := strconv.ParseInt(ts, 10, 64); err == nil && sec > 0 {
			t.PublishedAt = time.Unix(sec, 0).UTC()
		}
	}
	if t.PublishedAt.IsZero() {
		t.PublishedAt = parseHTMLDate(nodeText(cells[4]))
	}

	// Cells 5, 6, 7: Seeders, Leechers, Completed.
	t.Seeders = parseIntText(nodeText(cells[5]))
	t.Leechers = parseIntText(nodeText(cells[6]))
	t.Completed = parseIntText(nodeText(cells[7]))
	t.Meta = ParseTitleWithCategory(t.Title, t.Category)

	return t, true
}

func parseHasNextPage(doc *html.Node) bool {
	pag := findFirstElement(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "ul" && hasClass(n, "pagination")
	})
	if pag == nil {
		return false
	}
	for _, li := range findAllElements(pag, "li") {
		if hasClass(li, "next") && !hasClass(li, "disabled") {
			return true
		}
	}
	for _, a := range findAllElements(pag, "a") {
		if strings.EqualFold(getAttr(a, "rel"), "next") {
			return true
		}
	}
	return false
}

type rssFeed struct {
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title      string `xml:"title"`
	Link       string `xml:"link"`
	GUID       string `xml:"guid"`
	PubDate    string `xml:"pubDate"`
	InfoHash   string `xml:"infoHash"`
	CategoryID string `xml:"categoryId"`
	Size       string `xml:"size"`
	Seeders    int    `xml:"seeders"`
	Leechers   int    `xml:"leechers"`
	Downloads  int    `xml:"downloads"`
}

// ParseRSS parses a Nyaa RSS XML feed into Torrent records.
func ParseRSS(body []byte, baseURL, fallbackCategory string) ([]Torrent, error) {
	var feed rssFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("decode indexer rss: %w", err)
	}

	baseURL = strings.TrimRight(baseURL, "/")
	out := make([]Torrent, 0, len(feed.Channel.Items))
	for _, item := range feed.Channel.Items {
		hash := strings.ToLower(strings.TrimSpace(item.InfoHash))
		if hash == "" {
			continue
		}
		nyaaID := parseNyaaIDFromPath(item.GUID)
		if nyaaID == 0 {
			nyaaID = parseNyaaIDFromPath(item.Link)
		}
		cat := strings.TrimSpace(item.CategoryID)
		if cat == "" {
			cat = fallbackCategory
		}
		torrentURL := strings.TrimSpace(item.Link)
		if torrentURL == "" && nyaaID > 0 && baseURL != "" {
			torrentURL = fmt.Sprintf("%s/download/%d.torrent", baseURL, nyaaID)
		}
		title := strings.TrimSpace(item.Title)
		sizeLabel := strings.TrimSpace(item.Size)

		out = append(out, Torrent{
			NyaaID:      nyaaID,
			Title:       title,
			InfoHash:    hash,
			Magnet:      BuildMagnet(hash, title),
			TorrentURL:  torrentURL,
			Category:    cat,
			SizeBytes:   ParseSize(sizeLabel),
			SizeLabel:   sizeLabel,
			Seeders:     item.Seeders,
			Leechers:    item.Leechers,
			Completed:   item.Downloads,
			PublishedAt: parsePubDate(item.PubDate),
			Meta:        ParseTitleWithCategory(title, cat),
		})
	}
	return out, nil
}

// BuildMagnet builds a magnet URI from a lowercase hex infohash and display name.
func BuildMagnet(infoHash, title string) string {
	v := url.Values{}
	v.Set("dn", title)
	v.Add("tr", "udp://open.stealth.si:80/announce")
	v.Add("tr", "udp://tracker.opentrackr.org:1337/announce")
	return "magnet:?xt=urn:btih:" + strings.ToLower(strings.TrimSpace(infoHash)) + "&" + v.Encode()
}

// ExtractInfoHashFromMagnet extracts a 40-char lowercase hex infohash from a magnet URI (hex or base32).
func ExtractInfoHashFromMagnet(magnet string) string {
	u, err := url.Parse(strings.TrimSpace(magnet))
	if err != nil {
		return ""
	}
	for _, xt := range u.Query()["xt"] {
		lower := strings.ToLower(strings.TrimSpace(xt))
		if !strings.HasPrefix(lower, "urn:btih:") {
			continue
		}
		rawHash := strings.TrimPrefix(lower, "urn:btih:")
		if len(rawHash) == 40 {
			if _, err := hex.DecodeString(rawHash); err == nil {
				return rawHash
			}
		}
		if len(rawHash) == 32 {
			decoded, err := base32.StdEncoding.DecodeString(strings.ToUpper(rawHash))
			if err == nil && len(decoded) == 20 {
				return hex.EncodeToString(decoded)
			}
		}
	}
	return ""
}

// ParseSize converts a Nyaa size label (e.g., "1.5 GiB", "420.0 MiB") to bytes.
func ParseSize(raw string) int64 {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) != 2 {
		return 0
	}
	val, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || val < 0 {
		return 0
	}
	var mult float64
	switch strings.ToLower(fields[1]) {
	case "b", "bytes":
		mult = 1
	case "kib":
		mult = 1024
	case "mib":
		mult = 1024 * 1024
	case "gib":
		mult = 1024 * 1024 * 1024
	case "tib":
		mult = 1024 * 1024 * 1024 * 1024
	case "kb":
		mult = 1000
	case "mb":
		mult = 1000 * 1000
	case "gb":
		mult = 1000 * 1000 * 1000
	case "tb":
		mult = 1000 * 1000 * 1000 * 1000
	default:
		return 0
	}
	return int64(val * mult)
}

func parseNyaaIDFromPath(raw string) int64 {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0
	}
	if u, err := url.Parse(trimmed); err == nil && u.Path != "" {
		trimmed = u.Path
	}
	base := path.Base(trimmed)
	base = strings.TrimSuffix(base, ".torrent")
	id, err := strconv.ParseInt(base, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func parsePubDate(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func parseHTMLDate(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func parseIntText(raw string) int {
	clean := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	n, err := strconv.Atoi(clean)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func findFirstElement(root *html.Node, match func(*html.Node) bool) *html.Node {
	if root == nil {
		return nil
	}
	if match(root) {
		return root
	}
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if found := findFirstElement(c, match); found != nil {
			return found
		}
	}
	return nil
}

func findAllElements(root *html.Node, tag string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == tag {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func hasClass(n *html.Node, target string) bool {
	for _, attr := range n.Attr {
		if attr.Key == "class" {
			for _, cls := range strings.Fields(attr.Val) {
				if cls == target {
					return true
				}
			}
		}
	}
	return false
}

func getAttr(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
