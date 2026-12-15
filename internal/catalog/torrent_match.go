// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/store"
)

// UpdateTorrentMatch stores a per-torrent AniList override (0 = explicitly unmatched).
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
	return s.store.UpsertTorrentMapping(ctx, store.TorrentMappingRecord{
		InfoHash:  hash,
		AniListID: anilistID,
		UpdatedAt: time.Now().UTC().Unix(),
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

func (s *Service) lookupTorrentOverride(ctx context.Context, infoHash string) (int, bool) {
	hash := strings.ToLower(strings.TrimSpace(infoHash))
	if hash == "" {
		return 0, false
	}
	mapping, err := s.store.GetTorrentMapping(ctx, hash)
	if err != nil || mapping == nil {
		return 0, false
	}
	return mapping.AniListID, true
}

func (s *Service) resolveOverrideSeriesByAniListID(ctx context.Context, anilistID int, fallbackTitle string) resolvedSeries {
	id := fmt.Sprintf("al:%d", anilistID)
	if meta, err := s.loadOrFetchAniList(ctx, anilistID); err == nil {
		return resolvedSeries{
			ID: id,
			Summary: SeriesSummary{
				ID:        id,
				AniListID: meta.AniListID,
				Title:     meta.Title,
				CoverURL:  meta.CoverURL,
				Status:    meta.Status,
				Genres:    meta.Genres,
				Matched:   true,
			},
		}
	}
	return resolvedSeries{
		ID: id,
		Summary: SeriesSummary{
			ID:        id,
			AniListID: anilistID,
			Title:     fallbackTitle,
			Matched:   true,
		},
	}
}

func (s *Service) resolveTorrentOverrideSeries(ctx context.Context, infoHash, norm, fallbackTitle string) (resolvedSeries, bool) {
	anilistID, ok := s.lookupTorrentOverride(ctx, infoHash)
	if !ok {
		return resolvedSeries{}, false
	}
	if anilistID > 0 {
		return s.resolveOverrideSeriesByAniListID(ctx, anilistID, fallbackTitle), true
	}
	id := FormatNyaaSeriesID(norm)
	return resolvedSeries{
		ID: id,
		Summary: SeriesSummary{
			ID:      id,
			Title:   fallbackTitle,
			Matched: false,
		},
	}, true
}
