// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package nyaa implements Nyaa HTML/RSS search and browse clients, .torrent bencode inspection, and release title parsing.
package nyaa

import (
	"strings"
	"time"
)

// Nyaa literature category codes.
const (
	CategoryAllLiterature = "3_0"
	CategoryEnglish       = "3_1"
	CategoryNonEnglish    = "3_2"
	CategoryRaw           = "3_3"
)

// Nyaa sort keys.
const (
	SortLatest    = "id"
	SortSeeders   = "seeders"
	SortLeechers  = "leechers"
	SortCompleted = "downloads"
)

// SearchQuery configures a Nyaa browse or search request.
type SearchQuery struct {
	Query    string
	Category string
	Sort     string
	Page     int
}

// SearchResult holds a single page of Nyaa releases and pagination metadata.
type SearchResult struct {
	Torrents    []Torrent
	Page        int
	HasNextPage bool
	Source      string // "html" or "rss"
}

// Torrent represents a parsed Nyaa torrent listing.
type Torrent struct {
	NyaaID      int64
	Title       string
	InfoHash    string
	Magnet      string
	TorrentURL  string
	Category    string
	SizeBytes   int64
	SizeLabel   string
	Seeders     int
	Leechers    int
	Completed   int
	PublishedAt time.Time
	Meta        ReleaseMeta
}

// ReleaseMeta holds structured series, volume, chapter, release group, and format fields parsed from a title.
type ReleaseMeta struct {
	SeriesTitle     string
	NormalizedTitle string
	Group           string
	Edition         string
	Volume          string
	VolumeEnd       string
	Chapter         string
	ChapterEnd      string
	Format          string
	IsDigital       bool
	IsArchive       bool
	IsBatch         bool
	IsNonManga      bool
}

// Metainfo holds decoded .torrent bencode metadata and file listing.
type Metainfo struct {
	InfoHash    string
	Name        string
	PieceLength int64
	PieceCount  int
	TotalSize   int64
	Files       []TorrentFile
}

// TorrentFile describes one file inside a .torrent metainfo dictionary.
type TorrentFile struct {
	Index     int
	Path      string
	Size      int64
	Meta      ReleaseMeta
	IsArchive bool
	IsImage   bool
}

// NormalizeCategory returns a supported Nyaa literature category, defaulting to 3_1 (English).
func NormalizeCategory(raw string) string {
	switch strings.TrimSpace(raw) {
	case CategoryAllLiterature, CategoryEnglish, CategoryNonEnglish, CategoryRaw:
		return strings.TrimSpace(raw)
	default:
		return CategoryEnglish
	}
}

// IsValidInfoHash reports whether raw is a 40-character hexadecimal BitTorrent v1 infohash.
func IsValidInfoHash(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

// NormalizeSort maps user-facing sort aliases to Nyaa query sort parameters, defaulting to seeders.
func NormalizeSort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "latest", "id", "date":
		return SortLatest
	case "leechers", "active":
		return SortLeechers
	case "downloads", "completed":
		return SortCompleted
	default:
		return SortSeeders
	}
}
