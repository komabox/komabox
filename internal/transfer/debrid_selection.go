// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transfer

import (
	"fmt"
	"os"
	"strings"

	"github.com/komabox/komabox/internal/storage"
	"github.com/komabox/komabox/internal/store"
)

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
	if singleFile {
		dst, ok := storage.ResolveContainedNewPath(baseDir, storagePath)
		if !ok {
			return "", fmt.Errorf("destination %q escapes torrent dir", storagePath)
		}
		return dst, nil
	}
	resolvedRoot, ok := storage.ResolveContainedNewPath(baseDir, storagePath)
	if !ok {
		return "", fmt.Errorf("storage path %q escapes torrent dir", storagePath)
	}
	dst, ok := storage.ResolveContainedSubpath(resolvedRoot, rootName, filePath)
	if !ok {
		return "", fmt.Errorf("destination %q escapes torrent root %q", filePath, resolvedRoot)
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
