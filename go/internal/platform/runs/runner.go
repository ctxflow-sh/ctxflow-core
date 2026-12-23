package runs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/vgarvardt/gue/v6"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

const (
	// queueName is the gue queue of the steps of this library.
	queueName = "runs"
	// ownQueueName is the queue of the kinds with OwnQueue. It is worked after the other one.
	ownQueueName = "runs_own"
	// unknownKindDelay is how long a step of a kind this process does not know waits: another process (a newer
	// version during a rolling deploy) may know it.
	unknownKindDelay = 5 * time.Minute
	// retryAfterFailure is the wait before the next look at the queue when the last one failed.
	retryAfterFailure = 30 * time.Second
	// retryWhenBusy is the wait before the next look when a step is due but another process holds it (so this one could
	// not take it): without it, every request would look again at once.
	retryWhenBusy = 5 * time.Second
	// resumeEvery is the longest an active process goes without looking at the queue: while requests arrive, one look
	// every resumeEvery finds the steps another process left (its lease ended when its connection did).
	resumeEvery = 5 * time.Minute
	// DefaultStepTimeout is the statement timeout of the transaction of a step.
	DefaultStepTimeout = time.Minute
	// maxQueueAttempts is how many times the queue row of a step may fail outside the step (the database was not
	// reachable, the commit failed) before its execution is closed as failed. A retry of the kind, or a wait for a
	// kind this process does not know, queues a new row and does not count.
	maxQueueAttempts = 8
	// DefaultPausedAfter is how old the heartbeat of a running execution is before it is reported as paused.
	DefaultPausedAfter = 2 * time.Minute
)

// ErrUnknownKind is returned for a kind that was never registered.
var ErrUnknownKind = errors.New("unknown kind")

// Config of a Runner.
type Config struct {
	// Enabled is false for a process that must not work the queue (CTXFLOW_JOBS=off): Boot, Kick and Activity do nothing
	// there. Start still queues executions, for another process to work.
	Enabled bool
	// PausedAfter is the age of the heartbeat from which a running execution is reported as paused (zero means DefaultPausedAfter).
	PausedAfter time.Duration
	// StepTimeout is the statement timeout of the transaction of a step, for a kind that sets none (zero means
	// DefaultStepTimeout).
	StepTimeout time.Duration
}

// Runner holds the kinds and works the queue on demand.
type Runner struct {
	pool              *db.Pool
	bg                *background.Group
	base              context.Context
	log               *slog.Logger
	cfg               Config
	client            *gue.Client
	worker, ownWorker *gue.Worker
	// stuck is set when a step could not be committed or rescheduled, so the drain stops instead of taking it again at once.
	stuck atomic.Bool

	mu    sync.Mutex
	kinds map[string]*entry
	// draining is set while a goroutine works the queue; again asks that goroutine for one more pass.
	draining, again bool
	// pending says the queue may hold work, due at wake (zero: now). Activity reads it and makes no query.
	pending bool
	wake    time.Time
	// scanned is when this process last looked at the queue.
	scanned time.Time
	// claimed is set while the queue holds a row that covers external work; wakeClaim then looks at the queue when it
	// expires, with no need of activity.
	claimed   bool
	wakeClaim *time.Timer
}

// NewRunner returns a Runner on pool. base is the context of the process: the work it starts outlives the request that
// started it, runs under base and is tracked by bg so that a shutdown can wait for it. It makes no database call.
func NewRunner(base context.Context, pool *db.Pool, bg *background.Group, log *slog.Logger, cfg Config) (*Runner, error) {
	if cfg.PausedAfter <= 0 {
		cfg.PausedAfter = DefaultPausedAfter
	}
	if cfg.StepTimeout <= 0 {
		cfg.StepTimeout = DefaultStepTimeout
	}
	r := &Runner{pool: pool, bg: bg, base: txmode.Background(base), log: log, cfg: cfg, kinds: map[string]*entry{}}
	client, err := gue.NewClient(pool.SQL(), gue.WithClientLogger(log), gue.WithClientBackoff(queueBackoff))
	if err != nil {
		return nil, fmt.Errorf("runs: queue client: %w", err)
	}
	r.client = client
	context.AfterFunc(r.base, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.setClaimWake(nil)
	})
	if r.worker, err = r.newWorker(client, queueName, log); err != nil {
		return nil, err
	}
	if r.ownWorker, err = r.newWorker(client, ownQueueName, log); err != nil {
		return nil, err
	}
	return r, nil
}

