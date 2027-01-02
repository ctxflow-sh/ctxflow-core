package purge

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/timekey"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Service holds the use cases of the deletion module.
type Service struct {
	pool  *db.Pool
	trail audit.Source
	log   *slog.Logger
	kick  *kicker
	// before is work that runs first in every sweep run.
	before func(context.Context) (json.RawMessage, error)
}

// SweepJob is the name of the job that runs the sweep.
const SweepJob = "purge:sweep"

// sweepInterval is the least time between two runs started by activity.
const sweepInterval = time.Hour

// NewService returns a Service that works on pool and registers the sweep as a job of runner. base is the context of
// the process: a purge that "delete now" starts in the background runs under it, not under the request, and is tracked
// by bg so shutdown can wait for it. The kick and the periodic run go through runner, so they never overlap.
func NewService(base context.Context, pool *db.Pool, runner *jobs.Runner, bg *background.Group, trail audit.Source, log *slog.Logger) (*Service, error) {
	s := &Service{pool: pool, trail: trail, log: log}
	err := runner.Register(jobs.Job{
		Name: SweepJob, Interval: sweepInterval,
		Report: s.sweepReport,
	})
	if err != nil {
		return nil, err
	}
	s.kick = &kicker{base: base, bg: bg, sweep: func(ctx context.Context) {
		// A failure is logged by the runner.
		_, _ = runner.Run(ctx, SweepJob)
	}}
	return s, nil
}

// BeforeSweep sets what the purge sweep runs first, in the same locked run: the end-user erasure (first, because it is
// short and the purge may use up the budget). Its report is the "erasures" field of the sweep's report. Call it before
// the first job run (before the first request, or before `sweep` runs the job).
func (s *Service) BeforeSweep(fn func(context.Context) (json.RawMessage, error)) { s.before = fn }

// sweepReport is the sweep job: the work before it, then the purge. The report is `{"erasures": ..., "due": ...}`.
func (s *Service) sweepReport(ctx context.Context) (json.RawMessage, error) {
	erasures := json.RawMessage(`null`)
	if s.before != nil {
		var err error
		if erasures, err = s.before(ctx); err != nil {
			return nil, err
		}
	}
	res, err := s.sweep(ctx)
	if err != nil {
		return nil, err
	}
	return jobs.Report(struct {
		Erasures json.RawMessage `json:"erasures"`
		SweepResult
	}{erasures, res}, nil)
}

// MarkDeleted marks the target deleted and returns when it becomes purgeable. The tenant is the caller's. A target that
// is missing or already deleted is a 404. Deleting a project marks every environment under it, so each one is purged on
// its own schedule and nothing of them is readable meanwhile.
func (s *Service) MarkDeleted(ctx context.Context, scope Scope, t Target, requestedBy string) (out MarkedDeleted, err error) {
	err = audit.InTenant(ctx, s.trail, s.pool, t.TenantID, audit.ActorFromRef(requestedBy), db.Options{}, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
		// The name is read before the mark hides the target.
		name, err := targetName(ctx, tx, scope, t)
		if err != nil {
			return err
		}
		marked, found, err := readMark(ctx, tx, scope, t, requestedBy)
		if err != nil {
			return err
		}
		if !found {
			return notFound(scope)
		}
		out = marked
		return rec.Record(ctx, tx, eventOf(deleted, scope, t, name))
	})
	return out, err
}

// Restore undoes a delete in its grace period (the mark, the revoked keys, a "cancelled" audit row). 404 when it is
// not pending, 409 when the purge started or the parent is deleted. The caller checks the role.
func (s *Service) Restore(ctx context.Context, scope Scope, t Target, cancelledBy string) error {
	return s.onPending(ctx, t, cancelledBy, pendingStep{scope, restored, readCancel, assertRestored})
}

// pendingStep is what a caller does to a pending deletion: move changes it and answers a status that check judges.
type pendingStep struct {
	scope Scope
	kind  deletion
	move  func(context.Context, db.TenantTx, Scope, Target, string) (string, error)
	check func(Scope, string) error
}

// onPending takes a step on a pending deletion and records it.
func (s *Service) onPending(ctx context.Context, t Target, by string, step pendingStep) error {
	return audit.InTenant(ctx, s.trail, s.pool, t.TenantID, audit.ActorFromRef(by), db.Options{}, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
		// The name is read before the step can hide the target.
		name, err := pendingName(ctx, tx, step.scope, t)
		if err != nil {
			return err
		}
		status, err := step.move(ctx, tx, step.scope, t, by)
		if err != nil {
			return err
		}
		if err := step.check(step.scope, status); err != nil {
			return err
		}
		return rec.Record(ctx, tx, eventOf(step.kind, step.scope, t, name))
	})
}

// PurgeNow is "delete now": it marks a pending deletion to be purged without waiting for the grace period and starts
// the sweep. It cannot be undone: a restore answers 409 afterwards. 404 when it is not pending, 409 when the parent is
// deleted too. The caller checks the role.
func (s *Service) PurgeNow(ctx context.Context, scope Scope, t Target, expeditedBy string) error {
	if err := s.onPending(ctx, t, expeditedBy, pendingStep{scope, purgeSoon, readExpedite, assertExpedited}); err != nil {
		return err
	}
	s.kick.start()
	return nil
}

