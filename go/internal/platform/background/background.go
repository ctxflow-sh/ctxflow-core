// Package background tracks goroutines that outlive the request that started them, so shutdown can wait for them
// with a bound.
package background

import (
	"context"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Group counts running background tasks. The zero value is ready to use.
type Group struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n drops to zero; nil while n is zero

	base   context.Context // ends with Cancel; made on first use
	cancel context.CancelFunc
}

func (g *Group) baseLocked() context.Context {
	if g.base == nil {
		g.base, g.cancel = context.WithCancel(context.Background())
	}
	return g.base
}

// Cancel ends the context of every task started with Detached. Shutdown calls it when its budget is spent.
func (g *Group) Cancel() {
	g.mu.Lock()
	g.baseLocked()
	g.mu.Unlock()
	g.cancel()
}

// Detached returns a context for a task: it keeps the values of parent but not its cancellation (the request that
// started the task may end first), ends after timeout, and ends when the group is cancelled. It is background work: the request limits of the database
// (txmode.Background) do not apply to it.
func (g *Group) Detached(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	g.mu.Lock()
	base := g.baseLocked()
	g.mu.Unlock()
	ctx, cancel := context.WithTimeout(txmode.Background(context.WithoutCancel(parent)), timeout)
	stop := context.AfterFunc(base, cancel)
	return ctx, func() { stop(); cancel() }
}

// Spawn runs a best-effort task that outlives the request of parent: Go with the context of Detached. It returns at
// once.
func (g *Group) Spawn(parent context.Context, timeout time.Duration, fn func(ctx context.Context)) {
	ctx, cancel := g.Detached(parent, timeout)
	g.Go(func() {
		defer cancel()
		fn(ctx)
	})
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
