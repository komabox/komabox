// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package debrid provides a provider-agnostic DebridClient interface, multi-provider SQLite cache manager, and Debrid provider implementations.
package debrid

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/config"
	"github.com/komabox/komabox/internal/logging"
	"github.com/komabox/komabox/internal/store"
)

var logger = logging.Module("debrid")

const (
	debridCacheTTL             = 15 * time.Minute
	probeNegativeCacheTTL      = 5 * time.Minute
	userTorrentsActiveFreshTTL = 5 * time.Second
	userTorrentsIdleFreshTTL   = 30 * time.Second
	userTorrentsStaleTTL       = 5 * time.Minute
)

// ErrNotCached is returned when a torrent is not cached on a provider and uncached queuing is disabled.
var ErrNotCached = errors.New("torrent not cached on debrid provider")

// CachedFile describes a file inside a Debrid-cached torrent.
type CachedFile struct {
	ID   string `json:"id"`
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

// UserTorrent represents a torrent present in a user's Debrid account queue/library.
type UserTorrent struct {
	Provider string       `json:"provider,omitempty"`
	ID       string       `json:"id"`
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
	Provider string  `json:"provider,omitempty"`
	Ready    bool    `json:"ready"`
	URL      string  `json:"url,omitempty"`
	Progress float64 `json:"progress"`
	State    string  `json:"state"`
}

// DebridClient defines the provider-agnostic Debrid operations.
type DebridClient interface {
	Name() string
	Enabled() bool
	SupportsCacheCheck() bool
	CheckCached(ctx context.Context, hashes []string) (map[string]CachedTorrent, error)
	ListUserTorrents(ctx context.Context) ([]UserTorrent, error)
	ResolveOrQueueFile(ctx context.Context, magnet, infoHash, filePath string, allowUncached bool) (ResolveResult, error)
}

type userTorrentsFlight struct {
	done  chan struct{}
	items []UserTorrent
	err   error
}

type userTorrentsCache struct {
	mu         sync.Mutex
	items      []UserTorrent
	fetchedAt  time.Time
	hasValue   bool
	refreshing bool
	inflight   *userTorrentsFlight
	bypassNext bool
	generation uint64
}

type freshUserTorrentsLister interface {
	ListUserTorrentsFresh(ctx context.Context) ([]UserTorrent, error)
}

type torrentDeleter interface {
	DeleteTorrent(ctx context.Context, torrentID string) error
}

// Manager coordinates one or more priority-ordered DebridClients with provider-scoped SQLite caching
// and satisfies catalog.DebridChecker.
type Manager struct {
	mu           sync.RWMutex
	clients      []DebridClient
	store        *store.Store
	nowFn        func() time.Time
	utCache      userTorrentsCache
	resolveCache resolveCache
}

// NewManager wraps a single DebridClient with SQLite debrid_cache persistence.
func NewManager(client DebridClient, st *store.Store) *Manager {
	var clients []DebridClient
	if client != nil {
		clients = []DebridClient{client}
	}
	return NewMultiManager(clients, st)
}

// NewMultiManager wraps an ordered slice of DebridClients with provider-scoped SQLite debrid_cache persistence.
func NewMultiManager(clients []DebridClient, st *store.Store) *Manager {
	m := &Manager{
		store: st,
		nowFn: func() time.Time { return time.Now().UTC() },
	}
	m.SetClients(clients)
	return m
}

// SetClients hot-swaps the priority-ordered list of DebridClients at runtime.
func (m *Manager) SetClients(clients []DebridClient) {
	filtered := make([]DebridClient, 0, len(clients))
	for _, cl := range clients {
		if cl != nil {
			filtered = append(filtered, cl)
		}
	}
	m.mu.Lock()
	m.clients = filtered
	m.mu.Unlock()
	m.invalidateUserTorrentsCache()
	m.resolveCache.clear()
}

func (m *Manager) invalidateUserTorrentsCache() {
	if m == nil {
		return
	}
	m.utCache.mu.Lock()
	m.utCache.items = nil
	m.utCache.fetchedAt = time.Time{}
	m.utCache.hasValue = false
	m.utCache.bypassNext = true
	m.utCache.generation++
	m.utCache.mu.Unlock()
}

// DeleteUserTorrent removes a torrent from the specified Debrid provider account,
// invalidates the user-torrents cache, and removes debrid_downloads tracking when infoHash is provided.
func (m *Manager) DeleteUserTorrent(ctx context.Context, provider, torrentID, infoHash string) error {
	if m == nil {
		return errors.New("debrid manager unavailable")
	}
	prov := strings.ToLower(strings.TrimSpace(provider))
	id := strings.TrimSpace(torrentID)
	if id == "" {
		return errors.New("torrent id is required")
	}
	clients := m.enabledClients()
	if len(clients) == 0 {
		return errors.New("no debrid provider configured")
	}
	var target DebridClient
	for _, cl := range clients {
		if prov == "" || strings.EqualFold(cl.Name(), prov) {
			target = cl
			break
		}
	}
	if target == nil {
		return errors.New("debrid provider not configured or disabled: " + prov)
	}
	deleter, ok := target.(torrentDeleter)
	if !ok {
		return errors.New("debrid provider does not support torrent deletion: " + target.Name())
	}
	if err := deleter.DeleteTorrent(ctx, id); err != nil {
		return err
	}
	m.invalidateUserTorrentsCache()
	if h := strings.ToLower(strings.TrimSpace(infoHash)); h != "" && m.store != nil {
		_ = m.store.DeleteDebridDownload(ctx, h)
	}
	return nil
}

func (m *Manager) enabledClients() []DebridClient {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DebridClient, 0, len(m.clients))
	for _, cl := range m.clients {
		if cl != nil && cl.Enabled() {
			out = append(out, cl)
		}
	}
	return out
}

