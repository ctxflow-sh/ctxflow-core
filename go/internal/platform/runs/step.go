package runs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/vgarvardt/gue/v6"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
)

const (
	// maxError is the longest error text stored in an execution.
	maxError = 2000
	// contextGrace is how much longer than the statement timeout the context of a step lives.
	contextGrace = 10 * time.Second
)

// stepLimit is the time limit of a step of the kind: its own, or the runner's.
func stepLimit(e *entry, fallback time.Duration) time.Duration {
	if e != nil && e.timeout > 0 {
		return e.timeout
	}
	return fallback
}

// stepWork is one step of one execution, in the transaction that holds the lock of its queue row. A step with external
// work has two of those transactions, one before the work and one after it.
type stepWork struct {
	r *Runner
	c *db.Capture
	e *entry
	// id is the execution.
	id string
	// enqueue puts the next step in the queue, in the same transaction.
	enqueue enqueueFunc
	// inline is set for a step worked outside the queue (RunNow): it queues no next step, the caller goes on.
	inline bool
	// direct is set when the execution was started by RunNow: its queue row is only a rescue, and a periodic kind queues
	// no successor.
	direct bool
	// errorCount is the failures outside the step that the queue row of the step counts.
	errorCount int
}

// stepResult is what the caller of a step needs to know after it.
type stepResult struct {
	// retryIn is the wait before the step is tried again, after a failure that the policy retries.
	retryIn time.Duration
	// more is set when the execution is not over.
	more bool
	// claim is set when the step reserved external work: the caller does it once the transaction of the step committed.
	claim *claim
}

// savepoint runs fn in a nested transaction of the step, with the Tx the kind works with.
type savepoint func(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error

// work is the handler of the queue: one step of the execution named in the arguments of the queue row.
func (r *Runner) work(ctx context.Context, j *gue.Job) error {
	c := db.CaptureOf(ctx)
	if c == nil {
		return errors.New("runs: a step ran outside a captured transaction")
	}
	// Every transaction of the step has the statement timeout of its kind; the context only backs it up.
	timeout := stepLimit(r.entry(j.Type), r.cfg.StepTimeout)
	ctx, cancel := context.WithTimeout(db.WithStatementTimeout(ctx, timeout), timeout+contextGrace)
	defer cancel()
	var args queueArgs
	if err := json.Unmarshal(j.Args, &args); err != nil || args.ExecutionID == "" {
		r.log.Error("queued step without an execution, dropped", "kind", j.Type)
		return nil
	}
	// A step that waits (a retry, a kind this process does not know) is queued again as a new row, not rescheduled by
	// gue, so that the error count of a queue row counts only the failures outside the step (see maxQueueAttempts).
	later := func(after time.Duration) error {
		job, err := queued(j.Queue, j.Type, args.ExecutionID, time.Now().Add(after))
		if err != nil {
			return err
		}
		return r.client.EnqueueTx(ctx, job, j.Tx())
	}
	e := r.entry(j.Type)
	if e == nil {
		return later(unknownKindDelay)
	}
	var scope Scope
	var found bool
	err := c.WithoutTenant(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		scope, found, err = findScope(ctx, tx, args.ExecutionID)
		return err
	})
	if err != nil {
		return err
	}
	if !found { // purged with its owner: nothing left to do
		return nil
	}
	w := &stepWork{r: r, c: c, e: e, id: args.ExecutionID, enqueue: func(ctx context.Context, job *gue.Job) error {
		return r.client.EnqueueTx(ctx, job, j.Tx())
	}, errorCount: int(j.ErrorCount)}
	if int(j.ErrorCount) >= maxQueueAttempts { // the step keeps failing outside the step itself: stop here
		last := "unknown error"
		if j.LastError != nil {
			last = *j.LastError
		}
		_, err := w.closeFailed(ctx, scope, int(j.ErrorCount), fmt.Sprintf("the queue could not run the step (database or commit failure) after %d tries: %s", j.ErrorCount, textx.Storable(last, maxError)))
		return err
	}
	res, err := w.run(ctx, scope)
	if err != nil {
		return err
	}
	if res.claim != nil {
		return handOver(ctx, res.claim)
	}
	if res.retryIn > 0 {
		return later(res.retryIn)
	}
	return nil
}

