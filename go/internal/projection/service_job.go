package projection

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
)

// JobName is the name of the background rebuild in the job runner (and of `ctxflow sweep <name>`).
const JobName = "span:rebuild"

// jobInterval is the time between two runs of the job: a run that finds nothing pending is one cheap query. A chain
// another process holds, or one that failed, is tried again at the next run.
const jobInterval = time.Minute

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

// RegisterJob adds the background rebuild to the runner: it keeps the `span` rows of the chains a new version left
// behind up to date while the server runs, so an upgrade needs no command. The runner's lock keeps two processes from
// rebuilding at once; the run ends at the end of ctx, after the current batch.
func (s *Service) RegisterJob(runner *jobs.Runner) error {
	return runner.Register(jobs.Job{Name: JobName, Interval: jobInterval, Run: s.runJob})
}

// runJob is one run: nothing when nothing is pending, else a rebuild of the pending chains.
func (s *Service) runJob(ctx context.Context) error {
	status, err := s.Pending(ctx)
	if err != nil {
		return fmt.Errorf("projection: count pending chains: %w", err)
	}
	if status.Pending == 0 {
		return nil
	}
	s.log.Info("span rebuild started", "chains", status.Pending, "capped", status.Capped)
	started := time.Now()
	summary, err := s.Rebuild(ctx, RebuildOptions{BatchSize: DefaultBatchSize}, RebuildHooks{
		Error: func(line string) { s.log.Warn("span rebuild chain failed", "detail", line) },
	})
	if err != nil {
		return err
	}
	s.log.Info("span rebuild finished", "rebuilt", summary.Chains, "events", summary.Events, "failed", summary.Failed,
		"pending", summary.Pending, "ms", time.Since(started).Milliseconds(), "stopped", summary.Stopped)
	return nil
}

// Kicker starts the rebuild at once, in the background, when the instance status finds chains pending (work no run is
// doing, for example after an older instance kept appending). A kick while one runs is dropped: the run lists the
// chains again.
type Kicker struct {
	base context.Context
	bg   *background.Group
	run  func(ctx context.Context) error
	log  *slog.Logger

	mu      sync.Mutex
	running bool
}

// NewKicker returns a Kicker that calls run (the runner's Run of JobName) in the background, tracked by bg; the run
// ends with base.
func NewKicker(base context.Context, bg *background.Group, run func(ctx context.Context) error, log *slog.Logger) *Kicker {
	return &Kicker{base: base, bg: bg, run: run, log: log}
}

// Kick starts a run unless one is alive or the base context has ended. It never blocks.
func (k *Kicker) Kick() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.running || k.base.Err() != nil {
		return
	}
	k.running = true
	k.bg.Go(func() {
		defer func() {
			k.mu.Lock()
			k.running = false
			k.mu.Unlock()
		}()
		// A failure is logged by the runner.
		_ = k.run(k.base)
	})
}