// newWorker builds the worker of a queue. Every step goes to one handler (the unknown-type function): the kind is the
// job type and is looked up there.
func (r *Runner) newWorker(client *gue.Client, queue string, log *slog.Logger) (*gue.Worker, error) {
	w, err := gue.NewWorker(client, gue.WorkMap{},
		gue.WithWorkerQueue(queue),
		gue.WithWorkerPollStrategy(gue.RunAtPollStrategy),
		gue.WithWorkerLogger(log),
		gue.WithWorkerUnknownJobWorkFunc(r.work),
		gue.WithWorkerHooksJobUndone(func(_ context.Context, j *gue.Job, err error) {
			r.stuck.Store(true)
			r.log.Error("queued step could not be committed", "kind", j.Type, "error", err.Error())
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("runs: queue worker: %w", err)
	}
	return w, nil
}

func (r *Runner) add(e *entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.kinds[e.name]; dup {
		return fmt.Errorf("runs: kind %q is already registered", e.name)
	}
	r.kinds[e.name] = e
	return nil
}

func (r *Runner) entry(name string) *entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.kinds[name]
}

// Boot is what the process owes at start: it queues the first execution of each periodic kind that has none, and works
// the queue once, off the caller's path. It is the only call that reads the queue without being asked to.
func (r *Runner) Boot() {
	if !r.cfg.Enabled || r.base.Err() != nil {
		return
	}
	r.bg.Go(func() {
		r.queuePeriodic(r.base)
		r.Kick()
	})
}

// queuePeriodic queues the first execution of each periodic kind that has none.
func (r *Runner) queuePeriodic(ctx context.Context) {
	r.mu.Lock()
	var periodic []*entry
	for _, e := range r.kinds {
		if e.interval > 0 {
			periodic = append(periodic, e)
		}
	}
	r.mu.Unlock()
	for _, e := range periodic {
		if _, err := r.startAt(ctx, e, InstanceScope(), e.zeroInput, "", time.Now()); err != nil {
			r.log.Error("periodic kind not queued", "kind", e.name, "error", err.Error())
		}
	}
}

// Sweep is for an external scheduler (`ctxflow sweep`) and works whatever Config.Enabled says: it queues the periodic
// kinds that have no execution, then works the queue in the calling goroutine until no step is due. It fails when a
// step could not be committed.
func (r *Runner) Sweep(ctx context.Context) error {
	r.queuePeriodic(ctx)
	if r.workAll(ctx) {
		return errors.New("runs: a queued step could not be committed")
	}
	return nil
}

// Activity is for the code that sees request activity. It makes no query: it looks at what the runner already knows,
// and starts working the queue (see Kick) when a queued step is due, or when the last look at the queue is older than
// resumeEvery (what another process left when it stopped). A process that sees no activity never looks.
func (r *Runner) Activity() {
	if !r.cfg.Enabled {
		return
	}
	r.mu.Lock()
	now := time.Now()
	due := r.pending && !now.Before(r.wake) || now.Sub(r.scanned) >= resumeEvery
	r.mu.Unlock()
	if due {
		r.Kick()
	}
}

// Kick works the queue off the caller's path until no step is due, and returns at once. A Kick while the queue is
// being worked asks for one more pass.
func (r *Runner) Kick() {
	if !r.cfg.Enabled || r.base.Err() != nil {
		return
	}
	r.mu.Lock()
	if r.draining {
		r.again = true
		r.mu.Unlock()
		return
	}
	r.draining = true
	r.mu.Unlock()
	r.bg.Go(r.drain)
}

// drain works the queue, then looks once at when the next step is due and remembers it.
func (r *Runner) drain() {
	for {
		r.mu.Lock()
		r.again = false
		r.mu.Unlock()
		stuck := r.workAll(r.base)
		next := r.nextWake(stuck)
		r.mu.Lock()
		if r.again && !stuck && r.base.Err() == nil {
			r.mu.Unlock()
			continue
		}
		r.pending, r.wake, r.draining, r.scanned = next.pending, next.wake, false, time.Now()
		r.setClaimWake(next.claim)
		r.mu.Unlock()
		return
	}
}

// setClaimWake replaces the timer of the next claim expiry (nil for none). The caller holds mu.
func (r *Runner) setClaimWake(at *time.Time) {
	if r.wakeClaim != nil {
		r.wakeClaim.Stop()
		r.wakeClaim = nil
	}
	r.claimed = at != nil
	if at == nil || r.base.Err() != nil {
		return
	}
	// A row that is due and still there is held by another process: not at once again.
	r.wakeClaim = time.AfterFunc(max(time.Until(*at), retryWhenBusy), r.Kick)
}

// workAll works steps until none is due, or base ends, or a step could not be committed (stuck).
func (r *Runner) workAll(base context.Context) (stuck bool) {
	r.stuck.Store(false)
	for base.Err() == nil {
		slot := &claimSlot{}
		ctx, _ := r.pool.Capture(context.WithValue(base, claimSlotKey{}, slot))
		worked := r.worker.WorkOne(ctx)
		if !worked && r.hasOwnQueue() {
			worked = r.ownWorker.WorkOne(ctx)
		}
		if slot.claim != nil { // known from here on: the next read of the queue may fail
			r.mu.Lock()
			r.claimed = true
			r.mu.Unlock()
		}
		if !worked {
			return false
		}
		if r.stuck.Load() {
			return true
		}
		if slot.claim == nil {
			continue
		}
		// The transaction of the step is committed and its connection released: now the external work.
		if _, err := r.external(base, slot.claim); err != nil {
			r.log.Error("external step not saved", "kind", slot.claim.w.e.name, "execution", slot.claim.w.id, "error", err.Error())
			return true
		}
	}
	return false
}

// hasOwnQueue reports whether a registered kind keeps its steps in the queue apart.
func (r *Runner) hasOwnQueue() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.kinds {
		if e.queue == ownQueueName {
			return true
		}
	}
	return false
}

