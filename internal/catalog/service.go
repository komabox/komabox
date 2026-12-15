// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

var logger = logging.Module("catalog")

const (
	nyaaQueryCacheTTL        = 10 * time.Minute
	metadataOngoingCacheTTL  = 7 * 24 * time.Hour
	metadataFinishedCacheTTL = 30 * 24 * time.Hour
	negativeMatchTTL         = 6 * time.Hour
	seriesBrowseTTL          = 24 * time.Hour
	seriesSearchTTL          = 6 * time.Hour
	browsePageSize           = 12
	maxBrowseNyaaPages       = 25
	maxSearchNyaaPages       = 3
	maxReleaseTorrents       = 25
	maxInspectConcurrency    = 5
	recentTorrentWindow      = 400

	// SortRecent lists series that have been downloaded/cached locally or triggered via Debrid, newest first.
	SortRecent = "recent"
)

func metadataCacheTTLForStatus(status string) time.Duration {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "FINISHED", "CANCELLED":
		return metadataFinishedCacheTTL
	default:
		return metadataOngoingCacheTTL
	}
}

// IsRecentSort reports whether a sort parameter selects the Recently Added local/debrid listing.
func IsRecentSort(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SortRecent, "recently_added", "recently-added":
		return true
	default:
		return false
	}
}

// Service coordinates Nyaa discovery, series grouping, AniList enrichment, and release expansion.
type Service struct {
	store         *store.Store
	nyaa          *nyaa.Client
	enricher      metadata.MetadataEnricher
	debrid        DebridChecker
	local         LocalAvailabilityChecker
	cloudSearcher CloudSearcher
	nowFn         func() time.Time
}

// NewService constructs a catalog Service backed by SQLite store, Nyaa client, and optional enricher/hooks.
func NewService(st *store.Store, nyaaClient *nyaa.Client, enricher metadata.MetadataEnricher) *Service {
	return &Service{
		store:    st,
		nyaa:     nyaaClient,
		enricher: enricher,
		nowFn:    func() time.Time { return time.Now().UTC() },
	}
}

// SetDebridChecker attaches an optional Debrid cache checker (used in Phase 3+).
func (s *Service) SetDebridChecker(d DebridChecker) {
	s.debrid = d
}

// SetLocalChecker attaches an optional per-release local/P2P availability checker.
func (s *Service) SetLocalChecker(l LocalAvailabilityChecker) {
	s.local = l
}

