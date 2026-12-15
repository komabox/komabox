// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func buildTestZIP(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

// rangeStubClient serves raw bytes over HTTP Range requests without binding a port.
func rangeStubClient(raw []byte) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodHead {
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(raw)),
					Header:        http.Header{"Accept-Ranges": []string{"bytes"}},
					Body:          io.NopCloser(bytes.NewReader(nil)),
				}, nil
			}
			rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
			parts := strings.SplitN(rng, "-", 2)
			if len(parts) != 2 {
				return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			}
			start, _ := strconv.Atoi(parts[0])
			end, _ := strconv.Atoi(parts[1])
			if end >= len(raw) {
				end = len(raw) - 1
			}
			slice := raw[start : end+1]
			return &http.Response{
				StatusCode:    http.StatusPartialContent,
				ContentLength: int64(len(slice)),
				Header: http.Header{
					"Content-Range": []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(raw))},
				},
				Body: io.NopCloser(bytes.NewReader(slice)),
			}, nil
		}),
	}
}

// buildStoredZIP builds a ZIP whose entries are stored (uncompressed), mirroring
// how debrid providers bundle whole chapter files into one server-side zip.
func buildStoredZIP(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatalf("create stored zip entry %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write stored zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close stored zip: %v", err)
	}
	return buf.Bytes()
}

