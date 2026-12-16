// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/metadata"
	"github.com/komabox/komabox/internal/store"
)

// resolvedSeries is the outcome of series identity and metadata resolution.
type resolvedSeries struct {
	ID             string
	Summary        SeriesSummary
	NormalizedKey  string
	AltTitles      []string
	Description    string
	DisplayTitle   string
	CustomCoverURL string
	ManualOverride bool
	HasMapping     bool
}

// seriesRef is the local-only identity reference for a torrent.
type seriesRef struct {
	ID                 string
	AniListID          int
	Matched            bool
	HasTorrentOverride bool
}

type titleSample struct {
	norm            string
	rawSeriesTitle  string
	rawTorrentTitle string
}

type resolverOptions struct {
	enrich           bool
	prefetchMappings bool
}

type mappingCacheEntry struct {
	loaded bool
	rec    *store.TitleMappingRecord
}

type torrentMappingCacheEntry struct {
	loaded bool
	rec    *store.TorrentMappingRecord
}

type metadataFetchResult struct {
	meta *metadata.SeriesMetadata
	err  error
}

type seriesResolver struct {
	svc    *Service
	ctx    context.Context
	now    time.Time
	bypass bool
	enrich bool

	mappingsLoaded bool
	mappings       []store.TitleMappingRecord
	mappingByKey   map[string]mappingCacheEntry

	torrentMappingsLoaded bool
	torrentMappings       map[string]store.TorrentMappingRecord
	torrentMappingCache   map[string]torrentMappingCacheEntry

	metaFetched map[int]metadataFetchResult

	cachedMeta       map[int]*metadata.SeriesMetadata
	cachedMetaLoaded map[int]bool
}

func (s *Service) newResolver(ctx context.Context, opts resolverOptions) *seriesResolver {
	r := &seriesResolver{
		svc:                 s,
		ctx:                 ctx,
		now:                 s.nowFn(),
		bypass:              config.CacheBypassFromContext(ctx),
		enrich:              opts.enrich,
		mappingByKey:        make(map[string]mappingCacheEntry),
		torrentMappings:     make(map[string]store.TorrentMappingRecord),
		torrentMappingCache: make(map[string]torrentMappingCacheEntry),
		metaFetched:         make(map[int]metadataFetchResult),
		cachedMeta:          make(map[int]*metadata.SeriesMetadata),
		cachedMetaLoaded:    make(map[int]bool),
	}
	if opts.prefetchMappings {
		r.loadAllMappings()
	}
	return r
}

func normalizeMappingKey(key string) string {
	return strings.ToLower(strings.TrimSpace(key))
}

func (r *seriesResolver) loadAllMappings() {
	if r.mappingsLoaded {
		return
	}
	if r.svc.store != nil {
		if mappings, err := r.svc.store.ListTitleMappings(r.ctx); err == nil {
			r.mappingsLoaded = true
			r.mappings = mappings
			for i := range mappings {
				rec := mappings[i]
				key := normalizeMappingKey(rec.NormalizedTitle)
				r.mappingByKey[key] = mappingCacheEntry{loaded: true, rec: &rec}
			}
		}
		if tm, err := r.svc.store.ListTorrentMappings(r.ctx); err == nil {
			r.torrentMappingsLoaded = true
			r.torrentMappings = tm
		}
	}
}

func (r *seriesResolver) allTitleMappings() []store.TitleMappingRecord {
	if !r.mappingsLoaded {
		r.loadAllMappings()
	}
	return r.mappings
}

func (r *seriesResolver) mappingForNorm(norm string) *store.TitleMappingRecord {
	key := normalizeMappingKey(norm)
	if entry, ok := r.mappingByKey[key]; ok && entry.loaded {
		return entry.rec
	}
	if r.mappingsLoaded || r.svc.store == nil {
		return nil
	}
	rec, err := r.svc.store.GetTitleMapping(r.ctx, key)
	if err != nil {
		return nil
	}
	r.mappingByKey[key] = mappingCacheEntry{loaded: true, rec: rec}
	return rec
}

