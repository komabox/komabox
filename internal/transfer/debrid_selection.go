// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transfer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/komabox/komabox/internal/nyaa"
	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

func resolveTargetIndices(files []store.TorrentFileRecord, rootName string, explicit []int, dirPrefix string, allFiles, replaceSelection bool) []int {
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
		normDir := storage.StripRootPrefix(dirPrefix, rootName)
		var out []int
		for _, f := range files {
			rel := storage.StripRootPrefix(f.Path, rootName)
			if nyaa.IsImagePath(rel) && storage.PathWithinDir(rel, normDir) {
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

func normalizeSelectedFiles(selected []int) []int {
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

func mergeSelectedIndices(existing, added []int) []int {
	seen := make(map[int]bool, len(existing)+len(added))
	out := make([]int, 0, len(existing)+len(added))
	for _, idx := range existing {
		if idx >= 0 && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	for _, idx := range added {
		if idx >= 0 && !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

func sanitizeStorageName(name, fallback string) string {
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

func isSingleFileLayout(files []store.TorrentFileRecord, rootName string) bool {
	if len(files) != 1 {
		return false
	}
	p := strings.Trim(strings.ReplaceAll(files[0].Path, "\\", "/"), "/")
	if !strings.Contains(p, "/") {
		return true
	}
	return storage.StripRootPrefix(p, rootName) == ""
}

func resolveDebridDestPath(baseDir, storagePath, rootName string, singleFile bool, filePath string) (string, error) {
	cleanBase := filepath.Clean(baseDir)
	var dst string
	if singleFile {
		dst = filepath.Clean(storagePath)
	} else {
		rel := storage.StripRootPrefix(filePath, rootName)
		if rel == "" {
			rel = filepath.Base(filepath.FromSlash(filePath))
		}
		dst = filepath.Clean(filepath.Join(storagePath, filepath.FromSlash(rel)))
	}
	if dst == cleanBase || !strings.HasPrefix(dst, cleanBase+string(filepath.Separator)) {
		return "", fmt.Errorf("destination %q escapes torrent dir", dst)
	}
	return dst, nil
}

func sumExistingBytes(baseDir, storagePath, rootName string, singleFile bool, filesByIndex map[int]store.TorrentFileRecord, indices []int) int64 {
	var total int64
	for _, idx := range indices {
		f, ok := filesByIndex[idx]
		if !ok {
			continue
		}
		dst, err := resolveDebridDestPath(baseDir, storagePath, rootName, singleFile, f.Path)
		if err != nil {
			continue
		}
		if st, err := os.Stat(dst); err == nil && !st.IsDir() {
			total += st.Size()
		}
	}
	return total
}
