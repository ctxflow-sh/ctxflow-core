// Package trace is the read side of the span tables: the pages of spans and traces of an environment and one trace
// with its spans. The projection module writes the tables; this one only reads them. The reference is server/trace
// (trace.service.ts, trace.repo.ts, trace.rules.ts and label.ts).
package trace

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

const (
	// statementLimit is the time a trace read may run; a longer one is cancelled and answers 503.
	statementLimit = 3 * time.Second
	// maxDetailSpans is the most spans the trace detail returns.
	maxDetailSpans = 1000
	// maxLinks is the most turns and steps listed as links of one trace.
	maxLinks = 1000
	// Rounds of the candidate walk of a spans page: each one reads four times the rows of the one before.
	maxRounds    = 3
	roundGrowth  = 4
	walkRows     = 4000
	walkMaxRows  = 256_000
	walkGrowth   = 8
	walkPerLimit = 100
	// The walk of a scoped sort starts at the rows the scope usually takes (an estimate of the spans per trace) and
	// doubles up to a budget of rows.
	scopeRowsPerTrace = 24
	scopeWalkGrowth   = 2
	scopeWalkMaxRows  = 2_000_000
)

// Service holds the use cases of the trace reads.
type Service struct {
	pool *db.Pool
	now  func() time.Time
}

// NewService returns a Service that reads from pool.
func NewService(pool *db.Pool) *Service {
	return &Service{pool: pool, now: time.Now}
}

// prepared is what a read needs before it lists: the plan, the anchor of its cursor and the projection state.
type prepared struct {
	plan     Plan
	anchor   Anchor
	indexing Indexing
}

// invalid is the 400 of a query or cursor that does not match.
func invalid(err error) error {
	switch {
	case errors.Is(err, ErrSortWindowTooLong):
		return apierr.Of(apierr.SortWindowTooLong, "", apierr.SortWindowData{Code: "sort_window_too_long"})
	case errors.Is(err, ErrInvalidQuery):
		return apierr.Of(apierr.Validation, "Invalid trace query", apierr.ValidationData{Issues: []apierr.ValidationIssue{}})
	}
	return err
}

// prepare validates the query and resolves its cursor inside the read transaction: the text sort value an anchored
// cursor names is read from the database.
func (s *Service) prepare(ctx context.Context, tx db.TenantTx, env db.Environment, q Query) (prepared, error) {
	plan, err := PlanQuery(env.EnvironmentID, q, s.now())
	if err != nil {
		return prepared{}, invalid(err)
	}
	var text []*string
	if c, ok := plan.TextCursorOf(); ok {
		if text, err = textAnchor(ctx, tx, env, q, plan.Window, c); err != nil {
			return prepared{}, err
		}
	}
	anchor, err := plan.AnchorOf(text)
	if err != nil {
		return prepared{}, invalid(err)
	}
	return prepared{plan: plan, anchor: anchor}, nil
}

// read runs fn in one transaction of the environment with the statement limit of a trace read.
func (s *Service) read(ctx context.Context, t tenant.Context, environmentID string, fn func(ctx context.Context, tx db.TenantTx, env db.Environment) error) error {
	return db.WithEnvironment(ctx, s.pool, t.TenantID, t.ProjectID, environmentID, db.EnvironmentOptions{},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			if err := tx.SetLocal(ctx, db.StatementTimeout(statementLimit)); err != nil {
				return err
			}
			return fn(ctx, tx, env)
		})
}

// page reads the query of a spans or traces page: prepare, the projection state, then list.
func (s *Service) page(ctx context.Context, t tenant.Context, environmentID string, q Query, list func(ctx context.Context, tx db.TenantTx, env db.Environment, p prepared) error) error {
	return s.read(ctx, t, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		p, err := s.prepare(ctx, tx, env, q)
		if err != nil {
			return err
		}
		ready, err := projectionReady(ctx, tx, env)
		if err != nil {
			return err
		}
		p.indexing = Indexing{State: "building"}
		if ready {
			p.indexing.State = "ready"
		}
		return list(ctx, tx, env, p)
	})
}

