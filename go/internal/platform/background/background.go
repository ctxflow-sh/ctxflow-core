// Package background tracks goroutines that outlive the request that started them, so shutdown can wait for them
// with a bound. It is the Go counterpart of a tracked waitUntil.
package background

import (
	"context"
	"sync"
)

// Group counts running background tasks. The zero value is ready to use.
type Group struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n drops to zero; nil while n is zero
}

// Go runs fn in a new goroutine that Wait accounts for.
func (g *Group) Go(fn func()) {
	g.mu.Lock()
	if g.n == 0 {
		g.idle = make(chan struct{})
	}
	g.n++
	g.mu.Unlock()
	go func() {
		defer g.done()
		fn()
	}()
}

func (g *Group) done() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n--
	if g.n == 0 {
		close(g.idle)
	}
}

// Wait returns nil when no task is running, or ctx's error when ctx ends first. Tasks started while it waits are
// waited for too.
func (g *Group) Wait(ctx context.Context) error {
	for {
		g.mu.Lock()
		idle := g.idle
		running := g.n > 0
		g.mu.Unlock()
		if !running {
			return nil
		}
		select {
		case <-idle:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
