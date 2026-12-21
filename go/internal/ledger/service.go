package ledger

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// AppendInfo tells a hook where the chain stood and where it stands.
type AppendInfo struct {
	PreviousHeadSeq int64
	HeadSeq         int64
}

// AppendHook is work that must commit with an append (or roll it back by returning an error), on the same
// transaction: spanSeqs[i] is the seq given to batch.Spans[i]. It must not write evidence.
type AppendHook func(ctx context.Context, tx db.TenantTx, spanSeqs []int64, info AppendInfo) error

// ComposeHooks runs the hooks in order, within the same transaction; nil hooks are skipped.
func ComposeHooks(hooks ...AppendHook) AppendHook {
	return func(ctx context.Context, tx db.TenantTx, spanSeqs []int64, info AppendInfo) error {
		for _, h := range hooks {
			if h == nil {
				continue
			}
			if err := h(ctx, tx, spanSeqs, info); err != nil {
				return err
			}
		}
		return nil
	}
}

// Service holds the use cases of the ledger.
type Service struct {
	pool *db.Pool
	now  func() time.Time
	// verifyDeadline is the total time the synchronous verification may take; zero means no limit of its own.
	verifyDeadline time.Duration
}

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool, now: time.Now}
}

// WithVerifyDeadline limits the whole of a synchronous verification (Verify) to d: a statement timeout limits each
// statement, and the check reads the chain page by page, so a long chain would otherwise run for as long as it needs.
func (s *Service) WithVerifyDeadline(d time.Duration) *Service {
	s.verifyDeadline = d
	return s
}

// Result is what an append did: the events appended and the new head seq.
type Result struct {
	Appended int
	HeadSeq  int64
}

// Append appends a batch to the chain in one transaction: the resource and scope events that the chain does not hold
// yet (looked up by content hash), then the spans. Serialization and hashing of payloads happen before the chain
// lock; under the lock only seq, time and the chain hash are added. Resources and scopes are reused only within the
// UTC day of the receive time (day epoch): the resource and scope events of a span are always in the same UTC day as
// the span. hook runs last, in the same transaction. A failed call appends nothing.
func (s *Service) Append(ctx context.Context, c Context, batch Batch, hook AppendHook) (Result, error) {
	prepared, err := Prepare(batch)
	if err != nil {
		return Result{}, err
	}
	var result Result
	err = db.WithTenant(ctx, s.pool, c.TenantID, db.Options{ProjectID: c.ProjectID}, func(ctx context.Context, tx db.TenantTx) error {
		result, err = s.appendPrepared(ctx, tx, c, prepared, hook)
		return err
	})
	return result, err
}

func (s *Service) appendPrepared(ctx context.Context, tx db.TenantTx, c Context, prepared PreparedBatch, hook AppendHook) (Result, error) {
	head, err := lockHead(ctx, tx, c)
	if err != nil {
		return Result{}, err
	}
	// Read after the lock is taken. The head row is locked until commit and every append of the chain runs under it,
	// so no other append adds events between knownContent and the insert, and receivedAt follows the order of the
	// chain (up to the clock differences of the app processes). That is what makes the day epoch of the content sound.
	receivedAt := s.now().UTC().Truncate(time.Millisecond)
	known, err := knownContent(ctx, tx, c, receivedAt, prepared.Resources, prepared.Scopes)
	if err != nil {
		return Result{}, err
	}
	events := newEvents(prepared, known)
	rows, newHead := ChainRows(c, events, head, receivedAt)
	if err := writeRows(ctx, tx, c, rows, events, newHead, receivedAt, len(prepared.Spans)); err != nil {
		return Result{}, err
	}
	// Spans are the last events of the batch, in batch order.
	first := newHead.Seq - int64(len(prepared.Spans)) + 1
	// The trace lookup of the end users named in the spans, in the same transaction; a trigger adds the trace to a
	// pending erasure of the user. Before the hooks, which read it.
	if err := saveEndUserTraces(ctx, tx, c, EndUserRows(c, prepared.Spans, first)); err != nil {
		return Result{}, err
	}
	if hook != nil {
		seqs := make([]int64, len(prepared.Spans))
		for i := range seqs {
			seqs[i] = first + int64(i)
		}
		if err := hook(ctx, tx, seqs, AppendInfo{PreviousHeadSeq: head.Seq, HeadSeq: newHead.Seq}); err != nil {
			return Result{}, fmt.Errorf("ledger: append hook: %w", err)
		}
	}
	return Result{Appended: len(rows), HeadSeq: newHead.Seq}, nil
}