func windowOut(w Window) WindowOut {
	from, to := w.Strings()
	return WindowOut{From: from, To: to}
}

// ListSpans reads a page of the received spans of an environment, newest first by default.
func (s *Service) ListSpans(ctx context.Context, t tenant.Context, environmentID string, q Query) (SpanPage, error) {
	q.Type = TypeSpan
	var out SpanPage
	err := s.page(ctx, t, environmentID, q, func(ctx context.Context, tx db.TenantTx, env db.Environment, p prepared) error {
		var err error
		out, err = s.spanPage(ctx, tx, env, q, p)
		return err
	})
	return out, err
}

// spanPage reads the candidates of the page (window, filters, cursor and order, a few more than the page), drops the
// ones a later version supersedes and reads more candidates while the page is short and rows remain. After the last
// round the cursor continues after the last candidate read.
func (s *Service) spanPage(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, p prepared) (SpanPage, error) {
	limit := int(q.Limit)
	kept, resume, err := s.keptCandidates(ctx, tx, env, q, p)
	if err != nil {
		return SpanPage{}, err
	}
	cursorAt := func(c SpanCandidate) *string {
		cursor := EncodeCursor(env.EnvironmentID, TypeSpan, p.plan, q.Sort, MakeKey(q.Sort, c.Sort), c.TraceRef, c.SpanRef)
		return &cursor
	}
	page := SpanPage{Items: []SpanSummary{}, Indexing: p.indexing, Window: windowOut(p.plan.Window)}
	for i, c := range kept {
		if i == limit {
			break
		}
		page.Items = append(page.Items, c.SpanSummary)
	}
	switch {
	case len(kept) > limit:
		page.NextCursor = cursorAt(kept[limit-1])
	case resume != nil:
		page.NextCursor = cursorAt(*resume)
	}
	return page, nil
}

// keptCandidates reads rounds of candidates until the page is full or the rows run out. resume is the last candidate
// read when the rounds ran out first.
func (s *Service) keptCandidates(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, p prepared) (kept []SpanCandidate, resume *SpanCandidate, err error) {
	limit := int(q.Limit)
	candidates := (q.Limit + 1) * 2
	for round := 0; ; round++ {
		rows, err := spanCandidates(ctx, tx, env, p.plan, q, p.anchor, candidates+1)
		if err != nil {
			return nil, nil, err
		}
		more := len(rows) > int(candidates)
		if more {
			rows = rows[:candidates]
		}
		kept = kept[:0]
		for _, r := range rows {
			if !r.Superseded {
				kept = append(kept, r)
			}
		}
		if len(kept) > limit || !more {
			return kept, nil, nil
		}
		if round >= maxRounds {
			return kept, &rows[len(rows)-1], nil
		}
		candidates *= roundGrowth
	}
}

// ListTraces reads a page of the trace summaries of an environment.
func (s *Service) ListTraces(ctx context.Context, t tenant.Context, environmentID string, q Query) (Page, error) {
	q.Type = TypeTrace
	var out Page
	err := s.page(ctx, t, environmentID, q, func(ctx context.Context, tx db.TenantTx, env db.Environment, p prepared) error {
		read, err := s.traceRows(ctx, tx, env, q, p)
		if err != nil {
			return err
		}
		rows := read.rows
		out = Page{Items: []Summary{}, Indexing: p.indexing, Window: windowOut(p.plan.Window), SortScope: read.scope}
		limit := int(q.Limit)
		for i, r := range rows {
			if i == limit {
				break
			}
			out.Items = append(out.Items, r.Summary)
		}
		// A page cut short continues after its last item; a full one after the item that ends it.
		if end := min(len(rows), limit); len(rows) > limit || (read.resume && end > 0) {
			last := rows[end-1]
			cursor := EncodeCursor(env.EnvironmentID, TypeTrace, p.plan, q.Sort, MakeKey(q.Sort, last.Sort), last.TraceRef, "")
			out.NextCursor = &cursor
		}
		return nil
	})
	return out, err
}

