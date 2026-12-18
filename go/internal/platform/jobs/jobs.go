// Package jobs runs the named background jobs of the process, without a cron.
//
// A job is a function that does physical clean-up (the purge sweep). Correctness never depends on it: what a job does
// late or not at all only delays the removal of data that is already hidden. Each run takes a database-wide lock named
// after the job, so any number of replicas, in-process tickers and `ctxflow sweep` commands never run the same job at
// once. The lock is a transaction-level advisory lock held by an idle transaction on a dedicated connection for the whole run
// (safe behind a transaction-mode pooler). When the process dies, the transaction ends and the lock goes.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sync"
	"time"
)

// ErrUnknown is returned for a job name that was never registered.
var ErrUnknown = errors.New("unknown job")

// Locker takes a named lock across processes without waiting.
type Locker interface {
	TryLock(ctx context.Context, key string) (release func(), ok bool, err error)
}

// Job is a named job that runs every Interval.
type Job struct {
	Name     string
	Interval time.Duration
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
	wg     sync.WaitGroup
}

// New returns an empty Runner.
func New(locker Locker, log *slog.Logger) *Runner {
	return &Runner{locker: locker, log: log}
}

// Register adds a job. Register every job before Start.
func (r *Runner) Register(j Job) error {
	if j.Name == "" || j.Interval <= 0 || (j.Run == nil) == (j.Report == nil) {
		return fmt.Errorf("job %q needs a name, an interval and one function", j.Name)
	}
	for _, e := range r.jobs {
		if e.job.Name == j.Name {
			return fmt.Errorf("job %q is already registered", j.Name)
		}
	}
	r.jobs = append(r.jobs, &entry{job: j, sem: make(chan struct{}, 1)})
	return nil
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
	select {
	case e.sem <- struct{}{}:
	case <-ctx.Done():
		return Ran, nil, ctx.Err()
	}
	defer func() { <-e.sem }()
	return r.runLocked(ctx, e)
}

// tick is Run for the ticker: a run already in progress here is a skip, not a wait.
func (r *Runner) tick(ctx context.Context, e *entry) {
	select {
	case e.sem <- struct{}{}:
	default:
		r.log.Info("job skipped", "job", e.job.Name, "reason", "running in this process")
		return
	}
	defer func() { <-e.sem }()
	_, _, _ = r.runLocked(ctx, e)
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

// jitterFraction is how far a wait strays from the interval, so replicas started together do not tick together.
const jitterFraction = 0.1

// jittered is d, plus or minus up to jitterFraction of it. A failing random source means no jitter.
func jittered(d time.Duration) time.Duration {
	width := int64(float64(d) * jitterFraction * 2)
	n, err := rand.Int(rand.Reader, big.NewInt(width+1))
	if err != nil {
		return d
	}
	return d - time.Duration(width/2) + time.Duration(n.Int64())
}

// Start runs every job once at once (so a process that lives less than one interval still does its work) and then at
// its interval, until ctx ends. It returns at once; Wait returns when the runs in progress have finished.
func (r *Runner) Start(ctx context.Context) {
	for _, e := range r.jobs {
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			r.loop(ctx, e)
		}()
	}
}

func (r *Runner) loop(ctx context.Context, e *entry) {
	r.tick(ctx, e)
	timer := time.NewTimer(jittered(e.job.Interval))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			r.tick(ctx, e)
			timer.Reset(jittered(e.job.Interval))
		}
	}
}

// Wait returns nil when every run that Start began has finished, or ctx's error when ctx ends first. Cancel the context
// of Start first.
func (r *Runner) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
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