// run does the step in the tenant of the execution.
func (w *stepWork) run(ctx context.Context, scope Scope) (stepResult, error) {
	return w.inScope(ctx, scope, func(ctx context.Context, h db.Handle, sp savepoint) (stepResult, error) {
		return w.step(ctx, scope, h, sp)
	})
}

// inScope runs body in a transaction of the tenant of the execution (none for the instance). An execution whose scope
// does not fit its kind, or whose environment is gone, is closed as failed.
func (w *stepWork) inScope(ctx context.Context, scope Scope, body func(ctx context.Context, h db.Handle, sp savepoint) (stepResult, error)) (stepResult, error) {
	if scope.Level() != w.e.level {
		return w.closeFailed(ctx, scope, 0, "the scope of the execution is not of the level of its kind")
	}
	var res stepResult
	if scope.Level() == Instance {
		err := w.c.WithoutTenant(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
			sp := func(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error {
				return tx.Savepoint(ctx, func(ctx context.Context, in db.Unscoped) error {
					return fn(ctx, Tx{level: Instance, instance: in})
				})
			}
			res, err = body(ctx, tx, sp)
			return err
		})
		return res, err
	}
	entered := false
	err := w.c.WithEnvironment(ctx, scope.TenantID, scope.EnvironmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) (err error) {
		entered = true
		sp := func(ctx context.Context, fn func(ctx context.Context, tx Tx) error) error {
			return tx.Savepoint(ctx, func(ctx context.Context, in db.TenantTx) error {
				return fn(ctx, Tx{level: Environment, tenant: in, env: env})
			})
		}
		res, err = body(ctx, tx, sp)
		return err
	})
	if apiErr, ok := errors.AsType[*apierr.Error](err); !entered && ok && apiErr.Code == apierr.NotFound {
		return w.closeFailed(ctx, scope, 0, "the environment does not exist")
	}
	return res, err
}

// step locks the execution, runs the kind's step in a savepoint and stores what it returned. For a step with external
// work it runs the preparation instead, and claims the execution.
func (w *stepWork) step(ctx context.Context, scope Scope, h db.Handle, sp savepoint) (stepResult, error) {
	ex, err := lockRow(ctx, h, w.id)
	if errors.Is(err, db.ErrNoRows) { // purged between the lookup and the lock
		return stepResult{}, nil
	}
	if err != nil {
		return stepResult{}, err
	}
	if over(ex) {
		return stepResult{}, nil
	}
	args := argsOf(ex)
	var out stepOutcome
	var work externalWork
	var phaseIndex int
	stepErr := sp(ctx, func(ctx context.Context, tx Tx) error {
		if w.e.total != nil && len(ex.Cursor) == 0 && ex.Total == nil {
			total, err := w.e.total(ctx, tx, ex.Input)
			if err != nil {
				return fmt.Errorf("total: %w", err)
			}
			args.total = &total
		}
		var err error
		if w.e.external != nil {
			work, err = callPrepare(ctx, w.e, tx, args)
			return err
		}
		if out, err = callStep(ctx, w.e, tx, args); err != nil {
			return err
		}
		phaseIndex, err = w.e.phaseIndex(out.progress.Phase)
		return err
	})
	if stepErr != nil {
		return w.failed(ctx, h, args.attempt, stepErr)
	}
	if w.e.external != nil {
		return w.claim(ctx, scope, h, args, work)
	}
	return w.advance(ctx, h, args.total, phaseIndex, out)
}

// over says whether an execution has ended.
func over(ex JobExecution) bool {
	return Status(ex.Status) == Succeeded || Status(ex.Status) == Failed
}

// argsOf is what the next step of an execution receives.
func argsOf(ex JobExecution) stepArgs {
	return stepArgs{input: ex.Input, cursor: ex.Cursor, total: ex.Total, attempt: int(ex.Attempts) + 1}
}

// callStep calls the kind's step and turns a panic into an error.
func callStep(ctx context.Context, e *entry, tx Tx, a stepArgs) (out stepOutcome, err error) {
	defer recoverStep(&err)
	return e.step(ctx, tx, a)
}

