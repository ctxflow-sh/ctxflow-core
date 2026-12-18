package projection

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// Pause before the second try of the background rebuild; it doubles after each try up to maxPause.
const (
	firstPause = 30 * time.Second
	maxPause   = 5 * time.Minute
)

// PendingStatus is how many chains wait for a rebuild, up to a cap.
type PendingStatus struct {
	Pending int
	Capped  bool
}

// Pending counts the chains whose projection is not the one of this code, up to a cap.
func (s *Service) Pending(ctx context.Context) (PendingStatus, error) {
	chains, err := s.listChains(ctx, ProjectionTag, false, nil, nil, pendingCap+1)
	if err != nil {
		return PendingStatus{}, err
	}
	return PendingStatus{Pending: min(len(chains), pendingCap), Capped: len(chains) > pendingCap}, nil
}

// Background keeps the `span` rows of the chains a new version left behind up to date while the server runs, so an
// upgrade needs no command. When chains remain (another instance has them, a chain failed) it waits and tries again
// with a growing pause. It ends when nothing is pending or when its context ends.
type Background struct {
	svc *Service
	log *slog.Logger

	mu      sync.Mutex
	running bool
	wg      sync.WaitGroup
}

// NewBackground returns the background rebuild of svc.
func NewBackground(svc *Service, log *slog.Logger) *Background {
	return &Background{svc: svc, log: log}
}

// Kick starts the loop unless one is alive or ctx has ended. It never blocks and never fails; the loop stops when ctx
// ends.
func (b *Background) Kick(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running || ctx.Err() != nil {
		return
	}
	b.running = true
	b.wg.Go(func() {
		defer func() {
			b.mu.Lock()
			b.running = false
			b.mu.Unlock()
		}()
		b.loop(ctx)
	})
}

// Wait returns when the loop that is alive has ended.
func (b *Background) Wait() { b.wg.Wait() }

func (b *Background) loop(ctx context.Context) {
	wait := firstPause
	for ctx.Err() == nil && b.attempt(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, maxPause)
	}
}

// attempt is one try: false when nothing is left to do, true when chains are still pending or the run failed.
func (b *Background) attempt(ctx context.Context) bool {
	status, err := b.svc.Pending(context.WithoutCancel(ctx))
	if err != nil {
		if ctx.Err() == nil {
			b.log.Warn("span rebuild failed", "error", err.Error())
		}
		return ctx.Err() == nil
	}
	if status.Pending == 0 {
		return false
	}
	b.log.Info("span rebuild started", "chains", status.Pending, "capped", status.Capped)
	started := time.Now()
	summary, err := b.svc.Rebuild(ctx, RebuildOptions{BatchSize: DefaultBatchSize}, RebuildHooks{
		Error: func(line string) { b.log.Warn("span rebuild chain failed", "detail", line) },
	})
	if err != nil {
		if ctx.Err() == nil {
			b.log.Warn("span rebuild failed", "error", err.Error())
		}
		return ctx.Err() == nil
	}
	b.log.Info("span rebuild finished", "rebuilt", summary.Chains, "events", summary.Events, "failed", summary.Failed,
		"pending", summary.Pending, "ms", time.Since(started).Milliseconds(), "stopped", summary.Stopped)
	return summary.Pending > 0 && !summary.Stopped
}
