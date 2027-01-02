// Package erasure is the erasure of an end user's data by user id. The user is matched by trace: every trace where any
// span names the user (`user.id`, or a compat source) is erased whole, so the spans of third parties inside it go too.
// The scores the user gave (source end_user or api, the user as author) go as well, on any trace.
//
// A request hides the data at once (the database function deletes the `span` rows of the traces, and the projection
// skips a pending erasure's traces), so nothing depends on a job. The physical erase (tombstones in the ledger, the text
// and the rows) comes after the grace period, in the job `erasure:sweep`.
package erasure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/timekey"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
)

// Sweep limits.
const (
	// stepRows is the rows one step touches at most.
	stepRows = 1000
	// maxSteps is the steps one run takes at most: a big backlog goes on at the next runs.
	maxSteps = 200
	// dueLimit is the requests listed per run.
	dueLimit = 50
)

// ErrNoLabeler is returned by the search when no TurnLabeler was given.
var ErrNoLabeler = errors.New("erasure: the search needs a turn labeler")

// Reprojector projects the span events of traces again, in the transaction of the caller (a cancel brings the data back).
type Reprojector interface {
	Reproject(ctx context.Context, tx db.TenantTx, c ledger.Context, traceIDs []string) error
}

// TurnLabeler resolves, for traces of one environment, who owns each turn: the latest version of every span of each
// trace, labelled by the rule of the conversation pages. A trace with no span is left out. It is called with at most
// MaxTracesPerLoad traces.
type TurnLabeler interface {
	LabelTraces(ctx context.Context, tx db.TenantTx, c ledger.Context, traceIDs []string) ([]LabeledTrace, error)
}

// Service holds the use cases of the erasure module.
type Service struct {
	pool      *db.Pool
	projector Reprojector
	labeler   TurnLabeler
	trail     audit.Source
	log       *slog.Logger
	now       func() time.Time
}

// NewService returns a Service on pool. labeler may be nil: the search then fails with ErrNoLabeler, the other
// operations work. The sweep is not a job of its own: the purge sweep runs it first (see purge.Service.BeforeSweep).
func NewService(pool *db.Pool, projector Reprojector, labeler TurnLabeler, trail audit.Source, log *slog.Logger) *Service {
	return &Service{pool: pool, projector: projector, labeler: labeler, trail: trail, log: log, now: time.Now}
}

// SweepReport is Sweep as the JSON of its counts.
func (s *Service) SweepReport(ctx context.Context) (json.RawMessage, error) {
	return jobs.Report(s.Sweep(ctx))
}

func (s *Service) inProject(ctx context.Context, scope Scope, snapshot bool, fn func(ctx context.Context, tx db.TenantTx) error) error {
	return db.WithTenant(ctx, s.pool, scope.TenantID, db.Options{ProjectID: scope.ProjectID, Snapshot: snapshot},
		func(ctx context.Context, tx db.TenantTx) error {
			if err := assertProject(ctx, tx, scope); err != nil {
				return err
			}
			return fn(ctx, tx)
		})
}

// ListPending is the pending erasures of the project, oldest first, with the name of who requested each.
func (s *Service) ListPending(ctx context.Context, scope Scope) (out []PendingErasure, err error) {
	err = s.inProject(ctx, scope, true, func(ctx context.Context, tx db.TenantTx) (err error) {
		out, err = readPendingList(ctx, tx, scope)
		return err
	})
	for i := range out {
		out[i].EraseAt = purge.GraceEnd(out[i].RequestedAt)
	}
	return out, err
}

// Search is what exists for the user per environment: the scores the user gave, the traces found (or, while an erasure
// is pending, the traces it hides) and, per turn, the user's own spans, turns and conversations. The turns of other users in the same traces,
// turns that resolve to no user and spans outside any turn are reported apart (`Shared`): the erasure takes them too.
// While an erasure is pending there is nothing left to count.
func (s *Service) Search(ctx context.Context, scope Scope, userID string) (out SearchResult, err error) {
	err = s.inProject(ctx, scope, true, func(ctx context.Context, tx db.TenantTx) error {
		if s.labeler == nil {
			return ErrNoLabeler
		}
		pending, err := readPending(ctx, tx, scope, userID)
		if err != nil {
			return err
		}
		found, err := readFoundTraces(ctx, tx, scope, userID, pending != nil)
		if err != nil {
			return err
		}
		var p *Pending
		if pending != nil {
			p = &Pending{RequestedAt: pending.requestedAt, EraseAt: purge.GraceEnd(pending.requestedAt)}
		}
		out, err = s.searchEnvironments(ctx, tx, scope, userID, found, p)
		return err
	})
	return out, err
}

