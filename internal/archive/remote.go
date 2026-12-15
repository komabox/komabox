// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultRangeBlockSize = 1 << 20 // 1 MiB
	defaultRangeMaxBlocks = 16      // 16 MiB
)

type inflightBlock struct {
	done chan struct{}
	data []byte
	err  error
}

type cachedBlock struct {
	idx  int64
	data []byte
}

// RangeReaderAt implements io.ReaderAt over HTTP Range requests with block-level LRU caching and in-flight dedup.
type RangeReaderAt struct {
	ctx       context.Context
	http      *http.Client
	url       string
	size      int64
	blockSize int64
	maxBlocks int

	mu       sync.Mutex
	blocks   map[int64]*list.Element
	lru      *list.List
	inflight map[int64]*inflightBlock
}

// NewRangeReaderAt probes remote resource size via HEAD (or Range probe fallback) and prepares a block-cached ReaderAt.
func NewRangeReaderAt(ctx context.Context, httpClient *http.Client, targetURL string) (*RangeReaderAt, int64, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	size, err := probeContentLength(ctx, httpClient, targetURL)
	if err != nil {
		return nil, 0, err
	}
	return &RangeReaderAt{
		ctx:       ctx,
		http:      httpClient,
		url:       targetURL,
		size:      size,
		blockSize: defaultRangeBlockSize,
		maxBlocks: defaultRangeMaxBlocks,
		blocks:    make(map[int64]*list.Element),
		lru:       list.New(),
		inflight:  make(map[int64]*inflightBlock),
	}, size, nil
}

// OpenRemoteZIP opens a remote .cbz/.zip over HTTP Range requests.
func OpenRemoteZIP(ctx context.Context, httpClient *http.Client, targetURL string) (*ZIPArchive, error) {
	ra, size, err := NewRangeReaderAt(ctx, httpClient, targetURL)
	if err != nil {
		return nil, err
	}
	return OpenZIPReaderAt(ra, size, nil)
}

// OpenRemoteArchive opens a remote .cbz/.zip over HTTP Range requests, descending
// into the nested chapter archive matching preferName when the outer archive holds
// no image pages of its own.
func OpenRemoteArchive(ctx context.Context, httpClient *http.Client, targetURL, preferName string) (PageArchive, error) {
	ra, size, err := NewRangeReaderAt(ctx, httpClient, targetURL)
	if err != nil {
		return nil, err
	}
	return openZIPReaderAt(ra, size, preferName, nil, 0)
}

const defaultMaxDownloadBytes int64 = 2 << 30 // 2 GiB safety ceiling

// DownloadToFile streams a remote archive URL to dstPath atomically via a temporary sibling file,
// bounded by defaultMaxDownloadBytes.
func DownloadToFile(ctx context.Context, httpClient *http.Client, targetURL, dstPath string) error {
	return DownloadToFileWithLimit(ctx, httpClient, targetURL, dstPath, defaultMaxDownloadBytes)
}

// DownloadToFileWithLimit streams a remote archive URL to dstPath atomically via a temporary
// sibling file, rejecting downloads that exceed maxBytes (defaults to 2 GiB when maxBytes <= 0).
func DownloadToFileWithLimit(ctx context.Context, httpClient *http.Client, targetURL, dstPath string, maxBytes int64) error {
	return DownloadToFileWithLimitProgress(ctx, httpClient, targetURL, dstPath, maxBytes, nil)
}

// DownloadToFileWithLimitProgress is DownloadToFileWithLimit with optional byte progress callbacks.
// total is the response Content-Length, or -1 when unknown.
func DownloadToFileWithLimitProgress(ctx context.Context, httpClient *http.Client, targetURL, dstPath string, maxBytes int64, onProgress func(written, total int64)) error {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxDownloadBytes
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download failed with status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return fmt.Errorf("remote archive size %d exceeds cache limit %d bytes", resp.ContentLength, maxBytes)
	}

	tmpPath := dstPath + ".tmp"
	f, err := os.Create(tmpPath)
	if err != nil {
		return err
	}
	dst := io.Writer(f)
	if onProgress != nil {
		onProgress(0, resp.ContentLength)
		dst = &progressWriter{w: f, total: resp.ContentLength, onProgress: onProgress}
	}
	written, err := io.Copy(dst, io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if written > maxBytes {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("remote archive exceeded cache limit of %d bytes", maxBytes)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, dstPath)
}