// queues is the queues this process works.
func (r *Runner) queues() []string {
	if r.hasOwnQueue() {
		return []string{queueName, ownQueueName}
	}
	return []string{queueName}
}

// wakeUp is what a look at the queue leaves to remember.
type wakeUp struct {
	// pending says the queue may hold work, due at wake.
	pending bool
	wake    time.Time
	// claim is when the first claim on external work expires, nil when there is none.
	claim *time.Time
}

// nextWake reads when the earliest queued step is due. After a failure it asks to look again later.
func (r *Runner) nextWake(stuck bool) wakeUp {
	var next, claim *time.Time
	queues := r.queues()
	err := db.WithoutTenant(r.base, r.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (err error) {
		if next, err = dueQueueRun(ctx, tx, queues); err != nil || next == nil {
			return err
		}
		claim, err = claimExpiry(ctx, tx, queues)
		return err
	})
	later := time.Now().Add(retryAfterFailure)
	switch {
	case err != nil:
		r.log.Error("queue not read", "error", err.Error())
		r.mu.Lock()
		defer r.mu.Unlock()
		if !r.claimed { // no claim known: activity looks again
			return wakeUp{pending: true, wake: later}
		}
		return wakeUp{pending: true, wake: later, claim: &later}
	case next == nil:
		return wakeUp{}
	case stuck && next.Before(later):
		if claim != nil && claim.Before(later) { // the same wait after a failure
			claim = &later
		}
		return wakeUp{pending: true, wake: later, claim: claim}
	case !next.After(time.Now()):
		return wakeUp{pending: true, wake: time.Now().Add(retryWhenBusy), claim: claim}
	}
	return wakeUp{pending: true, wake: *next, claim: claim}
}

// queueArgs is all that a queued step carries: the state is in the execution.
type queueArgs struct {
	ExecutionID string `json:"execution_id"`
}

// queued is the queue row of the next step of an execution.
func queued(queue, kind, executionID string, runAt time.Time) (*gue.Job, error) {
	args, err := json.Marshal(queueArgs{ExecutionID: executionID})
	if err != nil {
		return nil, fmt.Errorf("runs: encode queue arguments: %w", err)
	}
	return &gue.Job{Queue: queue, Type: kind, Args: args, RunAt: runAt}, nil
}

// enqueueFunc puts a step in the queue in the transaction the caller works in.
type enqueueFunc func(ctx context.Context, job *gue.Job) error

// withScope runs fn in the transaction of c with the tenant of the scope (none for the instance).
func withScope(ctx context.Context, c *db.Capture, s Scope, fn func(ctx context.Context, h db.Handle) error) error {
	if s.TenantID == "" {
		return c.WithoutTenant(ctx, func(ctx context.Context, tx db.Unscoped) error { return fn(ctx, tx) })
	}
	return c.WithTenant(ctx, s.TenantID, func(ctx context.Context, tx db.TenantTx) error { return fn(ctx, tx) })
}

// startAt queues an execution and its first step, due at runAt, and works the queue. When one of the kind and scope is
// already active it queues nothing and returns the active one.
func (r *Runner) startAt(ctx context.Context, e *entry, scope Scope, input json.RawMessage, requestedBy string, runAt time.Time) (Execution, error) {
	ex, started, err := r.queue(ctx, e, scope, input, requestedBy, runAt, nil)
	if started {
		r.Kick()
	}
	return ex, err
}

