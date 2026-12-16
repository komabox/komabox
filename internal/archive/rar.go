// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"sync"

	"github.com/nwaples/rardecode/v2"
)

// solidRARSem bounds concurrent full-stream solid RAR decodes to prevent CPU saturation.
var solidRARSem = make(chan struct{}, 2)

type semReadCloser struct {
	io.ReadCloser
	once    sync.Once
	release func()
}

func (s *semReadCloser) Close() error {
	err := s.ReadCloser.Close()
	s.once.Do(s.release)
	return err
}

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
func (r *RARArchive) OpenPage(ctx context.Context, index int) (io.ReadCloser, string, string, error) {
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

	// Solid archives require sequential decoding from the start of the stream; bound concurrency.
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case solidRARSem <- struct{}{}:
	case <-ctx.Done():
		return nil, "", "", ctx.Err()
	}
	release := func() { <-solidRARSem }

	rc, err := rardecode.OpenReader(r.filePath)
	if err != nil {
		release()
		return nil, "", "", errors.New("open solid rar failed")
	}
	for {
		hdr, err := rc.Next()
		if err != nil {
			_ = rc.Close()
			release()
			return nil, "", "", fmt.Errorf("seek solid rar entry %q: %w", target.Name, err)
		}
		if hdr.Name == target.Name {
			return &semReadCloser{ReadCloser: rc, release: release}, name, ContentTypeForFilename(name), nil
		}
	}
}

// FilePath returns the on-disk path of the RAR archive.
func (r *RARArchive) FilePath() string {
	return r.filePath
}

// Close satisfies PageArchive.
func (r *RARArchive) Close() error {
	return nil
}
