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

// DirArchive streams naturally-sorted loose image files from a directory on disk,
// confined to root via os.Root so symlinks and relative segments cannot escape.
type DirArchive struct {
	root  *os.Root
	pages []string // slash-separated paths relative to root
}

// OpenDir scans dirPath for readable image pages and sorts them naturally.
func OpenDir(dirPath string) (*DirArchive, error) {
	root, err := os.OpenRoot(dirPath)
	if err != nil {
		return nil, errors.New("open image directory failed")
	}
	var pages []string
	walkErr := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if isUsableImageName(p) {
			pages = append(pages, p)
		}
		return nil
	})
	if walkErr != nil {
		_ = root.Close()
		return nil, errors.New("scan image directory failed")
	}
	sortNaturally(pages, func(p string) string { return p })
	if len(pages) == 0 {
		_ = root.Close()
		return nil, errors.New("directory contains no readable image pages")
	}
	return &DirArchive{
		root:  root,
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

// OpenPage opens a loose image file strictly within the confined directory root.
func (d *DirArchive) OpenPage(_ context.Context, index int) (io.ReadCloser, string, string, error) {
	if index < 0 || index >= len(d.pages) {
		return nil, "", "", fmt.Errorf("page index %d out of range [0, %d)", index, len(d.pages))
	}
	rel := d.pages[index]
	f, err := d.root.Open(rel)
	if err != nil {
		return nil, "", "", err
	}
	name := filepath.Base(rel)
	var size int64
	if st, statErr := f.Stat(); statErr == nil {
		size = st.Size()
	}
	return WrapSized(f, size), name, ContentTypeForFilename(name), nil
}

// Close releases the underlying confined directory root handle.
func (d *DirArchive) Close() error {
	if d.root != nil {
		return d.root.Close()
	}
	return nil
}
