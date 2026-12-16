// Copyright 2026 The Komabox Authors
// SPDX-License-Identifier: AGPL-3.0-or-later

package archive

import (
	"container/list"
	"sync"
)

type cacheEntry struct {
	key string
	arc PageArchive
}

// Cache holds recently opened PageArchive handles in an in-memory LRU cache.
type Cache struct {
	maxEntries int
	mu         sync.Mutex
	items      map[string]*list.Element
	lru        *list.List
}

// NewCache creates an archive LRU cache capped at maxEntries (defaults to 32).
func NewCache(maxEntries int) *Cache {
	if maxEntries <= 0 {
		maxEntries = 32
	}
	return &Cache{
		maxEntries: maxEntries,
		items:      make(map[string]*list.Element),
		lru:        list.New(),
	}
}

// Get retrieves a cached PageArchive by key and marks it most-recently-used.
func (c *Cache) Get(key string) (PageArchive, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.lru.MoveToFront(elem)
	return elem.Value.(cacheEntry).arc, true
}

// Put stores a PageArchive under key, evicting and closing the oldest entry when capacity is exceeded.
func (c *Cache) Put(key string, arc PageArchive) {
	if arc == nil || key == "" {
		return
	}
	c.mu.Lock()
	var evicted PageArchive
	if elem, ok := c.items[key]; ok {
		old := elem.Value.(cacheEntry).arc
		if old != arc {
			evicted = old
		}
		elem.Value = cacheEntry{key: key, arc: arc}
		c.lru.MoveToFront(elem)
	} else {
		elem := c.lru.PushFront(cacheEntry{key: key, arc: arc})
		c.items[key] = elem
		if c.lru.Len() > c.maxEntries {
			back := c.lru.Back()
			if back != nil {
				c.lru.Remove(back)
				ent := back.Value.(cacheEntry)
				delete(c.items, ent.key)
				evicted = ent.arc
			}
		}
	}
	c.mu.Unlock()

	if evicted != nil {
		_ = evicted.Close()
	}
}

// Delete removes and closes a cached archive entry if present.
func (c *Cache) Delete(key string) {
	c.mu.Lock()
	var evicted PageArchive
	if elem, ok := c.items[key]; ok {
		c.lru.Remove(elem)
		evicted = elem.Value.(cacheEntry).arc
		delete(c.items, key)
	}
	c.mu.Unlock()
	if evicted != nil {
		_ = evicted.Close()
	}
}

// DeleteFunc removes and closes every cached archive for which match returns true.
func (c *Cache) DeleteFunc(match func(key string, arc PageArchive) bool) int {
	if c == nil || match == nil {
		return 0
	}
	c.mu.Lock()
	var evicted []PageArchive
	for key, elem := range c.items {
		ent := elem.Value.(cacheEntry)
		if match(key, ent.arc) {
			c.lru.Remove(elem)
			delete(c.items, key)
			evicted = append(evicted, ent.arc)
		}
	}
	c.mu.Unlock()
	for _, arc := range evicted {
		_ = arc.Close()
	}
	return len(evicted)
}

// CloseAll closes and clears all cached archives.
func (c *Cache) CloseAll() {
	c.mu.Lock()
	var all []PageArchive
	for _, elem := range c.items {
		all = append(all, elem.Value.(cacheEntry).arc)
	}
	c.items = make(map[string]*list.Element)
	c.lru.Init()
	c.mu.Unlock()

	for _, arc := range all {
		_ = arc.Close()
	}
}
