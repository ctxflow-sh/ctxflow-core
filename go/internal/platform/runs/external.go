package runs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/vgarvardt/gue/v6"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

const (
	// beatsPerPause is how many heartbeats external work sends in the time that would report it as paused.
	beatsPerPause = 4
	// shutdownSave is how long the save of finished external work may still take once the process is stopping.
	shutdownSave = 3 * time.Second
	// claimPriority marks the queue row of a claim. In one queue with one worker it only breaks ties of due time.
	claimPriority = gue.JobPriorityLow
	// lostWork is the error of a queue row whose external work never reached its save.
	lostWork = "the process stopped, or the result of the step could not be committed"
)

// ExternalStep is a step in three phases, made by External.
type ExternalStep[In, Cursor, Result any] struct {
	prepare func(ctx context.Context, tx Tx, in StepInput[In, Cursor]) (boundWork[In, Cursor, Result], error)
}

// boundWork and boundSave are the two later phases with the value of the phase before already in them.
type (
	boundWork[In, Cursor, Result any] func(ctx context.Context) (boundSave[In, Cursor, Result], error)
	boundSave[In, Cursor, Result any] func(ctx context.Context, tx Tx, in StepInput[In, Cursor]) (StepResult[Cursor, Result], error)
)

// External builds the step of a kind that waits on an external service, so that no transaction or connection is held
// while it waits:
//
//   - prepare, in a transaction: reads what to do, may reserve it, and returns it as a Job;
//   - work, with no transaction: the slow calls. Its context ends at the step timeout, at shutdown, or when the step
//     lost its claim (the execution was purged or taken over);
//   - save, in a transaction: writes the results and returns the cursor and the progress, as Kind.Step does.
//
// An error or a panic in any phase is retried per Kind.Retry from the stored cursor. A process that stops between
// prepare and save leaves the step to run again from that cursor once the claim expires (the step timeout), or at once
// after an orderly shutdown. What prepare wrote stays committed, so prepare must also accept what an interrupted try
// reserved, and work may repeat calls that were already made. What save writes is committed exactly once.
//
// Work runs in the only step worker of the process: keep it short (see the package documentation).
func External[In, Cursor, Result, Job, Output any](
	prepare func(ctx context.Context, tx Tx, in StepInput[In, Cursor]) (Job, error),
	work func(ctx context.Context, job Job) (Output, error),
	save func(ctx context.Context, tx Tx, in StepInput[In, Cursor], out Output) (StepResult[Cursor, Result], error),
) ExternalStep[In, Cursor, Result] {
	if prepare == nil || work == nil || save == nil {
		return ExternalStep[In, Cursor, Result]{}
	}
	return ExternalStep[In, Cursor, Result]{prepare: func(ctx context.Context, tx Tx, in StepInput[In, Cursor]) (boundWork[In, Cursor, Result], error) {
		job, err := prepare(ctx, tx, in)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (boundSave[In, Cursor, Result], error) {
			out, err := work(ctx, job)
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context, tx Tx, in StepInput[In, Cursor]) (StepResult[Cursor, Result], error) {
				return save(ctx, tx, in, out)
			}, nil
		}, nil
	}}
}

// The phases of an external step with the types of the kind erased.
type (
	externalPrepare func(ctx context.Context, tx Tx, a stepArgs) (externalWork, error)
	externalWork    func(ctx context.Context) (externalSave, error)
	externalSave    func(ctx context.Context, tx Tx, a stepArgs) (stepOutcome, error)
)

func eraseExternal[In, Cursor, Result any](s ExternalStep[In, Cursor, Result]) externalPrepare {
	return func(ctx context.Context, tx Tx, a stepArgs) (externalWork, error) {
		in, err := decodeStep[In, Cursor](a)
		if err != nil {
			return nil, err
		}
		work, err := s.prepare(ctx, tx, in)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (externalSave, error) {
			save, err := work(ctx)
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context, tx Tx, a stepArgs) (stepOutcome, error) {
				in, err := decodeStep[In, Cursor](a)
				if err != nil {
					return stepOutcome{}, err
				}
				res, err := save(ctx, tx, in)
				if err != nil {
					return stepOutcome{}, err
				}
				return encodeStep(res)
			}, nil
		}, nil
	}
}

// errClaimLost rolls back a save whose claim is not held any more, so that the queue row of the claim stays when
// nothing else took the step.
var errClaimLost = errors.New("runs: the claim of the step is lost")

// claim is external work that the transaction of a prepared step reserved.
type claim struct {
	// w is the step without its transaction.
	w     stepWork
	scope Scope
	// jobID is the queue row that brings the step back if it is never saved; empty for a step worked outside the queue.
	jobID string
	// marks are the heartbeats that identify the claim: the last one known to be committed and those written after it
	// whose commit failed, which may or may not be in the row.
	marks   []time.Time
	timeout time.Duration
	work    externalWork
}

