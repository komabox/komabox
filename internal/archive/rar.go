// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"

	"github.com/nwaples/rardecode/v2"
)

// RARArchive streams image pages from a local .cbr or .rar archive using pure-Go rardecode.
type RARArchive struct {
	filePath string
	pages    []*rardecode.File
}

// OpenRAR indexes image entries inside a local RAR/CBR file without unpacking to disk.
func OpenRAR(filePath string) (*RARArchive, error) {
	files, err := rardecode.List(filePath)
	if err != nil {
		return nil, fmt.Errorf("list rar archive %q: %w", filePath, err)
	}
	pages := make([]*rardecode.File, 0, len(files))
	for _, f := range files {
		if f.IsDir {
			continue
		}
		if !isUsableImageName(f.Name) {
			continue
		}
		pages = append(pages, f)
	}
	sortNaturally(pages, func(f *rardecode.File) string { return f.Name })
	if len(pages) == 0 {
		return nil, errors.New("rar archive contains no readable image pages")
	}
	return &RARArchive{
		filePath: filePath,
		pages:    pages,
	}, nil
}

// PageCount returns the number of image pages in the RAR archive.
func (r *RARArchive) PageCount() int {
	return len(r.pages)
}

// PageName returns the base filename of page index.
func (r *RARArchive) PageName(index int) (string, error) {
	if index < 0 || index >= len(r.pages) {
		return "", fmt.Errorf("page index %d out of range [0, %d)", index, len(r.pages))
	}
	return path.Base(r.pages[index].Name), nil
}

// OpenPage opens an image stream for page index, supporting both non-solid and solid RAR entries.
func (r *RARArchive) OpenPage(_ context.Context, index int) (io.ReadCloser, string, string, error) {
	if index < 0 || index >= len(r.pages) {
		return nil, "", "", fmt.Errorf("page index %d out of range [0, %d)", index, len(r.pages))
	}
	target := r.pages[index]
	name := path.Base(target.Name)

	if !target.Solid {
		rc, err := target.Open()
		if err == nil {
			return rc, name, ContentTypeForFilename(name), nil
		}
		if !errors.Is(err, rardecode.ErrSolidOpen) {
			return nil, "", "", fmt.Errorf("open rar page %q: %w", target.Name, err)
		}
	}

	// Solid archives require sequential decoding from the start of the stream.
	rc, err := rardecode.OpenReader(r.filePath)
	if err != nil {
		return nil, "", "", fmt.Errorf("open solid rar %q: %w", r.filePath, err)
	}
	for {
		hdr, err := rc.Next()
		if err != nil {
			_ = rc.Close()
			return nil, "", "", fmt.Errorf("seek solid rar entry %q: %w", target.Name, err)
		}
		if hdr.Name == target.Name {
			return rc, name, ContentTypeForFilename(name), nil
		}
	}
}

// Close satisfies PageArchive.
func (r *RARArchive) Close() error {
	return nil
}
