// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

// GetSeries returns canonical or fallback metadata for a series ID ("al:<id>" or "nyaa:<slug>").
func (s *Service) GetSeries(ctx context.Context, seriesID string) (SeriesDetail, error) {
	anilistID, nyaaKey, err := ParseSeriesID(seriesID)
	if err != nil {
		return SeriesDetail{}, err
	}

	canonicalID := canonicalSeriesID(anilistID, nyaaKey)
	if anilistID > 0 {
		resolver := s.newResolver(ctx, resolverOptions{enrich: true})
		meta, err := resolver.loadMetadata(anilistID)
		if err != nil {
			return SeriesDetail{}, err
		}
		resolved := resolver.matchedSeries(anilistID, meta.Title, &meta)
		return SeriesDetail{
			ID:             canonicalID,
			AniListID:      anilistID,
			Title:          resolved.Summary.Title,
			AltTitles:      meta.AltTitles,
			CoverURL:       resolved.Summary.CoverURL,
			Description:    meta.Description,
			Genres:         meta.Genres,
			Status:         meta.Status,
			Matched:        true,
			NormalizedKey:  nyaa.NormalizeTitle(meta.Title),
			ManualOverride: resolved.ManualOverride,
			NeedsDiscovery: s.seriesNeedsDiscovery(ctx, canonicalID, s.nowFn()),
		}, nil
	}

	// Fallback Nyaa-only series metadata.
	torrents, err := s.findTorrentsForSeries(ctx, seriesTorrentQuery{
		nyaaKey: nyaaKey,
	})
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

	resolver := s.newResolver(ctx, resolverOptions{})
	resolved := resolver.unmatchedSeries(nyaaKey, displayTitle, "", resolver.mappingForNorm(nyaaKey))
	return SeriesDetail{
		ID:             canonicalID,
		Title:          resolved.Summary.Title,
		CoverURL:       resolved.Summary.CoverURL,
		Genres:         genres,
		Matched:        false,
		NormalizedKey:  nyaaKey,
		ManualOverride: resolved.ManualOverride,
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

	targetNorms, firstMapped := s.buildTargetNorms(ctx, anilistID, nyaaKey, canonicalMeta)
	torrentMappings, _ := s.store.ListTorrentMappings(ctx)
	torrents, err := s.findTorrentsForSeries(ctx, seriesTorrentQuery{
		anilistID:       anilistID,
		nyaaKey:         nyaaKey,
		meta:            canonicalMeta,
		targetNorms:     targetNorms,
		firstMapped:     firstMapped,
		torrentMappings: torrentMappings,
		catFilter:       catFilter,
		discoverSort:    discoverSort,
		autoDiscover:    true,
	})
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
	for _, t := range torrents {
		if mapping, ok := torrentMappings[strings.ToLower(strings.TrimSpace(t.InfoHash))]; ok && mapping.AniListID > 0 {
			overrideMatched[t.InfoHash] = true
		}
	}
	params := releaseFilterParams{
		seriesID:        seriesID,
		policy:          policy,
		hideUncached:    opts.HideUncached,
		maxUninspected:  maxReleaseTorrents,
		targetNorms:     targetNorms,
		inspected:       catalogStatus.Inspected,
		p2pStates:       catalogStatus.P2PStates,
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
	p2pStates       map[string]string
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

	prefetchedFiles, prefetchedTooLarge := s.prefetchTorrentFiles(ctx, filtered, params.inspected)

	items := make([]ReleaseItem, 0)
	for _, t := range filtered {
		if isLargeTorrentSize(t.Size) || prefetchedTooLarge[t.InfoHash] {
			continue
		}
		_, tracked := params.p2pStates[strings.ToLower(strings.TrimSpace(t.InfoHash))]
		isDebrid := debridCached[t.InfoHash]
		avail := classifyFallbackAvailability(t, isDebrid)

		if params.policy == config.UncachedPolicyHide && !tracked && !isDebrid {
			continue
		}
		if params.hideUncached && !tracked && !isDebrid && t.Seeders <= 0 {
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
		if errors.Is(err, ErrTorrentTooLarge) {
			continue
		}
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
			expanded = s.expandFilesToReleases(ctx, t, files, avail, filterNorms)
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

func normalizeDiscoverSort(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	return nyaa.NormalizeSort(s)
}

func (s *Service) buildTargetNorms(ctx context.Context, anilistID int, nyaaKey string, meta *metadata.SeriesMetadata) (map[string]struct{}, string) {
	targetNorms := make(map[string]struct{})
	firstMapped := ""
	if anilistID > 0 {
		if mapped, err := s.store.ListNormalizedTitlesForAniList(ctx, anilistID); err == nil {
			for _, n := range mapped {
				if firstMapped == "" {
					firstMapped = n
				}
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
	return targetNorms, firstMapped
}

type seriesTorrentQuery struct {
	anilistID       int
	nyaaKey         string
	meta            *metadata.SeriesMetadata
	targetNorms     map[string]struct{}
	firstMapped     string
	torrentMappings map[string]store.TorrentMappingRecord
	catFilter       string
	discoverSort    string
	autoDiscover    bool
}

func (s *Service) findTorrentsForSeries(ctx context.Context, q seriesTorrentQuery) ([]store.TorrentRecord, error) {
	targetNorms := q.targetNorms
	firstMapped := q.firstMapped
	if targetNorms == nil {
		targetNorms, firstMapped = s.buildTargetNorms(ctx, q.anilistID, q.nyaaKey, q.meta)
	}

	var searchQuery string
	if q.anilistID > 0 {
		if q.meta != nil {
			searchQuery = q.meta.Title
		}
		if searchQuery == "" {
			searchQuery = firstMapped
		}
	} else if q.nyaaKey != "" {
		searchQuery = q.nyaaKey
	}

	torrentMappings := q.torrentMappings
	if torrentMappings == nil {
		torrentMappings, _ = s.store.ListTorrentMappings(ctx)
	}
	matchesSeries := func(r store.TorrentRecord, pt parsedTorrent) bool {
		if mapping, ok := torrentMappings[strings.ToLower(strings.TrimSpace(r.InfoHash))]; ok {
			if mapping.AniListID > 0 {
				return q.anilistID > 0 && mapping.AniListID == q.anilistID
			}
			_, ok := targetNorms[pt.norm]
			return q.anilistID == 0 && ok
		}
		_, ok := targetNorms[pt.norm]
		return ok
	}

	recent, err := s.store.ListRecentTorrents(ctx, recentTorrentWindow)
	if err != nil {
		return nil, err
	}
	if q.anilistID > 0 {
		if mappedTorrents, err := s.store.ListTorrentsByMappingAniList(ctx, q.anilistID, recentTorrentWindow); err == nil && len(mappedTorrents) > 0 {
			recent = append(recent, mappedTorrents...)
		}
	}
	// Also search full torrent history by target normalized titles so older imported
	// batch torrents from deep indexer pages are never pushed out by recentTorrentWindow.
	var normList []string
	if len(targetNorms) > 0 {
		normList = make([]string, 0, len(targetNorms))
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
			if isLargeTorrentSize(r.Size) {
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
	if q.discoverSort != "" {
		if s.nyaa == nil {
			return nil, fmt.Errorf("indexer client unavailable")
		}
		if searchQuery != "" {
			searchCat := nyaa.CategoryAllLiterature
			if q.catFilter != "" {
				searchCat = nyaa.NormalizeCategory(q.catFilter)
			}
			res, err := s.nyaa.Search(ctx, nyaa.SearchQuery{
				Query:    searchQuery,
				Category: searchCat,
				Sort:     q.discoverSort,
				Page:     1,
			})
			if err != nil {
				return nil, fmt.Errorf("indexer discover search: %w", err)
			}
			_ = s.store.MarkSeriesSearched(ctx, []string{canonicalSeriesID(q.anilistID, q.nyaaKey)}, s.nowFn())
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
	} else if (q.autoDiscover || len(matched) == 0) && searchQuery != "" && s.nyaa != nil {
		searchCat := nyaa.CategoryAllLiterature
		if q.catFilter != "" {
			searchCat = nyaa.NormalizeCategory(q.catFilter)
		}
		sortKey := nyaa.SortSeeders
		if q.autoDiscover {
			sortKey = nyaa.SortLatest
		}
		recs, _, _, err := s.fetchOrLoadQuery(ctx, searchQuery, searchCat, sortKey, 1)
		if err != nil {
			logger.WarnContext(ctx, "auto-discover indexer search failed, falling back to cached torrents",
				"seriesId", canonicalSeriesID(q.anilistID, q.nyaaKey),
				"query", searchQuery,
				"sort", sortKey,
				"err", err,
			)
		} else {
			_ = s.store.MarkSeriesSearched(ctx, []string{canonicalSeriesID(q.anilistID, q.nyaaKey)}, s.nowFn())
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
	if len(normList) > 0 {
		if fileMatched, err := s.store.ListTorrentsByFileNormalizedSeries(ctx, normList, recentTorrentWindow); err == nil {
			for _, r := range fileMatched {
				if _, ok := seen[r.InfoHash]; ok {
					continue
				}
				if isLargeTorrentSize(r.Size) {
					continue
				}
				pm := nyaa.ParseTitleWithCategory(r.Title, r.Category)
				if isDisregardedRelease(pm) {
					continue
				}
				if mapping, ok := torrentMappings[strings.ToLower(strings.TrimSpace(r.InfoHash))]; ok {
					if mapping.AniListID > 0 {
						if q.anilistID <= 0 || mapping.AniListID != q.anilistID {
							continue
						}
					} else if q.anilistID > 0 {
						continue
					}
				}
				seen[r.InfoHash] = struct{}{}
				matched = append(matched, r)
			}
		}
	}

	if q.discoverSort == nyaa.SortSeeders {
		sort.SliceStable(matched, func(i, j int) bool {
			if matched[i].Seeders != matched[j].Seeders {
				return matched[i].Seeders > matched[j].Seeders
			}
			return matched[i].PublishedAt > matched[j].PublishedAt
		})
	} else if q.discoverSort == nyaa.SortLatest || q.autoDiscover {
		sort.SliceStable(matched, func(i, j int) bool {
			return matched[i].PublishedAt > matched[j].PublishedAt
		})
	}

	return matched, nil
}