// queue inserts an execution and queues its first step in one transaction, or finds the active one (started false).
// admit, when set, runs in that transaction after the execution is inserted and before its step is queued, only when
// the execution is new: an error from it rolls the insert back and is returned.
func (r *Runner) queue(ctx context.Context, e *entry, scope Scope, input json.RawMessage, requestedBy string, runAt time.Time, admit AdmitFunc) (ex Execution, started bool, err error) {
	if err := scope.check(e.level); err != nil {
		return Execution{}, false, err
	}
	// The active execution may end between the conflict and the read of it: look again.
	for range 3 {
		var row JobExecution
		err = r.pool.WithSQLTx(ctx, func(ctx context.Context, c *db.Capture) error {
			return withScope(ctx, c, scope, func(ctx context.Context, h db.Handle) (err error) {
				enqueue := func(ctx context.Context, job *gue.Job) error {
					if err := admitIn(ctx, h, admit); err != nil {
						return err
					}
					return r.client.EnqueueTx(ctx, job, c.SQLTx())
				}
				row, started, err = queueExecution(ctx, h, enqueue, e, scope, input, requestedBy, runAt)
				return err
			})
		})
		if errors.Is(err, errActiveEnded) {
			continue
		}
		if err != nil {
			return Execution{}, false, err
		}
		return r.toExecution(row), started, nil
	}
	return Execution{}, false, errActiveEnded
}

// AdmitFunc decides, in the transaction that inserts a new execution of a tenant scope, whether it may start. It is not
// called when the scope already has an active execution. An error stops the start and rolls the insert back.
type AdmitFunc func(ctx context.Context, tx db.TenantTx) error

func admitIn(ctx context.Context, h db.Handle, admit AdmitFunc) error {
	if admit == nil {
		return nil
	}
	tx, ok := h.(db.TenantTx)
	if !ok {
		return errors.New("runs: an admission needs the scope of a tenant")
	}
	return admit(ctx, tx)
}

var errActiveEnded = errors.New("runs: the active execution ended while it was read")

// queueExecution inserts the execution and enqueues its first step, or reads the active execution.
func queueExecution(ctx context.Context, h db.Handle, enqueue enqueueFunc, e *entry, scope Scope, input json.RawMessage, requestedBy string, runAt time.Time) (JobExecution, bool, error) {
	id := uuid.NewString()
	inserted, err := addExecution(ctx, h, id, e.name, scope, input, len(e.phases), requestedBy)
	if err != nil {
		return JobExecution{}, false, err
	}
	if !inserted {
		row, err := activeExecution(ctx, h, e.name, scope)
		if errors.Is(err, db.ErrNoRows) {
			return JobExecution{}, false, errActiveEnded
		}
		return row, false, err
	}
	job, err := queued(e.queue, e.name, id, runAt)
	if err != nil {
		return JobExecution{}, false, err
	}
	if err := enqueue(ctx, job); err != nil {
		return JobExecution{}, false, fmt.Errorf("runs: queue first step: %w", err)
	}
	row, err := readExecution(ctx, h, id, scope)
	return row, true, err
}

func (r *Runner) start(ctx context.Context, e *entry, scope Scope, input json.RawMessage, requestedBy string) (Execution, error) {
	return r.startAt(ctx, e, scope, input, requestedBy, time.Now())
}

// readScoped runs fn in a read transaction in the tenant of the scope.
func (r *Runner) readScoped(ctx context.Context, s Scope, fn func(ctx context.Context, h db.Handle) error) error {
	if s.TenantID == "" {
		return db.WithoutTenant(ctx, r.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) error { return fn(ctx, tx) })
	}
	return db.WithTenant(ctx, r.pool, s.TenantID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error { return fn(ctx, tx) })
}

// Get returns one execution of the scope, or a NOT_FOUND error when the scope has none with this id (an execution of
// another tenant is never told apart from one that does not exist).
func (r *Runner) Get(ctx context.Context, scope Scope, id string) (Execution, error) {
	var row JobExecution
	err := r.readScoped(ctx, scope, func(ctx context.Context, h db.Handle) (err error) {
		row, err = readExecution(ctx, h, id, scope)
		return err
	})
	if errors.Is(err, db.ErrNoRows) {
		return Execution{}, apierr.NewNotFound("Execution not found")
	}
	if err != nil {
		return Execution{}, err
	}
	return r.toExecution(row), nil
}

