package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// The omissions readers. The reference is server/analytics/omissions.repo.ts: the counts of a window come from SQL over
// the turns of the window, the list walks the window by slices of turn start time and reads each candidate turn from its
// labelled trace, so the rows are exact.

// OmissionQuery is the filters and the page of the omission readers. FromText and ToText are the bounds as the caller
// sent them: the summary echoes them.
type OmissionQuery struct {
	From, To         time.Time
	FromText, ToText string
	Agent            string
	Kind             string
	Limit            int
	Cursor           string
}

// window is the window of the reads: from raised to the retention floor.
func (q OmissionQuery) window(env db.Environment) omissionWindow {
	w := omissionWindow{From: env.RaiseToFloor(q.From), To: q.To}
	if q.Agent != "" {
		w.Agent = &q.Agent
	}
	return w
}

// withoutNestedLoops runs a read over CTEs that the planner cannot count with nested loops off (it picks a nested loop
// that rescans a CTE per row), then puts the setting back.
func withoutNestedLoops(ctx context.Context, tx db.TenantTx, read func() error) error {
	if err := tx.SetLocal(ctx, db.NestedLoops(false), db.JIT(false)); err != nil {
		return err
	}
	if err := read(); err != nil {
		return err
	}
	return tx.SetLocal(ctx, db.NestedLoops(false).Reset(), db.JIT(false).Reset())
}

// scopeC6 is why C6 cannot be shown for `stale_context` in the scope: nil when it was not asked for, the signals are
// missing, or some retrieved item has a known state.
func scopeC6(ctx context.Context, tx db.TenantTx, env db.Environment, scope C6Scope, present map[Signal]bool, wanted bool) (*why, error) {
	if !staleContextComputed || !wanted || !staleRequirementsMet(present) {
		return nil, nil
	}
	return c6Availability(ctx, tx, env, scope)
}

// loadKindReasons is why each kind is unavailable, from the signals and the retrieval probe of the environment.
func loadKindReasons(ctx context.Context, tx db.TenantTx, env db.Environment, present map[Signal]bool, c6 *why) (map[string]*why, error) {
	hasRetrieval, err := loadAnyRetrieval(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	return kindReasons(present, hasRetrieval, c6), nil
}

// OmissionSummary is the count per kind in the slice; every kind is listed, an unavailable one with its reason.
func (s *Service) OmissionSummary(ctx context.Context, c tenant.Context, environmentID string, q OmissionQuery) (out OmissionSummary, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		out, err = omissionSummary(ctx, tx, env, q)
		return err
	})
	return out, err
}

func omissionSummary(ctx context.Context, tx db.TenantTx, env db.Environment, q OmissionQuery) (OmissionSummary, error) {
	if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
		return OmissionSummary{}, err
	}
	w := q.window(env)
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return OmissionSummary{}, err
	}
	var stale *C6Aggregate
	var c6 *why
	if staleContextComputed && staleRequirementsMet(present) {
		agg, err := c6Aggregate(ctx, tx, env, C6Scope{From: &w.From, To: &w.To, Agent: w.Agent}, C6Options{})
		if err != nil {
			return OmissionSummary{}, err
		}
		stale, c6 = &agg, c6UnavailableOf(agg.Coverage)
	}
	reasons, err := loadKindReasons(ctx, tx, env, present, c6)
	if err != nil {
		return OmissionSummary{}, err
	}
	counts, err := sliceCounts(ctx, tx, env, w, availableKinds(reasons))
	if err != nil {
		return OmissionSummary{}, err
	}
	if stale != nil {
		counts["stale_context"] = stale.Stale
	}
	var agent *string
	if q.Agent != "" {
		agent = &q.Agent
	}
	return omissionSummaryOf(env.EnvironmentID, q.FromText, q.ToText, agent, reasons, counts, stale), nil
}