func (r *seriesResolver) cacheMapping(rec store.TitleMappingRecord) {
	key := normalizeMappingKey(rec.NormalizedTitle)
	copyRec := rec
	r.mappingByKey[key] = mappingCacheEntry{loaded: true, rec: &copyRec}
	if r.mappingsLoaded {
		r.mappings = append(r.mappings, copyRec)
	}
}

func (r *seriesResolver) torrentMapping(infoHash string) (store.TorrentMappingRecord, bool) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return store.TorrentMappingRecord{}, false
	}
	if r.torrentMappingsLoaded {
		rec, ok := r.torrentMappings[hash]
		return rec, ok
	}
	if entry, ok := r.torrentMappingCache[hash]; ok && entry.loaded {
		if entry.rec == nil {
			return store.TorrentMappingRecord{}, false
		}
		return *entry.rec, true
	}
	if r.svc.store == nil {
		return store.TorrentMappingRecord{}, false
	}
	rec, err := r.svc.store.GetTorrentMapping(r.ctx, hash)
	if err != nil || rec == nil {
		r.torrentMappingCache[hash] = torrentMappingCacheEntry{loaded: true}
		return store.TorrentMappingRecord{}, false
	}
	r.torrentMappingCache[hash] = torrentMappingCacheEntry{loaded: true, rec: rec}
	return *rec, true
}

func mappingPreferred(a, b store.TitleMappingRecord) bool {
	if a.ManualOverride != b.ManualOverride {
		return a.ManualOverride
	}
	if a.UpdatedAt != b.UpdatedAt {
		return a.UpdatedAt > b.UpdatedAt
	}
	return normalizeMappingKey(a.NormalizedTitle) < normalizeMappingKey(b.NormalizedTitle)
}

func selectPreferredMapping(records []store.TitleMappingRecord, requirePresentation bool) *store.TitleMappingRecord {
	var best *store.TitleMappingRecord
	for i := range records {
		m := &records[i]
		if requirePresentation && !m.ManualOverride && strings.TrimSpace(m.CustomCoverURL) == "" {
			continue
		}
		if best == nil || mappingPreferred(*m, *best) {
			best = m
		}
	}
	return best
}

func (r *seriesResolver) preferredMappingForAniList(anilistID int) *store.TitleMappingRecord {
	if anilistID <= 0 {
		return nil
	}
	if r.mappingsLoaded {
		candidates := make([]store.TitleMappingRecord, 0)
		for _, m := range r.mappings {
			if m.AniListID == anilistID {
				candidates = append(candidates, m)
			}
		}
		return selectPreferredMapping(candidates, true)
	}
	if r.svc.store == nil {
		return nil
	}
	m, _ := r.svc.store.GetManualMappingForAniList(r.ctx, anilistID)
	return m
}

func (r *seriesResolver) loadMetadata(anilistID int) (metadata.SeriesMetadata, error) {
	if result, ok := r.metaFetched[anilistID]; ok {
		if result.err != nil {
			return metadata.SeriesMetadata{}, result.err
		}
		if result.meta != nil {
			return *result.meta, nil
		}
	}
	meta, err := r.svc.loadOrFetchAniList(r.ctx, anilistID)
	if err != nil {
		r.metaFetched[anilistID] = metadataFetchResult{err: err}
		return metadata.SeriesMetadata{}, err
	}
	copyMeta := meta
	r.metaFetched[anilistID] = metadataFetchResult{meta: &copyMeta}
	return meta, nil
}

func (r *seriesResolver) prefetchCachedMetadata(ids []int) {
	if len(ids) == 0 || r.svc.store == nil {
		return
	}
	records, err := r.svc.store.ListMetadataByIDs(r.ctx, ids)
	if err != nil {
		return
	}
	for _, id := range ids {
		if id <= 0 || r.cachedMetaLoaded[id] {
			continue
		}
		if rec, ok := records[id]; ok {
			recCopy := rec
			meta := metadataFromCache(&recCopy)
			r.cachedMeta[id] = &meta
		}
		r.cachedMetaLoaded[id] = true
	}
}