type progressWriter struct {
	w          io.Writer
	written    int64
	total      int64
	onProgress func(written, total int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.written += int64(n)
		p.onProgress(p.written, p.total)
	}
	return n, err
}

// ReadAt reads len(p) bytes starting at offset off using block-aligned HTTP Range requests.
func (r *RangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("negative offset")
	}
	if off >= r.size {
		return 0, io.EOF
	}

	total := 0
	for total < len(p) && off < r.size {
		blockIdx := off / r.blockSize
		inBlockOff := off % r.blockSize

		block, err := r.getBlock(blockIdx)
		if err != nil {
			return total, err
		}
		if inBlockOff >= int64(len(block)) {
			return total, io.EOF
		}

		n := copy(p[total:], block[inBlockOff:])
		total += n
		off += int64(n)
	}
	if total < len(p) {
		return total, io.EOF
	}
	return total, nil
}

func (r *RangeReaderAt) getBlock(idx int64) ([]byte, error) {
	r.mu.Lock()
	if elem, ok := r.blocks[idx]; ok {
		r.lru.MoveToFront(elem)
		data := elem.Value.(cachedBlock).data
		r.mu.Unlock()
		return data, nil
	}
	if call, ok := r.inflight[idx]; ok {
		r.mu.Unlock()
		<-call.done
		return call.data, call.err
	}
	call := &inflightBlock{done: make(chan struct{})}
	r.inflight[idx] = call
	r.mu.Unlock()

	data, err := r.fetchBlock(idx)

	r.mu.Lock()
	delete(r.inflight, idx)
	call.data = data
	call.err = err
	if err == nil {
		if elem, ok := r.blocks[idx]; ok {
			r.lru.MoveToFront(elem)
		} else {
			elem := r.lru.PushFront(cachedBlock{idx: idx, data: data})
			r.blocks[idx] = elem
			for r.lru.Len() > r.maxBlocks {
				oldest := r.lru.Back()
				if oldest == nil {
					break
				}
				r.lru.Remove(oldest)
				delete(r.blocks, oldest.Value.(cachedBlock).idx)
			}
		}
	}
	r.mu.Unlock()
	close(call.done)

	return data, err
}

func (r *RangeReaderAt) fetchBlock(idx int64) ([]byte, error) {
	start := idx * r.blockSize
	end := start + r.blockSize - 1
	if end >= r.size {
		end = r.size - 1
	}

	reqCtx := r.ctx
	if reqCtx == nil {
		reqCtx = context.Background()
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, r.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))

	resp, err := r.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected range status %d", resp.StatusCode)
	}
	expected := end - start + 1
	data, err := io.ReadAll(io.LimitReader(resp.Body, expected))
	if err != nil {
		return nil, err
	}
	return data, nil
}

func probeContentLength(ctx context.Context, client *http.Client, targetURL string) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, targetURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && resp.ContentLength > 0 {
			return resp.ContentLength, nil
		}
	}

	// Fall back to a 1-byte Range GET to read Content-Range total size.
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Range", "bytes=0-0")
	resp, err = client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)

	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if idx := strings.LastIndex(cr, "/"); idx != -1 {
			if total, parseErr := strconv.ParseInt(strings.TrimSpace(cr[idx+1:]), 10, 64); parseErr == nil && total > 0 {
				return total, nil
			}
		}
	}
	if resp.ContentLength > 0 && resp.StatusCode == http.StatusOK {
		return resp.ContentLength, nil
	}
	return 0, errors.New("remote server did not return archive size")
}