// searchEnvironments counts what the user owns in the traces found of each environment. While an erasure is pending the
// `span` rows are gone, so only the traces it hides are counted.
func (s *Service) searchEnvironments(ctx context.Context, tx db.TenantTx, scope Scope, userID string, found []foundEnvironment, pending *Pending) (SearchResult, error) {
	rows := make([]SearchRow, 0, len(found))
	users := []SharedUser{}
	unresolved, partial := 0, false
	for _, f := range found {
		if pending != nil {
			rows = append(rows, SearchRow{Environment: f.name, Traces: len(f.traceIDs)})
			continue
		}
		mine, err := s.endUserTurns(ctx, tx, chainOf(scope, f.id), userID, f.traceIDs)
		if err != nil {
			return SearchResult{}, err
		}
		rows = append(rows, SearchRow{
			Environment: f.name, Traces: len(f.traceIDs), Spans: mine.Spans, Conversations: mine.Conversations, Turns: mine.Turns,
			Scores: f.scores,
		})
		unresolved += mine.UnresolvedTurns
		partial = partial || mine.Partial
		for _, o := range mine.Others {
			users = append(users, SharedUser{Environment: f.name, UserRef: o.UserRef, Turns: o.Turns, Conversations: o.Conversations})
		}
	}
	return searchResult(userID, rows, users, unresolved, partial, pending), nil
}

// endUserTurns resolves the user's turns inside traceIDs (already narrowed by the end-user lookup), in chunks. At most
// MaxLabeledTraces traces are read.
func (s *Service) endUserTurns(ctx context.Context, tx db.TenantTx, c ledger.Context, userID string, traceIDs []string) (Turns, error) {
	acc := newTurnsAcc(len(traceIDs))
	ids := labeledTraceIDs(traceIDs)
	for start := 0; start < len(ids); start += MaxTracesPerLoad {
		labeled, err := s.labeler.LabelTraces(ctx, tx, c, ids[start:min(start+MaxTracesPerLoad, len(ids))])
		if err != nil {
			return Turns{}, fmt.Errorf("label traces: %w", err)
		}
		for _, t := range labeled {
			acc.addTrace(userID, t)
		}
	}
	return acc.finish(), nil
}

// Request hides the data of the user at once (see the package comment) and returns the time of the physical erase. 404
// when nothing was found, 409 when a request for the user is already pending.
func (s *Service) Request(ctx context.Context, scope Scope, userID, requestedBy string) (Result, error) {
	var environments []string
	var requestedAt time.Time
	rec, err := s.trail.For(ctx, scope.TenantID, audit.UserActor(requestedBy))
	if err != nil {
		return Result{}, err
	}
	err = s.inProject(ctx, scope, false, func(ctx context.Context, tx db.TenantTx) (err error) {
		if err := lockErasures(ctx, tx, scope.ProjectID); err != nil {
			return err
		}
		if environments, requestedAt, err = callRequest(ctx, tx, scope, userID, requestedBy); err != nil {
			return err
		}
		pending, err := readPending(ctx, tx, scope, userID)
		if err != nil || pending == nil {
			return err
		}
		return rec.Record(ctx, tx, erasureEvent(audit.ErasureRequested, scope, pending.id))
	})
	if err != nil {
		return Result{}, err
	}
	at := purge.GraceEnd(requestedAt)
	return Result{UserID: userID, Status: "pending", Environments: len(environments), EraseAt: &at}, nil
}

// Cancel cancels the pending erasure inside its grace period and before the sweep started: the data comes back, because
// only the affected traces are projected again from the ledger (which was never touched). 404 without a pending
// request, 409 once the grace period is over or the erase started.
func (s *Service) Cancel(ctx context.Context, scope Scope, userID, cancelledBy string) (Result, error) {
	var environments []string
	rec, err := s.trail.For(ctx, scope.TenantID, audit.UserActor(cancelledBy))
	if err != nil {
		return Result{}, err
	}
	err = s.inProject(ctx, scope, false, func(ctx context.Context, tx db.TenantTx) error {
		if err := lockErasures(ctx, tx, scope.ProjectID); err != nil {
			return err
		}
		pending, err := readPending(ctx, tx, scope, userID)
		if err != nil {
			return err
		}
		// Read before the cancel forgets them.
		traces, err := pendingTraces(ctx, tx, pending)
		if err != nil {
			return err
		}
		if environments, err = callCancel(ctx, tx, scope, userID, cancelledBy); err != nil {
			return err
		}
		if err := s.restore(ctx, tx, scope, environments, traces); err != nil {
			return err
		}
		// callCancel answers 404 without a pending request, so there is one here.
		return rec.Record(ctx, tx, erasureEvent(audit.ErasureCancelled, scope, pending.id))
	})
	if err != nil {
		return Result{}, err
	}
	return Result{UserID: userID, Status: "cancelled", Environments: len(environments)}, nil
}

