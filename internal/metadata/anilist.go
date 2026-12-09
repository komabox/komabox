// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package metadata provides manga metadata enrichment interfaces and an AniList GraphQL client.
package metadata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/nyaa"
)

var logger = logging.Module("metadata")

const DefaultMatchThreshold = 0.72

var oneShotCueRe = regexp.MustCompile(`(?i)(?:\bone[-\s]?shots?\b|読切|読み切り)`)

// SeriesMetadata holds canonical manga series metadata returned by an enricher.
type SeriesMetadata struct {
	AniListID   int      `json:"anilistId"`
	Title       string   `json:"title"`
	AltTitles   []string `json:"altTitles"`
	CoverURL    string   `json:"coverUrl"`
	Description string   `json:"description"`
	Genres      []string `json:"genres"`
	Status      string   `json:"status"`
	Format      string   `json:"format,omitempty"`
}

// MetadataEnricher resolves canonical series metadata by title or upstream ID.
type MetadataEnricher interface {
	SearchManga(ctx context.Context, query string, limit int) ([]SeriesMetadata, error)
	GetMangaByID(ctx context.Context, anilistID int) (SeriesMetadata, error)
	MatchTitle(ctx context.Context, title string) (SeriesMetadata, float64, error)
}

// TitleMatchResult holds the outcome of matching a single title in a batch lookup.
type TitleMatchResult struct {
	Metadata SeriesMetadata
	Score    float64
	Err      error
}

// BatchTitleMatcher is an optional extension of MetadataEnricher that resolves multiple titles
// in a single aliased GraphQL request to minimize latency and avoid rate-limit bursts.
type BatchTitleMatcher interface {
	MatchTitlesBatch(ctx context.Context, titles []string) map[string]TitleMatchResult
}

// AniListClient queries AniList's GraphQL API for manga metadata.
type AniListClient struct {
	endpoint  string
	userAgent string
	http      *http.Client

	rateMu       sync.Mutex
	limiter      *rate.Limiter
	blockedUntil time.Time
}