// sliceCounts is the omissions per kind (high confidence) over the turns of the slice, in SQL. stale_context is not
// here: it needs the lineage of every item.
func sliceCounts(ctx context.Context, tx db.TenantTx, env db.Environment, w omissionWindow, kinds []string) (map[string]int, error) {
	out := map[string]int{}
	var wanted []string
	for _, k := range kinds {
		if k != "stale_context" {
			wanted = append(wanted, k)
		}
	}
	if len(wanted) == 0 {
		return out, nil
	}
	var rows map[string]int
	err := withoutNestedLoops(ctx, tx, func() (err error) {
		rows, err = loadOmissionCounts(ctx, tx, env, w)
		return err
	})
	if err != nil {
		return nil, err
	}
	for _, k := range wanted {
		if n, ok := rows[k]; ok {
			out[k] = n
		}
	}
	return out, nil
}

// ListOmissions is the omissions of the environment, newest turn first, filtered by kind, window and agent. Unavailable
// kinds are left out and listed apart. One call reads at most maxScans candidate batches; when they run out it returns the
// items found with the cursor of where it stopped (a short page, never a lost one).
func (s *Service) ListOmissions(ctx context.Context, c tenant.Context, environmentID string, q OmissionQuery) (out OmissionPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		out, err = listOmissions(ctx, tx, env, q)
		return err
	})
	return out, err
}

func listOmissions(ctx context.Context, tx db.TenantTx, env db.Environment, q OmissionQuery) (OmissionPage, error) {
	if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
		return OmissionPage{}, err
	}
	w := q.window(env)
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return OmissionPage{}, err
	}
	c6, err := scopeC6(ctx, tx, env, C6Scope{From: &w.From, To: &w.To, Agent: w.Agent}, present, q.Kind == "" || q.Kind == "stale_context")
	if err != nil {
		return OmissionPage{}, err
	}
	reasons, err := loadKindReasons(ctx, tx, env, present, c6)
	if err != nil {
		return OmissionPage{}, err
	}
	available, unavailable := splitKinds(reasons, q.Kind)
	if len(available) == 0 {
		return OmissionPage{Items: []Omission{}, Unavailable: unavailable}, nil
	}
	scan := &omissionScan{tx: tx, env: env, q: q, w: w, kinds: available, want: wantedOf(available), items: []Omission{}}
	if q.Cursor != "" {
		p, ok := decodeOmissionPosition(q.Cursor)
		if !ok {
			return OmissionPage{}, invalidCursor()
		}
		scan.after = &p
	}
	if err := scan.run(ctx); err != nil {
		return OmissionPage{}, err
	}
	items, next := scan.page()
	return OmissionPage{Items: items, NextCursor: next, Unavailable: unavailable}, nil
}

// wantedOf is the candidate turns the available kinds look for.
func wantedOf(kinds []string) wantedKinds {
	return wantedKinds{
		NoRetrieval: hasString(kinds, "no_retrieval"),
		Failed:      hasString(kinds, "tool_failed") || hasString(kinds, "retrieval_failed"),
		Stale:       hasString(kinds, "stale_context"),
	}
}

func hasString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// omissionScan is the state of the read of one page: what it found so far and where it would continue.
type omissionScan struct {
	tx    db.TenantTx
	env   db.Environment
	q     OmissionQuery
	w     omissionWindow
	kinds []string
	want  wantedKinds
	after *omissionPosition

	items     []Omission
	positions []omissionPosition
	// resume is the position that says "everything from here down is still to read".
	resume *omissionPosition
	scans  int
}

// full is whether the page has one row over its size.
func (s *omissionScan) full() bool { return len(s.items) > s.q.Limit }

// run walks the dated turns, newest slice first, then the turns with no start time.
func (s *omissionScan) run(ctx context.Context) error {
	// Narrow first: the list walks the window by SLICES of turn start time, newest first. A slice reads the traces
	// that have an activity span in it, completes them and keeps the turns that start in the slice, so no turn is
	// read twice and the cost of one slice does not depend on the size of the window.
	lo, hi, dated, err := loadStartBounds(ctx, s.tx, s.env, s.w)
	if err != nil {
		return err
	}
	if (s.after == nil || s.after.At != nil) && dated {
		if err := s.scanDated(ctx, lo, hi); err != nil {
			return err
		}
	}
	if s.resume == nil && !s.full() {
		return s.scanUndated(ctx)
	}
	return nil
}