// recoverStep turns a panic of the code of a kind into the error of its step. It is called with defer.
func recoverStep(err *error) {
	if p := recover(); p != nil {
		*err = fmt.Errorf("step panicked: %v", p)
	}
}

// phaseIndex is the position (from 1) of a phase code, 0 for a kind with no phases.
func (e *entry) phaseIndex(phase string) (int, error) {
	if len(e.phases) == 0 {
		if phase != "" {
			return 0, fmt.Errorf("phase %q is not declared: the kind has none", phase)
		}
		return 0, nil
	}
	i := slices.Index(e.phases, phase)
	if i < 0 {
		return 0, fmt.Errorf("phase %q is not one of the phases of the kind", phase)
	}
	return i + 1, nil
}

// advance stores what the step returned and queues the next step, or closes the execution.
func (w *stepWork) advance(ctx context.Context, h db.Handle, stored0 *int64, phaseIndex int, out stepOutcome) (stepResult, error) {
	s := stored{
		note: out.note, phase: out.progress.Phase, phaseIndex: phaseIndex, phaseCount: len(w.e.phases),
		done: out.progress.Done, total: out.progress.Total,
	}
	if s.total == nil {
		s.total = stored0
	}
	if out.finished {
		s.result = out.result
		if err := writeProgress(ctx, h, w.id, s, true); err != nil {
			return stepResult{}, err
		}
		return stepResult{}, w.afterClose(ctx, h)
	}
	s.cursor = out.cursor
	if err := writeProgress(ctx, h, w.id, s, false); err != nil {
		return stepResult{}, err
	}
	if w.inline {
		return stepResult{more: true}, nil
	}
	job, err := queued(w.e.queue, w.e.name, w.id, time.Now().Add(out.wait))
	if err != nil {
		return stepResult{}, err
	}
	if out.wait > 0 {
		// Marked like a claim, so that a timer brings the step back with no need of request activity.
		job.Priority = claimPriority
	}
	if err := w.enqueue(ctx, job); err != nil {
		return stepResult{}, fmt.Errorf("runs: queue next step: %w", err)
	}
	return stepResult{more: true}, nil
}

// failed stores the failure of a step. Within the attempts of the kind the step is tried again after the backoff; after
// the last one the execution is failed.
func (w *stepWork) failed(ctx context.Context, h db.Handle, attempt int, stepErr error) (stepResult, error) {
	final := attempt >= w.e.retry.Attempts
	w.r.log.Warn("step failed", "kind", w.e.name, "execution", w.id, "attempt", attempt, "final", final, "error", stepErr.Error())
	if err := storeFailure(ctx, h, w.id, attempt, textx.Storable(stepErr.Error(), maxError), final); err != nil {
		return stepResult{}, err
	}
	if final {
		return stepResult{}, w.afterClose(ctx, h)
	}
	return stepResult{retryIn: max(w.e.retry.Backoff(attempt), time.Millisecond), more: true}, nil
}

// closeFailed fails an execution that cannot run (its scope does not fit, its environment is gone, its step keeps
// failing outside the kind's retry). attempts is the count to store; zero means one more than the stored count.
func (w *stepWork) closeFailed(ctx context.Context, scope Scope, attempts int, message string) (stepResult, error) {
	err := withScope(ctx, w.c, scope, func(ctx context.Context, h db.Handle) error {
		ex, err := lockRow(ctx, h, w.id)
		if errors.Is(err, db.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if over(ex) {
			return nil
		}
		if err := storeFailure(ctx, h, w.id, max(attempts, int(ex.Attempts)+1), message, true); err != nil {
			return err
		}
		return w.afterClose(ctx, h)
	})
	return stepResult{}, err
}

// afterClose queues the next execution of a periodic kind, once this one is over (succeeded or failed).
func (w *stepWork) afterClose(ctx context.Context, h db.Handle) error {
	if w.e.interval <= 0 || w.direct {
		return nil
	}
	_, _, err := queueExecution(ctx, h, w.enqueue, w.e, InstanceScope(), w.e.zeroInput, "", time.Now().Add(w.e.interval))
	if errors.Is(err, errActiveEnded) { // something else queued it already
		return nil
	}
	return err
}
