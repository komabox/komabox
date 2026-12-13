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
	"strings"
)

// maxNestedArchiveDepth bounds recursion into archives that contain archives.
const maxNestedArchiveDepth = 3

var errNoImagePages = errors.New("archive contains no readable image pages")

// ZIPArchive streams image pages from a ZIP/CBZ archive backed by any io.ReaderAt.
type ZIPArchive struct {
	reader *zip.Reader
	pages  []*zip.File
	closer io.Closer
}

// OpenZIPReaderAt opens a ZIP/CBZ archive from r of known byte size.
func OpenZIPReaderAt(r io.ReaderAt, size int64, closer io.Closer) (*ZIPArchive, error) {
	return openZIPReaderAt(r, size, "", closer, 0)
}

// openZIPReaderAt opens r as a page archive, descending into a nested stored
// ZIP/CBZ entry when r holds no image pages of its own (e.g. a debrid provider
// that bundles every chapter of a release into one server-side zip).
func openZIPReaderAt(r io.ReaderAt, size int64, preferName string, closer io.Closer, depth int) (*ZIPArchive, error) {
	if r == nil || size <= 0 {
		return nil, errors.New("invalid zip reader or size")
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("open zip central directory: %w", err)
	}
	pages := zipImagePages(zr)
	if len(pages) > 0 {
		return &ZIPArchive{
			reader: zr,
			pages:  pages,
			closer: closer,
		}, nil
	}
	if depth >= maxNestedArchiveDepth {
		return nil, errNoImagePages
	}
	entry := nestedArchiveEntry(zr, preferName)
	if entry == nil {
		return nil, errNoImagePages
	}
	if entry.Method != zip.Store {
		return nil, fmt.Errorf("nested archive %q is compressed; only stored archives can be streamed in place", entry.Name)
	}
	offset, err := entry.DataOffset()
	if err != nil {
		return nil, fmt.Errorf("locate nested archive %q: %w", entry.Name, err)
	}
	innerSize := int64(entry.UncompressedSize64)
	return openZIPReaderAt(io.NewSectionReader(r, offset, innerSize), innerSize, preferName, closer, depth+1)
}

func zipImagePages(zr *zip.Reader) []*zip.File {
	pages := make([]*zip.File, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !isUsableImageName(f.Name) {
			continue
		}
		pages = append(pages, f)
	}
	sortNaturally(pages, func(f *zip.File) string { return f.Name })
	return pages
}

// nestedArchiveEntry picks the nested ZIP/CBZ entry matching preferName, falling
// back to the only nested archive entry when preferName has no match.
func nestedArchiveEntry(zr *zip.Reader, preferName string) *zip.File {
	candidates := make([]*zip.File, 0, 1)
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !isNestedArchiveName(f.Name) {
			continue
		}
		candidates = append(candidates, f)
	}
	if len(candidates) == 0 {
		return nil
	}
	if want := archiveBaseName(preferName); want != "" {
		for _, f := range candidates {
			if archiveBaseName(f.Name) == want {
				return f
			}
		}
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	return nil
}

func isNestedArchiveName(p string) bool {
	norm := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if strings.HasPrefix(norm, "__MACOSX/") || strings.Contains(norm, "/__MACOSX/") {
		return false
	}
	base := path.Base(norm)
	if base == "" || base == "." || strings.HasPrefix(base, ".") {
		return false
	}
	switch path.Ext(strings.ToLower(base)) {
	case ".cbz", ".zip":
		return true
	default:
		return false
	}
}

func archiveBaseName(p string) string {
	base := strings.ToLower(path.Base(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")))
	if base == "." || base == "/" {
		return ""
	}
	return base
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