func TestRemoteNestedZIPOpensRequestedChapter(t *testing.T) {
	chapterOne := buildTestZIP(t, map[string][]byte{
		"001.jpg": []byte("c001-page-1"),
	})
	chapterTwo := buildTestZIP(t, map[string][]byte{
		"001.jpg": []byte("c002-page-1"),
		"002.png": []byte("c002-page-2"),
	})
	bundle := buildStoredZIP(t, map[string][]byte{
		"Sample Series (2026) (Digital)/Sample Series c001 (2026) (Digital).cbz": chapterOne,
		"Sample Series (2026) (Digital)/Sample Series c002 (2026) (Digital).cbz": chapterTwo,
	})

	arc, err := OpenRemoteArchive(context.Background(), rangeStubClient(bundle), "https://cdn.example.test/bundle.zip", "Sample Series c002 (2026) (Digital).cbz")
	if err != nil {
		t.Fatalf("OpenRemoteArchive failed: %v", err)
	}
	defer arc.Close()

	if arc.PageCount() != 2 {
		t.Fatalf("expected 2 pages from nested chapter, got %d", arc.PageCount())
	}
	rc, name, ct, err := arc.OpenPage(context.Background(), 1)
	if err != nil {
		t.Fatalf("OpenPage(1) failed: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if name != "002.png" || ct != "image/png" || string(data) != "c002-page-2" {
		t.Fatalf("unexpected nested page: name=%q ct=%q body=%q", name, ct, data)
	}
}

func TestRemoteNestedZIPFallsBackToOnlyCandidate(t *testing.T) {
	chapter := buildTestZIP(t, map[string][]byte{
		"001.jpg": []byte("only-page"),
	})
	bundle := buildStoredZIP(t, map[string][]byte{
		"Bundle/Bundle.cbz": chapter,
	})

	arc, err := OpenRemoteArchive(context.Background(), rangeStubClient(bundle), "https://cdn.example.test/bundle.zip", "Some Other Chapter.cbz")
	if err != nil {
		t.Fatalf("OpenRemoteArchive failed: %v", err)
	}
	defer arc.Close()

	if arc.PageCount() != 1 {
		t.Fatalf("expected 1 page from the only nested chapter, got %d", arc.PageCount())
	}
}

func TestRemoteNestedZIPRejectsUnmatchedBundle(t *testing.T) {
	bundle := buildStoredZIP(t, map[string][]byte{
		"Bundle/Bundle c001.cbz": buildTestZIP(t, map[string][]byte{"001.jpg": []byte("one")}),
		"Bundle/Bundle c002.cbz": buildTestZIP(t, map[string][]byte{"001.jpg": []byte("two")}),
	})

	_, err := OpenRemoteArchive(context.Background(), rangeStubClient(bundle), "https://cdn.example.test/bundle.zip", "Bundle c009.cbz")
	if err == nil || !strings.Contains(err.Error(), "no readable image pages") {
		t.Fatalf("expected no-image-pages error for unmatched multi-chapter bundle, got %v", err)
	}
}

func TestRemoteNestedZIPRejectsCompressedEntry(t *testing.T) {
	bundle := buildTestZIP(t, map[string][]byte{
		"Bundle/Bundle c001.cbz": buildTestZIP(t, map[string][]byte{"001.jpg": []byte("one")}),
	})

	_, err := OpenRemoteArchive(context.Background(), rangeStubClient(bundle), "https://cdn.example.test/bundle.zip", "Bundle c001.cbz")
	if err == nil || !strings.Contains(err.Error(), "compressed") {
		t.Fatalf("expected compressed-entry error, got %v", err)
	}
}

func TestLocalZIPOpensNestedChapter(t *testing.T) {
	bundle := buildStoredZIP(t, map[string][]byte{
		"Bundle/Bundle c001.cbz": buildTestZIP(t, map[string][]byte{"001.jpg": []byte("local-nested")}),
	})
	p := filepath.Join(t.TempDir(), "bundle.zip")
	if err := os.WriteFile(p, bundle, 0o644); err != nil {
		t.Fatal(err)
	}

	arc, err := OpenLocalZIP(p)
	if err != nil {
		t.Fatalf("OpenLocalZIP failed: %v", err)
	}
	defer arc.Close()

	if arc.PageCount() != 1 {
		t.Fatalf("expected 1 page from nested chapter, got %d", arc.PageCount())
	}
	rc, _, _, err := arc.OpenPage(context.Background(), 0)
	if err != nil {
		t.Fatalf("OpenPage(0) failed: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != "local-nested" {
		t.Fatalf("unexpected nested local page body: %q", data)
	}
}

func TestLocalZIPNaturalSortAndIgnoreMacOSX(t *testing.T) {
	raw := buildTestZIP(t, map[string][]byte{
		"__MACOSX/._1.jpg":    []byte("junk"),
		"chapter/10.jpg":      []byte("page-10"),
		"chapter/2.jpg":       []byte("page-2"),
		"chapter/01.png":      []byte("page-1"),
		"chapter/credits.txt": []byte("ignored"),
	})

	p := filepath.Join(t.TempDir(), "sample.cbz")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	arc, err := OpenLocalZIP(p)
	if err != nil {
		t.Fatalf("OpenLocalZIP failed: %v", err)
	}
	defer arc.Close()

	if arc.PageCount() != 3 {
		t.Fatalf("expected 3 image pages, got %d", arc.PageCount())
	}
	expected := []struct {
		name string
		body string
		ct   string
	}{
		{"01.png", "page-1", "image/png"},
		{"2.jpg", "page-2", "image/jpeg"},
		{"10.jpg", "page-10", "image/jpeg"},
	}
	for i, want := range expected {
		rc, name, ct, err := arc.OpenPage(context.Background(), i)
		if err != nil {
			t.Fatalf("OpenPage(%d) failed: %v", i, err)
		}
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if name != want.name || string(data) != want.body || ct != want.ct {
			t.Fatalf("page %d = (%q, %q, %q), want (%q, %q, %q)", i, name, data, ct, want.name, want.body, want.ct)
		}
	}
}

func TestRemoteRangeZIP(t *testing.T) {
	raw := buildTestZIP(t, map[string][]byte{
		"001.jpg": bytes.Repeat([]byte("A"), 256),
		"002.png": bytes.Repeat([]byte("B"), 256),
	})

	var rangeRequests atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodHead {
				return &http.Response{
					StatusCode:    http.StatusOK,
					ContentLength: int64(len(raw)),
					Header:        http.Header{"Accept-Ranges": []string{"bytes"}},
					Body:          io.NopCloser(bytes.NewReader(nil)),
				}, nil
			}
			rangeRequests.Add(1)
			rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
			parts := strings.SplitN(rng, "-", 2)
			start, _ := strconv.Atoi(parts[0])
			end, _ := strconv.Atoi(parts[1])
			if end >= len(raw) {
				end = len(raw) - 1
			}
			slice := raw[start : end+1]
			return &http.Response{
				StatusCode:    http.StatusPartialContent,
				ContentLength: int64(len(slice)),
				Header: http.Header{
					"Content-Range": []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(raw))},
				},
				Body: io.NopCloser(bytes.NewReader(slice)),
			}, nil
		}),
	}

	arc, err := OpenRemoteZIP(context.Background(), client, "https://cdn.example.test/sample.cbz")
	if err != nil {
		t.Fatalf("OpenRemoteZIP failed: %v", err)
	}
	defer arc.Close()

	if arc.PageCount() != 2 {
		t.Fatalf("expected 2 pages, got %d", arc.PageCount())
	}
	rc, name, _, err := arc.OpenPage(context.Background(), 1)
	if err != nil {
		t.Fatalf("OpenPage(1) failed: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if name != "002.png" || !bytes.Equal(data, bytes.Repeat([]byte("B"), 256)) {
		t.Fatalf("unexpected remote page 1: name=%q len=%d", name, len(data))
	}
	// Entire archive fits in 1 block (1 MiB), so only 1 Range GET should have been made.
	if rangeRequests.Load() != 1 {
		t.Fatalf("expected 1 cached block fetch, got %d", rangeRequests.Load())
	}
}