// traceRead is the rows of a trace page (limit + 1 at most) and how far its sort reached.
type traceRead struct {
	rows  []Candidate
	scope SortScope
	// resume says the page was cut short and continues after its last row.
	resume bool
}

// traceRows reads limit + 1 trace summaries.
//
// A newest or oldest page walks the received index from the sort end for a number of rows and summarizes only the
// traces it met that match the filters (walkedTraces). A trace with a filter that the walk does not settle (few
// matches) is read from the span rows that match the filter instead (the indexes of service, status and receipt), as
// is a read of one trace id.
//
// Any other sort orders the newest SortScopeTraces traces of the window by their latest receipt: the first traces
// of a walk when there is no filter, else the traces with a matching span.
func (s *Service) traceRows(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, p prepared) (traceRead, error) {
	f := q.Filters()
	if Indexed(q.Sort) {
		if f.TraceID == nil {
			read, settled, err := s.walkedTraces(ctx, tx, env, q, p)
			if err != nil || settled {
				return read, err
			}
		}
		rows, err := tracePage(ctx, tx, env, p.plan, q, p.anchor, traceScan{})
		return traceRead{rows: rows, scope: SortScope{Among: SortScopeTraces}}, err
	}
	if f.Unfiltered() {
		return s.scopedTraces(ctx, tx, env, q, p)
	}
	rows, err := tracePage(ctx, tx, env, p.plan, q, p.anchor, traceScan{ScopeLimit: SortScopeTraces})
	return traceRead{rows: rows, scope: scopeOf(rows)}, err
}

// scopeOf is the scope of a read of every candidate: limited when the sort chose from more traces than it orders.
func scopeOf(rows []Candidate) SortScope {
	scope := SortScope{Among: SortScopeTraces}
	if len(rows) > 0 {
		scope.Limited = rows[0].ScopeTotal > SortScopeTraces
	}
	return scope
}

// walkedTraces is the page of newest or oldest, without reading the whole window: it walks the received-time index
// from the sort end for a number of rows, summarizes only the traces it met (that match the filters) and keeps the
// page when no trace it did not meet can change it. A trace it did not meet has every receipt past the last walked
// time (the edge), so its sort value is not before the edge either; the page is complete when its last row is strictly
// before it. Otherwise the walk grows.
//
// When the walk reaches its row budget: a read with filters is not settled (the caller reads the matching spans, few
// when the walk found so little); a read without filters answers the part of the page that is settled, truncated.
func (s *Service) walkedTraces(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, p prepared) (read traceRead, settled bool, err error) {
	newest := q.Sort == "newest"
	limit := int(q.Limit)
	var page []Candidate
	for rows := max(int64(walkRows), int64(limit)*walkPerLimit); rows <= walkMaxRows; rows *= walkGrowth {
		edge, err := walkEdge(ctx, tx, env, p.plan, newest, p.anchor, rows-1)
		if err != nil {
			return traceRead{}, false, err
		}
		if page, err = tracePage(ctx, tx, env, p.plan, q, p.anchor, traceScan{Walk: true, WalkNewest: newest, Edge: edge}); err != nil {
			return traceRead{}, false, err
		}
		if edge == nil || (len(page) > limit && page[limit].Beyond) {
			return traceRead{rows: page, scope: SortScope{Among: SortScopeTraces}}, true, nil
		}
	}
	if !q.Filters().Unfiltered() {
		return traceRead{}, false, nil
	}
	cut := 0
	for cut < len(page) && page[cut].Beyond {
		cut++
	}
	return traceRead{rows: page[:cut], scope: SortScope{Among: SortScopeTraces, Truncated: true}, resume: true}, true, nil
}

