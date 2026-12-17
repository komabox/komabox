// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"fmt"
	"strings"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

type parsedTorrent struct {
	rec  store.TorrentRecord
	meta nyaa.ReleaseMeta
	norm string
}

func parseNormalizedTorrent(rec store.TorrentRecord) parsedTorrent {
	meta := nyaa.ParseTitleWithCategory(rec.Title, rec.Category)
	norm := meta.NormalizedTitle
	if norm == "" {
		norm = nyaa.NormalizeTitle(rec.Title)
	}
	if norm == "" {
		norm = rec.InfoHash
	}
	return parsedTorrent{
		rec:  rec,
		meta: meta,
		norm: norm,
	}
}

// Browse fetches a Nyaa browse/search page (cached in SQLite) and groups torrents into series summaries,
// internally paginating at 12 distinct series titles per page to keep AniList enrichment rate-limit friendly.
func (s *Service) Browse(ctx context.Context, req BrowseRequest) (BrowseResult, error) {
	if req.BypassCache {
		ctx = config.WithCacheBypass(ctx)
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	q := strings.TrimSpace(req.Query)
	if IsRecentSort(req.Sort) {
		return s.browseRecent(ctx, q, page)
	}
	cat := nyaa.NormalizeCategory(req.Category)
	sortKey := nyaa.NormalizeSort(req.Sort)

	window, hasNext, source, err := s.loadBrowsePageWindow(ctx, q, cat, sortKey, page)
	if err != nil {
		return BrowseResult{}, err
	}

	items, orderedKeys := s.groupParsedTorrents(ctx, window)

	if len(orderedKeys) > 0 {
		now := s.nowFn()
		if q == "" {
			_ = s.store.MarkSeriesBrowsed(ctx, orderedKeys, now)
		} else {
			_ = s.store.MarkSeriesSearched(ctx, orderedKeys, now)
		}
	}

	logger.DebugContext(ctx, "browse completed", "query", q, "category", cat, "sort", sortKey, "page", page, "items", len(items), "hasNext", hasNext, "source", source)
	return BrowseResult{
		Items:       items,
		Page:        page,
		HasNextPage: hasNext,
		Source:      source,
	}, nil
}

func (s *Service) groupParsedTorrents(ctx context.Context, window []parsedTorrent) ([]SeriesSummary, []string) {
	resolver := s.newResolver(ctx, resolverOptions{enrich: true, prefetchMappings: true})

	seenNorm := make(map[string]struct{}, len(window))
	unique := make([]titleSample, 0, browsePageSize)
	for _, pt := range window {
		// Skip AniList title resolution for norms whose torrents are all overridden in torrent_mappings.
		if _, hasOverride := resolver.torrentMapping(pt.rec.InfoHash); hasOverride {
			continue
		}
		if _, ok := seenNorm[pt.norm]; ok {
			continue
		}
		seenNorm[pt.norm] = struct{}{}
		unique = append(unique, titleSample{
			norm:            pt.norm,
			rawSeriesTitle:  pt.meta.SeriesTitle,
			rawTorrentTitle: pt.rec.Title,
		})
	}

	resolvedByNorm := resolver.resolveTitles(unique)

	var orderedKeys []string
	grouped := make(map[string]*SeriesSummary)

	for _, pt := range window {
		rec := pt.rec
		base := resolvedByNorm[pt.norm]
		res := resolver.resolveWithTorrentOverride(base, rec.InfoHash, pt.norm, pt.meta.SeriesTitle, rec.Title)

		summary, exists := grouped[res.ID]
		if !exists {
			copySummary := res.Summary
			grouped[res.ID] = &copySummary
			summary = grouped[res.ID]
			orderedKeys = append(orderedKeys, res.ID)
		}
		summary.ReleaseCount++
		if rec.Seeders > summary.MaxSeeders {
			summary.MaxSeeders = rec.Seeders
		}
		if rec.PublishedAt > summary.LatestAt {
			summary.LatestAt = rec.PublishedAt
			summary.LatestTitle = formatSummaryLatestTitle(pt.meta)
		} else if summary.LatestTitle == "" {
			summary.LatestTitle = formatSummaryLatestTitle(pt.meta)
		}
	}

	items := make([]SeriesSummary, 0, len(orderedKeys))
	for _, k := range orderedKeys {
		items = append(items, *grouped[k])
	}
	return items, orderedKeys
}

func formatSummaryLatestTitle(meta nyaa.ReleaseMeta) string {
	switch {
	case meta.Chapter != "" && meta.ChapterEnd != "":
		return "Ch. " + meta.Chapter + "-" + meta.ChapterEnd
	case meta.Chapter != "":
		return "Ch. " + meta.Chapter
	case meta.Volume != "" && meta.VolumeEnd != "":
		return "Vol. " + meta.Volume + "-" + meta.VolumeEnd
	case meta.Volume != "":
		return "Vol. " + meta.Volume
	default:
		return ""
	}
}

func (s *Service) browseRecent(ctx context.Context, q string, targetPage int) (BrowseResult, error) {
	recs, err := s.store.ListRecentDownloadTorrents(ctx)
	if err != nil {
		return BrowseResult{}, err
	}
	qLower := strings.ToLower(q)

	normPage := make(map[string]int)
	distinctCount := 0
	var window []parsedTorrent
	hasNext := false

	for _, rec := range recs {
		if isLargeTorrentSize(rec.Size) {
			continue
		}
		if qLower != "" && !strings.Contains(strings.ToLower(rec.Title), qLower) {
			continue
		}
		pt := parseNormalizedTorrent(rec)
		assignedPage, seen := normPage[pt.norm]
		if !seen {
			assignedPage = (distinctCount / browsePageSize) + 1
			normPage[pt.norm] = assignedPage
			distinctCount++
		}
		if assignedPage == targetPage {
			window = append(window, pt)
		} else if assignedPage > targetPage {
			hasNext = true
		}
	}

	items, _ := s.groupParsedTorrents(ctx, window)
	logger.DebugContext(ctx, "browse recent completed", "query", q, "page", targetPage, "items", len(items), "hasNext", hasNext)
	return BrowseResult{
		Items:       items,
		Page:        targetPage,
		HasNextPage: hasNext,
		Source:      "local",
	}, nil
}

// loadBrowsePageWindow slices Nyaa's (typically ~75-item) pages into internal pages of browsePageSize (12)
// distinct normalized titles so each client page triggers at most browsePageSize AniList lookups.
// For keyword searches (q != ""), each client page scans at most maxSearchNyaaPages Nyaa pages to avoid
// crawling dozens of duplicate pages for massive series.
func (s *Service) loadBrowsePageWindow(ctx context.Context, q, cat, sortKey string, targetPage int) ([]parsedTorrent, bool, string, error) {
	currentPage := 1
	currentNorms := make(map[string]struct{}, browsePageSize)
	var window []parsedTorrent
	source := ""
	isSearch := strings.TrimSpace(q) != ""
	nyaaPagesInCurrentClientPage := 0

	for nyaaPage := 1; nyaaPage <= maxBrowseNyaaPages; nyaaPage++ {
		recs, nyaaHasNext, pageSource, err := s.fetchOrLoadQuery(ctx, q, cat, sortKey, nyaaPage)
		if err != nil {
			// If crossing a Nyaa page boundary failed after collecting partial results for targetPage, return what we have.
			if currentPage == targetPage && len(window) > 0 {
				return window, false, source, nil
			}
			return nil, false, "", err
		}
		if source == "" || pageSource != "cache" {
			source = pageSource
		}
		if len(recs) == 0 {
			if currentPage == targetPage {
				return window, false, source, nil
			}
			return nil, false, source, nil
		}
		nyaaPagesInCurrentClientPage++

		for _, rec := range recs {
			pt := parseNormalizedTorrent(rec)
			if isDisregardedRelease(pt.meta) || isLargeTorrentSize(rec.Size) {
				continue
			}
			if _, exists := currentNorms[pt.norm]; !exists && len(currentNorms) >= browsePageSize {
				if currentPage == targetPage {
					return window, true, source, nil
				}
				currentPage++
				currentNorms = make(map[string]struct{}, browsePageSize)
				nyaaPagesInCurrentClientPage = 1
			}
			currentNorms[pt.norm] = struct{}{}
			if currentPage == targetPage {
				window = append(window, pt)
			}
		}

		reachedSearchCap := isSearch && nyaaPagesInCurrentClientPage >= maxSearchNyaaPages
		if len(currentNorms) >= browsePageSize || reachedSearchCap {
			if currentPage == targetPage {
				return window, nyaaHasNext && nyaaPage < maxBrowseNyaaPages, source, nil
			}
			currentPage++
			currentNorms = make(map[string]struct{}, browsePageSize)
			nyaaPagesInCurrentClientPage = 0
		}

		if !nyaaHasNext {
			if currentPage == targetPage {
				return window, false, source, nil
			}
			return nil, false, source, nil
		}
	}

	if currentPage == targetPage {
		return window, false, source, nil
	}
	return nil, false, source, nil
}

func (s *Service) fetchOrLoadQuery(ctx context.Context, q, cat, sortKey string, page int) ([]store.TorrentRecord, bool, string, error) {
	cacheKey := fmt.Sprintf("%s|%s|%s|%d", strings.ToLower(q), cat, sortKey, page)
	now := s.nowFn()

	if !config.CacheBypassFromContext(ctx) {
		if cached, err := s.store.GetNyaaQueryCache(ctx, cacheKey, now); err == nil && cached != nil {
			recs, err := s.store.GetTorrentsByNyaaIDs(ctx, cached.NyaaIDs)
			if err == nil && len(recs) == len(cached.NyaaIDs) {
				return recs, cached.HasNext, "cache", nil
			}
		}
	}

	res, err := s.nyaa.Search(ctx, nyaa.SearchQuery{
		Query:    q,
		Category: cat,
		Sort:     sortKey,
		Page:     page,
	})
	if err != nil {
		return nil, false, "", err
	}

	recs := make([]store.TorrentRecord, 0, len(res.Torrents))
	nyaaIDs := make([]int64, 0, len(res.Torrents))
	for _, t := range res.Torrents {
		rec := toTorrentRecord(t)
		recs = append(recs, rec)
		if t.NyaaID > 0 {
			nyaaIDs = append(nyaaIDs, t.NyaaID)
		}
	}
	if len(recs) > 0 {
		_ = s.store.UpsertTorrents(ctx, recs)
	}
	if len(nyaaIDs) > 0 && len(nyaaIDs) == len(recs) {
		_ = s.store.SetNyaaQueryCache(ctx, cacheKey, nyaaIDs, res.HasNextPage, now.Add(nyaaQueryCacheTTL))
	}
	return recs, res.HasNextPage, res.Source, nil
}
