package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The head rows of a page of calls. A head row is the row a call is listed by: the latest version of a tool row that is
// not the server or transport row of a call that a client row holds. A page is taken from the rows in order, so it never
// builds every call of the window first.

// headsRead is the head rows read and, when the budget ended the read before the page was full, where the next page starts.
type headsRead struct {
	rows   []headRow
	resume *keyset
}

// headsFunc reads the first n head rows of a scope in page order after a position.
type headsFunc func(ctx context.Context, sc headScope, n int, at *keyset) ([]headRow, error)

// headReader reads the head rows of the calls list for one query.
type headReader struct {
	tx    db.TenantTx
	env   db.Environment
	q     ActionsQuery
	win   headWindow
	after *keyset
}

func (r *headReader) heads(ctx context.Context, sc headScope, n int, at *keyset) ([]headRow, error) {
	return loadHeads(ctx, r.tx, r.env, r.win, sc, n, at)
}

// readCallHeads is the head rows of a page of calls. A user (with or without an agent): narrowed by the user's traces,
// with the agent tested per row, and kept by the user of their call. The unattributed bucket with an agent: narrowed by
// the agent first, then kept by the user of the call. Otherwise by the window alone.
func (r *headReader) readCallHeads(ctx context.Context) (headsRead, error) {
	userScope := r.q.User != "" || r.q.Unattributed
	want := r.q.Limit + 1
	switch {
	case r.q.Agent != "" && r.q.User == "":
		// Narrow by the agent first; for the unattributed bucket the rows it finds are then kept by the user of their call.
		heads := r.heads
		maxBatch := agentMaxBatch
		if userScope {
			maxBatch = userAgentMaxBatch
			heads = func(ctx context.Context, sc headScope, n int, at *keyset) ([]headRow, error) {
				kept, err := r.matchingHeads(ctx, r.heads, sc, n, at, 0)
				return kept.rows, err
			}
		}
		return r.agentHeads(ctx, want, heads, maxBatch)
	case userScope:
		return r.matchingHeads(ctx, r.heads, headScope{}, want, r.after, userHeadsBudget)
	default:
		rows, err := r.heads(ctx, headScope{}, want, r.after)
		return headsRead{rows: rows}, err
	}
}

// agentHeads is the head rows of a page of the calls of one agent (no user), newest first, at most n, and `resume`: when
// the budget ran out before the page was full, the arrival time of the scanned boundary; the next page starts strictly
// below it.
//
//  1. Exact ordered read over the newest agentTopRows activity rows of the window (before the cursor): a page of a common
//     agent is there, in a few ms.
//  2. Else, in batches that grow by 4 up to maxBatch: (a) the newest tool rows of the window in a trace with an agent span
//     of that agent that contains them in time (a superset of the exact test), with nested loops off; (b) the exact head
//     rows among the traces and time range of the batch. Stops at n rows, when (a) runs out, or when the largest batch does
//     not fill the page (a short page with `resume`, never a lost one).
func (r *headReader) agentHeads(ctx context.Context, n int, heads headsFunc, maxBatch int) (headsRead, error) {
	top, err := heads(ctx, headScope{Top: true}, n, r.after)
	if err != nil {
		return headsRead{}, err
	}
	if len(top) >= n {
		return headsRead{rows: top}, nil
	}
	var found []headRow
	batch := agentFirstBatch
	var le, lt *string
	if r.after != nil {
		le = &r.after.Time
	}
	for {
		candidates, err := r.candidates(ctx, le, lt, batch)
		if err != nil {
			return headsRead{}, err
		}
		if len(candidates) == 0 {
			return headsRead{rows: found}, nil
		}
		last := candidates[len(candidates)-1]
		more, err := heads(ctx, headScope{TraceIDs: candidateTraces(candidates), RecvGE: &last.ReceivedAt, RecvLT: lt}, n-len(found), r.after)
		if err != nil {
			return headsRead{}, err
		}
		found = append(found, more...)
		if len(found) >= n || len(candidates) < batch {
			return headsRead{rows: found}, nil
		}
		if batch >= maxBatch {
			return headsRead{rows: found, resume: &keyset{Time: last.ReceivedAt}}, nil
		}
		le, lt = nil, &last.ReceivedAt
		batch = min(batch*4, maxBatch)
	}
}

