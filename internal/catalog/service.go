// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"fmt"
	"strings"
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
	store    *store.Store
	nyaa     *nyaa.Client
	enricher metadata.MetadataEnricher
	debrid   DebridChecker
	local    LocalAvailabilityChecker
	nowFn    func() time.Time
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

func isDisregardedRelease(pm nyaa.ReleaseMeta) bool {
	return nyaa.IsUnsupportedFormat(pm.Format) || pm.IsNonManga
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