// scopedTraces is the page of a sort other than newest and oldest without filters: it walks the received-time index
// from the newest end until the traces past its edge are more than SortScopeTraces (or the window ends), and orders
// the newest SortScopeTraces of them. A walk that reaches its row budget first orders the traces it settled, truncated.
func (s *Service) scopedTraces(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, p prepared) (traceRead, error) {
	var read []Candidate
	for rows := int64(SortScopeTraces) * scopeRowsPerTrace; ; rows *= scopeWalkGrowth {
		edge, err := walkEdge(ctx, tx, env, p.plan, true, Anchor{}, rows-1)
		if err != nil {
			return traceRead{}, err
		}
		if read, err = tracePage(ctx, tx, env, p.plan, q, p.anchor, traceScan{Walk: true, WalkNewest: true, Edge: edge, ScopeLimit: SortScopeTraces}); err != nil {
			return traceRead{}, err
		}
		scope := scopeOf(read)
		// An empty page with a cursor says nothing of the scope: the page after the last one is not a reason to walk on.
		if edge == nil || scope.Limited || (len(read) == 0 && p.anchor.Has) {
			return traceRead{rows: read, scope: scope}, nil
		}
		if rows*scopeWalkGrowth > scopeWalkMaxRows {
			scope.Limited, scope.Truncated = true, true
			return traceRead{rows: read, scope: scope}, nil
		}
	}
}

// GetTrace reads one trace with its bounded observed spans and its links. spanRef, when the trace has it, is always
// among the spans, even when the trace has more than maxDetailSpans.
func (s *Service) GetTrace(ctx context.Context, t tenant.Context, environmentID, traceRef, spanRef string) (Detail, error) {
	var out Detail
	err := s.read(ctx, t, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		summary, ok, err := readTraceSummary(ctx, tx, env, traceRef)
		if err != nil {
			return err
		}
		if !ok {
			return apierr.NewNotFound("Trace not found")
		}
		spans, truncated, err := detailSpans(ctx, tx, env, traceRef, spanRef)
		if err != nil {
			return err
		}
		missing, err := s.missingParents(ctx, tx, env, traceRef, spans)
		if err != nil {
			return err
		}
		links, err := traceLinks(ctx, tx, env, summary.TraceID)
		if err != nil {
			return err
		}
		out = Detail{
			Summary: summary, Spans: spans, Truncated: truncated, MissingParentCount: missing,
			Observation: "observed", Links: links,
		}
		return nil
	})
	return out, err
}

// detailSpans reads the bounded spans of a trace, ordered by id; truncated when the trace has more. spanRef, when the
// trace has it, is always among them.
func detailSpans(ctx context.Context, tx db.TenantTx, env db.Environment, traceRef, spanRef string) (spans []SpanSummary, truncated bool, err error) {
	var wanted []SpanSummary
	if spanRef != "" {
		if wanted, err = readTraceSpans(ctx, tx, env, traceRef, spanRef, true, false, 1); err != nil {
			return nil, false, err
		}
	}
	room := int32(maxDetailSpans)
	if len(wanted) > 0 {
		room--
	}
	rest, err := readTraceSpans(ctx, tx, env, traceRef, spanRef, false, spanRef != "", room+1)
	if err != nil {
		return nil, false, err
	}
	spans = append(wanted, rest[:min(len(rest), int(room))]...)
	sort.Slice(spans, func(i, j int) bool { return spans[i].SpanID < spans[j].SpanID })
	return spans, len(rest) > int(room), nil
}