// candidates is the batch of candidate rows below the bounds, read with nested loops off.
func (r *headReader) candidates(ctx context.Context, le, lt *string, batch int) (found []agentCandidate, err error) {
	err = withoutNestedLoops(ctx, r.tx, func() (err error) {
		found, err = loadAgentCandidates(ctx, r.tx, r.env, r.win, r.q.Agent, le, lt, batch)
		return err
	})
	return found, err
}

// candidateTraces is the distinct traces of the candidate rows, in order.
func candidateTraces(candidates []agentCandidate) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range candidates {
		if !seen[c.TraceID] {
			seen[c.TraceID] = true
			out = append(out, c.TraceID)
		}
	}
	return out
}

// keepAsked is the head rows whose call has the asked user.
func (r *headReader) keepAsked(ctx context.Context, rows []headRow) ([]headRow, error) {
	users, err := r.callUsers(ctx, distinctTraces(rows))
	if err != nil {
		return nil, err
	}
	var kept []headRow
	for _, h := range rows {
		if u, known := users[h.TraceID+"|"+h.SpanID]; known && r.isAsked(u) {
			kept = append(kept, h)
		}
	}
	return kept, nil
}

// matchingHeads is the first n head rows of `heads`, in page order after `from`, whose call has the user asked for or
// none (the unattributed bucket). The user of a call is that of the calls build: rows are read in rounds that grow, the
// calls of their traces are built and the matching rows kept, until n are kept or the source is spent. With a budget of
// rows to read the read stops when it is spent and `resume` is the position of the last row read: the next page starts
// right after it (no row twice, none lost; a short page with `resume` is valid). For a user the rows are narrowed to the
// traces that name it first.
func (r *headReader) matchingHeads(ctx context.Context, heads headsFunc, sc headScope, n int, from *keyset, budget int) (headsRead, error) {
	if r.q.User != "" {
		sc.User = &r.q.User
	}
	var kept []headRow
	at := from
	round := max(n, userHeadsFirst)
	spent := 0
	for {
		rows, err := heads(ctx, sc, round, at)
		if err != nil {
			return headsRead{}, err
		}
		spent += len(rows)
		matched, err := r.keepAsked(ctx, rows)
		if err != nil {
			return headsRead{}, err
		}
		kept = append(kept, matched...)
		if len(rows) == 0 || len(kept) >= n || len(rows) < round {
			return headsRead{rows: kept[:min(len(kept), n)]}, nil
		}
		last := rows[len(rows)-1]
		at = &keyset{Time: last.ReceivedAt, Ref: last.SpanRef}
		if budget > 0 && spent >= budget {
			return headsRead{rows: kept, resume: at}, nil
		}
		round = min(round*4, userHeadsMax)
	}
}

// isAsked is whether the user of a call is the asked one: the user, or none for the unattributed bucket.
func (r *headReader) isAsked(user *string) bool {
	if r.q.User != "" {
		return user != nil && *user == r.q.User
	}
	return user == nil
}

// callUsers is the user of each call of the traces, by `trace|span id` of each of its rows.
func (r *headReader) callUsers(ctx context.Context, traceIDs []string) (map[string]*string, error) {
	users := map[string]*string{}
	for start := 0; start < len(traceIDs); start += maxCallUserTraces {
		part := traceIDs[start:min(start+maxCallUserTraces, len(traceIDs))]
		rows, err := loadCallUsers(ctx, r.tx, r.env, part)
		if err != nil {
			return nil, err
		}
		for _, c := range rows {
			for _, id := range c.SpanIDs {
				users[c.TraceID+"|"+id] = c.UserRef
			}
		}
	}
	return users, nil
}

// maxCallUserTraces is the traces whose call users one statement reads.
const maxCallUserTraces = 100