// newEvents are the events to append: the resources and scopes the chain does not hold yet, then the spans.
func newEvents(prepared PreparedBatch, known map[string]struct{}) []PreparedEvent {
	var events []PreparedEvent
	for _, list := range [][]PreparedEvent{prepared.Resources, prepared.Scopes} {
		for _, e := range list {
			if _, ok := known[e.ContentHash]; !ok {
				events = append(events, e)
			}
		}
	}
	return append(events, prepared.Spans...)
}

// writeRows inserts the chain rows, moves the head and adds the spans to the month counter, in one transaction under
// the head lock, so the counter never drifts from the chain.
func writeRows(ctx context.Context, tx db.TenantTx, c Context, rows []NewEvent, events []PreparedEvent, head Head, receivedAt time.Time, spans int) error {
	canonical := make([]string, len(events))
	for i, e := range events {
		canonical[i] = e.Canonical
	}
	if err := insertEvents(ctx, tx, c, rows, canonical); err != nil {
		return err
	}
	if len(rows) > 0 {
		if err := updateHead(ctx, tx, c, head); err != nil {
			return err
		}
	}
	if spans > 0 {
		return countSpans(ctx, tx, c, receivedAt, spans)
	}
	return nil
}

// Verification is the result of a chain verification.
type Verification struct {
	// OK is false when Failure is set.
	OK bool
	// Checked is the events checked: those after the retention floor up to the head.
	Checked int64
	// Floor is the seq of the retention floor; nil for a chain never cut.
	Floor   *int64
	Failure *Failure
}

// Verify checks the chain from its retention floor to its head in one snapshot: gapless seq, prev_hash links, hashes,
// the columns derived from the payloads, that every span references a resource and a scope stored earlier (and still
// stored), and the head. It reads the whole remaining chain and writes nothing.
//
// admit runs once the environment is known to exist for the caller and before any of the chain is read: an error from
// it (a usage limit) stops the verification. A nil admit admits. A check that runs past the statement timeout or past the
// total deadline of the service fails with UNAVAILABLE and a message that says the chain is too long to verify in one
// request (the verification in the background has no such limit).
func (s *Service) Verify(ctx context.Context, tenantID, limitProjectID, environmentID string, admit func(ctx context.Context) error) (out Verification, err error) {
	if admit != nil {
		// Resolve the environment first, in its own short transaction: no unit is taken for a 404.
		err = db.WithEnvironment(ctx, s.pool, tenantID, limitProjectID, environmentID, db.EnvironmentOptions{Snapshot: true},
			func(context.Context, db.TenantTx, db.Environment) error { return nil })
		if err == nil {
			err = admit(ctx)
		}
		if err != nil {
			return Verification{}, err
		}
	}
	if s.verifyDeadline > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, s.verifyDeadline)
		defer cancel()
	}
	err = db.WithEnvironment(ctx, s.pool, tenantID, limitProjectID, environmentID, db.EnvironmentOptions{Snapshot: true},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			out, err = verifyChain(ctx, tx, Context{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID})
			return err
		})
	return out, verifyTimeout(err)
}

func verifyChain(ctx context.Context, tx db.TenantTx, c Context) (Verification, error) {
	floor, err := readFloor(ctx, tx, c)
	if err != nil {
		return Verification{}, err
	}
	state := NewVerifyState(floor)
	for {
		page, err := readPage(ctx, tx, c, state.ExpectedSeq-1)
		if err != nil {
			return Verification{}, err
		}
		if len(page) == 0 {
			break
		}
		for _, row := range page {
			if f := state.Verify(c, row); f != nil {
				return Verification{Failure: f}, nil
			}
		}
	}
	head, err := readHead(ctx, tx, c)
	if err != nil {
		return Verification{}, err
	}
	length := state.ExpectedSeq - 1
	if head.Seq != length || !sameText(head.Hash, state.PrevHash) {
		return Verification{Failure: &Failure{Seq: length, Reason: "chain head mismatch"}}, nil
	}
	out := Verification{OK: true, Checked: length}
	if floor != nil {
		out.Floor = &floor.Seq
		out.Checked -= floor.Seq
	}
	return out, nil
}
