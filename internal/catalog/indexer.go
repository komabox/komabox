// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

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

	resolver := s.newResolver(ctx, resolverOptions{prefetchMappings: true})
	items := make([]IndexerTorrentItem, 0, len(res.Torrents))
	for _, t := range res.Torrents {
		rec := toTorrentRecord(t)
		rec.InfoHash = strings.ToLower(strings.TrimSpace(rec.InfoHash))
		pt := parseNormalizedTorrent(rec)

		ref := resolver.localSeriesRef(rec.InfoHash, pt.norm)
		seriesID := ref.ID
		matched := ref.Matched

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
			Large:           isLargeTorrentSize(rec.Size),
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
	resolver := s.newResolver(ctx, resolverOptions{enrich: true})
	resolved := resolver.resolveTorrent(hash, pt.norm, pt.meta.SeriesTitle, stored.Title)

	large := isLargeTorrentSize(stored.Size)
	var files []store.TorrentFileRecord
	if !large {
		if inspect {
			if f, err := s.ensureTorrentFiles(ctx, stored); err == nil {
				files = f
			} else if errors.Is(err, ErrTorrentTooLarge) {
				large = true
			}
		} else if f, err := s.store.GetTorrentFiles(ctx, hash); err == nil {
			files = f
		}
	}

	isDebrid := false
	if s.debrid != nil {
		if checked, err := s.debrid.CheckCached(ctx, []string{hash}); err == nil {
			isDebrid = checked[hash]
		}
	}
	avail := classifyFallbackAvailability(stored, isDebrid)

	if !large && (len(files) > largeTorrentMaxFiles || (len(files) > 0 && tooManyReleaseUnits(discoverReleaseUnits(stored, files)))) {
		large = true
	}
	releases := make([]ReleaseItem, 0)
	if !large {
		if len(files) > 0 {
			releases = s.expandFilesToReleases(ctx, stored, files, avail, nil)
		} else if item, ok := s.releaseFromTorrentOnly(ctx, stored, avail); ok {
			releases = append(releases, item)
		}
		sortReleases(releases)
	}

	return IndexerImportResult{
		InfoHash:        hash,
		SeriesID:        resolved.Summary.ID,
		Matched:         resolved.Summary.Matched,
		NormalizedTitle: pt.norm,
		FileCount:       len(files),
		Releases:        releases,
		Large:           large,
	}, nil
}
