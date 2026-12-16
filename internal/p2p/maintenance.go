// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package p2p

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/anacrolix/torrent"

	"github.com/komabox/komabox/internal/store"
)

const activeMaintenanceInterval = 30 * time.Second

// NotifyMaintenance wakes the event-driven seeding/maintenance loop.
func (m *Manager) NotifyMaintenance() {
	if m == nil || m.wakeCh == nil {
		return
	}
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

// RunMaintenance reacts to active P2P transfers and policy changes, scheduling
// checks only while torrents are downloading or subject to seeding limits.
// When idle (no active downloads or pending seeding limits), no timer runs.
func (m *Manager) RunMaintenance(ctx context.Context) {
	if m == nil {
		return
	}
	var timer *time.Timer
	stopTimer := func() {
		if timer == nil {
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer = nil
	}
	defer stopTimer()

	runOnce := func() {
		stopTimer()
		if delay, ok := m.syncActiveTorrents(ctx); ok {
			timer = time.NewTimer(delay)
		}
	}

	runOnce()
	for {
		var timerC <-chan time.Time
		if timer != nil {
			timerC = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wakeCh:
			runOnce()
		case <-timerC:
			timer = nil
			runOnce()
		}
	}
}

// syncAndEnforcePolicies updates active P2P metrics in SQLite, enforces seeding limits, and enforces storage quotas.
func (m *Manager) syncAndEnforcePolicies(ctx context.Context) {
	_, _ = m.syncActiveTorrents(ctx)
	if m.storage != nil {
		_ = m.storage.EnforceStorageLimit(ctx)
	}
}

// syncActiveTorrents reconciles loaded torrents with SQLite and seeding policies,
// writing only changed rows and returning the next scheduled check delay (if any).
func (m *Manager) syncActiveTorrents(ctx context.Context) (time.Duration, bool) {
	if m == nil || m.client == nil || m.store == nil {
		return 0, false
	}
	m.mu.Lock()
	maxRatio := m.cfg.P2PSeedRatio
	maxDur := m.cfg.P2PSeedMaxDuration
	m.mu.Unlock()

	now := time.Now().UTC()
	baseDir := m.torrentDir()

	var (
		nextDelay   time.Duration
		hasNext     bool
		storageGrew bool
	)
	scheduleAfter := func(d time.Duration) {
		if d < 100*time.Millisecond {
			d = 100 * time.Millisecond
		}
		if !hasNext || d < nextDelay {
			nextDelay = d
			hasNext = true
		}
	}

	for _, t := range m.client.Torrents() {
		hash := t.InfoHash().HexString()
		rec, _ := m.store.GetP2PTorrent(ctx, hash)
		pinned := false
		external := false
		source := ""
		provider := ""
		var selected []int
		var completedAt int64
		var storagePath string
		var prevBytesUp int64
		prevState := ""
		if rec != nil {
			pinned = rec.Pinned
			external = rec.External
			source = rec.Source
			provider = rec.Provider
			selected = rec.SelectedFiles
			completedAt = rec.CompletedAt
			storagePath = rec.StoragePath
			prevBytesUp = rec.BytesUploaded
			prevState = rec.State
		}
		if name := t.Name(); name != "" && (storagePath == "" || filepath.Clean(storagePath) == filepath.Clean(baseDir)) {
			storagePath = filepath.Join(baseDir, name)
		}

		stats := t.Stats()
		bytesDone := t.BytesCompleted()
		bytesUp := m.totalBytesUploaded(hash, prevBytesUp, stats.BytesWrittenData.Int64())

		state := prevState
		if prevState == "paused" {
			t.DisallowDataDownload()
			t.DisallowDataUpload()
		} else {
			state = "downloading"
			if selectedFilesComplete(t, selected) {
				if prevState == "completed" {
					t.DisallowDataUpload()
					state = "completed"
				} else {
					state = "seeding"
				}
				if completedAt == 0 {
					completedAt = now.Unix()
				}
			}
		}

		// Enforce unified seeding limits.
		if state == "seeding" {
			ratioExceeded := maxRatio > 0 && bytesDone > 0 && float64(bytesUp)/float64(bytesDone) >= maxRatio
			durExceeded := maxDur > 0 && completedAt > 0 && now.Unix()-completedAt >= int64(maxDur.Seconds())
			if ratioExceeded || durExceeded {
				t.DisallowDataUpload()
				if rec == nil || rec.State != "completed" {
					logger.InfoContext(ctx, "p2p seeding limit reached, upload paused", "infoHash", hash, "ratioExceeded", ratioExceeded, "durExceeded", durExceeded)
				}
				state = "completed"
			}
		}

		if (rec == nil && bytesDone > 0) ||
			(rec != nil && bytesDone > rec.BytesDone) ||
			(prevState == "downloading" && (state == "seeding" || state == "completed")) {
			storageGrew = true
		}

		changed := rec == nil ||
			rec.State != state ||
			rec.StoragePath != storagePath ||
			rec.BytesDone != bytesDone ||
			rec.BytesUploaded != bytesUp ||
			rec.CompletedAt != completedAt
		if changed {
			_ = m.store.UpsertP2PTorrent(ctx, store.P2PTorrentRecord{
				InfoHash:      hash,
				State:         state,
				Source:        source,
				Provider:      provider,
				StoragePath:   storagePath,
				External:      external,
				SelectedFiles: selected,
				BytesDone:     bytesDone,
				BytesUploaded: bytesUp,
				Pinned:        pinned,
				LastAccessed:  lastAccessedOrZero(rec),
				CompletedAt:   completedAt,
			})
		}

		switch state {
		case "downloading":
			scheduleAfter(activeMaintenanceInterval)
		case "seeding":
			if maxRatio > 0 {
				scheduleAfter(activeMaintenanceInterval)
			}
			if maxDur > 0 && completedAt > 0 {
				deadline := time.Unix(completedAt, 0).Add(maxDur)
				scheduleAfter(deadline.Sub(now))
			}
		}
	}

	if storageGrew {
		m.invalidateUsageCache()
		if m.storage != nil {
			_ = m.storage.EnforceStorageLimit(ctx)
		}
	}
	return nextDelay, hasNext
}

// triggerVerifyData deduplicates asynchronous piece verification per infoHash and binds it to
// the manager-scoped context so concurrent callers cannot spawn goroutine storms and Close cancels cleanly.
func (m *Manager) triggerVerifyData(t *torrent.Torrent, hash string) {
	if m == nil || t == nil {
		return
	}
	norm := strings.ToLower(strings.TrimSpace(hash))
	if norm == "" {
		norm = strings.ToLower(t.InfoHash().HexString())
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if m.verifying == nil {
		m.verifying = make(map[string]bool)
	}
	if m.verifying[norm] {
		m.mu.Unlock()
		return
	}
	bgCtx := m.bgCtx
	if bgCtx == nil {
		bgCtx = context.Background()
	}
	if bgCtx.Err() != nil {
		m.mu.Unlock()
		return
	}
	m.verifying[norm] = true
	m.bgWG.Add(1)
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.verifying, norm)
			m.mu.Unlock()
			m.bgWG.Done()
		}()
		select {
		case <-t.GotInfo():
		case <-t.Closed():
			return
		case <-bgCtx.Done():
			return
		}
		_ = t.VerifyDataContext(bgCtx)
	}()
}

// totalBytesUploaded computes monotonic cumulative uploaded bytes across process restarts by
// anchoring a per-torrent baseline from persisted SQLite metrics and adding session upload delta.
func (m *Manager) totalBytesUploaded(hash string, persisted, session int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.baseUploaded == nil {
		m.baseUploaded = make(map[string]int64)
	}
	base, ok := m.baseUploaded[hash]
	if !ok {
		base = persisted
		m.baseUploaded[hash] = base
	} else if persisted > base+session {
		base = persisted - session
		m.baseUploaded[hash] = base
	}
	return max(persisted, base+session)
}

func lastAccessedOrZero(rec *store.P2PTorrentRecord) int64 {
	if rec == nil {
		return 0
	}
	return rec.LastAccessed
}