// ListPending lists the environments of a project, or the projects of the tenant, in their grace period: what Restore
// can bring back, and what is already being purged.
func (s *Service) ListPending(ctx context.Context, scope Scope, tenantID, projectID string) (out []Pending, err error) {
	err = db.WithTenant(ctx, s.pool, tenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		out, err = listPending(ctx, tx, scope, tenantID, projectID)
		return err
	})
	return out, err
}

// PendingImpact is what "delete now" takes for a target pending deletion: counts only.
func (s *Service) PendingImpact(ctx context.Context, scope Scope, t Target) (out Impact, err error) {
	err = db.WithTenant(ctx, s.pool, t.TenantID, db.Options{ProjectID: t.ProjectID, Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		out, err = readPendingImpact(ctx, tx, scope, t, "")
		return err
	})
	return out, err
}

// DeleteImpact is what deleting a live target takes, read in one consistent snapshot. A caller limited to one project
// reaches only that project.
func (s *Service) DeleteImpact(ctx context.Context, c tenant.Context, scope Scope, t Target) (out Impact, err error) {
	o := db.Options{ProjectID: t.ProjectID, LimitProjectID: c.ProjectID, Snapshot: true}
	err = db.WithTenant(ctx, s.pool, t.TenantID, o, func(ctx context.Context, tx db.TenantTx) error {
		out, err = deleteImpact(ctx, tx, scope, t)
		return err
	})
	return out, err
}

// WhenIdle returns when no kicked sweep is running or queued (for the test build).
func (s *Service) WhenIdle(ctx context.Context) error {
	return s.kick.whenIdle(ctx)
}

// Sweep limits.
const (
	// batchRows is the rows one step deletes at most.
	batchRows = 1000
	// maxSteps is the steps one run takes at most: a big backlog goes on at the next runs.
	maxSteps = 200
	// dueLimit is the items listed per run.
	dueLimit = 100
)

// SweepResult is what one sweep run did.
type SweepResult struct {
	Due      int   `json:"due"`
	Steps    int   `json:"steps"`
	Rows     int64 `json:"rows"`
	Finished int   `json:"finished"`
	Failed   int   `json:"failed"`
}

// sweep is the physical purge of what was deleted more than the grace period ago. The database lists what is due and
// does each step itself, through SECURITY DEFINER functions of the purger role, so there is no cross-tenant read of the
// app role. A step deletes at most batchRows rows in one transaction, so a big environment takes many short ones. The run
// starts at an item that rotates every minute, so a cut run never starves the rest.
func (s *Service) sweep(ctx context.Context) (SweepResult, error) {
	var items []due
	err := db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (err error) {
		items, err = readDue(ctx, tx, dueLimit)
		return err
	})
	res := SweepResult{Due: len(items)}
	if err != nil {
		return res, err
	}
	for _, d := range slicesx.Rotate(items, timekey.Minute(time.Now())) {
		s.purgeOne(ctx, d, &res)
		if ctx.Err() != nil || res.Steps >= maxSteps {
			break
		}
	}
	return res, nil
}

// purgeOne steps one target until it is gone or the run is out of steps; a failure is logged and counted.
func (s *Service) purgeOne(ctx context.Context, d due, res *SweepResult) {
	for res.Steps < maxSteps && ctx.Err() == nil {
		res.Steps++
		var rows int64
		var finished bool
		err := db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (err error) {
			rows, finished, err = runStep(ctx, tx, d, batchRows)
			return err
		})
		if err != nil {
			res.Failed++
			s.log.Error("purge sweep step failed", "scope", d.scope, "tenantId", d.tenantID, "projectId", d.projectID,
				"environmentId", d.environmentID, "error", err.Error())
			return
		}
		res.Rows += rows
		if finished {
			res.Finished++
			return
		}
	}
}

// kicker runs a sweep in the background after a "delete now": a second kick while one runs queues one more sweep, never
// more than one. Each kick sweeps twice, because a run in progress may have listed what was due before the mark.
type kicker struct {
	base  context.Context
	bg    *background.Group
	sweep func(context.Context)

	mu      sync.Mutex
	running bool
	again   bool
	done    chan struct{}
}

func (k *kicker) start() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.running {
		k.again = true
		return
	}
	k.running = true
	k.again = false
	k.done = make(chan struct{})
	done := k.done
	k.bg.Go(func() { k.run(done) })
}

func (k *kicker) run(done chan struct{}) {
	for {
		k.sweep(k.base)
		k.sweep(k.base)
		k.mu.Lock()
		if !k.again || k.base.Err() != nil {
			k.running = false
			k.mu.Unlock()
			close(done)
			return
		}
		k.again = false
		k.mu.Unlock()
	}
}

func (k *kicker) whenIdle(ctx context.Context) error {
	for {
		k.mu.Lock()
		running, done := k.running, k.done
		k.mu.Unlock()
		if !running {
			return nil
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