// heldBy says whether the execution is still in the hands of this claim.
func (c *claim) heldBy(ex JobExecution) bool {
	return Status(ex.Status) == Running && ex.HeartbeatAt != nil && slices.ContainsFunc(c.marks, ex.HeartbeatAt.Equal)
}

// claimSlot carries the claim of a queued step out of its handler, to be worked once its transaction is committed.
type (
	claimSlot    struct{ claim *claim }
	claimSlotKey struct{}
)

// handOver gives the claim of a step to the caller of the queue handler.
func handOver(ctx context.Context, c *claim) error {
	slot, ok := ctx.Value(claimSlotKey{}).(*claimSlot)
	if !ok {
		return errors.New("runs: a step with external work ran outside the runner")
	}
	slot.claim = c
	return nil
}

// claim reserves the execution for the work of a prepared step, in the transaction of the preparation. A queued step
// also queues the row that brings it back when the claim expires. That row already counts one failure outside the
// step, so that work that never reaches its save cannot be taken for ever (see maxQueueAttempts).
func (w *stepWork) claim(ctx context.Context, scope Scope, h db.Handle, args stepArgs, work externalWork) (stepResult, error) {
	c := &claim{w: *w, scope: scope, timeout: stepLimit(w.e, w.r.cfg.StepTimeout), work: work}
	c.w.c, c.w.enqueue = nil, nil
	if !w.inline {
		job, err := queued(w.e.queue, w.e.name, w.id, time.Now().Add(c.timeout+contextGrace))
		if err != nil {
			return stepResult{}, err
		}
		job.Priority = claimPriority
		if err := w.enqueue(ctx, job); err != nil {
			return stepResult{}, fmt.Errorf("runs: queue the claim: %w", err)
		}
		c.jobID = job.ID.String()
		if err := countQueuedFailures(ctx, h, c.jobID, w.errorCount+1, lostWork); err != nil {
			return stepResult{}, err
		}
	}
	at, err := storeClaim(ctx, h, w.id, args.total)
	if err != nil {
		return stepResult{}, err
	}
	c.marks = []time.Time{at}
	return stepResult{more: true, claim: c}, nil
}

// external does the work of a claim with no transaction open, then saves it. base is the context of the process: its
// end cancels the work. An error means nothing was saved and the claim is left to expire.
func (r *Runner) external(base context.Context, c *claim) (stepResult, error) {
	base = txmode.Background(base)
	// The claim exists only if the preparation committed.
	held, err := r.beat(base, c)
	if base.Err() != nil {
		return stepResult{}, r.release(base, c)
	}
	if err != nil || !held {
		return stepResult{more: true}, err
	}
	ctx, cancel := context.WithTimeout(base, c.timeout)
	defer cancel()
	stop := r.keepAlive(ctx, cancel, c)
	save, workErr := callWork(ctx, c.work)
	stop()
	if workErr != nil && base.Err() != nil { // interrupted, not failed: it runs again, with no attempt counted
		return stepResult{}, r.release(base, c)
	}
	return r.finish(base, c, save, workErr)
}

// beat renews the heartbeat of a claim in a transaction of its own; held is false when the claim was lost.
func (r *Runner) beat(ctx context.Context, c *claim) (held bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, contextGrace)
	defer cancel()
	var next time.Time
	err = r.pool.WithSQLTx(ctx, func(ctx context.Context, cp *db.Capture) error {
		return withScope(ctx, cp, c.scope, func(ctx context.Context, h db.Handle) error {
			ex, err := lockRow(ctx, h, c.w.id)
			if errors.Is(err, db.ErrNoRows) || err == nil && !c.heldBy(ex) {
				return nil
			}
			if err != nil {
				return err
			}
			if next, err = storeClaim(ctx, h, c.w.id, nil); err != nil {
				return err
			}
			held = true
			c.marks = append(c.marks, next) // a commit that reports an error may still have applied
			return nil
		})
	})
	if err == nil && held {
		c.marks = []time.Time{next}
	}
	return held, err
}

// keepAlive beats while the work of a claim runs and cancels it when the claim is lost. stop returns once no beat is
// under way.
func (r *Runner) keepAlive(ctx context.Context, cancel context.CancelFunc, c *claim) (stop func()) {
	done, stopped := make(chan struct{}), make(chan struct{})
	ticker := time.NewTicker(max(r.cfg.PausedAfter/beatsPerPause, time.Millisecond))
	go func() {
		defer close(stopped)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			held, err := r.beat(ctx, c) // a beat under way ends with the work, or at shutdown
			if err != nil {
				r.log.Warn("heartbeat not written", "kind", c.w.e.name, "execution", c.w.id, "error", err.Error())
				continue
			}
			if !held {
				cancel()
				return
			}
		}
	}()
	return func() {
		close(done)
		<-stopped
	}
}