// SetCloudSearcher attaches an optional future Debrid library searcher hook.
func (s *Service) SetCloudSearcher(cs CloudSearcher) {
	s.cloudSearcher = cs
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
	type normSample struct {
		norm           string
		rawSeriesTitle string
		torrentTitle   string
		fallback       resolvedSeries
	}
	seenNorm := make(map[string]struct{}, len(window))
	unique := make([]normSample, 0, browsePageSize)
	for _, pt := range window {
		if _, ok := seenNorm[pt.norm]; ok {
			continue
		}
		seenNorm[pt.norm] = struct{}{}
		unique = append(unique, normSample{
			norm:           pt.norm,
			rawSeriesTitle: pt.rawSeriesTitle,
			torrentTitle:   pt.rec.Title,
		})
	}

	resolvedByNorm := make(map[string]resolvedSeries, len(unique))
	var pending []normSample
	for _, u := range unique {
		if res, fallback, done := s.resolveSeriesFromCache(ctx, u.rawSeriesTitle, u.torrentTitle, u.norm); done {
			resolvedByNorm[u.norm] = res
		} else {
			u.fallback = fallback
			pending = append(pending, u)
		}
	}

	if len(pending) > 0 {
		if batchMatcher, ok := s.enricher.(metadata.BatchTitleMatcher); ok && len(pending) > 1 {
			titles := make([]string, 0, len(pending))
			for _, u := range pending {
				titles = append(titles, strings.TrimSpace(u.rawSeriesTitle))
			}
			batchRes := batchMatcher.MatchTitlesBatch(ctx, titles)
			for _, u := range pending {
				r := batchRes[strings.TrimSpace(u.rawSeriesTitle)]
				resolvedByNorm[u.norm] = s.applyTitleMatchResult(ctx, u.norm, u.rawSeriesTitle, u.fallback, r.Metadata, r.Score, r.Err)
			}
		} else {
			for _, u := range pending {
				matched, score, err := s.enricher.MatchTitle(ctx, u.rawSeriesTitle)
				resolvedByNorm[u.norm] = s.applyTitleMatchResult(ctx, u.norm, u.rawSeriesTitle, u.fallback, matched, score, err)
			}
		}
	}

	var orderedKeys []string
	grouped := make(map[string]*SeriesSummary)
	torrentMappings, _ := s.store.ListTorrentMappings(ctx)
	overrideResolved := make(map[int]resolvedSeries)

	for _, pt := range window {
		rec := pt.rec
		res := resolvedByNorm[pt.norm]
		if mapping, ok := torrentMappings[strings.ToLower(strings.TrimSpace(rec.InfoHash))]; ok {
			if mapping.AniListID > 0 {
				if cached, ok := overrideResolved[mapping.AniListID]; ok {
					res = cached
				} else {
					res = s.resolveOverrideSeriesByAniListID(ctx, mapping.AniListID, firstNonEmpty(pt.rawSeriesTitle, rec.Title, pt.norm))
					overrideResolved[mapping.AniListID] = res
				}
			} else {
				id := FormatNyaaSeriesID(pt.norm)
				res = resolvedSeries{
					ID: id,
					Summary: SeriesSummary{
						ID:      id,
						Title:   firstNonEmpty(pt.rawSeriesTitle, rec.Title, pt.norm),
						Matched: false,
					},
				}
			}
		}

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

// GetSeries returns canonical or fallback metadata for a series ID ("al:<id>" or "nyaa:<slug>").
func (s *Service) GetSeries(ctx context.Context, seriesID string) (SeriesDetail, error) {
	anilistID, nyaaKey, err := ParseSeriesID(seriesID)
	if err != nil {
		return SeriesDetail{}, err
	}

	canonicalID := canonicalSeriesID(anilistID, nyaaKey)
	if anilistID > 0 {
		meta, err := s.loadOrFetchAniList(ctx, anilistID)
		if err != nil {
			return SeriesDetail{}, err
		}
		detail := SeriesDetail{
			ID:             canonicalID,
			AniListID:      anilistID,
			Title:          meta.Title,
			AltTitles:      meta.AltTitles,
			CoverURL:       meta.CoverURL,
			Description:    meta.Description,
			Genres:         meta.Genres,
			Status:         meta.Status,
			Matched:        true,
			NormalizedKey:  nyaa.NormalizeTitle(meta.Title),
			NeedsDiscovery: s.seriesNeedsDiscovery(ctx, canonicalID, s.nowFn()),
		}
		if mapping, err := s.store.GetManualMappingForAniList(ctx, anilistID); err == nil && mapping != nil {
			detail.ManualOverride = mapping.ManualOverride
			if mapping.CustomCoverURL != "" {
				detail.CoverURL = mapping.CustomCoverURL
			}
		}
		return detail, nil
	}

	// Fallback Nyaa-only series metadata.
	mapping, _ := s.store.GetTitleMapping(ctx, nyaaKey)
	torrents, err := s.findTorrentsForSeries(ctx, 0, nyaaKey, nil, "", "", false)
	if err != nil {
		return SeriesDetail{}, err
	}

	displayTitle := strings.Title(nyaaKey) //nolint:staticcheck // Simple fallback display casing when no torrent title exists.
	foundSeriesTitle := false
	fallbackTorrentTitle := ""
	var genres []string
	seenTag := make(map[string]struct{})
	for _, t := range torrents {
		pm := nyaa.ParseTitleWithCategory(t.Title, t.Category)
		if pm.SeriesTitle != "" {
			displayTitle = pm.SeriesTitle
			foundSeriesTitle = true
		} else if fallbackTorrentTitle == "" && strings.TrimSpace(t.Title) != "" {
			fallbackTorrentTitle = strings.TrimSpace(t.Title)
		}
		if pm.Format != "" {
			tag := strings.ToUpper(pm.Format)
			if _, ok := seenTag[tag]; !ok {
				seenTag[tag] = struct{}{}
				genres = append(genres, tag)
			}
		}
		if pm.IsDigital {
			if _, ok := seenTag["Digital"]; !ok {
				seenTag["Digital"] = struct{}{}
				genres = append(genres, "Digital")
			}
		}
	}
	if !foundSeriesTitle && fallbackTorrentTitle != "" {
		displayTitle = fallbackTorrentTitle
	}
	if mapping != nil && strings.TrimSpace(mapping.DisplayTitle) != "" {
		displayTitle = mapping.DisplayTitle
	}

	cover := ""
	manual := false
	if mapping != nil {
		cover = mapping.CustomCoverURL
		manual = mapping.ManualOverride
	}

	return SeriesDetail{
		ID:             canonicalID,
		Title:          displayTitle,
		CoverURL:       cover,
		Genres:         genres,
		Matched:        false,
		NormalizedKey:  nyaaKey,
		ManualOverride: manual,
		NeedsDiscovery: s.seriesNeedsDiscovery(ctx, canonicalID, s.nowFn()),
	}, nil
}

// GetReleases returns expanded, availability-ranked releases for a series, lazily inspecting .torrent files.
func (s *Service) GetReleases(ctx context.Context, seriesID string, opts ReleasesOptions) ([]ReleaseItem, error) {
	if opts.BypassCache {
		ctx = config.WithCacheBypass(ctx)
	}
	anilistID, nyaaKey, err := ParseSeriesID(seriesID)
	if err != nil {
		return nil, err
	}

	var canonicalMeta *metadata.SeriesMetadata
	if anilistID > 0 {
		if m, err := s.loadOrFetchAniList(ctx, anilistID); err == nil {
			canonicalMeta = &m
		}
	}

	catFilter := strings.TrimSpace(opts.Category)
	if catFilter == nyaa.CategoryAllLiterature {
		catFilter = ""
	}
	discoverSort := normalizeDiscoverSort(opts.DiscoverSort)

	targetNorms := s.buildTargetNorms(ctx, anilistID, nyaaKey, canonicalMeta)
	torrents, err := s.findTorrentsForSeries(ctx, anilistID, nyaaKey, canonicalMeta, catFilter, discoverSort, true)
	if err != nil {
		return nil, err
	}

	policy := config.NormalizeUncachedPolicy(opts.UncachedPolicy)
	// Indexer fallback entries (nyaa:<slug>) have no matched canonical manga, so
	// manga-level curation filters (HideChapters, DedupReleases) are ignored to
	// present the torrent's releases as-is.
	isIndexerFallback := anilistID == 0
	hideChapters := opts.HideChapters && !isIndexerFallback
	dedupReleasesFlag := opts.DedupReleases && !isIndexerFallback

	candidateHashes := make([]string, 0, len(torrents))
	for _, t := range torrents {
		candidateHashes = append(candidateHashes, t.InfoHash)
	}
	catalogStatus, _ := s.store.GetTorrentCatalogStatus(ctx, candidateHashes)

	var readyLocal []store.TorrentRecord
	var uninspected []store.TorrentRecord
	var chapterReadyLocal []store.TorrentRecord
	var chapterUninspected []store.TorrentRecord
	for _, t := range torrents {
		if strings.TrimSpace(t.Category) == "" {
			continue
		}
		if catFilter != "" && t.Category != catFilter {
			continue
		}
		pm := nyaa.ParseTitleWithCategory(t.Title, t.Category)
		if isDisregardedRelease(pm) {
			continue
		}
		isReady := catalogStatus.Inspected[t.InfoHash] || catalogStatus.P2PStates[t.InfoHash] != ""
		// Keep single-chapter torrents separate when hideChapters is enabled so
		// newer chapter uploads cannot crowd out volume/batch releases, while
		// still allowing fallback when no volume releases exist.
		if hideChapters && pm.Chapter != "" && !pm.IsBatch {
			if isReady {
				chapterReadyLocal = append(chapterReadyLocal, t)
			} else {
				chapterUninspected = append(chapterUninspected, t)
			}
			continue
		}
		if isReady {
			readyLocal = append(readyLocal, t)
		} else {
			uninspected = append(uninspected, t)
		}
	}

	overrideMatched := make(map[string]bool)
	if mappings, err := s.store.ListTorrentMappings(ctx); err == nil {
		for _, t := range torrents {
			if mapping, ok := mappings[strings.ToLower(strings.TrimSpace(t.InfoHash))]; ok && mapping.AniListID > 0 {
				overrideMatched[t.InfoHash] = true
			}
		}
	}
	params := releaseFilterParams{
		seriesID:        seriesID,
		policy:          policy,
		hideUncached:    opts.HideUncached,
		maxUninspected:  maxReleaseTorrents,
		targetNorms:     targetNorms,
		inspected:       catalogStatus.Inspected,
		overrideMatched: overrideMatched,
	}
	items, usedUninspected := s.expandCandidateTorrents(ctx, readyLocal, uninspected, params)

	if hideChapters {
		if !hasVolumeRelease(items) && (len(chapterReadyLocal) > 0 || len(chapterUninspected) > 0) {
			remainingBudget := maxReleaseTorrents - usedUninspected
			if remainingBudget < 0 {
				remainingBudget = 0
			}
			chapterParams := params
			chapterParams.maxUninspected = remainingBudget
			chItems, _ := s.expandCandidateTorrents(ctx, chapterReadyLocal, chapterUninspected, chapterParams)
			items = append(items, chItems...)
		}
		if hasVolumeRelease(items) {
			items = filterOutChapterReleases(items)
		}
	}

	if dedupReleasesFlag {
		items = dedupReleases(items)
	}

	sortReleases(items)
	return items, nil
}

type releaseFilterParams struct {
	seriesID        string
	policy          string
	hideUncached    bool
	maxUninspected  int
	targetNorms     map[string]struct{}
	inspected       map[string]bool
	overrideMatched map[string]bool
}

func (s *Service) expandCandidateTorrents(
	ctx context.Context,
	readyLocal []store.TorrentRecord,
	uninspected []store.TorrentRecord,
	params releaseFilterParams,
) ([]ReleaseItem, int) {
	if len(readyLocal) == 0 && len(uninspected) == 0 {
		return nil, 0
	}

	// Check Debrid cache once across filtered candidates before selecting top-N uninspected torrents,
	// so uncached/hidden torrents do not waste Fast Mode or maxReleaseTorrents slots.
	checkHashes := make([]string, 0, len(readyLocal)+len(uninspected))
	for _, t := range readyLocal {
		checkHashes = append(checkHashes, t.InfoHash)
	}
	for _, t := range uninspected {
		checkHashes = append(checkHashes, t.InfoHash)
	}
	var debridCached map[string]bool
	if s.debrid != nil && len(checkHashes) > 0 {
		res, err := s.debrid.CheckCached(ctx, checkHashes)
		if err != nil {
			logger.WarnContext(ctx, "debrid cache check failed during release listing", "seriesId", params.seriesID, "hashes", len(checkHashes), "err", err)
		} else {
			debridCached = res
		}
	}

	eligibleUninspected := make([]store.TorrentRecord, 0, len(uninspected))
	for _, t := range uninspected {
		isDebrid := debridCached[t.InfoHash]
		if params.policy == config.UncachedPolicyHide && !isDebrid {
			continue
		}
		if params.hideUncached && !isDebrid && t.Seeders <= 0 {
			continue
		}
		eligibleUninspected = append(eligibleUninspected, t)
	}

	if len(eligibleUninspected) > params.maxUninspected {
		eligibleUninspected = eligibleUninspected[:params.maxUninspected]
	}

	filtered := make([]store.TorrentRecord, 0, len(readyLocal)+len(eligibleUninspected))
	filtered = append(filtered, readyLocal...)
	filtered = append(filtered, eligibleUninspected...)

	prefetchedFiles := s.prefetchTorrentFiles(ctx, filtered, params.inspected)

	items := make([]ReleaseItem, 0)
	for _, t := range filtered {
		p2pState, _ := s.store.GetP2PTorrent(ctx, t.InfoHash)
		isDebrid := debridCached[t.InfoHash]
		avail := classifyFallbackAvailability(t, isDebrid)
		fileFallbackAvail := classifyFallbackAvailability(t, isDebrid)

		if params.policy == config.UncachedPolicyHide && p2pState == nil && !isDebrid {
			continue
		}
		if params.hideUncached && p2pState == nil && !isDebrid && t.Seeders <= 0 {
			continue
		}

		var (
			files []store.TorrentFileRecord
			err   error
		)
		if pf, ok := prefetchedFiles[t.InfoHash]; ok {
			files = pf
		} else {
			files, err = s.ensureTorrentFiles(ctx, t)
		}
		var expanded []ReleaseItem
		if err != nil || len(files) == 0 {
			// Fall back to a single release entry from the torrent metadata itself.
			if item, ok := s.releaseFromTorrentOnly(ctx, t, avail); ok {
				expanded = append(expanded, item)
			}
		} else {
			var filterNorms map[string]struct{}
			if !params.overrideMatched[t.InfoHash] {
				if _, matchesTitle := params.targetNorms[parseNormalizedTorrent(t).norm]; !matchesTitle {
					filterNorms = params.targetNorms
				}
			}
			expanded = s.expandFilesToReleases(ctx, t, files, fileFallbackAvail, filterNorms)
		}

		for _, item := range expanded {
			if params.policy == config.UncachedPolicyHide && item.Availability != AvailLocal && item.Availability != AvailDebridCached {
				continue
			}
			if params.hideUncached && item.Availability == AvailUncached {
				continue
			}
			items = append(items, item)
		}
	}

	return items, len(eligibleUninspected)
}

// ResolveSeriesForRelease resolves the parent series ID ("al:<id>" or "nyaa:<slug>") for a release token.
func (s *Service) ResolveSeriesForRelease(ctx context.Context, releaseToken string) (string, error) {
	payload, err := DecodeReleaseToken(releaseToken)
	if err != nil {
		return "", err
	}
	return s.ResolveSeriesForTorrent(ctx, payload.InfoHash, payload.Torrent), nil
}

// ResolveSeriesForTorrent resolves the parent series ID ("al:<id>" or "nyaa:<slug>") for a torrent infoHash
// using local store metadata and title mappings without making external network calls.
func (s *Service) ResolveSeriesForTorrent(ctx context.Context, infoHash, fallbackTitle string) string {
	title := strings.TrimSpace(fallbackTitle)
	category := ""
	if s.store != nil && strings.TrimSpace(infoHash) != "" {
		if t, err := s.store.GetTorrentByInfoHash(ctx, infoHash); err == nil && t != nil {
			if strings.TrimSpace(t.Title) != "" {
				title = t.Title
			}
			category = t.Category
		}
	}
	overrideID, hasOverride := s.lookupTorrentOverride(ctx, infoHash)
	if hasOverride && overrideID > 0 {
		return fmt.Sprintf("al:%d", overrideID)
	}
	if title == "" {
		return ""
	}
	parsed := parseNormalizedTorrent(store.TorrentRecord{
		InfoHash: infoHash,
		Title:    title,
		Category: category,
	})
	if parsed.norm == "" {
		return ""
	}
	if hasOverride {
		return FormatNyaaSeriesID(parsed.norm)
	}
	if s.store != nil {
		if mapping, err := s.store.GetTitleMapping(ctx, parsed.norm); err == nil && mapping != nil && mapping.AniListID > 0 {
			return fmt.Sprintf("al:%d", mapping.AniListID)
		}
	}
	return FormatNyaaSeriesID(parsed.norm)
}

// SearchIndexer fetches a single raw page directly from the indexer without series grouping,
// AniList enrichment, or SQLite auto-ingestion, annotated with local catalog and optional Debrid status.
func (s *Service) SearchIndexer(ctx context.Context, req IndexerSearchRequest) (IndexerSearchResult, error) {
	if s.nyaa == nil {
		return IndexerSearchResult{}, fmt.Errorf("indexer client unavailable")
	}
	if req.BypassCache {
		ctx = config.WithCacheBypass(ctx)
	}
	q := strings.TrimSpace(req.Query)
	cat := nyaa.NormalizeCategory(req.Category)
	sortKey := nyaa.NormalizeSort(req.Sort)
	page := req.Page
	if page < 1 {
		page = 1
	}

	res, err := s.nyaa.Search(ctx, nyaa.SearchQuery{
		Query:    q,
		Category: cat,
		Sort:     sortKey,
		Page:     page,
	})
	if err != nil {
		return IndexerSearchResult{}, fmt.Errorf("indexer search: %w", err)
	}

	hashes := make([]string, 0, len(res.Torrents))
	for _, t := range res.Torrents {
		if h := strings.ToLower(strings.TrimSpace(t.InfoHash)); h != "" {
			hashes = append(hashes, h)
		}
	}

	catalogStatus, _ := s.store.GetTorrentCatalogStatus(ctx, hashes)

	var debridCached map[string]bool
	if req.CheckDebrid && s.debrid != nil && len(hashes) > 0 {
		checked, checkErr := s.debrid.CheckCached(ctx, hashes)
		if checkErr != nil {
			logger.WarnContext(ctx, "debrid cache check failed during indexer search", "query", q, "page", page, "err", checkErr)
		} else {
			debridCached = checked
		}
	}

	mappingCache := make(map[string]*store.TitleMappingRecord)
	torrentMappings, _ := s.store.ListTorrentMappings(ctx)
	items := make([]IndexerTorrentItem, 0, len(res.Torrents))
	for _, t := range res.Torrents {
		rec := toTorrentRecord(t)
		rec.InfoHash = strings.ToLower(strings.TrimSpace(rec.InfoHash))
		pt := parseNormalizedTorrent(rec)

		mapping, seen := mappingCache[pt.norm]
		if !seen {
			if m, err := s.store.GetTitleMapping(ctx, pt.norm); err == nil {
				mapping = m
			}
			mappingCache[pt.norm] = mapping
		}

		seriesID := FormatNyaaSeriesID(pt.norm)
		matched := false
		if override, ok := torrentMappings[rec.InfoHash]; ok {
			if override.AniListID > 0 {
				seriesID = fmt.Sprintf("al:%d", override.AniListID)
				matched = true
			}
		} else if mapping != nil && mapping.AniListID > 0 {
			seriesID = fmt.Sprintf("al:%d", mapping.AniListID)
			matched = true
		}

		var debridPtr *bool
		if debridCached != nil {
			v := debridCached[rec.InfoHash]
			debridPtr = &v
		}

		items = append(items, IndexerTorrentItem{
			NyaaID:          rec.NyaaID,
			InfoHash:        rec.InfoHash,
			Title:           rec.Title,
			Category:        rec.Category,
			Size:            rec.Size,
			SizeLabel:       rec.SizeLabel,
			Seeders:         rec.Seeders,
			Leechers:        rec.Leechers,
			Completed:       rec.Completed,
			PublishedAt:     rec.PublishedAt,
			NormalizedTitle: pt.norm,
			SeriesID:        seriesID,
			Matched:         matched,
			Volume:          pt.meta.Volume,
			Chapter:         pt.meta.Chapter,
			Group:           pt.meta.Group,
			Format:          pt.meta.Format,
			IsBatch:         pt.meta.IsBatch,
			Disregarded:     isDisregardedRelease(pt.meta),
			InCatalog:       catalogStatus.InCatalog[rec.InfoHash],
			Inspected:       catalogStatus.Inspected[rec.InfoHash],
			P2PState:        catalogStatus.P2PStates[rec.InfoHash],
			DebridCached:    debridPtr,
		})
	}

	return IndexerSearchResult{
		Query:       q,
		Category:    cat,
		Sort:        sortKey,
		Page:        res.Page,
		HasNextPage: res.HasNextPage,
		Source:      res.Source,
		Items:       items,
	}, nil
}

// ImportIndexerTorrent persists a torrent from raw indexer search into SQLite, optionally inspects
// its .torrent file list, resolves its series ID, and returns its expanded releases.
func (s *Service) ImportIndexerTorrent(ctx context.Context, rec store.TorrentRecord, inspect bool) (IndexerImportResult, error) {
	hash := strings.ToLower(strings.TrimSpace(rec.InfoHash))
	if hash == "" {
		return IndexerImportResult{}, fmt.Errorf("infoHash is required")
	}
	title := strings.TrimSpace(rec.Title)
	if title == "" {
		return IndexerImportResult{}, fmt.Errorf("title is required")
	}
	rec.InfoHash = hash
	rec.Title = title
	if strings.TrimSpace(rec.Category) == "" {
		rec.Category = nyaa.CategoryEnglish
	} else {
		rec.Category = nyaa.NormalizeCategory(rec.Category)
	}

	if err := s.store.UpsertTorrents(ctx, []store.TorrentRecord{rec}); err != nil {
		return IndexerImportResult{}, fmt.Errorf("upsert torrent: %w", err)
	}

	stored := rec
	if existing, err := s.store.GetTorrentByInfoHash(ctx, hash); err == nil && existing != nil {
		stored = *existing
	}

	pt := parseNormalizedTorrent(stored)
	resolved, overridden := s.resolveTorrentOverrideSeries(ctx, hash, pt.norm, firstNonEmpty(pt.rawSeriesTitle, stored.Title, pt.norm))
	if !overridden {
		resolved = s.resolveSeriesForTitle(ctx, pt.rawSeriesTitle, stored.Title, pt.norm)
	}

	var files []store.TorrentFileRecord
	if inspect {
		if f, err := s.ensureTorrentFiles(ctx, stored); err == nil {
			files = f
		}
	} else if f, err := s.store.GetTorrentFiles(ctx, hash); err == nil {
		files = f
	}

	isDebrid := false
	if s.debrid != nil {
		if checked, err := s.debrid.CheckCached(ctx, []string{hash}); err == nil {
			isDebrid = checked[hash]
		}
	}
	avail := classifyFallbackAvailability(stored, isDebrid)

	releases := make([]ReleaseItem, 0)
	if len(files) > 0 {
		releases = s.expandFilesToReleases(ctx, stored, files, avail, nil)
	} else if item, ok := s.releaseFromTorrentOnly(ctx, stored, avail); ok {
		releases = append(releases, item)
	}
	sortReleases(releases)

	return IndexerImportResult{
		InfoHash:        hash,
		SeriesID:        resolved.Summary.ID,
		Matched:         resolved.Summary.Matched,
		NormalizedTitle: pt.norm,
		FileCount:       len(files),
		Releases:        releases,
	}, nil
}

type parsedTorrent struct {
	rec            store.TorrentRecord
	meta           nyaa.ReleaseMeta
	norm           string
	rawSeriesTitle string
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
		rec:            rec,
		meta:           meta,
		norm:           norm,
		rawSeriesTitle: meta.SeriesTitle,
	}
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
			if isDisregardedRelease(pt.meta) {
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

type resolvedSeries struct {
	ID      string
	Summary SeriesSummary
}

func (s *Service) resolveSeriesFromCache(ctx context.Context, rawSeriesTitle, rawTorrentTitle, norm string) (resolvedSeries, resolvedSeries, bool) {
	fallbackTitle := strings.TrimSpace(rawSeriesTitle)
	if fallbackTitle == "" {
		fallbackTitle = strings.TrimSpace(rawTorrentTitle)
	}
	if fallbackTitle == "" {
		fallbackTitle = norm
	}
	fallback := resolvedSeries{
		ID: FormatNyaaSeriesID(norm),
		Summary: SeriesSummary{
			ID:      FormatNyaaSeriesID(norm),
			Title:   fallbackTitle,
			Matched: false,
		},
	}

	now := s.nowFn()
	bypass := config.CacheBypassFromContext(ctx)
	mapping, _ := s.store.GetTitleMapping(ctx, norm)
	if mapping != nil {
		if mapping.AniListID > 0 && (!bypass || mapping.ManualOverride) {
			if meta, err := s.loadOrFetchAniList(ctx, mapping.AniListID); err == nil {
				cover := meta.CoverURL
				if mapping.CustomCoverURL != "" {
					cover = mapping.CustomCoverURL
				}
				id := fmt.Sprintf("al:%d", meta.AniListID)
				return resolvedSeries{
					ID: id,
					Summary: SeriesSummary{
						ID:        id,
						AniListID: meta.AniListID,
						Title:     meta.Title,
						CoverURL:  cover,
						Status:    meta.Status,
						Genres:    meta.Genres,
						Matched:   true,
					},
				}, fallback, true
			}
		}
		if strings.TrimSpace(mapping.DisplayTitle) != "" {
			fallback.Summary.Title = mapping.DisplayTitle
		}
		if mapping.ManualOverride || (!bypass && mapping.AniListID == 0 && now.Unix()-mapping.UpdatedAt < int64(negativeMatchTTL.Seconds())) {
			if mapping.CustomCoverURL != "" {
				fallback.Summary.CoverURL = mapping.CustomCoverURL
			}
			return fallback, fallback, true
		}
	}

	if s.enricher == nil || strings.TrimSpace(rawSeriesTitle) == "" {
		return fallback, fallback, true
	}
	return resolvedSeries{}, fallback, false
}

func (s *Service) applyTitleMatchResult(
	ctx context.Context,
	norm, rawSeriesTitle string,
	fallback resolvedSeries,
	matched metadata.SeriesMetadata,
	score float64,
	err error,
) resolvedSeries {
	now := s.nowFn()
	if err != nil {
		logger.WarnContext(ctx, "anilist title match failed, using nyaa fallback", "title", rawSeriesTitle, "norm", norm, "err", err)
		return fallback
	}
	if matched.AniListID <= 0 || score < metadata.DefaultMatchThreshold {
		logger.DebugContext(ctx, "anilist title match missed threshold, caching negative mapping", "title", rawSeriesTitle, "norm", norm, "score", score)
		_ = s.store.UpsertTitleMapping(ctx, store.TitleMappingRecord{
			NormalizedTitle: norm,
			AniListID:       0,
			ManualOverride:  false,
			UpdatedAt:       now.Unix(),
		})
		return fallback
	}

	_ = s.store.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID:   matched.AniListID,
		Title:       matched.Title,
		AltTitles:   matched.AltTitles,
		CoverURL:    matched.CoverURL,
		Description: matched.Description,
		Genres:      matched.Genres,
		Status:      matched.Status,
		ExpiresAt:   now.Add(metadataCacheTTLForStatus(matched.Status)).Unix(),
	})
	_ = s.store.UpsertTitleMapping(ctx, store.TitleMappingRecord{
		NormalizedTitle: norm,
		AniListID:       matched.AniListID,
		ManualOverride:  false,
		UpdatedAt:       now.Unix(),
	})

	id := fmt.Sprintf("al:%d", matched.AniListID)
	return resolvedSeries{
		ID: id,
		Summary: SeriesSummary{
			ID:        id,
			AniListID: matched.AniListID,
			Title:     matched.Title,
			CoverURL:  matched.CoverURL,
			Status:    matched.Status,
			Genres:    matched.Genres,
			Matched:   true,
		},
	}
}

func (s *Service) resolveSeriesForTitle(ctx context.Context, rawSeriesTitle, rawTorrentTitle, norm string) resolvedSeries {
	if res, fallback, done := s.resolveSeriesFromCache(ctx, rawSeriesTitle, rawTorrentTitle, norm); done {
		return res
	} else {
		matched, score, err := s.enricher.MatchTitle(ctx, rawSeriesTitle)
		return s.applyTitleMatchResult(ctx, norm, rawSeriesTitle, fallback, matched, score, err)
	}
}

func metadataFromCache(cached *store.MetadataRecord) metadata.SeriesMetadata {
	return metadata.SeriesMetadata{
		AniListID:   cached.AniListID,
		Title:       cached.Title,
		AltTitles:   cached.AltTitles,
		CoverURL:    cached.CoverURL,
		Description: metadata.NormalizeDescription(cached.Description),
		Genres:      cached.Genres,
		Status:      cached.Status,
	}
}

func (s *Service) loadOrFetchAniList(ctx context.Context, anilistID int) (metadata.SeriesMetadata, error) {
	now := s.nowFn()
	cached, expired, err := s.store.GetMetadata(ctx, anilistID, now)
	if !config.CacheBypassFromContext(ctx) && err == nil && cached != nil && !expired {
		return metadataFromCache(cached), nil
	}

	if s.enricher == nil {
		if cached != nil {
			return metadataFromCache(cached), nil
		}
		return metadata.SeriesMetadata{}, fmt.Errorf("metadata %d unavailable", anilistID)
	}

	fresh, fetchErr := s.enricher.GetMangaByID(ctx, anilistID)
	if fetchErr != nil {
		logger.WarnContext(ctx, "anilist metadata fetch failed", "anilistId", anilistID, "usingStaleCache", cached != nil, "err", fetchErr)
		if cached != nil {
			return metadataFromCache(cached), nil
		}
		return metadata.SeriesMetadata{}, fetchErr
	}

	_ = s.store.UpsertMetadata(ctx, store.MetadataRecord{
		AniListID:   fresh.AniListID,
		Title:       fresh.Title,
		AltTitles:   fresh.AltTitles,
		CoverURL:    fresh.CoverURL,
		Description: fresh.Description,
		Genres:      fresh.Genres,
		Status:      fresh.Status,
		ExpiresAt:   now.Add(metadataCacheTTLForStatus(fresh.Status)).Unix(),
	})
	return fresh, nil
}

func canonicalSeriesID(anilistID int, nyaaKey string) string {
	if anilistID > 0 {
		return fmt.Sprintf("al:%d", anilistID)
	}
	return FormatNyaaSeriesID(nyaaKey)
}

func (s *Service) seriesNeedsDiscovery(ctx context.Context, seriesID string, now time.Time) bool {
	rec, err := s.store.GetSeriesDiscovery(ctx, seriesID)
	if err != nil || rec == nil {
		return false
	}
	nowUnix := now.UTC().Unix()
	if rec.LastBrowsedAt <= 0 || nowUnix-rec.LastBrowsedAt >= int64(seriesBrowseTTL.Seconds()) {
		return false
	}
	if rec.LastSearchedAt > 0 && nowUnix-rec.LastSearchedAt < int64(seriesSearchTTL.Seconds()) {
		return false
	}
	return true
}

func normalizeDiscoverSort(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	return nyaa.NormalizeSort(s)
}

func (s *Service) buildTargetNorms(ctx context.Context, anilistID int, nyaaKey string, meta *metadata.SeriesMetadata) map[string]struct{} {
	targetNorms := make(map[string]struct{})
	if anilistID > 0 {
		if mapped, err := s.store.ListNormalizedTitlesForAniList(ctx, anilistID); err == nil {
			for _, n := range mapped {
				targetNorms[n] = struct{}{}
			}
		}
		if meta != nil {
			if n := nyaa.NormalizeTitle(meta.Title); n != "" {
				targetNorms[n] = struct{}{}
			}
			for _, alt := range meta.AltTitles {
				if n := nyaa.NormalizeTitle(alt); n != "" {
					targetNorms[n] = struct{}{}
				}
			}
		}
	} else if nyaaKey != "" {
		targetNorms[nyaaKey] = struct{}{}
	}
	return targetNorms
}

func (s *Service) findTorrentsForSeries(ctx context.Context, anilistID int, nyaaKey string, meta *metadata.SeriesMetadata, catFilter, discoverSort string, autoDiscover bool) ([]store.TorrentRecord, error) {
	targetNorms := s.buildTargetNorms(ctx, anilistID, nyaaKey, meta)
	var searchQuery string

	if anilistID > 0 {
		var mapped []string
		if m, err := s.store.ListNormalizedTitlesForAniList(ctx, anilistID); err == nil {
			mapped = m
		}
		if meta != nil {
			searchQuery = meta.Title
		}
		if searchQuery == "" && len(mapped) > 0 {
			searchQuery = mapped[0]
		}
	} else if nyaaKey != "" {
		searchQuery = nyaaKey
	}

	torrentMappings, _ := s.store.ListTorrentMappings(ctx)
	matchesSeries := func(r store.TorrentRecord, pt parsedTorrent) bool {
		if mapping, ok := torrentMappings[strings.ToLower(strings.TrimSpace(r.InfoHash))]; ok {
			if mapping.AniListID > 0 {
				return anilistID > 0 && mapping.AniListID == anilistID
			}
			_, ok := targetNorms[pt.norm]
			return anilistID == 0 && ok
		}
		_, ok := targetNorms[pt.norm]
		return ok
	}

	recent, err := s.store.ListRecentTorrents(ctx, recentTorrentWindow)
	if err != nil {
		return nil, err
	}
	if anilistID > 0 {
		if mappedTorrents, err := s.store.ListTorrentsByMappingAniList(ctx, anilistID, recentTorrentWindow); err == nil && len(mappedTorrents) > 0 {
			recent = append(recent, mappedTorrents...)
		}
	}
	// Also search full torrent history by target normalized titles so older imported
	// batch torrents from deep indexer pages are never pushed out by recentTorrentWindow.
	if len(targetNorms) > 0 {
		normList := make([]string, 0, len(targetNorms))
		for n := range targetNorms {
			normList = append(normList, n)
		}
		sort.Strings(normList)
		if historic, err := s.store.SearchTorrentsByNorms(ctx, normList, recentTorrentWindow); err == nil && len(historic) > 0 {
			recent = append(recent, historic...)
		}
	}

	seen := make(map[string]struct{})
	match := func(recs []store.TorrentRecord) []store.TorrentRecord {
		var out []store.TorrentRecord
		localSeen := make(map[string]struct{})
		for _, r := range recs {
			if _, ok := localSeen[r.InfoHash]; ok {
				continue
			}
			pt := parseNormalizedTorrent(r)
			if isDisregardedRelease(pt.meta) {
				continue
			}
			if matchesSeries(r, pt) {
				localSeen[r.InfoHash] = struct{}{}
				seen[r.InfoHash] = struct{}{}
				out = append(out, r)
			}
		}
		return out
	}

	matched := match(recent)
	if discoverSort != "" {
		if s.nyaa == nil {
			return nil, fmt.Errorf("indexer client unavailable")
		}
		if searchQuery != "" {
			searchCat := nyaa.CategoryAllLiterature
			if catFilter != "" {
				searchCat = nyaa.NormalizeCategory(catFilter)
			}
			res, err := s.nyaa.Search(ctx, nyaa.SearchQuery{
				Query:    searchQuery,
				Category: searchCat,
				Sort:     discoverSort,
				Page:     1,
			})
			if err != nil {
				return nil, fmt.Errorf("indexer discover search: %w", err)
			}
			_ = s.store.MarkSeriesSearched(ctx, []string{canonicalSeriesID(anilistID, nyaaKey)}, s.nowFn())
			if len(res.Torrents) > 0 {
				recs := make([]store.TorrentRecord, 0, len(res.Torrents))
				for _, t := range res.Torrents {
					recs = append(recs, toTorrentRecord(t))
				}
				_ = s.store.UpsertTorrents(ctx, recs)
				combined := make([]store.TorrentRecord, 0, len(recs)+len(recent))
				combined = append(combined, recs...)
				combined = append(combined, recent...)
				seen = make(map[string]struct{})
				matched = match(combined)
			}
		}
	} else if (autoDiscover || len(matched) == 0) && searchQuery != "" && s.nyaa != nil {
		searchCat := nyaa.CategoryAllLiterature
		if catFilter != "" {
			searchCat = nyaa.NormalizeCategory(catFilter)
		}
		sortKey := nyaa.SortSeeders
		if autoDiscover {
			sortKey = nyaa.SortLatest
		}
		recs, _, _, err := s.fetchOrLoadQuery(ctx, searchQuery, searchCat, sortKey, 1)
		if err != nil {
			logger.WarnContext(ctx, "auto-discover indexer search failed, falling back to cached torrents",
				"seriesId", canonicalSeriesID(anilistID, nyaaKey),
				"query", searchQuery,
				"sort", sortKey,
				"err", err,
			)
		} else {
			_ = s.store.MarkSeriesSearched(ctx, []string{canonicalSeriesID(anilistID, nyaaKey)}, s.nowFn())
			if len(recs) > 0 {
				combined := make([]store.TorrentRecord, 0, len(recs)+len(recent))
				combined = append(combined, recs...)
				combined = append(combined, recent...)
				seen = make(map[string]struct{})
				matched = match(combined)
			}
		}
	}

	// Include already-inspected multi-series/pack torrents containing files matching targetNorms.
	if len(targetNorms) > 0 {
		normList := make([]string, 0, len(targetNorms))
		for n := range targetNorms {
			normList = append(normList, n)
		}
		if fileMatched, err := s.store.ListTorrentsByFileNormalizedSeries(ctx, normList, recentTorrentWindow); err == nil {
			for _, r := range fileMatched {
				if _, ok := seen[r.InfoHash]; ok {
					continue
				}
				pm := nyaa.ParseTitleWithCategory(r.Title, r.Category)
				if isDisregardedRelease(pm) {
					continue
				}
				if mapping, ok := torrentMappings[strings.ToLower(strings.TrimSpace(r.InfoHash))]; ok {
					if mapping.AniListID > 0 {
						if anilistID <= 0 || mapping.AniListID != anilistID {
							continue
						}
					} else if anilistID > 0 {
						continue
					}
				}
				seen[r.InfoHash] = struct{}{}
				matched = append(matched, r)
			}
		}
	}

	if discoverSort == nyaa.SortSeeders {
		sort.SliceStable(matched, func(i, j int) bool {
			if matched[i].Seeders != matched[j].Seeders {
				return matched[i].Seeders > matched[j].Seeders
			}
			return matched[i].PublishedAt > matched[j].PublishedAt
		})
	} else if discoverSort == nyaa.SortLatest || autoDiscover {
		sort.SliceStable(matched, func(i, j int) bool {
			return matched[i].PublishedAt > matched[j].PublishedAt
		})
	}

	return matched, nil
}

func (s *Service) ensureTorrentFiles(ctx context.Context, t store.TorrentRecord) ([]store.TorrentFileRecord, error) {
	has, err := s.store.HasTorrentFiles(ctx, t.InfoHash)
	if err == nil && has {
		return s.store.GetTorrentFiles(ctx, t.InfoHash)
	}

	var mi *nyaa.Metainfo
	var raw []byte
	if len(t.RawMetainfo) > 0 {
		mi, err = nyaa.DecodeMetainfo(t.RawMetainfo)
		raw = t.RawMetainfo
	} else if s.nyaa != nil && t.NyaaID > 0 {
		torrentURL := fmt.Sprintf("/download/%d.torrent", t.NyaaID)
		mi, raw, err = s.nyaa.FetchMetainfo(ctx, torrentURL)
	}
	if err != nil || mi == nil {
		if err != nil {
			logger.WarnContext(ctx, "failed to inspect torrent file list", "infoHash", t.InfoHash, "nyaaId", t.NyaaID, "err", err)
		}
		return nil, err
	}

	if len(raw) > 0 && len(t.RawMetainfo) == 0 {
		_ = s.store.SaveTorrentMetainfo(ctx, t.InfoHash, raw)
	}

	fileRecs := make([]store.TorrentFileRecord, 0, len(mi.Files))
	for _, f := range mi.Files {
		fileRecs = append(fileRecs, store.TorrentFileRecord{
			InfoHash:         t.InfoHash,
			FileIndex:        f.Index,
			Path:             f.Path,
			Size:             f.Size,
			ParsedVolume:     f.Meta.Volume,
			ParsedChapter:    f.Meta.Chapter,
			GroupName:        f.Meta.Group,
			NormalizedSeries: f.Meta.NormalizedTitle,
			IsArchive:        f.IsArchive,
		})
	}
	if len(fileRecs) > 0 {
		_ = s.store.ReplaceTorrentFiles(ctx, t.InfoHash, fileRecs)
	}
	return fileRecs, nil
}

// prefetchTorrentFiles inspects uninspected torrents concurrently using a bounded worker pool.
func (s *Service) prefetchTorrentFiles(
	ctx context.Context,
	torrents []store.TorrentRecord,
	alreadyInspected map[string]bool,
) map[string][]store.TorrentFileRecord {
	var toFetch []store.TorrentRecord
	for _, t := range torrents {
		if !alreadyInspected[t.InfoHash] {
			toFetch = append(toFetch, t)
		}
	}
	if len(toFetch) <= 1 {
		return nil
	}

	startedAt := time.Now()
	workers := min(maxInspectConcurrency, len(toFetch))
	jobs := make(chan store.TorrentRecord, len(toFetch))
	for _, t := range toFetch {
		jobs <- t
	}
	close(jobs)

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		results = make(map[string][]store.TorrentFileRecord, len(toFetch))
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for t := range jobs {
				if ctx.Err() != nil {
					return
				}
				files, err := s.ensureTorrentFiles(ctx, t)
				if err == nil && len(files) > 0 {
					mu.Lock()
					results[t.InfoHash] = files
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	logger.DebugContext(ctx, "parallel torrent inspection completed",
		"requested", len(toFetch),
		"inspected", len(results),
		"workers", workers,
		"durationMs", time.Since(startedAt).Milliseconds(),
	)
	return results
}

var nonSeriesFolderNorms = map[string]bool{
	"extra": true, "extras": true, "bonus": true, "omake": true,
	"special": true, "specials": true, "cover": true, "covers": true,
	"art": true, "artbook": true, "artbooks": true,
}

func (s *Service) expandFilesToReleases(
	ctx context.Context,
	t store.TorrentRecord,
	files []store.TorrentFileRecord,
	avail string,
	filterNorms map[string]struct{},
) []ReleaseItem {
	discovered := discoverReleaseUnits(t, files)
	torrentMeta := discovered.torrentMeta
	isMultiSeries := discovered.isMultiSeries
	includeSeriesTitle := isMultiSeries && len(filterNorms) == 0

	overrides, err := s.store.ListReleaseOverrides(ctx, t.InfoHash)
	if err != nil {
		logger.WarnContext(ctx, "failed to load release overrides", "infoHash", t.InfoHash, "err", err)
		overrides = map[string]store.ReleaseOverrideRecord{}
	}

	items := make([]ReleaseItem, 0)
	for _, u := range discovered.archives {
		if len(filterNorms) > 0 {
			if _, ok := filterNorms[u.SeriesNorm]; !ok {
				continue
			}
		}

		f := u.File
		fileMeta := u.Meta
		group := firstNonEmpty(fileMeta.Group, u.DirGroup, torrentMeta.Group, f.GroupName)
		edition := firstNonEmpty(fileMeta.Edition, torrentMeta.Edition)
		parsedVol, parsedChap := archiveUnitParsedNumbers(u, torrentMeta, isMultiSeries)
		vol, chap := applyReleaseOverride(parsedVol, parsedChap, overrides[u.ReleaseKey])

		tok, err := EncodeReleaseToken(ReleaseTokenPayload{
			InfoHash:  t.InfoHash,
			FileIndex: f.FileIndex,
			Torrent:   t.Title,
		})
		if err != nil {
			continue
		}

		titleSeries := ""
		if includeSeriesTitle {
			titleSeries = u.SeriesName
		}
		title := formatMultiSeriesReleaseTitle(path.Base(f.Path), titleSeries, u.SeriesNorm, vol, chap, edition, group)

		itemAvail, itemProg := s.resolveReleaseAvailability(ctx, t.InfoHash, f.FileIndex, "", avail)
		items = append(items, ReleaseItem{
			ReleaseToken:     tok,
			NyaaID:           t.NyaaID,
			InfoHash:         t.InfoHash,
			FileIndex:        f.FileIndex,
			FilePath:         f.Path,
			SeriesTitle:      titleSeries,
			Title:            title,
			TorrentTitle:     t.Title,
			Group:            group,
			Edition:          edition,
			Volume:           vol,
			Chapter:          chap,
			VolumeNumber:     parseNumberOrNegOne(vol),
			ChapterNumber:    chapterNumberForRelease(vol, chap),
			Category:         t.Category,
			Size:             f.Size,
			TorrentSize:      t.Size,
			Seeders:          t.Seeders,
			Leechers:         t.Leechers,
			Completed:        t.Completed,
			PublishedAt:      t.PublishedAt,
			Availability:     itemAvail,
			DownloadProgress: itemProg,
			Format:           strings.TrimPrefix(strings.ToLower(path.Ext(f.Path)), "."),
		})
	}

	for _, u := range discovered.folders {
		if len(filterNorms) > 0 {
			if _, ok := filterNorms[u.SeriesNorm]; !ok {
				continue
			}
		}

		label := u.Path
		if label == "." || label == "" {
			label = t.Title
		}
		pm := u.Meta
		group := firstNonEmpty(pm.Group, u.DirGroup, torrentMeta.Group)
		edition := firstNonEmpty(pm.Edition, torrentMeta.Edition)
		parsedVol, parsedChap := folderUnitParsedNumbers(u, torrentMeta, isMultiSeries)
		vol, chap := applyReleaseOverride(parsedVol, parsedChap, overrides[u.ReleaseKey])

		tok, err := EncodeReleaseToken(ReleaseTokenPayload{
			InfoHash:  t.InfoHash,
			FileIndex: u.FileIndex,
			DirPrefix: u.Path,
			Torrent:   t.Title,
		})
		if err != nil {
			continue
		}

		titleSeries := ""
		if includeSeriesTitle {
			titleSeries = u.SeriesName
		}
		title := fmt.Sprintf("%s (%d pages)", formatMultiSeriesReleaseTitle(path.Base(label), titleSeries, u.SeriesNorm, vol, chap, edition, group), u.PageCount)

		itemAvail, itemProg := s.resolveReleaseAvailability(ctx, t.InfoHash, u.FileIndex, u.Path, avail)
		items = append(items, ReleaseItem{
			ReleaseToken:     tok,
			NyaaID:           t.NyaaID,
			InfoHash:         t.InfoHash,
			FileIndex:        u.FileIndex,
			FilePath:         u.Path,
			SeriesTitle:      titleSeries,
			Title:            title,
			TorrentTitle:     t.Title,
			Group:            group,
			Edition:          edition,
			Volume:           vol,
			Chapter:          chap,
			VolumeNumber:     parseNumberOrNegOne(vol),
			ChapterNumber:    chapterNumberForRelease(vol, chap),
			Category:         t.Category,
			Size:             u.Size,
			TorrentSize:      t.Size,
			Seeders:          t.Seeders,
			Leechers:         t.Leechers,
			Completed:        t.Completed,
			PublishedAt:      t.PublishedAt,
			Availability:     itemAvail,
			DownloadProgress: itemProg,
			Format:           "dir",
		})
	}

	// When metainfo has been inspected (len(files) > 0) and yielded no supported comic archives
	// or image directories (e.g. an EPUB-only light novel torrent), return empty instead of falling
	// back to releaseFromTorrentOnly.
	return items
}

func formatMultiSeriesReleaseTitle(fallback, seriesTitle, seriesNorm, vol, chap, edition, group string) string {
	base := formatReleaseTitle(fallback, vol, chap, edition, group)
	if seriesTitle == "" {
		return base
	}
	if vol != "" || chap != "" || edition != "" {
		return seriesTitle + " — " + base
	}
	if seriesNorm != "" && strings.Contains(nyaa.NormalizeTitle(base), seriesNorm) {
		return base
	}
	return seriesTitle + " — " + base
}

func isDisregardedRelease(pm nyaa.ReleaseMeta) bool {
	return nyaa.IsUnsupportedFormat(pm.Format) || pm.IsNonManga
}

func (s *Service) releaseFromTorrentOnly(ctx context.Context, t store.TorrentRecord, avail string) (ReleaseItem, bool) {
	pm := nyaa.ParseTitleWithCategory(t.Title, t.Category)
	if isDisregardedRelease(pm) {
		return ReleaseItem{}, false
	}
	tok, err := EncodeReleaseToken(ReleaseTokenPayload{
		InfoHash:  t.InfoHash,
		FileIndex: 0,
		Torrent:   t.Title,
	})
	if err != nil {
		return ReleaseItem{}, false
	}
	itemAvail, itemProg := s.resolveReleaseAvailability(ctx, t.InfoHash, 0, "", avail)
	return ReleaseItem{
		ReleaseToken:     tok,
		NyaaID:           t.NyaaID,
		InfoHash:         t.InfoHash,
		FileIndex:        0,
		Title:            formatReleaseTitle(t.Title, pm.Volume, pm.Chapter, pm.Edition, pm.Group),
		TorrentTitle:     t.Title,
		Group:            pm.Group,
		Edition:          pm.Edition,
		Volume:           pm.Volume,
		Chapter:          pm.Chapter,
		VolumeNumber:     parseNumberOrNegOne(pm.Volume),
		ChapterNumber:    chapterNumberForRelease(pm.Volume, pm.Chapter),
		Category:         t.Category,
		Size:             t.Size,
		TorrentSize:      t.Size,
		Seeders:          t.Seeders,
		Leechers:         t.Leechers,
		Completed:        t.Completed,
		PublishedAt:      t.PublishedAt,
		Availability:     itemAvail,
		DownloadProgress: itemProg,
		Format:           pm.Format,
	}, true
}

func (s *Service) resolveReleaseAvailability(
	ctx context.Context,
	infoHash string,
	fileIndex int,
	dirPrefix, defaultAvail string,
) (avail string, progress float64) {
	if s.local != nil {
		ls := s.local.CheckReleaseAvailability(ctx, infoHash, fileIndex, dirPrefix)
		switch ls.Availability {
		case AvailLocal:
			return AvailLocal, 0
		case AvailDownloading:
			return AvailDownloading, ls.Progress
		}
	}
	return defaultAvail, 0
}

func classifyFallbackAvailability(t store.TorrentRecord, isDebridCached bool) string {
	if isDebridCached {
		return AvailDebridCached
	}
	if t.Seeders > 0 {
		return AvailP2PSeeded
	}
	return AvailUncached
}

func availabilityRank(avail string) int {
	switch avail {
	case AvailLocal:
		return 0
	case AvailDebridCached:
		return 1
	case AvailDownloading:
		return 2
	case AvailP2PSeeded:
		return 3
	default:
		return 4
	}
}

func isChapterRelease(item ReleaseItem) bool {
	return item.Chapter != "" || item.ChapterNumber >= 0
}

func isVolumeRelease(item ReleaseItem) bool {
	return !isChapterRelease(item) && (item.Volume != "" || item.VolumeNumber >= 0)
}

func hasVolumeRelease(items []ReleaseItem) bool {
	for _, item := range items {
		if isVolumeRelease(item) {
			return true
		}
	}
	return false
}

func filterOutChapterReleases(items []ReleaseItem) []ReleaseItem {
	out := make([]ReleaseItem, 0, len(items))
	for _, item := range items {
		if isChapterRelease(item) {
			continue
		}
		out = append(out, item)
	}
	return out
}

type releaseDedupKey struct {
	isChapter bool
	number    float64
}

func dedupReleases(items []ReleaseItem) []ReleaseItem {
	// Releases are scoped to one series, so key by release type (volume vs chapter)
	// and number only. SeriesTitle is empty for single-series torrents and would
	// otherwise prevent matching.
	bestIdx := make(map[releaseDedupKey]int)
	out := make([]ReleaseItem, 0, len(items))

	for _, item := range items {
		isChapter := isChapterRelease(item)
		var key releaseDedupKey
		if isChapter {
			if item.ChapterNumber < 0 {
				out = append(out, item)
				continue
			}
			key = releaseDedupKey{isChapter: true, number: item.ChapterNumber}
		} else {
			if item.VolumeNumber < 0 {
				out = append(out, item)
				continue
			}
			key = releaseDedupKey{isChapter: false, number: item.VolumeNumber}
		}
		idx, exists := bestIdx[key]
		if !exists {
			bestIdx[key] = len(out)
			out = append(out, item)
			continue
		}
		if prefersReleaseCandidate(item, out[idx]) {
			out[idx] = item
		}
	}
	return out
}

func isCompilationRelease(item ReleaseItem) bool {
	return strings.EqualFold(strings.TrimSpace(item.Edition), "Compilation")
}

func prefersReleaseCandidate(candidate, current ReleaseItem) bool {
	// Prefer a regular release over a Compilation edition for the same volume/chapter.
	if isCompilationRelease(candidate) != isCompilationRelease(current) {
		return !isCompilationRelease(candidate)
	}
	if ra, rb := availabilityRank(candidate.Availability), availabilityRank(current.Availability); ra != rb {
		return ra < rb
	}
	if candidate.Seeders != current.Seeders {
		return candidate.Seeders > current.Seeders
	}
	return candidate.PublishedAt > current.PublishedAt
}

// sortReleases orders releases by chapter (newest first), then volume, availability, seeders,
// and publish date. Because each chapter usually ships as its own torrent, chapter must be the
// primary key; ranking availability or seeders first scrambles the chapter list. Volume-only and
// untagged releases carry ChapterNumber = -1 and therefore land after numbered chapters, newest
// volume first.
func sortReleases(items []ReleaseItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.SeriesTitle != b.SeriesTitle {
			if a.SeriesTitle == "" || b.SeriesTitle == "" {
				return a.SeriesTitle != ""
			}
			la, lb := strings.ToLower(a.SeriesTitle), strings.ToLower(b.SeriesTitle)
			if la != lb {
				return la < lb
			}
		}
		if a.ChapterNumber != b.ChapterNumber {
			return a.ChapterNumber > b.ChapterNumber
		}
		if a.VolumeNumber != b.VolumeNumber {
			return a.VolumeNumber > b.VolumeNumber
		}
		if ra, rb := availabilityRank(a.Availability), availabilityRank(b.Availability); ra != rb {
			return ra < rb
		}
		if a.InfoHash == b.InfoHash {
			return a.FileIndex < b.FileIndex
		}
		if a.Seeders != b.Seeders {
			return a.Seeders > b.Seeders
		}
		return a.PublishedAt > b.PublishedAt
	})
}

func chapterNumberForRelease(vol, chap string) float64 {
	// Volume-only releases keep chapter_number = -1 so Vol. 1 never collides with Ch. 1.
	if chap == "" {
		return -1
	}
	return parseNumberOrNegOne(chap)
}

func parseNumberOrNegOne(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return -1
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return -1
	}
	return v
}

func formatReleaseTitle(fallback, vol, chap, edition, group string) string {
	var parts []string
	if vol != "" {
		parts = append(parts, "Vol. "+vol)
	}
	if chap != "" {
		parts = append(parts, "Ch. "+chap)
	}
	if len(parts) == 0 && edition == "" {
		return fallback
	}
	if edition != "" {
		if len(parts) > 0 {
			parts = append(parts, "("+edition+")")
		} else {
			parts = append(parts, edition)
		}
	}
	label := strings.Join(parts, " ")
	if group != "" {
		label += " [" + group + "]"
	}
	return label
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func toTorrentRecord(t nyaa.Torrent) store.TorrentRecord {
	var pub int64
	if !t.PublishedAt.IsZero() {
		pub = t.PublishedAt.UTC().Unix()
	}
	return store.TorrentRecord{
		NyaaID:      t.NyaaID,
		InfoHash:    t.InfoHash,
		Title:       t.Title,
		Category:    t.Category,
		Size:        t.SizeBytes,
		SizeLabel:   t.SizeLabel,
		Seeders:     t.Seeders,
		Leechers:    t.Leechers,
		Completed:   t.Completed,
		PublishedAt: pub,
	}
}