// page is the rows of the page and the cursor that continues it. A full page continues after its last row; a page cut
// short by the slice budget continues at the slice where the read stopped.
func (s *omissionScan) page() ([]Omission, *string) {
	items := s.items[:min(len(s.items), s.q.Limit)]
	next := s.resume
	if s.full() && len(items) > 0 {
		next = &s.positions[len(items)-1]
	}
	if next == nil {
		return items, nil
	}
	c := encodeOmissionPosition(*next)
	return items, &c
}

// firstSlice is the end of the first slice, just after the cursor (the cursor turn is read again for its later rows) or
// after the last start time, and the keyset that continues at the cursor turn.
func (s *omissionScan) firstSlice(ctx context.Context, hi string) (string, *omissionKeyset, error) {
	if s.after == nil || s.after.At == nil {
		end, err := loadSliceEnd(ctx, s.tx, hi)
		return end, nil, err
	}
	end, err := loadSliceEnd(ctx, s.tx, *s.after.At)
	return end, &omissionKeyset{At: s.after.At, Trace: s.after.Trace, Turn: s.after.Turn}, err
}

// scanDated walks the dated turns, newest slice first; the slice doubles while it finds nothing.
func (s *omissionScan) scanDated(ctx context.Context, lo, hi string) error {
	end, keyset, err := s.firstSlice(ctx, hi)
	if err != nil {
		return err
	}
	width := float64(sliceStartSeconds)
	for !s.full() {
		done, err := loadSliceDone(ctx, s.tx, end, lo)
		if err != nil || done {
			return err
		}
		if s.scans >= maxScans {
			s.resume = &omissionPosition{At: &end}
			return nil
		}
		start, err := loadSliceStart(ctx, s.tx, end, width)
		if err != nil {
			return err
		}
		if err := s.readSlice(ctx, omissionSlice{Dated: true, Lo: start, Hi: end}, keyset); err != nil {
			return err
		}
		if s.full() || s.resume != nil {
			return nil
		}
		end, keyset, width = start, nil, min(width*2, sliceMaxSeconds)
	}
	return nil
}

// readSlice reads the candidates of one dated slice, batch by batch, until the page is full or the budget is spent.
func (s *omissionScan) readSlice(ctx context.Context, slice omissionSlice, first *omissionKeyset) error {
	traces, err := loadOmissionTraces(ctx, s.tx, s.env, s.w, slice)
	if err != nil {
		return err
	}
	keyset := first
	for len(traces) > 0 {
		cands, err := s.candidates(ctx, traces, slice, keyset)
		if err != nil {
			return err
		}
		s.scans++
		if len(cands) < candidateBatch || s.full() {
			return nil
		}
		tail := cands[len(cands)-1]
		if s.scans >= maxScans {
			// Budget spent inside a slice: the cursor is the last turn read, with no row after it.
			s.resume = &omissionPosition{At: tail.At, Trace: tail.TraceID, Turn: valueOr(tail.TurnSpan, ""), Kind: "￿"}
			return nil
		}
		keyset = keysetAfter(tail, tail.At)
	}
	return nil
}

// scanUndated walks the turns with no start time, which come last.
func (s *omissionScan) scanUndated(ctx context.Context) error {
	var keyset *omissionKeyset
	if s.after != nil && s.after.At == nil {
		keyset = &omissionKeyset{Trace: s.after.Trace, Turn: s.after.Turn}
	}
	slice := omissionSlice{}
	traces, err := loadOmissionTraces(ctx, s.tx, s.env, s.w, slice)
	if err != nil {
		return err
	}
	for len(traces) > 0 && !s.full() {
		cands, err := s.candidates(ctx, traces, slice, keyset)
		if err != nil {
			return err
		}
		if len(cands) < candidateBatch {
			return nil
		}
		keyset = keysetAfter(cands[len(cands)-1], nil)
	}
	return nil
}

// keysetAfter is the keyset that continues strictly after a candidate.
func keysetAfter(tail omissionCandidate, at *string) *omissionKeyset {
	return &omissionKeyset{At: at, Trace: tail.TraceID, Turn: valueOr(tail.TurnSpan, ""), Strict: true}
}

