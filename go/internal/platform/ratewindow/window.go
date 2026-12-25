// Package ratewindow limits how often a key may act, in memory: about limit actions per sliding window. The estimate
// is over fixed windows aligned to the epoch:
//
//	estimated = previous * (1 - elapsed fraction of the current window) + current
//
// The counts are per process: with N replicas the limit is N times higher, and a restart resets them.
package ratewindow

import (
	"sync"
	"time"
)

// counts is what a key did in the window `index` and in the one before.
type counts struct {
	index             int64
	current, previous int
}

// ahead is true for counts more than one window after index: the clock jumped forward and came back.
func (c counts) ahead(index int64) bool { return c.index > index+1 }

// at moves the counts to the window index, which is not older than theirs.
func (c counts) at(index int64) counts {
	switch c.index {
	case index:
		return c
	case index - 1:
		return counts{index: index, previous: c.current}
	}
	return counts{index: index}
}

// Window counts the actions of each key. It is safe for concurrent use and holds at most capacity keys.
type Window[K comparable] struct {
	length          time.Duration
	limit, capacity int
	now             func() time.Time

	mu   sync.Mutex
	keys map[K]counts
	// swept is the last window in which the stale keys were dropped.
	swept int64
}

// New returns a Window that allows about limit actions per key in any window of the given length. It holds at most
// capacity keys (at least one); now is the clock.
func New[K comparable](length time.Duration, limit, capacity int, now func() time.Time) *Window[K] {
	return &Window[K]{length: length, limit: limit, capacity: capacity, now: now, keys: map[K]counts{}}
}

// Allow counts one action of key and reports true, or reports false, counting nothing, when the action would pass
// the maximum.
func (w *Window[K]) Allow(key K) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	now, length := w.now().UnixNano(), int64(w.length)
	index := now / length
	elapsed := float64(now-index*length) / float64(length)
	c, known := w.keys[key]
	if !known {
		w.makeRoom(index)
	}
	// Counts from far ahead say nothing about now: they are dropped, so the key is not held until the clock gets there.
	if !known || c.ahead(index) {
		c = counts{index: index}
	}
	// A clock that stepped back one window stays in the window the key has reached, at its start.
	if c.index > index {
		index, elapsed = c.index, 0
	}
	c = c.at(index)
	allowed := float64(c.previous)*(1-elapsed)+float64(c.current)+1 <= float64(w.limit)
	if allowed {
		c.current++
	}
	w.keys[key] = c
	return allowed
}

// makeRoom keeps room for one more key: when the table is full, the keys that no longer weigh are dropped (once per
// window), and if none could be, one key is dropped, which starts its count again.
func (w *Window[K]) makeRoom(index int64) {
	if len(w.keys) < w.capacity {
		return
	}
	if w.swept != index {
		w.swept = index
		for k, c := range w.keys {
			if c.index < index-1 || c.ahead(index) {
				delete(w.keys, k)
			}
		}
	}
	for k := range w.keys {
		if len(w.keys) < w.capacity {
			return
		}
		delete(w.keys, k)
	}
}
