// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package catalog orchestrates Nyaa browse/search, series grouping, AniList enrichment, and lazy release expansion.
package catalog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/komabox/komabox/internal/nyaa"
)

// Availability ranking states for releases.
const (
	AvailLocal        = "local"
	AvailDebridCached = "debrid_cached"
	AvailDownloading  = "downloading"
	AvailP2PSeeded    = "p2p_seeded"
	AvailUncached     = "uncached"
)

// CloudRelease represents a release discovered in a user's remote Debrid/cloud library (future extension hook).
type CloudRelease struct {
	InfoHash string
	Title    string
	FilePath string
	Size     int64
}

// CloudSearcher is an optional extension hook for searching directly inside a user's Debrid cloud library.
type CloudSearcher interface {
	SearchCloud(ctx context.Context, query string) ([]CloudRelease, error)
}

// DebridChecker checks whether torrent infohashes are instantly cached on a configured Debrid provider.
type DebridChecker interface {
	CheckCached(ctx context.Context, hashes []string) (map[string]bool, error)
}

// LocalReleaseState describes the live local or in-progress P2P state for a single release.
type LocalReleaseState struct {
	Availability string
	Progress     float64
}

// LocalAvailabilityChecker inspects per-release local completion and active P2P download state.
type LocalAvailabilityChecker interface {
	CheckReleaseAvailability(ctx context.Context, infoHash string, fileIndex int, dirPrefix string) LocalReleaseState
}

// BrowseRequest configures a browse or search query.
type BrowseRequest struct {
	Query       string
	Category    string
	Sort        string
	Page        int
	BypassCache bool
}

// BrowseResult holds grouped series summaries for a browse/search page.
type BrowseResult struct {
	Items       []SeriesSummary `json:"items"`
	Page        int             `json:"page"`
	HasNextPage bool            `json:"hasNextPage"`
	Source      string          `json:"source"`
}

// IndexerSearchRequest configures a direct, ungrouped indexer page query.
type IndexerSearchRequest struct {
	Query       string
	Category    string
	Sort        string
	Page        int
	CheckDebrid bool
	BypassCache bool
}

// IndexerTorrentItem represents a single raw torrent row from the indexer with local catalog context.
type IndexerTorrentItem struct {
	NyaaID          int64  `json:"nyaaId"`
	InfoHash        string `json:"infoHash"`
	Title           string `json:"title"`
	Category        string `json:"category"`
	Size            int64  `json:"size"`
	SizeLabel       string `json:"sizeLabel,omitempty"`
	Seeders         int    `json:"seeders"`
	Leechers        int    `json:"leechers"`
	Completed       int    `json:"completed"`
	PublishedAt     int64  `json:"publishedAt"`
	NormalizedTitle string `json:"normalizedTitle"`
	SeriesID        string `json:"seriesId"`
	Matched         bool   `json:"matched"`
	Volume          string `json:"volume,omitempty"`
	Chapter         string `json:"chapter,omitempty"`
	Group           string `json:"group,omitempty"`
	Format          string `json:"format,omitempty"`
	IsBatch         bool   `json:"isBatch,omitempty"`
	Disregarded     bool   `json:"disregarded,omitempty"`
	InCatalog       bool   `json:"inCatalog"`
	Inspected       bool   `json:"inspected"`
	P2PState        string `json:"p2pState,omitempty"`
	DebridCached    *bool  `json:"debridCached,omitempty"`
}

// IndexerSearchResult holds one raw indexer page without series grouping or AniList lookups.
type IndexerSearchResult struct {
	Query       string               `json:"query"`
	Category    string               `json:"category"`
	Sort        string               `json:"sort"`
	Page        int                  `json:"page"`
	HasNextPage bool                 `json:"hasNextPage"`
	Source      string               `json:"source"`
	Items       []IndexerTorrentItem `json:"items"`
}

// IndexerImportResult summarizes an explicitly imported/inspected torrent from the indexer.
type IndexerImportResult struct {
	InfoHash        string        `json:"infoHash"`
	SeriesID        string        `json:"seriesId"`
	Matched         bool          `json:"matched"`
	NormalizedTitle string        `json:"normalizedTitle"`
	FileCount       int           `json:"fileCount"`
	Releases        []ReleaseItem `json:"releases"`
}

// SeriesSummary represents a grouped manga entry in browse/search results.
type SeriesSummary struct {
	ID           string   `json:"id"`
	AniListID    int      `json:"anilistId,omitempty"`
	Title        string   `json:"title"`
	CoverURL     string   `json:"coverUrl"`
	Status       string   `json:"status,omitempty"`
	Genres       []string `json:"genres,omitempty"`
	Matched      bool     `json:"matched"`
	ReleaseCount int      `json:"releaseCount"`
	MaxSeeders   int      `json:"maxSeeders"`
	LatestAt     int64    `json:"latestAt"`
	LatestTitle  string   `json:"latestTitle,omitempty"`
}

// SeriesDetail represents full canonical or fallback metadata for a series.
type SeriesDetail struct {
	ID             string   `json:"id"`
	AniListID      int      `json:"anilistId,omitempty"`
	Title          string   `json:"title"`
	AltTitles      []string `json:"altTitles,omitempty"`
	CoverURL       string   `json:"coverUrl"`
	Description    string   `json:"description,omitempty"`
	Genres         []string `json:"genres,omitempty"`
	Status         string   `json:"status,omitempty"`
	Matched        bool     `json:"matched"`
	NormalizedKey  string   `json:"normalizedKey"`
	ManualOverride bool     `json:"manualOverride"`
	NeedsDiscovery bool     `json:"needsDiscovery,omitempty"`
}

