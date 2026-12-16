// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package stream

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/komabox/komabox/internal/debrid"
)

const defaultDebridResolveCacheTTL = 5 * time.Second

type debridResolveKey struct {
	infoHash      string
	filePath      string
	allowUncached bool
	keepProbe     bool
}

type debridResolveOutcome struct {
	res       debrid.ResolveResult
	provider  string
	attempted bool
	err       error
}

type debridResolveEntry struct {
	done      chan struct{}
	outcome   debridResolveOutcome
	expiresAt time.Time
}

type debridResolveCache struct {
	mu      sync.Mutex
	entries map[debridResolveKey]*debridResolveEntry
}

func (c *debridResolveCache) resolve(
	ctx context.Context,
	key debridResolveKey,
	ttl time.Duration,
	fn func(context.Context) debridResolveOutcome,
) debridResolveOutcome {
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[debridResolveKey]*debridResolveEntry)
	}
	now := time.Now()
	if entry, ok := c.entries[key]; ok {
		select {
		case <-entry.done:
			if now.Before(entry.expiresAt) {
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
				return debridResolveOutcome{attempted: true, err: ctx.Err()}
			}
		}
	}
	entry := &debridResolveEntry{done: make(chan struct{})}
	c.entries[key] = entry
	pruneDebridResolveEntries(c.entries, now, key)
	c.mu.Unlock()

	completed := false
	defer func() {
		if completed {
			return
		}
		c.mu.Lock()
		entry.outcome = debridResolveOutcome{attempted: true, err: errors.New("debrid resolution aborted")}
		close(entry.done)
		delete(c.entries, key)
		c.mu.Unlock()
	}()

	outcome := fn(context.WithoutCancel(ctx))

	c.mu.Lock()
	entry.outcome = outcome
	if outcome.err == nil {
		entry.expiresAt = time.Now().Add(ttl)
	} else {
		delete(c.entries, key)
	}
	close(entry.done)
	completed = true
	pruneDebridResolveEntries(c.entries, time.Now(), key)
	c.mu.Unlock()
	return outcome
}

func pruneDebridResolveEntries(entries map[debridResolveKey]*debridResolveEntry, now time.Time, keep debridResolveKey) {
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