// List returns the executions of the scope, newest first, at most limit of them. A kind narrows it ("" for all).
func (r *Runner) List(ctx context.Context, scope Scope, kind string, limit int) ([]Execution, error) {
	var rows []JobExecution
	err := r.readScoped(ctx, scope, func(ctx context.Context, h db.Handle) (err error) {
		rows, err = readExecutions(ctx, h, scope, kind, limit)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]Execution, len(rows))
	for i, row := range rows {
		out[i] = r.toExecution(row)
	}
	return out, nil
}

// toExecution maps a row and derives the paused flag from the clock.
func (r *Runner) toExecution(row JobExecution) Execution {
	ex := Execution{
		ID: row.ID, Kind: row.Kind, Status: Status(row.Status),
		Scope: rowScope(row),
		Phase: deref(row.Phase), PhaseIndex: int(row.PhaseIndex), PhaseCount: int(row.PhaseCount),
		Done: row.Done, Total: row.Total, Note: row.Note, Input: row.Input, Result: row.Result,
		Attempts: int(row.Attempts), Error: deref(row.Error), RequestedBy: deref(row.RequestedBy),
		RequestedAt: row.RequestedAt, StartedAt: row.StartedAt, HeartbeatAt: row.HeartbeatAt, FinishedAt: row.FinishedAt,
	}
	ex.Paused = r.paused(ex)
	return ex
}

// paused says whether a running execution has stopped making progress: its heartbeat is older than PausedAfter. A
// step that failed and waits for its retry is not paused until its backoff, counted from the heartbeat, has also passed.
func (r *Runner) paused(ex Execution) bool {
	if ex.Status != Running || ex.HeartbeatAt == nil {
		return false
	}
	due := *ex.HeartbeatAt
	if e := r.entry(ex.Kind); e != nil && ex.Attempts > 0 && ex.Error != "" { // no error: its work is running
		due = due.Add(e.retry.Backoff(ex.Attempts))
	}
	return time.Since(due) > r.cfg.PausedAfter
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// rescueDelay is how long after RunNow starts an execution its queue row waits: if the process stops before the
// execution ends, the queue resumes it from its cursor.
const rescueDelay = 5 * time.Minute

// RunNow works an execution of the kind to its end in the calling goroutine, one transaction per step, without taking
// it from the queue; it returns the execution in its final state. It exists for the test build, which answers a test
// when the work is over. The execution has a queue row (due after rescueDelay), so one that does not end here is
// resumed by the queue, not left active with no one to work it. When an execution of the kind and scope is already
// active (a periodic kind queued at start) that one is worked, and a periodic kind queues its successor as usual.
func (r *Runner) RunNow(ctx context.Context, kind string, scope Scope, input json.RawMessage, requestedBy string) (Execution, error) {
	e := r.entry(kind)
	if e == nil {
		return Execution{}, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	ctx = txmode.Background(ctx)
	ex, started, err := r.queue(ctx, e, scope, input, requestedBy, time.Now().Add(rescueDelay), nil)
	if err != nil {
		return Execution{}, err
	}
	for {
		var more bool
		retry, err := r.directStep(ctx, e, scope, ex.ID, started, &more)
		if err != nil {
			return Execution{}, err
		}
		if !more {
			return r.Get(ctx, scope, ex.ID)
		}
		select {
		case <-time.After(retry):
		case <-ctx.Done():
			return Execution{}, ctx.Err()
		}
	}
}

// directStep works one step of an execution outside the queue (fresh: it was started by RunNow, so a periodic kind
// does not queue a successor). more is set while the execution is not over; retry is
// the wait before the step is tried again after a failure (zero after a step that went through).
func (r *Runner) directStep(ctx context.Context, e *entry, scope Scope, id string, fresh bool, more *bool) (retry time.Duration, err error) {
	var res stepResult
	err = r.pool.WithSQLTx(ctx, func(ctx context.Context, c *db.Capture) (err error) {
		w := &stepWork{r: r, c: c, e: e, id: id, enqueue: func(ctx context.Context, job *gue.Job) error { return r.client.EnqueueTx(ctx, job, c.SQLTx()) }, inline: true, direct: fresh}
		res, err = w.run(ctx, scope)
		return err
	})
	if err == nil && res.claim != nil {
		res, err = r.external(ctx, res.claim)
	}
	retry, *more = res.retryIn, res.more
	return retry, err
}

// queueBackoff is the wait before a step that failed outside the kind's own retry (see maxQueueAttempts) is taken
// again: 5 s, 10 s, 20 s ... up to 5 minutes.
func queueBackoff(failures int) time.Duration {
	return DefaultBackoff(failures)
}