// missingParents counts the spans whose parent span the trace has no version of.
func (s *Service) missingParents(ctx context.Context, tx db.TenantTx, env db.Environment, traceRef string, spans []SpanSummary) (int, error) {
	seen := map[string]bool{}
	var parents []string
	for _, sp := range spans {
		if sp.ParentSpanID != nil && !seen[*sp.ParentSpanID] {
			seen[*sp.ParentSpanID] = true
			parents = append(parents, *sp.ParentSpanID)
		}
	}
	if len(parents) == 0 {
		return 0, nil
	}
	found, err := knownSpanIDs(ctx, tx, env, traceRef, parents)
	if err != nil {
		return 0, err
	}
	missing := 0
	for _, sp := range spans {
		if sp.ParentSpanID != nil && !found[*sp.ParentSpanID] {
			missing++
		}
	}
	return missing, nil
}

func startedBefore(a, b *time.Time, aID, bID string) bool {
	switch {
	case a == nil && b != nil:
		return true
	case a != nil && b == nil:
		return false
	case a != nil && !a.Equal(*b):
		return a.Before(*b)
	}
	return aID < bID
}

// traceLinks are the turns and pipeline steps of the trace traceID (raw id): the turns, and the run of each step, as
// the labelling gives them over the latest versions of its spans. Seq is null: the order of a turn in its
// conversation is not a fact of one trace.
func traceLinks(ctx context.Context, tx db.TenantTx, env db.Environment, traceID string) (Links, error) {
	links := Links{Turns: []TurnLink{}, Steps: []StepLink{}}
	loaded, err := loadTraceSpans(ctx, tx, env, []string{traceID}, WithFloor)
	if err != nil {
		return links, err
	}
	spans := loaded[traceID]
	if len(spans) == 0 {
		return links, nil
	}
	labels := LabelTrace(spans)
	turns := labels.Turns
	sort.SliceStable(turns, func(i, j int) bool {
		return startedBefore(turns[i].StartedAt, turns[j].StartedAt, turns[i].TurnSpanID, turns[j].TurnSpanID)
	})
	for _, t := range turns[:min(len(turns), maxLinks)] {
		link := TurnLink{
			Ref: TurnRefOf(traceID, t.TurnSpanID), SpanRef: SpanLinkOf(env.EnvironmentID, traceID, t.TurnSpanID).SpanRef,
		}
		if t.Conversation.Value != nil {
			ref := ConversationRefOf(env.EnvironmentID, *t.Conversation.Value)
			link.ConversationRef = &ref
		}
		links.Turns = append(links.Turns, link)
	}
	var steps []LabelSpan
	for _, sp := range spans {
		if sp.StepName != nil {
			steps = append(steps, sp)
		}
	}
	sort.SliceStable(steps, func(i, j int) bool {
		return startedBefore(steps[i].StartedAt, steps[j].StartedAt, steps[i].SpanID, steps[j].SpanID)
	})
	names, err := readPipelineNames(ctx, tx, env, traceID)
	if err != nil {
		return links, err
	}
	for _, sp := range steps[:min(len(steps), maxLinks)] {
		run := labels.Spans[sp.SpanID].Run.Value
		if run == nil {
			continue
		}
		link := StepLink{SpanRef: SpanLinkOf(env.EnvironmentID, traceID, sp.SpanID).SpanRef, RunRef: *run}
		if name, ok := names[*run]; ok {
			link.RunName = &name
		}
		links.Steps = append(links.Steps, link)
	}
	return links, nil
}

// TurnRefs returns the refs of the turns of a trace in turn order, read in the environment of the project the caller
// names. A trace with no span there, or an environment of another project, has none.
func (s *Service) TurnRefs(ctx context.Context, t tenant.Context, projectID, environmentID, traceID string) ([]string, error) {
	var refs []string
	err := s.read(ctx, t, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if env.ProjectID != projectID {
			return nil
		}
		labels, err := LabelTraces(ctx, tx, env, []string{traceID})
		if err != nil {
			return err
		}
		for _, turn := range labels[traceID].Turns {
			refs = append(refs, TurnRefOf(traceID, turn.TurnSpanID))
		}
		return nil
	})
	return refs, err
}
