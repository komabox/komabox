// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package debrid

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/config"
)

const (
	// DefaultResolveTimeout bounds a detached Debrid resolution when ResolveRequest.Timeout is zero.
	DefaultResolveTimeout = 20 * time.Second
	// DefaultResolveCacheTTL is the short coalescing cache TTL when ResolveRequest.CoalesceTTL is zero.
	DefaultResolveCacheTTL = 5 * time.Second
)

// ResolveRequest configures a coalesced, policy-aware Debrid file resolution.
type ResolveRequest struct {
	Magnet              string
	InfoHash            string
	FilePath            string
	Policy              string
	DeleteUncachedProbe bool
	Timeout             time.Duration
	// CoalesceTTL controls how long a successful outcome is reused after completion.
	// Zero uses DefaultResolveCacheTTL; negative values coalesce concurrent in-flight
	// callers only without retaining the completed outcome.
	CoalesceTTL time.Duration
}

// ResolveOutcome reports the outcome of a policy-aware Debrid resolution.
type ResolveOutcome struct {
	Result    ResolveResult
	Provider  string
	Attempted bool
	Err       error
}

type resolveCacheKey struct {
	infoHash      string
	filePath      string
	allowUncached bool
	keepProbe     bool
}

type resolveCacheEntry struct {
	done      chan struct{}
	outcome   ResolveOutcome
	expiresAt time.Time
}

type resolveCache struct {
	mu      sync.Mutex
	entries map[resolveCacheKey]*resolveCacheEntry
}

func (c *resolveCache) clear() {
	c.mu.Lock()
	c.entries = nil
	c.mu.Unlock()
}

func (c *resolveCache) resolve(
	ctx context.Context,
	nowFn func() time.Time,
	key resolveCacheKey,
	ttl time.Duration,
	fn func(context.Context) ResolveOutcome,
) ResolveOutcome {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[resolveCacheKey]*resolveCacheEntry)
	}
	now := nowFn()
	if entry, ok := c.entries[key]; ok {
		select {
		case <-entry.done:
			if ttl > 0 && now.Before(entry.expiresAt) {
				c.mu.Unlock()
				return entry.outcome
			}
			delete(c.entries, key)
		default:
			c.mu.Unlock()
			select {
			case <-entry.done:
				return entry.outcome
			case <-ctx.Done():
				return ResolveOutcome{Attempted: true, Err: ctx.Err()}
			}
		}
	}
	entry := &resolveCacheEntry{done: make(chan struct{})}
	c.entries[key] = entry
	pruneResolveEntries(c.entries, now, key)
	c.mu.Unlock()

	go func() {
		completed := false
		defer func() {
			if completed {
				return
			}
			_ = recover()
			c.mu.Lock()
			entry.outcome = ResolveOutcome{Attempted: true, Err: errors.New("debrid resolution aborted")}
			close(entry.done)
			if c.entries[key] == entry {
				delete(c.entries, key)
			}
			c.mu.Unlock()
		}()

		outcome := fn(context.WithoutCancel(ctx))

		c.mu.Lock()
		entry.outcome = outcome
		if outcome.Err == nil && ttl > 0 {
			entry.expiresAt = nowFn().Add(ttl)
		} else if c.entries[key] == entry {
			delete(c.entries, key)
		}
		close(entry.done)
		completed = true
		pruneResolveEntries(c.entries, nowFn(), key)
		c.mu.Unlock()
	}()

	select {
	case <-entry.done:
		return entry.outcome
	case <-ctx.Done():
		return ResolveOutcome{Attempted: true, Err: ctx.Err()}
	}
}

func pruneResolveEntries(entries map[resolveCacheKey]*resolveCacheEntry, now time.Time, keep resolveCacheKey) {
	for key, entry := range entries {
		if key == keep {
			continue
		}
		select {
		case <-entry.done:
			if !now.Before(entry.expiresAt) {
				delete(entries, key)
			}
		default:
		}
	}
}

// CanServeLocal reports whether an active Debrid provider can serve a local download under
// req.Policy. It reuses the canonical cached check and probe-resolve path without starting a job.
func (m *Manager) CanServeLocal(ctx context.Context, req ResolveRequest) bool {
	if m == nil || !m.Enabled() {
		return false
	}
	normHash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if normHash == "" {
		return false
	}
	policy := config.NormalizeUncachedPolicy(req.Policy)
	if policy == config.UncachedPolicyDebrid {
		return true
	}
	cachedMap, checkErr := m.CheckCached(ctx, []string{normHash})
	if checkErr == nil && cachedMap[normHash] {
		return true
	}
	if !m.HasProbeProvider() {
		return false
	}
	outcome := m.Resolve(ctx, ResolveRequest{
		Magnet:              req.Magnet,
		InfoHash:            normHash,
		FilePath:            req.FilePath,
		Policy:              policy,
		DeleteUncachedProbe: req.DeleteUncachedProbe,
		Timeout:             req.Timeout,
		CoalesceTTL:         req.CoalesceTTL,
	})
	if outcome.Err != nil {
		if !errors.Is(outcome.Err, ErrNotCached) {
			logger.WarnContext(ctx, "debrid probe failed before local transfer", "infoHash", normHash, "err", outcome.Err)
		}
		return false
	}
	return outcome.Attempted && outcome.Result.Ready
}

// Resolve performs a coalesced, policy-aware Debrid lookup and optional uncached queue.
// It checks cache availability, enforces probe-on-play retention rules, applies a detached
// resolve timeout so leader cancellation does not abort shared work, and records successful
// resolutions in debrid_downloads.
func (m *Manager) Resolve(ctx context.Context, req ResolveRequest) ResolveOutcome {
	if m == nil || !m.Enabled() {
		return ResolveOutcome{}
	}
	normHash := strings.ToLower(strings.TrimSpace(req.InfoHash))
	if normHash == "" {
		return ResolveOutcome{}
	}

	policy := config.NormalizeUncachedPolicy(req.Policy)
	allowUncached := policy == config.UncachedPolicyDebrid
	keepProbe := policy == config.UncachedPolicyP2P && !req.DeleteUncachedProbe

	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultResolveTimeout
	}
	ttl := req.CoalesceTTL
	if ttl == 0 {
		ttl = DefaultResolveCacheTTL
	} else if ttl < 0 {
		ttl = 0
	}

	key := resolveCacheKey{
		infoHash:      normHash,
		filePath:      req.FilePath,
		allowUncached: allowUncached,
		keepProbe:     keepProbe,
	}

	return m.resolveCache.resolve(ctx, m.nowFn, key, ttl, func(resolveCtx context.Context) ResolveOutcome {
		debridCtx, cancel := context.WithTimeout(resolveCtx, timeout)
		defer cancel()

		out := m.resolveOrQueueFile(debridCtx, req.Magnet, normHash, req.FilePath, allowUncached, keepProbe)
		if !out.attempted {
			return ResolveOutcome{}
		}
		providerName := out.result.Provider
		if providerName == "" {
			providerName = m.ProviderName()
		}
		if out.err == nil && m.store != nil {
			_ = m.store.RecordDebridDownload(context.WithoutCancel(debridCtx), normHash, m.nowFn())
		}
		return ResolveOutcome{
			Result:    out.result,
			Provider:  providerName,
			Attempted: true,
			Err:       out.err,
		}
	})
}