// Enabled reports whether at least one configured Debrid client is active.
func (m *Manager) Enabled() bool {
	return len(m.enabledClients()) > 0
}

// ProviderName returns the highest-priority active Debrid provider name, or empty string if disabled.
func (m *Manager) ProviderName() string {
	clients := m.enabledClients()
	if len(clients) == 0 {
		return ""
	}
	return clients[0].Name()
}

// ProviderNames returns all active Debrid provider names in priority order.
func (m *Manager) ProviderNames() []string {
	clients := m.enabledClients()
	if len(clients) == 0 {
		return nil
	}
	names := make([]string, 0, len(clients))
	for _, cl := range clients {
		names = append(names, cl.Name())
	}
	return names
}

// HasCacheCheckProvider reports whether at least one active provider supports bulk cache checks.
func (m *Manager) HasCacheCheckProvider() bool {
	for _, cl := range m.enabledClients() {
		if cl.SupportsCacheCheck() {
			return true
		}
	}
	return false
}

// HasProbeProvider reports whether at least one active provider uses on-demand probe-on-play.
func (m *Manager) HasProbeProvider() bool {
	for _, cl := range m.enabledClients() {
		if !cl.SupportsCacheCheck() {
			return true
		}
	}
	return false
}

// CheckCached implements catalog.DebridChecker across all active providers using provider-scoped SQLite cache.
func (m *Manager) CheckCached(ctx context.Context, hashes []string) (map[string]bool, error) {
	out := make(map[string]bool)
	clients := m.enabledClients()
	if len(clients) == 0 || len(hashes) == 0 {
		return out, nil
	}

	normalized := normalizeHashes(hashes)
	if len(normalized) == 0 {
		return out, nil
	}

	var firstErr error
	anySucceeded := false
	for _, cl := range clients {
		providerRes, err := m.checkCachedForClient(ctx, cl, normalized)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		anySucceeded = true
		for h, cached := range providerRes {
			if cached {
				out[h] = true
			} else if _, exists := out[h]; !exists {
				out[h] = false
			}
		}
	}
	if !anySucceeded && firstErr != nil {
		return out, firstErr
	}
	return out, nil
}