// release gives the queue row of an interrupted claim back, due at once.
func (r *Runner) release(base context.Context, c *claim) error {
	if c.jobID == "" {
		return base.Err()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(base), shutdownSave)
	defer cancel()
	return db.WithoutTenant(ctx, r.pool, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) error {
		return requeueStep(ctx, tx, c.jobID, c.w.errorCount)
	})
}

// finish saves the work of a claim, or records its failure, in one transaction. It writes nothing when the claim is no
// longer held: the execution is over, gone, or another process took it.
func (r *Runner) finish(base context.Context, c *claim, save externalSave, workErr error) (stepResult, error) {
	// Finished work is saved also when the process is stopping, within shutdownSave.
	ctx, cancel := context.WithTimeout(db.WithStatementTimeout(context.WithoutCancel(base), c.timeout), c.timeout+contextGrace)
	defer cancel()
	defer context.AfterFunc(base, func() { time.AfterFunc(shutdownSave, cancel) })()
	res := stepResult{more: true}
	err := r.pool.WithSQLTx(ctx, func(ctx context.Context, cp *db.Capture) error {
		w := c.w
		w.c = cp
		w.enqueue = func(ctx context.Context, job *gue.Job) error { return r.client.EnqueueTx(ctx, job, cp.SQLTx()) }
		// The queue row first, then the execution: the order in which a queued step locks them.
		if err := dropClaimRow(ctx, cp, c.jobID); err != nil {
			return err
		}
		var err error
		res, err = w.inScope(ctx, c.scope, func(ctx context.Context, h db.Handle, sp savepoint) (stepResult, error) {
			return w.save(ctx, h, sp, c, save, workErr)
		})
		if err != nil || res.retryIn == 0 || w.inline {
			return err
		}
		job, err := queued(w.e.queue, w.e.name, w.id, time.Now().Add(res.retryIn))
		if err != nil {
			return err
		}
		return w.enqueue(ctx, job)
	})
	if errors.Is(err, errClaimLost) {
		r.log.Warn("external step discarded: its claim is lost", "kind", c.w.e.name, "execution", c.w.id)
		return stepResult{more: true}, nil
	}
	if err != nil {
		return stepResult{}, fmt.Errorf("runs: save external step: %w", err)
	}
	return res, nil
}

// dropClaimRow removes the queue row of a claim (none for a step worked outside the queue). A row that is not there
// was taken by another process, which queued its own: this one must not queue a second.
func dropClaimRow(ctx context.Context, cp *db.Capture, jobID string) error {
	if jobID == "" {
		return nil
	}
	return cp.WithoutTenant(ctx, func(ctx context.Context, tx db.Unscoped) error {
		found, err := dropQueuedStep(ctx, tx, jobID)
		if err == nil && !found {
			return errClaimLost
		}
		return err
	})
}

// save locks the execution, checks that the claim is still the one of this process and stores what the work gave.
func (w *stepWork) save(ctx context.Context, h db.Handle, sp savepoint, c *claim, save externalSave, workErr error) (stepResult, error) {
	ex, err := lockRow(ctx, h, w.id)
	if errors.Is(err, db.ErrNoRows) {
		return stepResult{}, nil
	}
	if err != nil {
		return stepResult{}, err
	}
	if over(ex) {
		return stepResult{}, nil
	}
	if !c.heldBy(ex) {
		return stepResult{}, errClaimLost
	}
	args := argsOf(ex)
	if workErr != nil {
		return w.failed(ctx, h, args.attempt, workErr)
	}
	var out stepOutcome
	var phaseIndex int
	saveErr := sp(ctx, func(ctx context.Context, tx Tx) (err error) {
		if out, err = callSave(ctx, save, tx, args); err != nil {
			return err
		}
		phaseIndex, err = w.e.phaseIndex(out.progress.Phase)
		return err
	})
	if saveErr != nil {
		return w.failed(ctx, h, args.attempt, saveErr)
	}
	return w.advance(ctx, h, args.total, phaseIndex, out)
}

// callPrepare, callWork and callSave call a phase of the kind and turn a panic into an error.
func callPrepare(ctx context.Context, e *entry, tx Tx, a stepArgs) (work externalWork, err error) {
	defer recoverStep(&err)
	return e.external(ctx, tx, a)
}

func callWork(ctx context.Context, work externalWork) (save externalSave, err error) {
	defer recoverStep(&err)
	return work(ctx)
}

func callSave(ctx context.Context, save externalSave, tx Tx, a stepArgs) (out stepOutcome, err error) {
	defer recoverStep(&err)
	return save(ctx, tx, a)
}
