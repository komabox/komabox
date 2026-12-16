// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"errors"
	"strings"

	"github.com/komabox/komabox/internal/store"
)

// NormalizeMappingKeys trims, lowercases, and deduplicates normalized title mapping keys
// while preserving first-seen order.
func NormalizeMappingKeys(raw []string) []string {
	keys := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		key := normalizeMappingKey(item)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	return keys
}

// UpdateTorrentMatch stores a per-torrent AniList override (0 = explicitly unmatched).
// When assigning an AniList ID, cached series metadata is primed with the standard status TTL.
func (s *Service) UpdateTorrentMatch(ctx context.Context, infoHash string, anilistID int) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	if anilistID < 0 {
		return errors.New("anilistId must be non-negative")
	}
	rec, err := s.store.GetTorrentByInfoHash(ctx, hash)
	if err != nil {
		return err
	}
	if rec == nil {
		return ErrTorrentNotFound
	}
	if anilistID > 0 {
		s.primeAniListMetadata(ctx, anilistID)
	}
	return s.store.UpsertTorrentMapping(ctx, store.TorrentMappingRecord{
		InfoHash:  hash,
		AniListID: anilistID,
		UpdatedAt: s.nowFn().Unix(),
	})
}

// ResetTorrentMatch removes a per-torrent AniList override.
func (s *Service) ResetTorrentMatch(ctx context.Context, infoHash string) error {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return errors.New("infoHash is required")
	}
	rec, err := s.store.GetTorrentByInfoHash(ctx, hash)
	if err != nil {
		return err
	}
	if rec == nil {
		return ErrTorrentNotFound
	}
	return s.store.DeleteTorrentMapping(ctx, hash)
}

// SaveManualTitleMappings persists manual title mappings for one or more normalized keys
// atomically in a single transaction, priming AniList metadata for the target ID with the
// standard status TTL.
func (s *Service) SaveManualTitleMappings(ctx context.Context, normalizedTitles []string, anilistID int, displayTitle, customCoverURL string) error {
	if anilistID < 0 {
		return errors.New("anilistId must be non-negative")
	}
	keys := NormalizeMappingKeys(normalizedTitles)
	if len(keys) == 0 {
		return errors.New("normalizedTitle is required")
	}
	if anilistID > 0 {
		s.primeAniListMetadata(ctx, anilistID)
	}
	now := s.nowFn().Unix()
	display := strings.TrimSpace(displayTitle)
	cover := strings.TrimSpace(customCoverURL)
	recs := make([]store.TitleMappingRecord, 0, len(keys))
	for _, key := range keys {
		recs = append(recs, store.TitleMappingRecord{
			NormalizedTitle: key,
			AniListID:       anilistID,
			ManualOverride:  true,
			CustomCoverURL:  cover,
			DisplayTitle:    display,
			UpdatedAt:       now,
		})
	}
	return s.store.UpsertTitleMappings(ctx, recs)
}

func (s *Service) primeAniListMetadata(ctx context.Context, anilistID int) {
	if anilistID <= 0 || s.enricher == nil {
		return
	}
	if _, err := s.loadOrFetchAniList(ctx, anilistID); err != nil {
		logger.WarnContext(ctx, "anilist metadata write-through failed", "anilistId", anilistID, "err", err)
	}
}
