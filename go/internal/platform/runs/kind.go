package runs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Tx is what a step works with: the transaction of the step, in the scope of its execution. A step of an environment
// reads and writes in the tenant of the environment; a step of the instance has no tenant.
type Tx struct {
	level    Level
	tenant   db.TenantTx
	env      db.Environment
	instance db.Unscoped
}

// ErrWrongLevel means a step asked for the transaction of the other level than its kind declares.
var ErrWrongLevel = errors.New("runs: the step works on another level")

// Environment is the transaction of a step of an environment, with the environment it works on.
func (t Tx) Environment() (db.TenantTx, db.Environment, error) {
	if t.level != Environment {
		return db.TenantTx{}, db.Environment{}, ErrWrongLevel
	}
	return t.tenant, t.env, nil
}

// Instance is the transaction of a step of the instance, with no tenant.
func (t Tx) Instance() (db.Unscoped, error) {
	if t.level != Instance {
		return db.Unscoped{}, ErrWrongLevel
	}
	return t.instance, nil
}

// Retry is how a kind retries a step that failed. The retry of a step is the same step, with its stored cursor.
type Retry struct {
	// Attempts is how many times a step is tried before the execution fails (zero means DefaultAttempts).
	Attempts int
	// Backoff is the wait before the retry that follows the given failed attempt (1 for the first). Nil means
	// DefaultBackoff.
	Backoff func(attempt int) time.Duration
}

// DefaultAttempts is the number of tries of a step of a kind that sets none.
const DefaultAttempts = 5

// DefaultBackoff waits 5 s, 10 s, 20 s ... up to 5 minutes.
func DefaultBackoff(attempt int) time.Duration {
	const base, limit = 5 * time.Second, 5 * time.Minute
	if attempt < 1 {
		attempt = 1
	}
	if attempt > 7 {
		return limit
	}
	return min(base<<(attempt-1), limit)
}

// StepInput is what a step receives.
type StepInput[In, Cursor any] struct {
	// Input is the document the execution was started with.
	Input In
	// Cursor is where the step before stopped; nil on the first step.
	Cursor *Cursor
	// Total is the total of the current phase as last stored (what Kind.Total returned on the first step), nil when unknown.
	Total *int64
	// Attempt is 1 for the first try of the step, 2 for the first retry, and so on.
	Attempt int
}

// Progress is what a step reports about the execution; the library stores it with the cursor, in the same transaction.
type Progress struct {
	// Phase is the code of the phase the execution is in after this step, one of Kind.Phases.
	Phase string
	// Done and Total count inside the phase. A nil Total keeps the stored one.
	Done  int64
	Total *int64
	// Note is optional data of the phase (any value that encodes to JSON).
	Note any
}

// StepResult is what a step returns.
type StepResult[Cursor, Result any] struct {
	Progress
	// Cursor is where the next step starts. It is stored with the progress.
	Cursor Cursor
	// Wait delays the next step (a service that asks to be called later). No worker is held meanwhile.
	Wait time.Duration
	// Finished ends the execution with Result.
	Finished bool
	Result   Result
}

// Kind is a kind of background work. In is the typed input of an execution, Cursor the position a step hands to the
// next, Result the final result. Register it once, at start-up.
type Kind[In, Cursor, Result any] struct {
	// Name is the kind written in the table and in the queue ("ledger.verify").
	Name string
	// Level is Instance or Environment. A periodic kind is an Instance kind.
	Level Level
	// Phases are the codes of the phases of the execution, in order. A kind with one phase may declare none.
	Phases []string
	Retry  Retry
	// OwnQueue keeps the steps of the kind apart from the others: a process where no kind asks for that queue never
	// reads them. It is for a kind that some processes do not register, so that they leave its steps as they are.
	OwnQueue bool
	// StepTimeout is the longest a step may run: the statement timeout of its transaction (zero means the runner's
	// Config.StepTimeout). A step is one short piece of work; a longer one is more steps.
	StepTimeout time.Duration
	// Interval makes the kind periodic: when an execution ends, the next one is queued to run after it. Zero is on demand.
	Interval time.Duration
	// Total, when set, is called once, in the first step, and gives the total of the first phase.
	Total func(ctx context.Context, tx Tx, in In) (int64, error)
	// Step does one short piece of the work in the transaction tx. An error rolls back what the step wrote in tx and
	// retries it per Retry. The step must be safe to run again from the same cursor.
	Step func(ctx context.Context, tx Tx, in StepInput[In, Cursor]) (StepResult[Cursor, Result], error)
	// External replaces Step for a step that waits on an external service: it does that work outside any transaction
	// (see External). A kind has Step or External, not both.
	External ExternalStep[In, Cursor, Result]
}

// Registered is a kind that was registered on a Runner. It starts executions of the kind.
type Registered[In, Cursor, Result any] struct {
	r *Runner
	e *entry
}

// entry is a registered kind with its types erased.
type entry struct {
	name     string
	level    Level
	phases   []string
	retry    Retry
	interval time.Duration
	timeout  time.Duration
	queue    string
	// zeroInput is the input of an execution that the process starts itself (a periodic kind): the encoded zero value.
	zeroInput json.RawMessage
	total     func(ctx context.Context, tx Tx, input json.RawMessage) (int64, error)
	// step is set for a kind with Step, external for one with External.
	step     func(ctx context.Context, tx Tx, in stepArgs) (stepOutcome, error)
	external externalPrepare
}

type stepArgs struct {
	input, cursor json.RawMessage
	total         *int64
	attempt       int
}

type stepOutcome struct {
	progress Progress
	note     json.RawMessage
	cursor   json.RawMessage
	finished bool
	result   json.RawMessage
	wait     time.Duration
}