// ReleasesOptions controls release listing and availability filtering for a series.
type ReleasesOptions struct {
	UncachedPolicy string
	Category       string
	DiscoverSort   string
	BypassCache    bool
	HideUncached   bool
	DedupVolumes   bool
	HideChapters   bool
}

// ReleaseItem represents a single readable volume, chapter, or loose-image directory inside a torrent.
type ReleaseItem struct {
	ReleaseToken     string  `json:"releaseToken"`
	NyaaID           int64   `json:"nyaaId"`
	InfoHash         string  `json:"infoHash"`
	FileIndex        int     `json:"fileIndex"`
	FilePath         string  `json:"filePath,omitempty"`
	SeriesTitle      string  `json:"seriesTitle,omitempty"`
	Title            string  `json:"title"`
	TorrentTitle     string  `json:"torrentTitle"`
	Group            string  `json:"group,omitempty"`
	Edition          string  `json:"edition,omitempty"`
	Volume           string  `json:"volume,omitempty"`
	Chapter          string  `json:"chapter,omitempty"`
	VolumeNumber     float64 `json:"volumeNumber"`
	ChapterNumber    float64 `json:"chapterNumber"`
	Category         string  `json:"category"`
	Size             int64   `json:"size"`
	TorrentSize      int64   `json:"torrentSize,omitempty"`
	Seeders          int     `json:"seeders"`
	Leechers         int     `json:"leechers"`
	Completed        int     `json:"completed"`
	PublishedAt      int64   `json:"publishedAt"`
	Availability     string  `json:"availability"`
	DownloadProgress float64 `json:"downloadProgress,omitempty"`
	Format           string  `json:"format,omitempty"`
}

// ReleaseTokenPayload identifies the exact torrent and file/directory for Phase 3 streaming.
type ReleaseTokenPayload struct {
	InfoHash  string `json:"h"`
	FileIndex int    `json:"i"`
	DirPrefix string `json:"d,omitempty"`
	Torrent   string `json:"t,omitempty"`
	Nonce     string `json:"n,omitempty"`
}

// EncodeReleaseToken encodes a ReleaseTokenPayload into a URL-safe opaque token.
func EncodeReleaseToken(p ReleaseTokenPayload) (string, error) {
	p.InfoHash = strings.ToLower(strings.TrimSpace(p.InfoHash))
	if !nyaa.IsValidInfoHash(p.InfoHash) {
		return "", errors.New("invalid infoHash")
	}
	if p.DirPrefix != "" && !IsSafeRelSubpath(p.DirPrefix) {
		return "", errors.New("invalid dirPrefix")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeReleaseToken decodes a URL-safe release token back into its payload.
func DecodeReleaseToken(token string) (ReleaseTokenPayload, error) {
	var out ReleaseTokenPayload
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return out, fmt.Errorf("decode release token: %w", err)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf("unmarshal release token: %w", err)
	}
	out.InfoHash = strings.ToLower(strings.TrimSpace(out.InfoHash))
	if !nyaa.IsValidInfoHash(out.InfoHash) {
		return out, errors.New("release token has invalid infoHash")
	}
	if out.DirPrefix != "" && !IsSafeRelSubpath(out.DirPrefix) {
		return out, errors.New("release token has invalid dirPrefix")
	}
	return out, nil
}

// IsSafeRelSubpath reports whether raw is a relative subpath free of absolute prefixes,
// backslashes, null bytes, or parent-directory ("..") traversal segments.
func IsSafeRelSubpath(raw string) bool {
	if raw == "" || strings.ContainsRune(raw, '\x00') || strings.ContainsRune(raw, '\\') {
		return false
	}
	if strings.HasPrefix(raw, "/") || (len(raw) >= 2 && raw[1] == ':') {
		return false
	}
	trimmed := strings.Trim(raw, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// FormatNyaaSeriesID creates a deterministic fallback series ID from a normalized title.
func FormatNyaaSeriesID(normalizedTitle string) string {
	slug := strings.Join(strings.Fields(nyaa.NormalizeTitle(normalizedTitle)), "-")
	if slug == "" {
		slug = "unknown"
	}
	return "nyaa:" + slug
}

// ParseSeriesID parses "al:<id>", numeric "<id>", or "nyaa:<slug>" into either an AniList ID or normalized fallback key.
func ParseSeriesID(seriesID string) (anilistID int, nyaaNormKey string, err error) {
	s := strings.TrimSpace(seriesID)
	if s == "" {
		return 0, "", errors.New("empty seriesId")
	}
	if strings.HasPrefix(s, "al:") {
		id, convErr := strconv.Atoi(strings.TrimPrefix(s, "al:"))
		if convErr != nil || id <= 0 {
			return 0, "", fmt.Errorf("invalid AniList seriesId %q", seriesID)
		}
		return id, "", nil
	}
	if strings.HasPrefix(s, "nyaa:") {
		slug := strings.TrimPrefix(s, "nyaa:")
		norm := nyaa.NormalizeTitle(strings.ReplaceAll(slug, "-", " "))
		if norm == "" {
			return 0, "", fmt.Errorf("invalid indexer seriesId %q", seriesID)
		}
		return 0, norm, nil
	}
	if id, convErr := strconv.Atoi(s); convErr == nil && id > 0 {
		return id, "", nil
	}
	return 0, "", fmt.Errorf("unsupported seriesId format %q", seriesID)
}
