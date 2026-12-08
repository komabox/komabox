// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
)

// ZIPArchive streams image pages from a ZIP/CBZ archive backed by any io.ReaderAt.
type ZIPArchive struct {
	reader *zip.Reader
	pages  []*zip.File
	closer io.Closer
}

// OpenZIPReaderAt opens a ZIP/CBZ archive from r of known byte size.
func OpenZIPReaderAt(r io.ReaderAt, size int64, closer io.Closer) (*ZIPArchive, error) {
	if r == nil || size <= 0 {
		return nil, errors.New("invalid zip reader or size")
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("open zip central directory: %w", err)
	}
	pages := make([]*zip.File, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !isUsableImageName(f.Name) {
			continue
		}
		pages = append(pages, f)
	}
	sortNaturally(pages, func(f *zip.File) string { return f.Name })
	if len(pages) == 0 {
		return nil, errors.New("archive contains no readable image pages")
	}
	return &ZIPArchive{
		reader: zr,
		pages:  pages,
		closer: closer,
	}, nil
}

// OpenLocalZIP opens a local .cbz or .zip file on disk.
func OpenLocalZIP(filePath string) (*ZIPArchive, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	arc, err := OpenZIPReaderAt(f, st.Size(), f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return arc, nil
}

// PageCount returns the number of image pages in the archive.
func (z *ZIPArchive) PageCount() int {
	return len(z.pages)
}

// PageName returns the base filename of page index.
func (z *ZIPArchive) PageName(index int) (string, error) {
	if index < 0 || index >= len(z.pages) {
		return "", fmt.Errorf("page index %d out of range [0, %d)", index, len(z.pages))
	}
	return path.Base(z.pages[index].Name), nil
}

// OpenPage opens an image page stream along with its filename and Content-Type.
func (z *ZIPArchive) OpenPage(_ context.Context, index int) (io.ReadCloser, string, string, error) {
	if index < 0 || index >= len(z.pages) {
		return nil, "", "", fmt.Errorf("page index %d out of range [0, %d)", index, len(z.pages))
	}
	f := z.pages[index]
	rc, err := f.Open()
	if err != nil {
		return nil, "", "", fmt.Errorf("open zip page %q: %w", f.Name, err)
	}
	name := path.Base(f.Name)
	var size int64
	if f.UncompressedSize64 <= math.MaxInt64 {
		size = int64(f.UncompressedSize64)
	}
	return WrapSized(rc, size), name, ContentTypeForFilename(name), nil
}

// Close releases the underlying ReaderAt closer if present.
func (z *ZIPArchive) Close() error {
	if z.closer != nil {
		return z.closer.Close()
	}
	return nil
}