func TestDirArchiveAndCache(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "10.webp"), []byte("w10"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "2.webp"), []byte("w2"), 0o644)

	arc, err := OpenDir(dir)
	if err != nil {
		t.Fatalf("OpenDir failed: %v", err)
	}

	cache := NewCache(1)
	cache.Put("dir1", arc)
	if got, ok := cache.Get("dir1"); !ok || got.PageCount() != 2 {
		t.Fatalf("expected cached dir archive, ok=%v", ok)
	}
	if name, _ := arc.PageName(0); name != "2.webp" {
		t.Fatalf("expected natural sort first page 2.webp, got %q", name)
	}
	cache.CloseAll()
}

func TestDownloadToFileWithLimit(t *testing.T) {
	dir := t.TempDir()

	// Rejects via Content-Length header before copying.
	headerClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: 1024,
				Body:          io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("x"), 1024))),
			}, nil
		}),
	}
	dest1 := filepath.Join(dir, "too-big-header.rar")
	if err := DownloadToFileWithLimit(context.Background(), headerClient, "https://cdn.example.test/a.rar", dest1, 128); err == nil {
		t.Fatalf("expected error when Content-Length exceeds limit")
	}
	if _, err := os.Stat(dest1); !os.IsNotExist(err) {
		t.Fatalf("expected dest1 not to exist after rejected download")
	}

	// Rejects streaming body exceeding limit even when Content-Length is unknown (-1) and cleans up .tmp.
	streamClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: -1,
				Body:          io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("y"), 512))),
			}, nil
		}),
	}
	dest2 := filepath.Join(dir, "too-big-stream.rar")
	if err := DownloadToFileWithLimit(context.Background(), streamClient, "https://cdn.example.test/b.rar", dest2, 128); err == nil {
		t.Fatalf("expected error when streamed body exceeds limit")
	}
	if _, err := os.Stat(dest2 + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("expected .tmp file to be cleaned up after oversized download")
	}

	// Accepts downloads within limit.
	okClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: 64,
				Body:          io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("z"), 64))),
			}, nil
		}),
	}
	dest3 := filepath.Join(dir, "ok.rar")
	if err := DownloadToFileWithLimit(context.Background(), okClient, "https://cdn.example.test/c.rar", dest3, 128); err != nil {
		t.Fatalf("expected download within limit to succeed, got %v", err)
	}
}

func TestDownloadToFileWithLimitProgress(t *testing.T) {
	dir := t.TempDir()
	payload := bytes.Repeat([]byte("p"), 96*1024)
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(payload)),
				Body:          io.NopCloser(bytes.NewReader(payload)),
			}, nil
		}),
	}
	dest := filepath.Join(dir, "progress.rar")
	var calls int
	var lastWritten, lastTotal int64
	err := DownloadToFileWithLimitProgress(context.Background(), client, "https://cdn.example.test/progress.rar", dest, int64(len(payload)), func(written, total int64) {
		calls++
		if written < lastWritten {
			t.Fatalf("progress went backwards: %d < %d", written, lastWritten)
		}
		if total != int64(len(payload)) {
			t.Fatalf("expected total %d, got %d", len(payload), total)
		}
		lastWritten = written
		lastTotal = total
	})
	if err != nil {
		t.Fatalf("expected download to succeed, got %v", err)
	}
	if calls == 0 {
		t.Fatal("expected progress callbacks")
	}
	if lastWritten != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("expected final progress %d/%d, got %d/%d", len(payload), len(payload), lastWritten, lastTotal)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("downloaded file contents differ")
	}
}

func TestValidateLocalArchiveRejectsMissingPageHeader(t *testing.T) {
	valid := buildStoredZIP(t, map[string][]byte{
		"001.png": []byte("first-page"),
		"002.png": []byte("second-page"),
	})
	validPath := filepath.Join(t.TempDir(), "valid.cbz")
	if err := os.WriteFile(validPath, valid, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLocalArchive(validPath); err != nil {
		t.Fatalf("expected valid archive to pass validation, got %v", err)
	}

	partial := append([]byte(nil), valid...)
	firstLocal := bytes.Index(partial, []byte("PK\x03\x04"))
	secondLocal := bytes.Index(partial[firstLocal+1:], []byte("PK\x03\x04"))
	centralDir := bytes.Index(partial, []byte("PK\x01\x02"))
	if firstLocal < 0 || secondLocal < 0 || centralDir <= 0 {
		t.Fatalf("expected sample zip layout")
	}
	secondLocal += firstLocal + 1
	clear(partial[secondLocal:centralDir])
	partialPath := filepath.Join(t.TempDir(), "partial.cbz")
	if err := os.WriteFile(partialPath, partial, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ValidateLocalArchive(partialPath); err == nil {
		t.Fatalf("expected partial archive to fail validation")
	}
}