func (r *seriesResolver) cachedMetadata(anilistID int) *metadata.SeriesMetadata {
	if anilistID <= 0 {
		return nil
	}
	if r.cachedMetaLoaded[anilistID] {
		return r.cachedMeta[anilistID]
	}
	if r.svc.store == nil {
		return nil
	}
	rec, _, err := r.svc.store.GetMetadata(r.ctx, anilistID, r.now)
	if err != nil || rec == nil {
		r.cachedMetaLoaded[anilistID] = true
		return nil
	}
	meta := metadataFromCache(rec)
	r.cachedMeta[anilistID] = &meta
	r.cachedMetaLoaded[anilistID] = true
	return &meta
}

func (r *seriesResolver) unmatchedSeries(norm, rawSeriesTitle, rawTorrentTitle string, mapping *store.TitleMappingRecord) resolvedSeries {
	title := firstNonEmpty(rawSeriesTitle, rawTorrentTitle, norm)
	id := FormatNyaaSeriesID(norm)
	res := resolvedSeries{
		ID:            id,
		NormalizedKey: norm,
		Summary: SeriesSummary{
			ID:      id,
			Title:   title,
			Matched: false,
		},
	}
	if mapping != nil {
		res.HasMapping = true
		res.ManualOverride = mapping.ManualOverride
		if display := strings.TrimSpace(mapping.DisplayTitle); display != "" {
			res.Summary.Title = display
			res.DisplayTitle = display
		}
		if cover := strings.TrimSpace(mapping.CustomCoverURL); cover != "" {
			res.Summary.CoverURL = cover
			res.CustomCoverURL = cover
		}
	}
	return res
}

func (r *seriesResolver) matchedSeries(anilistID int, fallbackTitle string, meta *metadata.SeriesMetadata) resolvedSeries {
	id := fmt.Sprintf("al:%d", anilistID)
	res := resolvedSeries{
		ID: id,
		Summary: SeriesSummary{
			ID:        id,
			AniListID: anilistID,
			Title:     strings.TrimSpace(fallbackTitle),
			Matched:   true,
		},
	}
	if meta != nil {
		if strings.TrimSpace(meta.Title) != "" {
			res.Summary.Title = meta.Title
		}
		res.Summary.CoverURL = meta.CoverURL
		res.Summary.Status = meta.Status
		res.Summary.Genres = meta.Genres
		res.AltTitles = meta.AltTitles
		res.Description = meta.Description
	}
	if mapping := r.preferredMappingForAniList(anilistID); mapping != nil {
		res.HasMapping = true
		res.ManualOverride = mapping.ManualOverride
		if display := strings.TrimSpace(mapping.DisplayTitle); display != "" {
			res.DisplayTitle = display
		}
		if cover := strings.TrimSpace(mapping.CustomCoverURL); cover != "" {
			res.Summary.CoverURL = cover
			res.CustomCoverURL = cover
		}
	}
	return res
}

type titleResolution struct {
	resolved     resolvedSeries
	fallback     resolvedSeries
	pendingMatch bool
}

