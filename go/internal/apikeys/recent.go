package apikeys

import (
	"sync"
	"time"
)

// recent remembers, for recentTTL and up to recentMax of them, what the process sent to the database.
type recent struct {
	now func() time.Time

	mu sync.Mutex
	at map[string]time.Time
}

func newRecent(now func() time.Time) *recent {
	return &recent{now: now, at: map[string]time.Time{}}
}

// remember notes name as sent and reports whether it was not sent in the last recentTTL.
func (r *recent) remember(name string) bool {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if sentAt, ok := r.at[name]; ok && now.Sub(sentAt) < recentTTL {
		return false
	}
	if len(r.at) >= recentMax {
		var oldest string
		var oldestAt time.Time
		for n, at := range r.at {
			if now.Sub(at) >= recentTTL {
				delete(r.at, n)
			} else if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = n, at
			}
		}
		// Still full: drop the oldest entry so memory stays bounded.
		if len(r.at) >= recentMax && oldest != "" {
			delete(r.at, oldest)
		}
	}
	r.at[name] = now
	return true
}

// forget drops name, so that the next remember of it reports true.
func (r *recent) forget(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.at, name)
}
