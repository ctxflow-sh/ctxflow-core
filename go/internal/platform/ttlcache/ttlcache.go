// Package ttlcache keeps values that are costly to read for a short time, in the memory of the process.
package ttlcache

import (
	"sync"
	"time"
)

// Cache holds values by key for a lifetime. Its keys must be a bounded set: an entry leaves only when it is replaced
// or dropped.
type Cache[V any] struct {
	lifetime time.Duration
	mu       sync.Mutex
	entries  map[string]entry[V]
}

type entry[V any] struct {
	value V
	until time.Time
}

// New returns an empty cache whose values live for lifetime.
func New[V any](lifetime time.Duration) *Cache[V] {
	return &Cache[V]{lifetime: lifetime, entries: map[string]entry[V]{}}
}

// Get is the value of key: the cached one (cached is true) or else what load reads, kept unless it failed. Concurrent
// misses may load more than once.
func (c *Cache[V]) Get(key string, load func() (V, error)) (value V, cached bool, err error) {
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && time.Now().Before(e.until) {
		return e.value, true, nil
	}
	if value, err = load(); err != nil {
		return value, false, err
	}
	c.mu.Lock()
	c.entries[key] = entry[V]{value: value, until: time.Now().Add(c.lifetime)}
	c.mu.Unlock()
	return value, false, nil
}

// Drop forgets the value of key.
func (c *Cache[V]) Drop(key string) {
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}
