// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package storage

import (
	"sort"
	"strings"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/store"
)

// FindTorrentFile looks up a TorrentFileRecord by its FileIndex rather than slice position.
func FindTorrentFile(files []store.TorrentFileRecord, fileIndex int) (store.TorrentFileRecord, bool) {
	for _, f := range files {
		if f.FileIndex == fileIndex {
			return f, true
		}
	}
	return store.TorrentFileRecord{}, false
}

// NormalizeSelectedFiles deduplicates, filters negative indices, and sorts file indices ascending.
func NormalizeSelectedFiles(selected []int) []int {
	if len(selected) == 0 {
		return []int{}
	}
	seen := make(map[int]bool, len(selected))
	out := make([]int, 0, len(selected))
	for _, idx := range selected {
		if idx >= 0 && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

// MergeSelectedIndices returns the sorted, deduplicated union of non-negative indices in existing and added.
func MergeSelectedIndices(existing, added []int) []int {
	combined := make([]int, 0, len(existing)+len(added))
	combined = append(combined, existing...)
	combined = append(combined, added...)
	return NormalizeSelectedFiles(combined)
}

// ResolveTargetIndices selects valid file indices from files based on explicit indices, a loose-image
// directory prefix, or all-files mode.
func ResolveTargetIndices(
	files []store.TorrentFileRecord,
	rootName string,
	explicit []int,
	dirPrefix string,
	allFiles, replaceSelection bool,
) []int {
	selectAll := allFiles || (!replaceSelection && len(explicit) == 0 && strings.TrimSpace(dirPrefix) == "")
	if selectAll {
		out := make([]int, 0, len(files))
		for _, f := range files {
			out = append(out, f.FileIndex)
		}
		sort.Ints(out)
		return out
	}
	if strings.TrimSpace(dirPrefix) != "" {
		normDir := StripRootPrefix(dirPrefix, rootName)
		var out []int
		for _, f := range files {
			rel := StripRootPrefix(f.Path, rootName)
			if nyaa.IsImagePath(rel) && PathWithinDir(rel, normDir) {
				out = append(out, f.FileIndex)
			}
		}
		sort.Ints(out)
		return out
	}
	valid := make(map[int]bool, len(files))
	for _, f := range files {
		valid[f.FileIndex] = true
	}
	var out []int
	seen := make(map[int]bool, len(explicit))
	for _, idx := range explicit {
		if valid[idx] && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

// SanitizeEntryName extracts a single safe path segment from name, returning fallback if invalid.
func SanitizeEntryName(name, fallback string) string {
	clean := strings.TrimSpace(name)
	clean = strings.ReplaceAll(clean, "\\", "/")
	if idx := strings.LastIndex(clean, "/"); idx >= 0 {
		clean = clean[idx+1:]
	}
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		return fallback
	}
	return clean
}