// NewAniListClient constructs an AniList GraphQL client.
func NewAniListClient(endpoint, userAgent string, httpClient *http.Client) *AniListClient {
	if strings.TrimSpace(endpoint) == "" {
		endpoint = "https://graphql.anilist.co"
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "komabox/0.1"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &AniListClient{
		endpoint:  strings.TrimRight(strings.TrimSpace(endpoint), "/"),
		userAgent: userAgent,
		http:      httpClient,
		limiter:   rate.NewLimiter(rate.Every(700*time.Millisecond), 2),
	}
}

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type anilistMedia struct {
	ID          int      `json:"id"`
	Status      string   `json:"status"`
	Format      string   `json:"format"`
	Description string   `json:"description"`
	Genres      []string `json:"genres"`
	Synonyms    []string `json:"synonyms"`
	Title       struct {
		Romaji  string `json:"romaji"`
		English string `json:"english"`
		Native  string `json:"native"`
	} `json:"title"`
	CoverImage struct {
		ExtraLarge string `json:"extraLarge"`
		Large      string `json:"large"`
	} `json:"coverImage"`
}

// SearchManga searches AniList for manga entries matching query.
func (c *AniListClient) SearchManga(ctx context.Context, query string, limit int) ([]SeriesMetadata, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 25 {
		limit = 10
	}

	const gql = `
query ($search: String, $perPage: Int) {
  Page(page: 1, perPage: $perPage) {
    media(search: $search, type: MANGA, sort: SEARCH_MATCH) {
      id
      status
      format
      description(asHtml: false)
      genres
      synonyms
      title { romaji english native }
      coverImage { extraLarge large }
    }
  }
}`

	var resp struct {
		Data struct {
			Page struct {
				Media []anilistMedia `json:"media"`
			} `json:"Page"`
		} `json:"data"`
	}
	if err := c.do(ctx, gql, map[string]any{"search": q, "perPage": limit}, &resp); err != nil {
		return nil, err
	}

	out := make([]SeriesMetadata, 0, len(resp.Data.Page.Media))
	for _, m := range resp.Data.Page.Media {
		out = append(out, toSeriesMetadata(m))
	}
	return out, nil
}

// GetMangaByID fetches canonical metadata for a single AniList manga ID.
func (c *AniListClient) GetMangaByID(ctx context.Context, anilistID int) (SeriesMetadata, error) {
	if anilistID <= 0 {
		return SeriesMetadata{}, errors.New("anilistID must be positive")
	}
	const gql = `
query ($id: Int) {
  Media(id: $id, type: MANGA) {
    id
    status
    format
    description(asHtml: false)
    genres
    synonyms
    title { romaji english native }
    coverImage { extraLarge large }
  }
}`

	var resp struct {
		Data struct {
			Media anilistMedia `json:"Media"`
		} `json:"data"`
	}
	if err := c.do(ctx, gql, map[string]any{"id": anilistID}, &resp); err != nil {
		return SeriesMetadata{}, err
	}
	if resp.Data.Media.ID == 0 {
		return SeriesMetadata{}, fmt.Errorf("anilist manga %d not found", anilistID)
	}
	return toSeriesMetadata(resp.Data.Media), nil
}

// MatchTitle queries AniList for title and returns the highest-scoring candidate if above DefaultMatchThreshold.
// For dual-language titles separated by " - ", " / ", or " | ", it falls back to searching individual title segments.
func (c *AniListClient) MatchTitle(ctx context.Context, title string) (SeriesMetadata, float64, error) {
	queries := make([]string, 0, 3)
	queries = append(queries, title)
	for _, seg := range splitDualTitleSegments(title) {
		queries = append(queries, seg)
	}

	var best SeriesMetadata
	var bestScore float64
	var lastErr error
	seenQuery := make(map[string]bool, len(queries))
	var pool []SeriesMetadata
	seenID := make(map[int]bool)

	for _, q := range queries {
		normQ := nyaa.NormalizeTitle(q)
		if normQ == "" || seenQuery[normQ] {
			continue
		}
		seenQuery[normQ] = true

		candidates, err := c.SearchManga(ctx, q, 8)
		if err != nil {
			lastErr = err
			continue
		}
		for _, cand := range candidates {
			if !seenID[cand.AniListID] {
				seenID[cand.AniListID] = true
				pool = append(pool, cand)
			}
		}
		candBest, candScore := MatchBest(title, pool)
		if candScore > bestScore {
			best = candBest
			bestScore = candScore
		}
		if bestScore >= DefaultMatchThreshold {
			logger.DebugContext(ctx, "anilist title matched", "query", title, "searchQuery", q, "title", best.Title, "anilistId", best.AniListID, "score", bestScore)
			return best, bestScore, nil
		}
	}

	if len(pool) == 0 && lastErr != nil {
		return SeriesMetadata{}, 0, lastErr
	}
	logger.DebugContext(ctx, "anilist title match below threshold", "query", title, "bestTitle", best.Title, "bestId", best.AniListID, "score", bestScore, "threshold", DefaultMatchThreshold)
	return SeriesMetadata{}, bestScore, nil
}

// searchMangaBatch executes a single aliased GraphQL query for multiple search strings.
func (c *AniListClient) searchMangaBatch(ctx context.Context, queries []string, limit int) (map[string][]SeriesMetadata, error) {
	if len(queries) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > 25 {
		limit = 8
	}

	var (
		varDefs []string
		fields  []string
		vars    = map[string]any{"perPage": limit}
		keys    = make([]string, len(queries))
	)
	varDefs = append(varDefs, "$perPage: Int")
	for i, q := range queries {
		alias := fmt.Sprintf("q%d", i)
		varName := fmt.Sprintf("s%d", i)
		keys[i] = alias
		varDefs = append(varDefs, fmt.Sprintf("$%s: String", varName))
		vars[varName] = q
		fields = append(fields, fmt.Sprintf(`%s: Page(page: 1, perPage: $perPage) {
    media(search: $%s, type: MANGA, sort: SEARCH_MATCH) {
      id
      status
      format
      description(asHtml: false)
      genres
      synonyms
      title { romaji english native }
      coverImage { extraLarge large }
    }
  }`, alias, varName))
	}

	gql := fmt.Sprintf("query (%s) {\n  %s\n}", strings.Join(varDefs, ", "), strings.Join(fields, "\n  "))

	var resp struct {
		Data map[string]struct {
			Media []anilistMedia `json:"media"`
		} `json:"data"`
	}
	if err := c.do(ctx, gql, vars, &resp); err != nil {
		return nil, err
	}

	out := make(map[string][]SeriesMetadata, len(queries))
	for i, q := range queries {
		page, ok := resp.Data[keys[i]]
		if !ok {
			continue
		}
		items := make([]SeriesMetadata, 0, len(page.Media))
		for _, m := range page.Media {
			items = append(items, toSeriesMetadata(m))
		}
		out[q] = items
	}
	return out, nil
}

// MatchTitlesBatch resolves multiple titles using aliased GraphQL queries (1 HTTP request for primary titles,
// plus at most 1 additional batched request for dual-language fallback segments that missed the threshold).
func (c *AniListClient) MatchTitlesBatch(ctx context.Context, titles []string) map[string]TitleMatchResult {
	results := make(map[string]TitleMatchResult, len(titles))
	uniqueTitles := make([]string, 0, len(titles))
	seen := make(map[string]bool, len(titles))
	for _, raw := range titles {
		t := strings.TrimSpace(raw)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		uniqueTitles = append(uniqueTitles, t)
	}
	if len(uniqueTitles) == 0 {
		return results
	}
	startedAt := time.Now()

	const maxBatchAliases = 12
	pools := make(map[string][]SeriesMetadata, len(uniqueTitles))
	seenIDs := make(map[string]map[int]bool, len(uniqueTitles))
	mergePool := func(title string, cands []SeriesMetadata) {
		if seenIDs[title] == nil {
			seenIDs[title] = make(map[int]bool, len(cands))
		}
		for _, cand := range cands {
			if !seenIDs[title][cand.AniListID] {
				seenIDs[title][cand.AniListID] = true
				pools[title] = append(pools[title], cand)
			}
		}
	}

	// Pass 1: primary titles in chunked aliased GraphQL calls.
	for start := 0; start < len(uniqueTitles); start += maxBatchAliases {
		end := min(start+maxBatchAliases, len(uniqueTitles))
		chunk := uniqueTitles[start:end]
		batchMap, err := c.searchMangaBatch(ctx, chunk, 8)
		if err != nil {
			for _, t := range chunk {
				results[t] = TitleMatchResult{Err: err}
			}
			continue
		}
		for _, t := range chunk {
			mergePool(t, batchMap[t])
			best, score := MatchBest(t, pools[t])
			if score >= DefaultMatchThreshold {
				results[t] = TitleMatchResult{Metadata: best, Score: score}
			}
		}
	}

	// Pass 2: collect dual-language fallback segments for titles that missed threshold.
	type segRef struct {
		title string
		seg   string
	}
	var segRefs []segRef
	var segQueries []string
	seenSegQ := make(map[string]bool)
	for _, t := range uniqueTitles {
		if r, done := results[t]; done && (r.Metadata.AniListID > 0 || r.Err != nil) {
			continue
		}
		normTitle := nyaa.NormalizeTitle(t)
		for _, seg := range splitDualTitleSegments(t) {
			normSeg := nyaa.NormalizeTitle(seg)
			if normSeg == "" || normSeg == normTitle {
				continue
			}
			segRefs = append(segRefs, segRef{title: t, seg: seg})
			if !seenSegQ[seg] {
				seenSegQ[seg] = true
				segQueries = append(segQueries, seg)
			}
		}
	}

	if len(segQueries) > 0 {
		segCandidates := make(map[string][]SeriesMetadata, len(segQueries))
		for start := 0; start < len(segQueries); start += maxBatchAliases {
			end := min(start+maxBatchAliases, len(segQueries))
			chunk := segQueries[start:end]
			batchMap, err := c.searchMangaBatch(ctx, chunk, 8)
			if err != nil {
				continue
			}
			for q, cands := range batchMap {
				segCandidates[q] = cands
			}
		}
		for _, ref := range segRefs {
			mergePool(ref.title, segCandidates[ref.seg])
		}
	}

	matchedCount := 0
	for _, t := range uniqueTitles {
		if r, done := results[t]; done && (r.Metadata.AniListID > 0 || r.Err != nil) {
			if r.Metadata.AniListID > 0 {
				matchedCount++
			}
			continue
		}
		best, score := MatchBest(t, pools[t])
		if score >= DefaultMatchThreshold {
			results[t] = TitleMatchResult{Metadata: best, Score: score}
			matchedCount++
		} else {
			results[t] = TitleMatchResult{Score: score}
		}
	}
	logger.DebugContext(ctx, "anilist batch title match completed",
		"titles", len(uniqueTitles),
		"matched", matchedCount,
		"fallbackQueries", len(segQueries),
		"durationMs", time.Since(startedAt).Milliseconds(),
	)
	return results
}

// MatchBest finds the closest matching candidate for rawTitle and returns its similarity score in [0, 1].
func MatchBest(rawTitle string, candidates []SeriesMetadata) (SeriesMetadata, float64) {
	normQuery := nyaa.NormalizeTitle(rawTitle)
	if normQuery == "" || len(candidates) == 0 {
		return SeriesMetadata{}, 0
	}
	segments := splitDualTitleSegments(rawTitle)
	normSegments := make([]string, 0, len(segments))
	for _, seg := range segments {
		if ns := nyaa.NormalizeTitle(seg); ns != "" && ns != normQuery {
			normSegments = append(normSegments, ns)
		}
	}

	queryIsOneShot := oneShotCueRe.MatchString(rawTitle)

	var best SeriesMetadata
	var bestScore float64
	for _, cand := range candidates {
		score := scoreCandidate(normQuery, normSegments, queryIsOneShot, cand)
		if score > bestScore {
			bestScore = score
			best = cand
		}
	}
	return best, bestScore
}

func scoreCandidate(normQuery string, normSegments []string, queryIsOneShot bool, cand SeriesMetadata) float64 {
	allTitles := make([]string, 0, 1+len(cand.AltTitles))
	if nt := nyaa.NormalizeTitle(cand.Title); nt != "" {
		allTitles = append(allTitles, nt)
	}
	for _, alt := range cand.AltTitles {
		if na := nyaa.NormalizeTitle(alt); na != "" {
			allTitles = append(allTitles, na)
		}
	}

	best := 0.0
	for i, t := range allTitles {
		if s := TitleSimilarity(normQuery, t); s > best {
			best = s
		}
		// Match concatenated dual-language titles (e.g. "Romaji Title English Title").
		for j := i + 1; j < len(allTitles); j++ {
			if allTitles[j] == t {
				continue
			}
			if s := TitleSimilarity(normQuery, t+" "+allTitles[j]); s > best {
				best = s
			}
			if s := TitleSimilarity(normQuery, allTitles[j]+" "+t); s > best {
				best = s
			}
		}
		for _, seg := range normSegments {
			if s := TitleSimilarity(seg, t) * 0.96; s > best {
				best = s
			}
		}
	}
	format := strings.TrimSpace(cand.Format)
	// Prefer serialized MANGA over NOVEL and, unless explicitly requested, ONE_SHOT when titles collide.
	if strings.EqualFold(format, "NOVEL") {
		best *= 0.9
	} else if queryIsOneShot && strings.EqualFold(format, "MANGA") {
		best *= 0.95
	} else if !queryIsOneShot && strings.EqualFold(format, "ONE_SHOT") {
		best *= 0.95
	}
	return best
}

func splitDualTitleSegments(raw string) []string {
	seps := []string{" / ", " | ", " - ", " – ", " — "}
	parts := []string{strings.TrimSpace(raw)}
	for _, sep := range seps {
		var next []string
		for _, p := range parts {
			for _, sub := range strings.Split(p, sep) {
				sub = strings.TrimSpace(sub)
				if sub != "" {
					next = append(next, sub)
				}
			}
		}
		parts = next
	}
	if len(parts) <= 1 {
		return nil
	}
	var out []string
	for _, p := range parts {
		norm := nyaa.NormalizeTitle(p)
		if norm == "" {
			continue
		}
		// Guard against short/generic suffixes like "Part 2" or "v2" hijacking matches.
		if len(strings.Fields(norm)) >= 2 || len([]rune(norm)) >= 6 {
			out = append(out, p)
		}
	}
	return out
}

// TitleSimilarity computes a combined Dice-bigram and token-overlap similarity in [0, 1] on normalized strings.
func TitleSimilarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1.0
	}
	dice := diceSimilarity(a, b)
	tok := tokenJaccard(a, b)
	if dice > tok {
		return 0.7*dice + 0.3*tok
	}
	return 0.5*dice + 0.5*tok
}