// candidates reads one batch of candidate turns and adds their omissions to the page. The statement joins CTEs that the
// planner estimates at one row: with nested loops on it scans each CTE once per row, so they are off for it only.
func (s *omissionScan) candidates(ctx context.Context, traces []string, slice omissionSlice, keyset *omissionKeyset) ([]omissionCandidate, error) {
	var cands []omissionCandidate
	err := withoutNestedLoops(ctx, s.tx, func() (err error) {
		cands, err = loadOmissionCandidates(ctx, s.tx, s.env, s.w, traces, slice, s.want, keyset)
		return err
	})
	if err != nil || len(cands) == 0 {
		return cands, err
	}
	return cands, s.take(ctx, cands)
}

// turnOfCandidate is the labelled turn a candidate names: its turn span, or the first turn of a synthesized one.
func turnOfCandidate(traces map[string]*DetailTrace, c omissionCandidate) (TurnView, bool) {
	t, ok := traces[c.TraceID]
	if !ok {
		return TurnView{}, false
	}
	for _, v := range turnViewsOf(t) {
		if c.TurnSpan == nil || v.SpanID == *c.TurnSpan {
			return v, true
		}
	}
	return TurnView{}, false
}

// take reads the turns of the candidates and adds their omissions to the page. The turns arrive newest first, so the
// page is in order; the turn of the cursor keeps only the rows after it.
func (s *omissionScan) take(ctx context.Context, cands []omissionCandidate) error {
	ids := make([]string, len(cands))
	for i, c := range cands {
		ids[i] = c.TraceID
	}
	traces, err := loadDetailTraces(ctx, s.tx, s.env, ids)
	if err != nil {
		return err
	}
	var views []TurnView
	var read []omissionCandidate
	for _, c := range cands {
		if v, ok := turnOfCandidate(traces, c); ok {
			views, read = append(views, v), append(read, c)
		}
	}
	found, err := omissionsOfViews(ctx, s.tx, s.env, views, s.kinds)
	if err != nil {
		return err
	}
	var subjects []string
	for _, v := range views {
		for _, o := range found[v.Ref] {
			subjects = append(subjects, o.Subject)
		}
	}
	hashes, err := loadSubjectHashes(ctx, s.tx, subjects)
	if err != nil {
		return err
	}
	for i, v := range views {
		rows := found[v.Ref]
		sortOmissionsInTurn(rows, hashes)
		s.addTurnRows(omissionPosition{At: read[i].At, Trace: read[i].TraceID, Turn: v.SpanID}, rows, hashes)
	}
	return nil
}

// addTurnRows adds the rows of one turn to the page, after the cursor, until the page is one row over full.
func (s *omissionScan) addTurnRows(key omissionPosition, rows []Omission, hashes map[string]string) {
	for _, o := range rows {
		if beforeCursor(s.after, key, o, hashes[o.Subject]) {
			continue
		}
		if s.full() {
			return
		}
		s.items = append(s.items, o)
		at := key
		at.Kind, at.Subject = o.Kind, hashes[o.Subject]
		s.positions = append(s.positions, at)
	}
}

// omissionsOfViews is the omissions of these turns by turn ref, only of `kinds`. The stale items of all the turns are
// judged in one pass.
func omissionsOfViews(ctx context.Context, tx db.TenantTx, env db.Environment, views []TurnView, kinds []string) (map[string][]Omission, error) {
	set := kindSet{Available: map[string]bool{}}
	for _, k := range kinds {
		if k != "stale_context" {
			set.Available[k] = true
		}
	}
	out, err := omissionsOfTurns(ctx, tx, env, views, set)
	if err != nil {
		return nil, err
	}
	if !staleContextComputed || !hasString(kinds, "stale_context") {
		return out, nil
	}
	stale, err := staleOmissionsOf(ctx, tx, env, views)
	if err != nil {
		return nil, err
	}
	for ref, rows := range stale {
		out[ref] = append(out[ref], rows...)
	}
	return out, nil
}
