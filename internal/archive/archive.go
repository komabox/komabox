// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package archive provides unified page streaming over CBZ/ZIP (local, HTTP Range, P2P), CBR/RAR, and loose image folders.
package archive

import (
	"context"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/eridil3/komabox/internal/nyaa"
)

// PageArchive abstracts ordered manga page access over any archive or folder source.
type PageArchive interface {
	PageCount() int
	PageName(index int) (string, error)
	OpenPage(ctx context.Context, index int) (io.ReadCloser, string, string, error)
	Close() error
}

// SizedReadCloser wraps an io.ReadCloser with its known byte length for HTTP Content-Length.
type SizedReadCloser struct {
	io.ReadCloser
	size int64
}

// WrapSized wraps rc with a known byte size when size > 0.
func WrapSized(rc io.ReadCloser, size int64) io.ReadCloser {
	if rc == nil || size <= 0 {
		return rc
	}
	return SizedReadCloser{ReadCloser: rc, size: size}
}

// Size returns the known byte length of the stream.
func (s SizedReadCloser) Size() int64 {
	return s.size
}

// ContentTypeForFilename returns the HTTP Content-Type for an image filename.
func ContentTypeForFilename(name string) string {
	switch strings.ToLower(path.Ext(strings.TrimSpace(name))) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".avif":
		return "image/avif"
	case ".bmp":
		return "image/bmp"
	default:
		return "application/octet-stream"
	}
}

func isUsableImageName(p string) bool {
	norm := strings.ReplaceAll(p, "\\", "/")
	if strings.HasPrefix(norm, "__MACOSX/") || strings.Contains(norm, "/__MACOSX/") {
		return false
	}
	base := path.Base(norm)
	if base == "" || base == "." || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "._") {
		return false
	}
	return nyaa.IsImagePath(base)
}

func sortNaturally[T any](items []T, nameFn func(T) string) {
	sort.Slice(items, func(i, j int) bool {
		return compareNatural(nameFn(items[i]), nameFn(items[j]))
	})
}

func compareNatural(a, b string) bool {
	la := strings.ToLower(a)
	lb := strings.ToLower(b)
	ia, ib := 0, 0
	for ia < len(la) && ib < len(lb) {
		ca, cb := rune(la[ia]), rune(lb[ib])
		if unicode.IsDigit(ca) && unicode.IsDigit(cb) {
			na, nextA := readNumber(la, ia)
			nb, nextB := readNumber(lb, ib)
			if na != nb {
				return na < nb
			}
			// Tie-break equal numeric values by string segment length (e.g. "01" before "1").
			if nextA-ia != nextB-ib {
				return nextA-ia > nextB-ib
			}
			ia, ib = nextA, nextB
			continue
		}
		if ca != cb {
			return ca < cb
		}
		ia++
		ib++
	}
	return len(la) < len(lb)
}

func readNumber(s string, start int) (int64, int) {
	end := start
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	n, err := strconv.ParseInt(s[start:end], 10, 64)
	if err != nil {
		return 0, end
	}
	return n, end
}