// Register adds a kind to the runner. Register every kind before the first Start, Boot or Activity.
func Register[In, Cursor, Result any](r *Runner, k Kind[In, Cursor, Result]) (*Registered[In, Cursor, Result], error) {
	if err := k.check(); err != nil {
		return nil, err
	}
	e := &entry{name: k.Name, level: k.Level, phases: slices.Clone(k.Phases), retry: k.Retry, interval: k.Interval, timeout: k.StepTimeout, queue: queueName}
	if k.OwnQueue {
		e.queue = ownQueueName
	}
	if e.retry.Attempts <= 0 {
		e.retry.Attempts = DefaultAttempts
	}
	if e.retry.Backoff == nil {
		e.retry.Backoff = DefaultBackoff
	}
	zero, err := json.Marshal(*new(In))
	if err != nil {
		return nil, fmt.Errorf("runs: kind %q: encode the empty input: %w", k.Name, err)
	}
	e.zeroInput = zero
	if k.Total != nil {
		e.total = func(ctx context.Context, tx Tx, input json.RawMessage) (int64, error) {
			in, err := Decode[In](input)
			if err != nil {
				return 0, err
			}
			return k.Total(ctx, tx, in)
		}
	}
	if k.Step != nil {
		e.step = func(ctx context.Context, tx Tx, a stepArgs) (stepOutcome, error) { return runStep(ctx, k, tx, a) }
	} else {
		e.external = eraseExternal(k.External)
	}
	if err := r.add(e); err != nil {
		return nil, err
	}
	return &Registered[In, Cursor, Result]{r: r, e: e}, nil
}

// check reports a kind that cannot be registered.
func (k Kind[In, Cursor, Result]) check() error {
	switch {
	case k.Name == "":
		return errors.New("runs: a kind needs a name")
	case (k.Step == nil) == (k.External.prepare == nil):
		return fmt.Errorf("runs: kind %q needs a step: Step or External, one of the two", k.Name)
	case k.Level != Instance && k.Level != Environment:
		return fmt.Errorf("runs: kind %q has no level", k.Name)
	case k.StepTimeout < 0:
		return fmt.Errorf("runs: kind %q: the step timeout is not negative", k.Name)
	case k.Interval < 0 || k.Interval > 0 && k.Level != Instance:
		return fmt.Errorf("runs: kind %q: only a kind of the instance has an interval", k.Name)
	case len(slices.Compact(slices.Sorted(slices.Values(k.Phases)))) != len(k.Phases) || slices.Contains(k.Phases, ""):
		return fmt.Errorf("runs: kind %q: the phases are distinct and not empty", k.Name)
	}
	return nil
}

// runStep decodes the documents of the step, calls the kind and encodes what it returns.
func runStep[In, Cursor, Result any](ctx context.Context, k Kind[In, Cursor, Result], tx Tx, a stepArgs) (stepOutcome, error) {
	in, err := decodeStep[In, Cursor](a)
	if err != nil {
		return stepOutcome{}, err
	}
	res, err := k.Step(ctx, tx, in)
	if err != nil {
		return stepOutcome{}, err
	}
	return encodeStep(res)
}

// decodeStep reads the documents of a step into the types of the kind.
func decodeStep[In, Cursor any](a stepArgs) (StepInput[In, Cursor], error) {
	in, err := Decode[In](a.input)
	if err != nil {
		return StepInput[In, Cursor]{}, err
	}
	var cursor *Cursor
	if len(a.cursor) > 0 {
		c, err := Decode[Cursor](a.cursor)
		if err != nil {
			return StepInput[In, Cursor]{}, err
		}
		cursor = &c
	}
	return StepInput[In, Cursor]{Input: in, Cursor: cursor, Total: a.total, Attempt: a.attempt}, nil
}

// encodeStep encodes the documents a step returned.
func encodeStep[Cursor, Result any](res StepResult[Cursor, Result]) (stepOutcome, error) {
	out := stepOutcome{progress: res.Progress, finished: res.Finished, wait: res.Wait}
	var err error
	if out.progress.Note != nil {
		if out.note, err = json.Marshal(out.progress.Note); err != nil {
			return stepOutcome{}, fmt.Errorf("runs: encode note: %w", err)
		}
	}
	if res.Finished {
		out.result, err = json.Marshal(res.Result)
	} else {
		out.cursor, err = json.Marshal(res.Cursor)
	}
	if err != nil {
		return stepOutcome{}, fmt.Errorf("runs: encode step result: %w", err)
	}
	return out, nil
}

// Start queues an execution of the kind in the scope, with the input, for the caller requestedBy ("" for the system),
// and runs it. When an execution of this kind and scope is already queued or running it starts nothing and returns that
// one. The scope must be of the level of the kind.
func (k *Registered[In, Cursor, Result]) Start(ctx context.Context, scope Scope, in In, requestedBy string) (Execution, error) {
	input, err := json.Marshal(in)
	if err != nil {
		return Execution{}, fmt.Errorf("runs: encode input: %w", err)
	}
	return k.r.start(ctx, k.e, scope, input, requestedBy)
}

// StartAdmitted is Start for a caller that must decide, in the transaction of the insert, whether a new execution
// may exist (a quota): admit runs only when the execution is new, and an error from it creates nothing. It returns
// the active execution and started false when there was one, so the caller knows whether it created a run.
func (k *Registered[In, Cursor, Result]) StartAdmitted(ctx context.Context, scope Scope, in In, requestedBy string, admit AdmitFunc) (ex Execution, started bool, err error) {
	input, err := json.Marshal(in)
	if err != nil {
		return Execution{}, false, fmt.Errorf("runs: encode input: %w", err)
	}
	ex, started, err = k.r.queue(ctx, k.e, scope, input, requestedBy, time.Now(), admit)
	if started {
		k.r.Kick()
	}
	return ex, started, err
}
