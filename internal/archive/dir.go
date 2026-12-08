// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// DirArchive streams naturally-sorted loose image files from a directory on disk.
type DirArchive struct {
	root  string
	pages []string
}

// OpenDir scans dirPath for readable image pages and sorts them naturally.
func OpenDir(dirPath string) (*DirArchive, error) {
	var pages []string
	err := filepath.WalkDir(dirPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(dirPath, p)
		if relErr != nil {
			return relErr
		}
		if isUsableImageName(filepath.ToSlash(rel)) {
			pages = append(pages, p)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan image dir %q: %w", dirPath, err)
	}
	sortNaturally(pages, func(p string) string {
		rel, _ := filepath.Rel(dirPath, p)
		return filepath.ToSlash(rel)
	})
	if len(pages) == 0 {
		return nil, errors.New("directory contains no readable image pages")
	}
	return &DirArchive{
		root:  dirPath,
		pages: pages,
	}, nil
}

// PageCount returns the number of loose images in the directory.
func (d *DirArchive) PageCount() int {
	return len(d.pages)
}

// PageName returns the base filename of page index.
func (d *DirArchive) PageName(index int) (string, error) {
	if index < 0 || index >= len(d.pages) {
		return "", fmt.Errorf("page index %d out of range [0, %d)", index, len(d.pages))
	}
	return filepath.Base(d.pages[index]), nil
}

// OpenPage opens a loose image file on disk.
func (d *DirArchive) OpenPage(_ context.Context, index int) (io.ReadCloser, string, string, error) {
	if index < 0 || index >= len(d.pages) {
		return nil, "", "", fmt.Errorf("page index %d out of range [0, %d)", index, len(d.pages))
	}
	p := d.pages[index]
	f, err := os.Open(p)
	if err != nil {
		return nil, "", "", err
	}
	name := filepath.Base(p)
	var size int64
	if st, statErr := f.Stat(); statErr == nil {
		size = st.Size()
	}
	return WrapSized(f, size), name, ContentTypeForFilename(name), nil
}

// Close satisfies PageArchive.
func (d *DirArchive) Close() error {
	return nil
}