// pendingTraces is the traces a pending request hides, by environment; none without a request.
func pendingTraces(ctx context.Context, tx db.TenantTx, pending *pendingRow) (map[string][]string, error) {
	if pending == nil {
		return nil, nil
	}
	return readErasureTraces(ctx, tx, pending.id, false)
}

// erasureEvent is the audit event of an erasure. It names the request, not the end user: the trail outlives the erasure.
func erasureEvent(action audit.Action, scope Scope, id string) audit.Event {
	return audit.Event{Action: action, ProjectID: scope.ProjectID, TargetID: id}
}

// restore projects the traces of a cancelled request again, and then deletes the conversation scores that only that
// request was keeping.
func (s *Service) restore(ctx context.Context, tx db.TenantTx, scope Scope, environments []string, traces map[string][]string) error {
	for _, id := range environments {
		if err := s.projector.Reproject(ctx, tx, chainOf(scope, id), traces[id]); err != nil {
			return fmt.Errorf("project the traces again: %w", err)
		}
	}
	_, err := s.deleteEndedScores(ctx, tx, scope, environments, "")
	return err
}

// deleteEndedScores deletes the scores of the conversations of the environments that have no turn left, and returns how
// many. A conversation with turns that another pending request hides keeps them: its cancellation brings the turns back,
// and its closing deletes and counts them. The spans of those turns are gone, so they are read from the ledger.
// closingID is the request being closed, "" for none. The transaction holds the lock of the erasures.
func (s *Service) deleteEndedScores(ctx context.Context, tx db.TenantTx, scope Scope, environments []string, closingID string) (int64, error) {
	ended, err := readScoredConversations(ctx, tx, scope, environments, true)
	if err != nil {
		return 0, err
	}
	var deleted int64
	for environmentID, refs := range ended {
		traces, err := readPendingTraces(ctx, tx, scope, environmentID, closingID)
		if err != nil {
			return 0, err
		}
		held, err := readTraceConversations(ctx, tx, scope, environmentID, traces)
		if err != nil {
			return 0, fmt.Errorf("read the hidden conversations from the ledger: %w", err)
		}
		n, err := deleteScoresOf(ctx, tx, scope, environmentID, slices.DeleteFunc(refs, func(ref string) bool {
			return slices.Contains(held, ref)
		}))
		if err != nil {
			return 0, err
		}
		deleted += n
	}
	return deleted, nil
}

// inSweep runs fn in one transaction of the project of the request, holding the lock of its erasures.
func (s *Service) inSweep(ctx context.Context, pending due, fn func(context.Context, db.TenantTx, Scope) error) error {
	scope := Scope{TenantID: pending.tenantID, ProjectID: pending.projectID}
	return db.WithTenant(ctx, s.pool, scope.TenantID, db.Options{ProjectID: scope.ProjectID},
		func(ctx context.Context, tx db.TenantTx) error {
			if err := lockErasures(ctx, tx, scope.ProjectID); err != nil {
				return err
			}
			return fn(ctx, tx, scope)
		})
}

// userConversations returns, by environment, the scored conversations that the user of the request took part in. The
// request took their spans away, so they are read from the ledger, before a step blanks its events. Nothing keeps them.
func (s *Service) userConversations(ctx context.Context, tx db.TenantTx, scope Scope, id string) (map[string][]string, error) {
	traces, err := readErasureTraces(ctx, tx, id, true)
	if err != nil {
		return nil, err
	}
	scored, err := readScoredConversations(ctx, tx, scope, slices.Sorted(maps.Keys(traces)), false)
	if err != nil {
		return nil, err
	}
	for environmentID, refs := range scored {
		taken, err := readTraceConversations(ctx, tx, scope, environmentID, traces[environmentID])
		if err != nil {
			return nil, fmt.Errorf("read the conversations of the user from the ledger: %w", err)
		}
		scored[environmentID] = slices.DeleteFunc(refs, func(ref string) bool { return !slices.Contains(taken, ref) })
	}
	return scored, nil
}

