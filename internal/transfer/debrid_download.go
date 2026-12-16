// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transfer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/debrid"
	"github.com/komabox/komabox/internal/store"
)

func (m *Manager) downloadSingleDebridFile(ctx context.Context, job *debridDownloadJob, idx int, f store.TorrentFileRecord, dst string) error {
	var cdnURL string
	policy := config.UncachedPolicyP2P
	if job.allowUncached {
		policy = config.UncachedPolicyDebrid
	}
	pollInterval := m.pollInterval
	if pollInterval <= 0 {
		pollInterval = defaultDebridPollInterval
	}

	deleteProbe := m.getConfig().DeleteUncachedProbe
	for attempt := 0; ; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		coalesceTTL := time.Duration(-1)
		if attempt == 0 && !job.allowUncached {
			// Reuse a fresh CanServeLocal probe result instead of issuing a duplicate remote lookup.
			coalesceTTL = 0
		}
		outcome := m.debrid.Resolve(ctx, debrid.ResolveRequest{
			Magnet:              job.magnet,
			InfoHash:            job.hash,
			FilePath:            f.Path,
			Policy:              policy,
			DeleteUncachedProbe: deleteProbe,
			CoalesceTTL:         coalesceTTL,
		})
		if outcome.Err != nil {
			return outcome.Err
		}
		if !outcome.Attempted {
			return debrid.ErrNotCached
		}
		res := outcome.Result
		if outcome.Provider != "" {
			job.mu.Lock()
			job.provider = outcome.Provider
			job.mu.Unlock()
		}
		if res.Ready && strings.TrimSpace(res.URL) != "" {
			cdnURL = res.URL
			job.mu.Lock()
			job.debridState = "downloading"
			job.debridProgress = 1
			job.mu.Unlock()
			break
		}
		if !job.allowUncached {
			return fmt.Errorf("debrid file not ready (%s)", res.State)
		}
		job.mu.Lock()
		job.debridState = res.State
		job.debridProgress = res.Progress
		job.mu.Unlock()

		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cdnURL, nil)
	if err != nil {
		return err
	}
	resp, err := m.downloadHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("debrid download HTTP %d", resp.StatusCode)
	}

	if resp.ContentLength > 0 {
		job.mu.Lock()
		if job.fileBytesTotal[idx] <= 0 {
			job.fileBytesTotal[idx] = resp.ContentLength
		}
		job.mu.Unlock()
	}

	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	buf := make([]byte, 64*1024)
	var written int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			nw, writeErr := out.Write(buf[:n])
			if writeErr != nil {
				_ = out.Close()
				_ = os.Remove(tmp)
				return writeErr
			}
			written += int64(nw)
			job.recordProgress(idx, written)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(tmp)
			return readErr
		}
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if resp.ContentLength > 0 && written != resp.ContentLength {
		_ = os.Remove(tmp)
		return fmt.Errorf("truncated debrid download: wrote %d of %d bytes", written, resp.ContentLength)
	}
	if f.Size > 0 && written != f.Size {
		_ = os.Remove(tmp)
		return fmt.Errorf("debrid download size mismatch: wrote %d bytes, expected %d", written, f.Size)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
