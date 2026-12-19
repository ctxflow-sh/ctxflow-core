// Package jobclaim starts the background jobs from activity, without a cron. A request that reached the database
// claims, in table job_run, the jobs whose last start is older than their interval, and runs only the ones it claimed.
// An idle instance wakes nothing, not even the database. Correctness never depends on a job: what a job does late, or
// not at all, only delays the removal of data that is already hidden from every read.
package jobclaim

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Trigger claims the jobs of a runner that are due and runs them.
type Trigger struct {
	pool    *db.Pool
	runner  *jobs.Runner
	bg      *background.Group
	base    context.Context
	log     *slog.Logger
	enabled bool
	// claiming is set while a claim is in flight: a Kick during it is dropped, so one busy client does not open a
	// read-write transaction per request.
	claiming atomic.Bool
}

// NewTrigger returns a Trigger for the jobs registered on runner at the time of each Kick. base is the context of the
// process: a run started by a request outlives the request, runs under base and is tracked by bg so that shutdown can
// wait for it. A Trigger that is not enabled does nothing (an external scheduler runs `ctxflow sweep` instead).
func NewTrigger(base context.Context, pool *db.Pool, runner *jobs.Runner, bg *background.Group, log *slog.Logger, enabled bool) *Trigger {
	return &Trigger{pool: pool, runner: runner, bg: bg, base: txmode.Background(base), log: log, enabled: enabled}
}

// Kick claims the due jobs and runs each one claimed, off the response path. It returns at once. A Kick while a claim
// is in flight does nothing (single flight, no time throttle: the claim in flight sees the same due jobs). A failure is
// logged, not returned: what a job leaves undone is picked up by the next claimed run.
func (t *Trigger) Kick() {
	if !t.enabled || t.base.Err() != nil || !t.claiming.CompareAndSwap(false, true) {
		return
	}
	t.bg.Go(func() {
		claimed := t.claim()
		t.claiming.Store(false)
		for _, name := range claimed {
			t.bg.Go(func() {
				if _, err := t.runner.Run(t.base, name); err != nil {
					t.log.Error("claimed job failed", "job", name, "error", err.Error())
				}
			})
		}
	})
}

// claim sets the start of every due job to now and returns the names it claimed.
func (t *Trigger) claim() []string {
	var claimed []string
	err := db.WithoutTenant(t.base, t.pool, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (err error) {
		claimed, err = claimJobs(ctx, tx, t.runner.Schedule())
		return err
	})
	if err != nil {
		t.log.Error("job claim failed", "error", err.Error())
		return nil
	}
	return claimed
}

// RunAtStart runs the named jobs once, now, off the caller's path, without a claim: the work a process owes at start
// (the span rebuild after an upgrade) must not wait for the first request. A name that is not registered (a job the
// instance turned off) is skipped.
func (t *Trigger) RunAtStart(names ...string) {
	if !t.enabled || t.base.Err() != nil {
		return
	}
	registered := t.runner.Names()
	for _, name := range names {
		if !slices.Contains(registered, name) {
			continue
		}
		t.bg.Go(func() {
			if _, err := t.runner.Run(t.base, name); err != nil {
				t.log.Error("job at start failed", "job", name, "error", err.Error())
			}
		})
	}
}

// WarnMissingRows logs a warning for each job activity starts that has no row in `job_run`: the claim only updates rows,
// so such a job would never run. It reads once, at start; a failure is logged, not returned.
func (t *Trigger) WarnMissingRows(ctx context.Context) {
	if !t.enabled {
		return
	}
	var have []string
	err := db.WithoutTenant(ctx, t.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (err error) {
		have, err = listJobNames(ctx, tx)
		return err
	})
	if err != nil {
		t.log.Error("job_run check failed", "error", fmt.Errorf("list job rows: %w", err).Error())
		return
	}
	for _, j := range t.runner.Schedule() {
		if !slices.Contains(have, j.Name) {
			t.log.Warn("job has no job_run row, so activity never starts it", "job", j.Name)
		}
	}
}