func diceSimilarity(a, b string) float64 {
	ra := []rune(a)
	rb := []rune(b)
	if len(ra) < 2 || len(rb) < 2 {
		if a == b {
			return 1
		}
		return 0
	}
	bgA := make(map[string]int, len(ra)-1)
	for i := 0; i < len(ra)-1; i++ {
		bgA[string(ra[i:i+2])]++
	}
	matches := 0
	for i := 0; i < len(rb)-1; i++ {
		bg := string(rb[i : i+2])
		if bgA[bg] > 0 {
			bgA[bg]--
			matches++
		}
	}
	return float64(2*matches) / float64((len(ra)-1)+(len(rb)-1))
}

func tokenJaccard(a, b string) float64 {
	fa := strings.Fields(a)
	fb := strings.Fields(b)
	if len(fa) == 0 || len(fb) == 0 {
		return 0
	}
	setA := make(map[string]struct{}, len(fa))
	for _, w := range fa {
		setA[w] = struct{}{}
	}
	setB := make(map[string]struct{}, len(fb))
	for _, w := range fb {
		setB[w] = struct{}{}
	}
	inter := 0
	for w := range setA {
		if _, ok := setB[w]; ok {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func (c *AniListClient) waitRateLimit(ctx context.Context) error {
	c.rateMu.Lock()
	blocked := c.blockedUntil
	lim := c.limiter
	c.rateMu.Unlock()

	if now := time.Now(); blocked.After(now) {
		wait := blocked.Sub(now)
		// Avoid stalling a user request for a full 60s AniList lockout; fail fast so Nyaa fallback is used.
		if wait > 5*time.Second {
			logger.WarnContext(ctx, "skipping anilist request during rate-limit cooldown", "remainingSec", int(wait.Seconds())+1)
			return fmt.Errorf("anilist rate limit cooldown active (%ds remaining)", int(wait.Seconds())+1)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	if lim != nil {
		return lim.Wait(ctx)
	}
	return nil
}

func (c *AniListClient) observeRateLimitHeaders(ctx context.Context, resp *http.Response) {
	if resp == nil {
		return
	}
	now := time.Now()
	c.rateMu.Lock()
	defer c.rateMu.Unlock()

	if resp.StatusCode == http.StatusTooManyRequests {
		wait := 60 * time.Second
		if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
			if sec, err := strconv.Atoi(raw); err == nil && sec > 0 {
				wait = time.Duration(sec) * time.Second
			}
		} else if raw := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")); raw != "" {
			if ts, err := strconv.ParseInt(raw, 10, 64); err == nil {
				if d := time.Until(time.Unix(ts, 0)); d > 0 {
					wait = d
				}
			}
		}
		c.blockedUntil = now.Add(wait)
		if c.limiter != nil {
			c.limiter.SetLimit(rate.Every(2100 * time.Millisecond))
			c.limiter.SetBurst(1)
		}
		return
	}

	limit, _ := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-RateLimit-Limit")))
	remaining, remErr := strconv.Atoi(strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")))
	if c.limiter == nil {
		return
	}
	if limit > 0 && limit <= 35 {
		// AniList degraded mode (~30 req/min): pace to ~28 req/min.
		if c.limiter.Burst() != 1 {
			logger.WarnContext(ctx, "anilist degraded rate limit detected, slowing request pacing", "limit", limit, "remaining", remaining)
		}
		c.limiter.SetLimit(rate.Every(2100 * time.Millisecond))
		c.limiter.SetBurst(1)
	} else if remErr == nil && remaining <= 3 {
		if c.limiter.Burst() != 1 {
			logger.WarnContext(ctx, "anilist rate limit nearly exhausted, slowing request pacing", "limit", limit, "remaining", remaining)
		}
		c.limiter.SetLimit(rate.Every(2100 * time.Millisecond))
		c.limiter.SetBurst(1)
	} else if limit >= 60 && (remErr != nil || remaining > 10) {
		c.limiter.SetLimit(rate.Every(700 * time.Millisecond))
		c.limiter.SetBurst(2)
	}
}

func (c *AniListClient) do(ctx context.Context, query string, vars map[string]any, out any) error {
	if err := c.waitRateLimit(ctx); err != nil {
		return err
	}
	payload, err := json.Marshal(gqlRequest{Query: query, Variables: vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.http.Do(req)
	if err != nil {
		logger.WarnContext(ctx, "anilist request failed", "endpoint", c.endpoint, "err", err)
		return fmt.Errorf("anilist request failed: %w", err)
	}
	defer resp.Body.Close()
	c.observeRateLimitHeaders(ctx, resp)

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		logger.WarnContext(ctx, "anilist read response failed", "status", resp.StatusCode, "err", err)
		return fmt.Errorf("read anilist response: %w", err)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		logger.WarnContext(ctx, "anilist rate limited",
			"status", resp.StatusCode,
			"retryAfter", resp.Header.Get("Retry-After"),
			"rateLimitRemaining", resp.Header.Get("X-RateLimit-Remaining"),
			"rateLimitReset", resp.Header.Get("X-RateLimit-Reset"),
		)
	} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		logger.WarnContext(ctx, "anilist unexpected status", "status", resp.StatusCode, "body", strings.TrimSpace(string(body)))
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("anilist status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		logger.WarnContext(ctx, "anilist decode failed", "err", err)
		return fmt.Errorf("decode anilist response: %w", err)
	}
	return nil
}

func toSeriesMetadata(m anilistMedia) SeriesMetadata {
	title := strings.TrimSpace(m.Title.English)
	if title == "" {
		title = strings.TrimSpace(m.Title.Romaji)
	}
	if title == "" {
		title = strings.TrimSpace(m.Title.Native)
	}

	seen := map[string]struct{}{strings.ToLower(title): {}}
	var alts []string
	addAlt := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		k := strings.ToLower(s)
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		alts = append(alts, s)
	}
	addAlt(m.Title.Romaji)
	addAlt(m.Title.English)
	addAlt(m.Title.Native)
	for _, syn := range m.Synonyms {
		addAlt(syn)
	}

	cover := strings.TrimSpace(m.CoverImage.ExtraLarge)
	if cover == "" {
		cover = strings.TrimSpace(m.CoverImage.Large)
	}
	return SeriesMetadata{
		AniListID:   m.ID,
		Title:       title,
		AltTitles:   alts,
		CoverURL:    cover,
		Description: NormalizeDescription(m.Description),
		Genres:      m.Genres,
		Status:      strings.TrimSpace(m.Status),
		Format:      strings.TrimSpace(m.Format),
	}
}