func (m *Manager) checkCachedForClient(ctx context.Context, cl DebridClient, normalized []string) (map[string]bool, error) {
	out := make(map[string]bool, len(normalized))
	providerKey := strings.ToLower(strings.TrimSpace(cl.Name()))
	now := m.nowFn()

	var missing []string
	if m.store != nil && !config.CacheBypassFromContext(ctx) {
		cachedMap, err := m.store.GetDebridCacheBatch(ctx, providerKey, normalized, now)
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
	if !cl.SupportsCacheCheck() {
		return out, nil
	}

	upstream, err := cl.CheckCached(ctx, missing)
	if err != nil {
		logger.WarnContext(ctx, "cache check failed", "provider", cl.Name(), "hashes", len(missing), "err", err)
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
			Provider:  providerKey,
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

func (m *Manager) getProbeCache(ctx context.Context, providerKey, normHash string) (cached bool, found bool) {
	if m.store == nil || normHash == "" || config.CacheBypassFromContext(ctx) {
		return false, false
	}
	cachedMap, err := m.store.GetDebridCacheBatch(ctx, providerKey, []string{normHash}, m.nowFn())
	if err != nil {
		return false, false
	}
	rec, ok := cachedMap[normHash]
	if !ok {
		return false, false
	}
	return rec.Cached, true
}

func (m *Manager) saveProbeCache(ctx context.Context, providerKey, normHash string, cached bool, ttl time.Duration) {
	if m.store == nil || normHash == "" {
		return
	}
	_ = m.store.UpsertDebridCache(ctx, []store.DebridCacheRecord{{
		Provider:  providerKey,
		InfoHash:  normHash,
		Cached:    cached,
		ExpiresAt: m.nowFn().Add(ttl).Unix(),
	}})
}

// ResolveOrQueueFile resolves a direct CDN URL from the highest-priority provider that has the torrent cached,
// or queues an uncached torrent on the highest-priority provider if allowUncached is true.
func (m *Manager) ResolveOrQueueFile(ctx context.Context, magnet, infoHash, filePath string, allowUncached bool) (ResolveResult, error) {
	out := m.resolveOrQueueFile(ctx, magnet, infoHash, filePath, allowUncached, false)
	return out.result, out.err
}

type resolveFileOutcome struct {
	result    ResolveResult
	err       error
	attempted bool
}

// resolveOrQueueFile runs the provider priority pipeline once per file: cached/probe providers
// first, then uncached queuing when allowed. The attempted flag preserves Resolve's
// "no eligible provider was contacted" outcome for cache-check-only managers.
func (m *Manager) resolveOrQueueFile(ctx context.Context, magnet, infoHash, filePath string, allowUncached, keepProbe bool) resolveFileOutcome {
	clients := m.enabledClients()
	if len(clients) == 0 {
		return resolveFileOutcome{}
	}

	normHash := strings.ToLower(strings.TrimSpace(infoHash))
	var lastErr error
	var queuedProbeRes *ResolveResult

	// The manager is eligible to attempt a resolve when uncached queuing is allowed or
	// a probe-on-play provider is active; cache-check-only managers set this below only
	// when a cache check reports cached.
	attempted := allowUncached
	for _, cl := range clients {
		if !cl.SupportsCacheCheck() {
			attempted = true
			break
		}
	}

	// Pass 1: try cached / probe-on-play providers in priority order without queuing uncached
	// (unless keepProbe is set on ctx for on-demand probe providers).
	for _, cl := range clients {
		providerKey := strings.ToLower(strings.TrimSpace(cl.Name()))
		if cl.SupportsCacheCheck() {
			cachedMap, err := m.checkCachedForClient(ctx, cl, []string{normHash})
			if err != nil || !cachedMap[normHash] {
				continue
			}
			attempted = true
			res, err := cl.ResolveOrQueueFile(ctx, magnet, infoHash, filePath, false)
			if err != nil {
				if !errors.Is(err, ErrNotCached) {
					logger.WarnContext(ctx, "cached resolve failed, trying next provider", "provider", cl.Name(), "infoHash", normHash, "err", err)
					lastErr = err
				}
				continue
			}
			if res.Provider == "" {
				res.Provider = cl.Name()
			}
			m.invalidateUserTorrentsCache()
			return resolveFileOutcome{result: res, attempted: attempted}
		}

		// Probe-on-play provider (e.g. Real-Debrid, AllDebrid, Debrid-Link).
		if cached, found := m.getProbeCache(ctx, providerKey, normHash); found && !cached {
			continue
		}
		res, err := cl.ResolveOrQueueFile(ctx, magnet, infoHash, filePath, keepProbe)
		if err == nil {
			if res.Provider == "" {
				res.Provider = cl.Name()
			}
			if res.Ready {
				m.saveProbeCache(ctx, providerKey, normHash, true, debridCacheTTL)
				m.invalidateUserTorrentsCache()
				return resolveFileOutcome{result: res, attempted: attempted}
			}
			if keepProbe && !allowUncached {
				m.saveProbeCache(ctx, providerKey, normHash, false, probeNegativeCacheTTL)
				m.invalidateUserTorrentsCache()
				if queuedProbeRes == nil {
					r := res
					queuedProbeRes = &r
				}
				continue
			}
			m.invalidateUserTorrentsCache()
			return resolveFileOutcome{result: res, attempted: attempted}
		}
		if errors.Is(err, ErrNotCached) {
			m.saveProbeCache(ctx, providerKey, normHash, false, probeNegativeCacheTTL)
			continue
		}
		logger.WarnContext(ctx, "probe resolve failed, trying next provider", "provider", cl.Name(), "infoHash", normHash, "err", err)
		lastErr = err
	}

	// Pass 2: if uncached queuing is allowed, try providers in priority order.
	if allowUncached {
		for _, cl := range clients {
			res, err := cl.ResolveOrQueueFile(ctx, magnet, infoHash, filePath, true)
			if err == nil {
				if res.Provider == "" {
					res.Provider = cl.Name()
				}
				if res.Ready && !cl.SupportsCacheCheck() {
					m.saveProbeCache(ctx, strings.ToLower(strings.TrimSpace(cl.Name())), normHash, true, debridCacheTTL)
				}
				m.invalidateUserTorrentsCache()
				return resolveFileOutcome{result: res, attempted: attempted}
			}
			logger.WarnContext(ctx, "uncached queue failed, trying next provider", "provider", cl.Name(), "infoHash", normHash, "err", err)
			lastErr = err
		}
	}

	if queuedProbeRes != nil {
		return resolveFileOutcome{result: *queuedProbeRes, attempted: attempted}
	}
	if lastErr != nil {
		return resolveFileOutcome{err: lastErr, attempted: attempted}
	}
	return resolveFileOutcome{err: ErrNotCached, attempted: attempted}
}

// ListUserTorrents aggregates user torrents from all active Debrid providers in priority order,
// using a short-lived stale-while-revalidate cache to avoid blocking frequent dashboard polls on
// remote provider latency.
func (m *Manager) ListUserTorrents(ctx context.Context) ([]UserTorrent, error) {
	clients := m.enabledClients()
	if len(clients) == 0 {
		return nil, nil
	}

	m.utCache.mu.Lock()
	now := m.nowFn()
	if m.utCache.hasValue {
		age := now.Sub(m.utCache.fetchedAt)
		freshTTL := userTorrentsIdleFreshTTL
		if hasActiveUserTorrent(m.utCache.items) {
			freshTTL = userTorrentsActiveFreshTTL
		}
		if age < freshTTL {
			out := cloneUserTorrents(m.utCache.items)
			m.utCache.mu.Unlock()
			return out, nil
		}
		if age < userTorrentsStaleTTL {
			out := cloneUserTorrents(m.utCache.items)
			if !m.utCache.refreshing {
				m.utCache.refreshing = true
				gen := m.utCache.generation
				go m.refreshUserTorrentsBackground(gen)
			}
			m.utCache.mu.Unlock()
			return out, nil
		}
	}

	if flight := m.utCache.inflight; flight != nil {
		m.utCache.mu.Unlock()
		select {
		case <-flight.done:
			if flight.err != nil {
				return nil, flight.err
			}
			return cloneUserTorrents(flight.items), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	flight := &userTorrentsFlight{done: make(chan struct{})}
	m.utCache.inflight = flight
	startGen := m.utCache.generation
	bypassRemote := m.utCache.bypassNext
	m.utCache.bypassNext = false
	m.utCache.mu.Unlock()

	go func() {
		var (
			items []UserTorrent
			err   error
		)
		completed := false
		defer func() {
			if !completed {
				if r := recover(); r != nil {
					err = errors.New("debrid user torrent refresh panicked")
				} else {
					err = errors.New("debrid user torrent refresh aborted")
				}
			}
			flight.items = items
			flight.err = err
			m.utCache.mu.Lock()
			if err == nil && m.utCache.generation == startGen {
				m.utCache.items = items
				m.utCache.fetchedAt = m.nowFn()
				m.utCache.hasValue = true
			}
			if m.utCache.inflight == flight {
				m.utCache.inflight = nil
			}
			close(flight.done)
			m.utCache.mu.Unlock()
		}()

		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), DefaultResolveTimeout)
		defer cancel()
		items, err = m.fetchUserTorrentsFromClients(fetchCtx, clients, bypassRemote)
		completed = true
	}()

	select {
	case <-flight.done:
		if flight.err != nil {
			return nil, flight.err
		}
		return cloneUserTorrents(flight.items), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ListUserTorrentsFresh bypasses the in-memory cache and queries all active Debrid providers directly,
// updating the cache on success.
func (m *Manager) ListUserTorrentsFresh(ctx context.Context) ([]UserTorrent, error) {
	clients := m.enabledClients()
	if len(clients) == 0 {
		return nil, nil
	}
	m.utCache.mu.Lock()
	startGen := m.utCache.generation
	m.utCache.mu.Unlock()

	items, err := m.fetchUserTorrentsFromClients(ctx, clients, true)
	if err != nil {
		return nil, err
	}
	m.utCache.mu.Lock()
	if m.utCache.generation == startGen {
		m.utCache.items = items
		m.utCache.fetchedAt = m.nowFn()
		m.utCache.hasValue = true
		m.utCache.bypassNext = false
	}
	m.utCache.mu.Unlock()
	return cloneUserTorrents(items), nil
}

func (m *Manager) refreshUserTorrentsBackground(startGen uint64) {
	defer func() {
		if recover() != nil {
			m.utCache.mu.Lock()
			m.utCache.refreshing = false
			m.utCache.mu.Unlock()
		}
	}()
	bgCtx, cancel := context.WithTimeout(context.Background(), DefaultResolveTimeout)
	defer cancel()
	clients := m.enabledClients()
	var (
		items []UserTorrent
		err   error
	)
	if len(clients) > 0 {
		items, err = m.fetchUserTorrentsFromClients(bgCtx, clients, false)
	}
	m.utCache.mu.Lock()
	m.utCache.refreshing = false
	if err == nil && len(clients) > 0 && m.utCache.generation == startGen {
		m.utCache.items = items
		m.utCache.fetchedAt = m.nowFn()
		m.utCache.hasValue = true
	}
	m.utCache.mu.Unlock()
}

func listClientUserTorrents(ctx context.Context, c DebridClient, bypassRemote bool) ([]UserTorrent, error) {
	if bypassRemote {
		if fl, ok := c.(freshUserTorrentsLister); ok {
			return fl.ListUserTorrentsFresh(ctx)
		}
	}
	return c.ListUserTorrents(ctx)
}

func (m *Manager) fetchUserTorrentsFromClients(ctx context.Context, clients []DebridClient, bypassRemote bool) ([]UserTorrent, error) {
	if len(clients) == 1 {
		items, err := listClientUserTorrents(ctx, clients[0], bypassRemote)
		if err != nil {
			logger.WarnContext(ctx, "list user torrents failed", "provider", clients[0].Name(), "err", err)
			return nil, err
		}
		for i := range items {
			if items[i].Provider == "" {
				items[i].Provider = clients[0].Name()
			}
		}
		return items, nil
	}

	type clientResult struct {
		items []UserTorrent
		err   error
	}
	results := make([]clientResult, len(clients))
	var wg sync.WaitGroup
	for idx, cl := range clients {
		wg.Add(1)
		go func(i int, c DebridClient) {
			defer wg.Done()
			items, err := listClientUserTorrents(ctx, c, bypassRemote)
			if err != nil {
				logger.WarnContext(ctx, "list user torrents failed", "provider", c.Name(), "err", err)
				results[i].err = err
				return
			}
			for j := range items {
				if items[j].Provider == "" {
					items[j].Provider = c.Name()
				}
			}
			results[i].items = items
		}(idx, cl)
	}
	wg.Wait()

	var all []UserTorrent
	var firstErr error
	anySucceeded := false
	for _, r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		anySucceeded = true
		all = append(all, r.items...)
	}
	if !anySucceeded && firstErr != nil {
		return nil, firstErr
	}
	return all, nil
}

func hasActiveUserTorrent(items []UserTorrent) bool {
	for _, item := range items {
		if !item.Ready && item.Progress < 1 {
			return true
		}
	}
	return false
}

func cloneUserTorrents(items []UserTorrent) []UserTorrent {
	if items == nil {
		return nil
	}
	return append([]UserTorrent(nil), items...)
}

func normalizeHashes(hashes []string) []string {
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
	return normalized
}
