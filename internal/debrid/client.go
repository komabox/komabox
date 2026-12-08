// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package debrid provides a provider-agnostic DebridClient interface, SQLite cache manager, and TorBox v1 implementation.
package debrid

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/store"
)

const debridCacheTTL = 15 * time.Minute

// CachedFile describes a file inside a Debrid-cached torrent.
type CachedFile struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// CachedTorrent describes a torrent confirmed cached on a Debrid provider.
type CachedTorrent struct {
	Hash  string       `json:"hash"`
	Name  string       `json:"name"`
	Size  int64        `json:"size"`
	Files []CachedFile `json:"files"`
}

// UserTorrent represents a torrent present in the user's Debrid account queue/library.
type UserTorrent struct {
	ID       int          `json:"id"`
	Hash     string       `json:"hash"`
	Name     string       `json:"name"`
	Size     int64        `json:"size"`
	Progress float64      `json:"progress"`
	State    string       `json:"state"`
	Ready    bool         `json:"ready"`
	Files    []CachedFile `json:"files"`
}

// ResolveResult describes either a ready direct download URL or active Debrid download progress.
type ResolveResult struct {
	Ready    bool    `json:"ready"`
	URL      string  `json:"url,omitempty"`
	Progress float64 `json:"progress"`
	State    string  `json:"state"`
}

// DebridClient defines the provider-agnostic Debrid operations.
type DebridClient interface {
	Name() string
	Enabled() bool
	CheckCached(ctx context.Context, hashes []string) (map[string]CachedTorrent, error)
	ListUserTorrents(ctx context.Context) ([]UserTorrent, error)
	ResolveOrQueueFile(ctx context.Context, magnet, infoHash, filePath string, allowUncached bool) (ResolveResult, error)
}

// Manager coordinates a DebridClient with SQLite caching and satisfies catalog.DebridChecker.
type Manager struct {
	mu     sync.RWMutex
	client DebridClient
	store  *store.Store
	nowFn  func() time.Time
}

// NewManager wraps a DebridClient with SQLite debrid_cache persistence.
func NewManager(client DebridClient, st *store.Store) *Manager {
	return &Manager{
		client: client,
		store:  st,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}
}

// SetClient hot-swaps the underlying DebridClient at runtime.
func (m *Manager) SetClient(client DebridClient) {
	m.mu.Lock()
	m.client = client
	m.mu.Unlock()
}

func (m *Manager) getClient() DebridClient {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.client
}

// Enabled reports whether a configured Debrid client is active.
func (m *Manager) Enabled() bool {
	if m == nil {
		return false
	}
	cl := m.getClient()
	return cl != nil && cl.Enabled()
}

// ProviderName returns the active Debrid provider name, or empty string if disabled.
func (m *Manager) ProviderName() string {
	cl := m.getClient()
	if cl == nil || !cl.Enabled() {
		return ""
	}
	return cl.Name()
}

// CheckCached implements catalog.DebridChecker using SQLite debrid_cache + upstream batch checks.
func (m *Manager) CheckCached(ctx context.Context, hashes []string) (map[string]bool, error) {
	out := make(map[string]bool)
	if !m.Enabled() || len(hashes) == 0 {
		return out, nil
	}

	normalized := make([]string, 0, len(hashes))
	seen := make(map[string]struct{}, len(hashes))
	for _, h := range hashes {
		nh := strings.ToLower(strings.TrimSpace(h))
		if nh == "" {
			continue
		}
		if _, ok := seen[nh]; !ok {
			seen[nh] = struct{}{}
			normalized = append(normalized, nh)
		}
	}
	if len(normalized) == 0 {
		return out, nil
	}

	now := m.nowFn()
	var missing []string
	if m.store != nil && !config.CacheBypassFromContext(ctx) {
		cachedMap, err := m.store.GetDebridCacheBatch(ctx, normalized, now)
		if err == nil {
			for _, h := range normalized {
				if rec, ok := cachedMap[h]; ok {
					out[h] = rec.Cached
				} else {
					missing = append(missing, h)
				}
			}
		} else {
			missing = normalized
		}
	} else {
		missing = normalized
	}

	if len(missing) == 0 {
		return out, nil
	}

	cl := m.getClient()
	if cl == nil || !cl.Enabled() {
		return out, nil
	}
	upstream, err := cl.CheckCached(ctx, missing)
	if err != nil {
		slog.Warn("debrid cache check failed", "provider", cl.Name(), "hashes", len(missing), "err", err)
		return out, err
	}

	expires := now.Add(debridCacheTTL).Unix()
	toSave := make([]store.DebridCacheRecord, 0, len(missing))
	for _, h := range missing {
		item, isCached := upstream[h]
		out[h] = isCached
		var filesJSON json.RawMessage
		if isCached && len(item.Files) > 0 {
			filesJSON, _ = json.Marshal(item.Files)
		}
		toSave = append(toSave, store.DebridCacheRecord{
			InfoHash:  h,
			Cached:    isCached,
			FilesJSON: filesJSON,
			ExpiresAt: expires,
		})
	}
	if m.store != nil {
		_ = m.store.UpsertDebridCache(ctx, toSave)
	}
	return out, nil
}

// ResolveOrQueueFile resolves a direct CDN URL or queues an uncached torrent if allowUncached is true.
func (m *Manager) ResolveOrQueueFile(ctx context.Context, magnet, infoHash, filePath string, allowUncached bool) (ResolveResult, error) {
	cl := m.getClient()
	if cl == nil || !cl.Enabled() {
		return ResolveResult{}, nil
	}
	return cl.ResolveOrQueueFile(ctx, magnet, infoHash, filePath, allowUncached)
}

// ListUserTorrents returns all user torrents from the Debrid provider.
func (m *Manager) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	cl := m.getClient()
	if cl == nil || !cl.Enabled() {
		return nil, nil
	}
	return cl.ListUserTorrents(ctx)
}
