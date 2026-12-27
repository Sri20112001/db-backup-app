// Package cache holds the small in-process cache used for data that is read
// often and changes rarely (region list, policies, notification settings).
//
// Writers call Invalidate right after the database write and before they
// answer the request, so a client that refetches after saving sees its change.
// The TTL only bounds staleness for writes this process cannot see: a second
// server instance, or someone editing the database by hand.
package cache

import (
	"sync"
	"time"
)

// Cache maps keys to values that expire after a fixed TTL. Values are shared
// between callers and must be treated as read-only.
type Cache[K comparable, V any] struct {
	ttl   time.Duration
	mu    sync.Mutex
	items map[K]item[V]
	gen   uint64 // bumped by Invalidate, see Get
}

type item[V any] struct {
	value   V
	expires time.Time
}

func New[K comparable, V any](ttl time.Duration) *Cache[K, V] {
	return &Cache[K, V]{ttl: ttl, items: make(map[K]item[V])}
}

// Get returns the cached value for key, calling load on a miss. Errors are
// returned and never cached.
func (c *Cache[K, V]) Get(key K, load func() (V, error)) (V, error) {
	c.mu.Lock()
	if it, ok := c.items[key]; ok && time.Now().Before(it.expires) {
		c.mu.Unlock()
		return it.value, nil
	}
	gen := c.gen
	c.mu.Unlock()

	value, err := load()
	if err != nil {
		return value, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// A write that landed while load was reading may not be in value. Hand it
	// to this caller, but do not keep it.
	if gen == c.gen {
		c.items[key] = item[V]{value: value, expires: time.Now().Add(c.ttl)}
	}
	return value, nil
}

// Invalidate drops key so the next Get reads the database again.
func (c *Cache[K, V]) Invalidate(key K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.items, key)
	c.gen++
}