func (r *seriesResolver) resolveTitleFromMapping(sm titleSample) titleResolution {
	mapping := r.mappingForNorm(sm.norm)
	fallback := r.unmatchedSeries(sm.norm, sm.rawSeriesTitle, sm.rawTorrentTitle, mapping)
	if mapping != nil {
		if mapping.AniListID > 0 && (!r.bypass || mapping.ManualOverride || !r.enrich) {
			if !r.enrich {
				return titleResolution{resolved: r.matchedSeries(mapping.AniListID, fallback.Summary.Title, nil), fallback: fallback}
			}
			if meta, err := r.loadMetadata(mapping.AniListID); err == nil {
				return titleResolution{resolved: r.matchedSeries(mapping.AniListID, fallback.Summary.Title, &meta), fallback: fallback}
			}
		}
		if mapping.ManualOverride || (!r.bypass && mapping.AniListID == 0 && r.now.Unix()-mapping.UpdatedAt < int64(negativeMatchTTL.Seconds())) {
			return titleResolution{resolved: fallback, fallback: fallback}
		}
	}
	if !r.enrich || r.svc.enricher == nil || strings.TrimSpace(sm.rawSeriesTitle) == "" {
		return titleResolution{resolved: fallback, fallback: fallback}
	}
	return titleResolution{fallback: fallback, pendingMatch: true}
}

func (r *seriesResolver) applyTitleMatchResult(
	sm titleSample,
	fallback resolvedSeries,
	matched metadata.SeriesMetadata,
	score float64,
	err error,
) resolvedSeries {
	if err != nil {
		logger.WarnContext(r.ctx, "anilist title match failed, using nyaa fallback", "title", sm.rawSeriesTitle, "norm", sm.norm, "err", err)
		return fallback
	}
	if matched.AniListID <= 0 || score < metadata.DefaultMatchThreshold {
		logger.DebugContext(r.ctx, "anilist title match missed threshold, caching negative mapping", "title", sm.rawSeriesTitle, "norm", sm.norm, "score", score)
		neg := store.TitleMappingRecord{
			NormalizedTitle: sm.norm,
			AniListID:       0,
			ManualOverride:  false,
			UpdatedAt:       r.now.Unix(),
		}
		_ = r.svc.store.UpsertTitleMapping(r.ctx, neg)
		r.cacheMapping(neg)
		return fallback
	}

	_ = r.svc.store.UpsertMetadata(r.ctx, store.MetadataRecord{
		AniListID:   matched.AniListID,
		Title:       matched.Title,
		AltTitles:   matched.AltTitles,
		CoverURL:    matched.CoverURL,
		Description: matched.Description,
		Genres:      matched.Genres,
		Status:      matched.Status,
		ExpiresAt:   r.now.Add(metadataCacheTTLForStatus(matched.Status)).Unix(),
	})
	mapping := store.TitleMappingRecord{
		NormalizedTitle: sm.norm,
		AniListID:       matched.AniListID,
		ManualOverride:  false,
		UpdatedAt:       r.now.Unix(),
	}
	_ = r.svc.store.UpsertTitleMapping(r.ctx, mapping)
	r.cacheMapping(mapping)
	copyMeta := matched
	r.metaFetched[matched.AniListID] = metadataFetchResult{meta: &copyMeta}
	return r.matchedSeries(matched.AniListID, fallback.Summary.Title, &matched)
}

func (r *seriesResolver) resolveTitles(samples []titleSample) map[string]resolvedSeries {
	out := make(map[string]resolvedSeries, len(samples))
	type pendingItem struct {
		sample   titleSample
		fallback resolvedSeries
	}
	pending := make([]pendingItem, 0)
	for _, sm := range samples {
		res := r.resolveTitleFromMapping(sm)
		if res.pendingMatch {
			pending = append(pending, pendingItem{sample: sm, fallback: res.fallback})
		} else {
			out[sm.norm] = res.resolved
		}
	}
	if len(pending) == 0 {
		return out
	}
	if batchMatcher, ok := r.svc.enricher.(metadata.BatchTitleMatcher); ok && len(pending) > 1 {
		titles := make([]string, 0, len(pending))
		for _, p := range pending {
			titles = append(titles, strings.TrimSpace(p.sample.rawSeriesTitle))
		}
		batchRes := batchMatcher.MatchTitlesBatch(r.ctx, titles)
		for _, p := range pending {
			br := batchRes[strings.TrimSpace(p.sample.rawSeriesTitle)]
			out[p.sample.norm] = r.applyTitleMatchResult(p.sample, p.fallback, br.Metadata, br.Score, br.Err)
		}
		return out
	}
	for _, p := range pending {
		matched, score, err := r.svc.enricher.MatchTitle(r.ctx, p.sample.rawSeriesTitle)
		out[p.sample.norm] = r.applyTitleMatchResult(p.sample, p.fallback, matched, score, err)
	}
	return out
}