// firstStep is the first step of a run. In the same transaction it deletes every score of the conversations the user
// took part in, after the step so that the lock order holds, and closes the request when the step left nothing: then a
// score written before the closing is gone and one written after it stays.
func (s *Service) firstStep(ctx context.Context, pending due) (rows int64, complete, closed bool, err error) {
	err = s.inSweep(ctx, pending, func(ctx context.Context, tx db.TenantTx, scope Scope) error {
		conversations, err := s.userConversations(ctx, tx, scope, pending.id)
		if err != nil {
			return err
		}
		if rows, complete, err = runStep(ctx, tx, pending.id, stepRows); err != nil {
			return err
		}
		deleted, err := deleteUserConversationScores(ctx, tx, scope, conversations)
		if err != nil {
			return err
		}
		if err := addScores(ctx, tx, pending.id, deleted); err != nil || !complete {
			return err
		}
		closed, err = s.close(ctx, tx, scope, pending.id)
		return err
	})
	return rows, complete, closed, err
}

// close closes an erasure whose steps are over, and in the same transaction deletes the scores of the conversations
// left with no turn. False when a span arrived since the last step.
func (s *Service) close(ctx context.Context, tx db.TenantTx, scope Scope, id string) (bool, error) {
	traces, err := readErasureTraces(ctx, tx, id, false)
	if err != nil {
		return false, err
	}
	deleted, err := s.deleteEndedScores(ctx, tx, scope, slices.Sorted(maps.Keys(traces)), id)
	if err != nil {
		return false, err
	}
	done, err := finish(ctx, tx, id, deleted)
	if err != nil || done {
		return done, err
	}
	return false, addScores(ctx, tx, id, deleted)
}

// closeOne is close in its own transaction, for a request that took more than one step.
func (s *Service) closeOne(ctx context.Context, pending due) (closed bool, err error) {
	err = s.inSweep(ctx, pending, func(ctx context.Context, tx db.TenantTx, scope Scope) error {
		closed, err = s.close(ctx, tx, scope, pending.id)
		return err
	})
	return closed, err
}

// SweepResult is what one erasure sweep run did (the same counters as the purge sweep).
type SweepResult struct {
	Due      int   `json:"due"`
	Steps    int   `json:"steps"`
	Rows     int64 `json:"rows"`
	Finished int   `json:"finished"`
	Failed   int   `json:"failed"`
}

// Sweep is the second half of the end-user erasure: the requests past their grace period. The database lists what is due
// and does each step itself (SECURITY DEFINER functions of the purger role). A step tombstones at most stepRows ledger
// rows (or deletes that many span_text or span rows), so a big erasure takes many short transactions across runs. When a
// step reports nothing left, finish closes the request: status `done`, counts, the audit row, no user data.
func (s *Service) Sweep(ctx context.Context) (SweepResult, error) {
	var res SweepResult
	var items []due
	err := db.WithoutTenant(ctx, s.pool, txmode.Snapshot, func(ctx context.Context, tx db.Unscoped) (err error) {
		items, err = readDue(ctx, tx, dueLimit)
		return err
	})
	if err != nil {
		return res, err
	}
	res.Due = len(items)
	for _, pending := range slicesx.Rotate(items, timekey.Minute(s.now())) {
		if err := s.eraseOne(ctx, pending, &res); err != nil {
			res.Failed++
			s.log.Error("erasure sweep failed", "tenantId", pending.tenantID, "projectId", pending.projectID, "error", err.Error())
		}
		if ctx.Err() != nil || res.Steps >= maxSteps {
			break
		}
	}
	return res, nil
}

// eraseOne steps one erasure until the database says nothing is left (or the budget ends the run) and closes it.
func (s *Service) eraseOne(ctx context.Context, pending due, res *SweepResult) error {
	complete, closed := false, false
	for first := true; !complete && ctx.Err() == nil && res.Steps < maxSteps; first = false {
		res.Steps++
		var rows int64
		var err error
		if first {
			rows, complete, closed, err = s.firstStep(ctx, pending)
		} else {
			err = db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, func(ctx context.Context, tx db.Unscoped) (err error) {
				rows, complete, err = runStep(ctx, tx, pending.id, stepRows)
				return err
			})
		}
		if err != nil {
			return err
		}
		res.Rows += rows
	}
	// Not closed although complete: a span arrived since the last step, or the steps ended without the closing.
	if complete && !closed {
		var err error
		if closed, err = s.closeOne(ctx, pending); err != nil {
			return err
		}
	}
	if closed {
		res.Finished++
	}
	return nil
}
