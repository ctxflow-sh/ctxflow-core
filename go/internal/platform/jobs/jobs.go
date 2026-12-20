// Package jobs holds the named background jobs of the process and runs them, without a cron. Activity starts them (see
// package jobclaim), a kick or `ctxflow sweep` starts one by hand; an on-demand job is started only by those.
//
// A job is a function that does physical clean-up (the purge sweep). Correctness never depends on it: what a job does
// late or not at all only delays the removal of data that is already hidden. Each run takes a database-wide lock named
// after the job, so any number of replicas, claimed runs, kicks and `ctxflow sweep` commands never run the same job at
// once. The lock is a transaction-level advisory lock held by an idle transaction on a dedicated connection, outside the app pool, for the whole run
// (safe behind a transaction-mode pooler). When the process dies, the transaction ends and the lock goes.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// ErrUnknown is returned for a job name that was never registered.
var ErrUnknown = errors.New("unknown job")

// Locker takes a named lock across processes without waiting.
type Locker interface {
	TryLock(ctx context.Context, key string) (release func(), ok bool, err error)
}

// Job is a named job. Interval is the least time between two runs that activity starts. A job with OnDemand set has no
// interval and activity never starts it: the process (at start, on a status check) or `ctxflow sweep` runs it by name.
type Job struct {
	Name     string
	Interval time.Duration
	OnDemand bool
	// Run does the work. A job that has something to report sets Report instead.
	Run func(ctx context.Context) error
	// Report is Run that also returns what the run did (counts), for the test build; the runner logs nothing of it.
	Report func(ctx context.Context) (json.RawMessage, error)
}

// Outcome says what a call to Run did.
type Outcome int

const (
	// Ran means the job ran to its end.
	Ran Outcome = iota
	// Skipped means another process holds the job's lock, so this one did nothing.
	Skipped
)

// lockPrefix names the advisory locks of the jobs.
const lockPrefix = "ctxflow:job:"

type entry struct {
	job Job
	// sem keeps the job from running twice in this process: a run holds its one slot.
	sem chan struct{}
}

// Runner holds the registered jobs and runs them.
type Runner struct {
	locker Locker
	log    *slog.Logger
	jobs   []*entry
}

// New returns an empty Runner.
func New(locker Locker, log *slog.Logger) *Runner {
	return &Runner{locker: locker, log: log}
}

// Register adds a job. Register every job before the first run (activity or `sweep`).
func (r *Runner) Register(j Job) error {
	if j.Name == "" || (j.Interval <= 0) == !j.OnDemand || (j.Run == nil) == (j.Report == nil) {
		return fmt.Errorf("job %q needs a name, an interval (none when on demand) and one function", j.Name)
	}
	for _, e := range r.jobs {
		if e.job.Name == j.Name {
			return fmt.Errorf("job %q is already registered", j.Name)
		}
	}
	r.jobs = append(r.jobs, &entry{job: j, sem: make(chan struct{}, 1)})
	return nil
}

// Schedule lists the registered jobs that activity starts (not the on-demand ones) with their intervals, in registration
// order.
func (r *Runner) Schedule() []Job {
	out := make([]Job, 0, len(r.jobs))
	for _, e := range r.jobs {
		if !e.job.OnDemand {
			out = append(out, e.job)
		}
	}
	return out
}

// Names lists the registered jobs in registration order.
func (r *Runner) Names() []string {
	out := make([]string, len(r.jobs))
	for i, e := range r.jobs {
		out[i] = e.job.Name
	}
	return out
}

func (r *Runner) find(name string) (*entry, error) {
	for _, e := range r.jobs {
		if e.job.Name == name {
			return e, nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrUnknown, name)
}

// Run runs a job now. In this process it waits for a run in progress (until ctx ends) and then runs again, so what the
// caller did before the call is seen. Across processes it does not wait: when another one holds the job's lock the outcome is Skipped.
func (r *Runner) Run(ctx context.Context, name string) (Outcome, error) {
	out, _, err := r.RunReport(ctx, name)
	return out, err
}

// RunReport is Run that also returns what the job reported (nil for a job that reports nothing, or a skipped run).
func (r *Runner) RunReport(ctx context.Context, name string) (Outcome, json.RawMessage, error) {
	e, err := r.find(name)
	if err != nil {
		return Ran, nil, err
	}
	ctx = txmode.Background(ctx) // a job is not bound by the request limits of the database
	select {
	case e.sem <- struct{}{}:
	case <-ctx.Done():
		return Ran, nil, ctx.Err()
	}
	defer func() { <-e.sem }()
	return r.runLocked(ctx, e)
}

func (r *Runner) runLocked(ctx context.Context, e *entry) (Outcome, json.RawMessage, error) {
	release, ok, err := r.locker.TryLock(ctx, lockPrefix+e.job.Name)
	if err != nil {
		r.log.Error("job lock failed", "job", e.job.Name, "error", err.Error())
		return Ran, nil, err
	}
	if !ok {
		r.log.Info("job skipped", "job", e.job.Name, "reason", "held by another process")
		return Skipped, nil, nil
	}
	defer release()
	start := time.Now()
	var report json.RawMessage
	if e.job.Report != nil {
		report, err = e.job.Report(ctx)
	} else {
		err = e.job.Run(ctx)
	}
	if err != nil {
		r.log.Error("job failed", "job", e.job.Name, "error", err.Error(), "took", time.Since(start).Round(time.Millisecond).String())
		return Ran, nil, fmt.Errorf("job %s: %w", e.job.Name, err)
	}
	r.log.Info("job ran", "job", e.job.Name, "took", time.Since(start).Round(time.Millisecond).String())
	return Ran, report, nil
}

// Report is the JSON of what a run did, for a job's Report function.
func Report[T any](v T, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode job report: %w", err)
	}
	return b, nil
}