func (r *seriesResolver) resolveTitle(sm titleSample) resolvedSeries {
	res := r.resolveTitleFromMapping(sm)
	if !res.pendingMatch {
		return res.resolved
	}
	matched, score, err := r.svc.enricher.MatchTitle(r.ctx, sm.rawSeriesTitle)
	return r.applyTitleMatchResult(sm, res.fallback, matched, score, err)
}

func (r *seriesResolver) applyTorrentOverride(override store.TorrentMappingRecord, norm, rawSeriesTitle, rawTorrentTitle string) resolvedSeries {
	fallbackTitle := firstNonEmpty(rawSeriesTitle, rawTorrentTitle, norm)
	if override.AniListID > 0 {
		if r.enrich {
			if meta, err := r.loadMetadata(override.AniListID); err == nil {
				return r.matchedSeries(override.AniListID, fallbackTitle, &meta)
			}
		}
		return r.matchedSeries(override.AniListID, fallbackTitle, nil)
	}
	return r.unmatchedSeries(norm, rawSeriesTitle, rawTorrentTitle, r.mappingForNorm(norm))
}

func (r *seriesResolver) resolveWithTorrentOverride(base resolvedSeries, infoHash, norm, rawSeriesTitle, rawTorrentTitle string) resolvedSeries {
	override, ok := r.torrentMapping(infoHash)
	if !ok {
		return base
	}
	return r.applyTorrentOverride(override, norm, rawSeriesTitle, rawTorrentTitle)
}

func (r *seriesResolver) resolveTorrent(infoHash, norm, rawSeriesTitle, rawTorrentTitle string) resolvedSeries {
	if override, ok := r.torrentMapping(infoHash); ok {
		return r.applyTorrentOverride(override, norm, rawSeriesTitle, rawTorrentTitle)
	}
	return r.resolveTitle(titleSample{norm: norm, rawSeriesTitle: rawSeriesTitle, rawTorrentTitle: rawTorrentTitle})
}

func (r *seriesResolver) seriesIDForTorrent(infoHash, title, category string) string {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	override, hasOverride := r.torrentMapping(hash)
	if hasOverride && override.AniListID > 0 {
		return fmt.Sprintf("al:%d", override.AniListID)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}
	parsed := parseNormalizedTorrent(store.TorrentRecord{
		InfoHash: hash,
		Title:    title,
		Category: category,
	})
	if parsed.norm == "" {
		return ""
	}
	if hasOverride {
		return FormatNyaaSeriesID(parsed.norm)
	}
	return r.localSeriesRef(hash, parsed.norm).ID
}

func (r *seriesResolver) localSeriesRef(infoHash, norm string) seriesRef {
	override, hasOverride := r.torrentMapping(infoHash)
	if hasOverride {
		if override.AniListID > 0 {
			return seriesRef{
				ID:                 fmt.Sprintf("al:%d", override.AniListID),
				AniListID:          override.AniListID,
				Matched:            true,
				HasTorrentOverride: true,
			}
		}
		return seriesRef{
			ID:                 FormatNyaaSeriesID(norm),
			HasTorrentOverride: true,
		}
	}
	if mapping := r.mappingForNorm(norm); mapping != nil && mapping.AniListID > 0 {
		return seriesRef{
			ID:        fmt.Sprintf("al:%d", mapping.AniListID),
			AniListID: mapping.AniListID,
			Matched:   true,
		}
	}
	return seriesRef{ID: FormatNyaaSeriesID(norm)}
}
