package trace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// The reads of the trace and span lists and of one trace. Every query pins the chain key (tenant, project,
// environment) and narrows by the window, the filters and the cursor before it looks at other versions of a span.

// timeoutMessage is what a read that ran past its time limit tells the client.
const timeoutMessage = "Trace query timed out; narrow the filters"

// readError wraps err, and turns a statement timeout into the declared UNAVAILABLE.
func readError(what string, err error) error {
	if db.IsStatementTimeout(err) {
		return apierr.New(apierr.Unavailable, timeoutMessage)
	}
	return fmt.Errorf("%s: %w", what, err)
}

// projectionReady says whether the span projection of the chain has reached its ledger head. Read only.
func projectionReady(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	row, err := New(db.Q(tx)).ProjectionState(ctx, ProjectionStateParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	if errors.Is(err, db.ErrNoRows) {
		return true, nil // no head: nothing to project
	}
	if err != nil {
		return false, readError("trace: projection state", err)
	}
	return row.LastSeq >= row.HeadSeq, nil
}

// textAnchor reads the stored text sort value of the span or trace a text-anchored cursor names, in the window: zero
// or one row (the trace has no span left in the window when it is zero); a nil value is a NULL one.
func textAnchor(ctx context.Context, tx db.TenantTx, env db.Environment, q Query, w Window, c TextCursor) ([]*string, error) {
	byName := strings.HasPrefix(q.Sort, "name_")
	var got []any
	var err error
	if q.Type == TypeSpan {
		got, err = New(db.Q(tx)).TextAnchorSpan(ctx, TextAnchorSpanParams{
			ByName: byName, TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			TraceRef: c.TraceRef, SpanRef: c.SpanRef, FromAt: w.From, ToAt: w.To,
		})
	} else {
		got, err = New(db.Q(tx)).TextAnchorTrace(ctx, TextAnchorTraceParams{
			ByName: byName, TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			TraceRef: c.TraceRef, FromAt: w.From, ToAt: w.To,
		})
	}
	if err != nil {
		return nil, readError("trace: text anchor", err)
	}
	rows := make([]*string, len(got))
	for i, v := range got {
		rows[i] = textOf(v)
	}
	return rows, nil
}

func floatOf(v any) *float64 {
	if f, ok := v.(float64); ok {
		return &f
	}
	return nil
}

func timeOf(v any) *time.Time {
	if t, ok := v.(time.Time); ok {
		return &t
	}
	return nil
}

func textOf(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func isoOf(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ISOMicros(*t)
	return &s
}

// SpanCandidate is a span read as a candidate of a page: its summary, its sort value and whether a later version of
// the span exists (so the row is not the one to show).
type SpanCandidate struct {
	SpanSummary
	Sort       SortValue
	Superseded bool
}

// spanRows reads the first maxRows candidate rows of a spans page in the order of its sort: the window, the filters
// and the keyset narrow them, and only then is each probed for a later version of its span. The four queries answer
// with the same columns.
func spanRows(ctx context.Context, tx db.TenantTx, env db.Environment, plan Plan, q Query, a Anchor, maxRows int32) ([]ListSpansNewestRow, error) {
	qs := New(db.Q(tx))
	f := q.Filters()
	var rows []ListSpansNewestRow
	var err error
	switch {
	case q.Sort == "newest" || q.Sort == "oldest":
		p := ListSpansNewestParams{
			TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: plan.Window.From, ToAt: plan.Window.To, TraceID: f.TraceID, SpanID: f.SpanID,
			HasBound: a.Has && a.IsTime, BoundAt: a.At, Service: f.Service, Status: f.Status, Term: f.Term,
			HasAfter: a.Has, AfterRef: a.Ref, AfterAt: a.At, MaxRows: maxRows,
		}
		if q.Sort == "newest" {
			rows, err = qs.ListSpansNewest(ctx, p)
			break
		}
		var oldest []ListSpansOldestRow
		oldest, err = qs.ListSpansOldest(ctx, ListSpansOldestParams(p))
		rows = slicesx.Map(oldest, func(r ListSpansOldestRow) ListSpansNewestRow { return ListSpansNewestRow(r) })
	case SortField(q.Sort) == "duration":
		var got []ListSpansByDurationRow
		got, err = qs.ListSpansByDuration(ctx, ListSpansByDurationParams{
			TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: plan.Window.From, ToAt: plan.Window.To, TraceID: f.TraceID, SpanID: f.SpanID, Service: f.Service,
			Status: f.Status, Term: f.Term, HasAfter: a.Has, AfterRef: a.Ref, AfterNull: a.Null, Ascending: Ascending(q.Sort),
			AfterNum: a.Num, MaxRows: maxRows,
		})
		rows = slicesx.Map(got, func(r ListSpansByDurationRow) ListSpansNewestRow { return ListSpansNewestRow(r) })
	default:
		var got []ListSpansByTextRow
		got, err = qs.ListSpansByText(ctx, ListSpansByTextParams{
			Field: SortField(q.Sort), TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			FromAt: plan.Window.From, ToAt: plan.Window.To, TraceID: f.TraceID, SpanID: f.SpanID, Service: f.Service,
			Status: f.Status, Term: f.Term, HasAfter: a.Has, AfterRef: a.Ref, AfterNull: a.Null, Ascending: Ascending(q.Sort),
			AfterTxt: a.Txt, MaxRows: maxRows,
		})
		rows = slicesx.Map(got, func(r ListSpansByTextRow) ListSpansNewestRow { return ListSpansNewestRow(r) })
	}
	if err != nil {
		return nil, readError("trace: list spans", err)
	}
	return rows, nil
}

// spanCandidates is spanRows as candidates of a page.
func spanCandidates(ctx context.Context, tx db.TenantTx, env db.Environment, plan Plan, q Query, a Anchor, maxRows int32) ([]SpanCandidate, error) {
	rows, err := spanRows(ctx, tx, env, plan, q, a, maxRows)
	if err != nil {
		return nil, err
	}
	out := make([]SpanCandidate, len(rows))
	for i, r := range rows {
		out[i] = SpanCandidate{
			TraceRef: r.TraceRef, SpanRef: r.SpanRef, LedgerSeq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, ParentSpanID: r.ParentSpanID,
			Name: r.Name, Kind: r.Kind, ServiceName: r.ServiceName, ScopeName: r.ScopeName, ScopeVersion: r.ScopeVersion,
			StartedAt: isoOf(r.StartedAt), EndedAt: isoOf(r.EndedAt), ReceivedAt: ISOMicros(r.ReceivedAt),
			DurationMs: r.DurationMs, Status: r.Status,
			Sort:       SortValue{Time: r.ReceivedAt, Num: floatOf(r.SortNum), Text: textOf(r.SortTxt)},
			Superseded: r.Superseded,
		}
		if t := out[i].Sort.Text; t != nil {
			out[i].Sort.Status = *t
		}
	}
	return out, nil
}

// traceCols are the columns of a trace summary as the queries return them.
type traceCols struct {
	TraceRef       string
	TraceID        string
	FirstStartedAt any
	LastEndedAt    any
	LastReceivedAt any
	DurationMs     any
	SpanCount      int32
	ErrorCount     int32
	RootCount      int32
	ServiceNames   []string
	SpanNames      []string
	Name           string
}

func (c traceCols) summary() Summary {
	received := time.Time{}
	if t := timeOf(c.LastReceivedAt); t != nil {
		received = *t
	}
	return Summary{
		TraceRef: c.TraceRef, TraceID: c.TraceID, FirstStartedAt: isoOf(timeOf(c.FirstStartedAt)),
		LastEndedAt: isoOf(timeOf(c.LastEndedAt)), LastReceivedAt: ISOMicros(received), DurationMs: floatOf(c.DurationMs),
		SpanCount: int(c.SpanCount), ErrorCount: int(c.ErrorCount), RootCount: int(c.RootCount),
		ServiceNames: slicesx.NonNil(c.ServiceNames), SpanNames: slicesx.NonNil(c.SpanNames), Name: c.Name,
	}
}

// Candidate is a trace summary of a page with its sort value.
type Candidate struct {
	Summary
	Sort SortValue
	// Beyond says (for a walked page) that the summary is past the edge of the walk.
	Beyond bool
	// ScopeTotal is how many traces a scoped sort chose from (0 when the sort has no scope).
	ScopeTotal int
}

func candidateOf(r ListTracesRow) Candidate {
	c := traceCols{
		TraceRef: r.TraceRef, TraceID: r.TraceID, FirstStartedAt: r.FirstStartedAt, LastEndedAt: r.LastEndedAt,
		LastReceivedAt: r.LastReceivedAt, DurationMs: r.DurationMs, SpanCount: r.SpanCount, ErrorCount: r.ErrorCount,
		RootCount: r.RootCount, ServiceNames: r.ServiceNames, SpanNames: r.SpanNames, Name: r.Name,
	}
	out := Candidate{Summary: c.summary()}
	if t := timeOf(r.LastReceivedAt); t != nil {
		out.Sort.Time = *t
	}
	out.Sort.Num, out.Sort.Text = floatOf(r.SortNum), textOf(r.SortTxt)
	out.Beyond = r.Beyond == true
	out.ScopeTotal = int(r.ScopeTotal)
	return out
}

// micros is the Unix time in microseconds, how a timestamp parameter reaches a query on a derived column.
func micros(t time.Time) int64 { return t.UnixMicro() }

// traceScan says how a read of trace summaries finds its candidate traces and how far its sort reaches.
type traceScan struct {
	// Walk takes the candidates from a walk of the received index (the traces with a span past Edge, every trace
	// when Edge is nil); otherwise from the span rows that match the filters.
	Walk bool
	// WalkNewest is the direction of the walk.
	WalkNewest bool
	Edge       *time.Time
	// ScopeLimit, when positive, sorts only the newest ScopeLimit traces (of those past the edge of a walk).
	ScopeLimit int32
	// Scored, when set, takes the candidates from these trace ids instead (the traces of a selective score filter).
	Scored []string
}

// tracePage reads one page (limit + 1 rows) of trace summaries in the two phases of ListTraces: the candidate
// traces by scan, then the exact filter, the scope, the cursor and the page over their latest spans.
func tracePage(ctx context.Context, tx db.TenantTx, env db.Environment, plan Plan, q Query, a Anchor, scan traceScan) ([]Candidate, error) {
	f := q.Filters()
	kind := "txt"
	switch KindOf(q.Sort) {
	case KeyTimestamp:
		kind = "ts"
	case KeyNumber:
		kind = "num"
	case KeyStatus, KeyText:
		// Stays "txt".
	}
	source := "index"
	if scan.Walk {
		source = "walk"
	}
	var chosen int32
	if scan.ScopeLimit > 0 && !scan.Walk && scan.Scored == nil {
		chosen = scan.ScopeLimit + 1
	}
	var edgeUs int64
	if scan.Edge != nil {
		edgeUs = micros(*scan.Edge)
	}
	// Only the score filter reads the scores, so only it needs the authors a pending erasure hides.
	hidden := db.HiddenAuthors{}
	if q.Score.Set() {
		var err error
		if hidden, err = db.HiddenScoreAuthors(ctx, tx, env.TenantID, env.ProjectID); err != nil {
			return nil, readError("trace: hidden score authors", err)
		}
	}
	rows, err := New(db.Q(tx)).ListTraces(ctx, ListTracesParams{
		Source: source, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FloorAt: env.ReceivedFrom(),
		FromAt: plan.Window.From, ToAt: plan.Window.To, HasBound: scan.Walk && a.Has && a.IsTime, WalkNewest: scan.WalkNewest, BoundAt: a.At,
		HasEdge: scan.Edge != nil, EdgeUs: edgeUs, TraceID: f.TraceID, Service: f.Service, Status: f.Status, Term: f.Term,
		Field: SortField(q.Sort), ScopeLimit: scan.ScopeLimit, ChosenLimit: chosen, Kind: kind, Ascending: Ascending(q.Sort), HasAfter: a.Has,
		AfterNull: a.Null, AfterRef: a.Ref, AfterUs: micros(a.At), AfterNum: a.Num, AfterTxt: a.Txt, PageLimit: plan.Limit + 1,
		ScoreField: ptrx.NilIfZero(q.Score.FieldID), ScoreSource: ptrx.NilIfZero(q.Score.Source), ScoreMin: q.Score.Min,
		ScoreMax: q.Score.Max, ScoredTraces: scan.Scored, ScoreFloor: env.ReceivedFrom(), HiddenAuthors: hidden,
	})
	if err != nil {
		return nil, readError("trace: list traces", err)
	}
	out := make([]Candidate, len(rows))
	for i, r := range rows {
		out[i] = candidateOf(r)
	}
	return out, nil
}

// walkEdge is the time of the first row left out by a walk of skip rows of the received index from the sort end; none
// when the walk reaches the end of the range.
func walkEdge(ctx context.Context, tx db.TenantTx, env db.Environment, plan Plan, newest bool, a Anchor, skip int64) (*time.Time, error) {
	qs := New(db.Q(tx))
	var at time.Time
	var err error
	if newest {
		at, err = qs.WalkEdgeNewest(ctx, WalkEdgeNewestParams{
			TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: plan.Window.From,
			ToAt: plan.Window.To, HasBound: a.Has && a.IsTime, BoundAt: a.At, Skip: skip,
		})
	} else {
		at, err = qs.WalkEdgeOldest(ctx, WalkEdgeOldestParams{
			TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, FromAt: plan.Window.From,
			ToAt: plan.Window.To, HasBound: a.Has && a.IsTime, BoundAt: a.At, Skip: skip,
		})
	}
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, readError("trace: walk edge", err)
	}
	return &at, nil
}

// walkMatched walks rows spans that match f from the newest end of the received index: the time of the last one read
// (the edge; none when the range holds fewer) and how many traces have a matching row after it.
func walkMatched(ctx context.Context, tx db.TenantTx, env db.Environment, plan Plan, rows int64, f Filters) (edge *time.Time, traces int, err error) {
	r, err := New(db.Q(tx)).MatchedWalk(ctx, MatchedWalkParams{
		TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		FromAt: plan.Window.From, ToAt: plan.Window.To, WalkRows: rows, TraceID: f.TraceID, Service: f.Service, Status: f.Status, Term: f.Term,
	})
	if err != nil {
		return nil, 0, readError("trace: matched walk", err)
	}
	return timeOf(r.EdgeAt), int(r.Traces), nil
}

// readTraceSummary reads the summary of one trace over the latest version of each of its spans; false when it has none.
func readTraceSummary(ctx context.Context, tx db.TenantTx, env db.Environment, traceRef string) (Summary, bool, error) {
	r, err := New(db.Q(tx)).TraceSummary(ctx, TraceSummaryParams{
		TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceRef: traceRef,
	})
	if errors.Is(err, db.ErrNoRows) {
		return Summary{}, false, nil
	}
	if err != nil {
		return Summary{}, false, readError("trace: summary", err)
	}
	return traceCols(r).summary(), true, nil
}

// readTraceSpans reads the latest version of the spans of a trace by span id: only spanRef, or every span but it, or all.
func readTraceSpans(ctx context.Context, tx db.TenantTx, env db.Environment, traceRef, spanRef string, only, without bool, maxRows int32) ([]SpanSummary, error) {
	rows, err := New(db.Q(tx)).TraceSpans(ctx, TraceSpansParams{
		TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceRef: traceRef,
		OnlySpan: only, SpanRef: spanRef, WithoutSpan: without, MaxRows: maxRows,
	})
	if err != nil {
		return nil, readError("trace: spans", err)
	}
	out := make([]SpanSummary, len(rows))
	for i, r := range rows {
		out[i] = SpanSummary{
			TraceRef: r.TraceRef, SpanRef: r.SpanRef, LedgerSeq: r.Seq, TraceID: r.TraceID, SpanID: r.SpanID, ParentSpanID: r.ParentSpanID,
			Name: r.Name, Kind: r.Kind, ServiceName: r.ServiceName, ScopeName: r.ScopeName, ScopeVersion: r.ScopeVersion,
			StartedAt: isoOf(r.StartedAt), EndedAt: isoOf(r.EndedAt), ReceivedAt: ISOMicros(r.ReceivedAt),
			DurationMs: r.DurationMs, Status: r.Status,
		}
	}
	return out, nil
}

// knownSpanIDs are the ids among spanIDs that the trace holds a span (of any version) for.
func knownSpanIDs(ctx context.Context, tx db.TenantTx, env db.Environment, traceRef string, spanIDs []string) (map[string]bool, error) {
	ids, err := New(db.Q(tx)).SpanIdsOfTrace(ctx, SpanIdsOfTraceParams{
		TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceRef: traceRef, SpanIds: spanIDs,
	})
	if err != nil {
		return nil, readError("trace: span ids", err)
	}
	found := make(map[string]bool, len(ids))
	for _, id := range ids {
		found[id] = true
	}
	return found, nil
}

// LabelledTraces are the latest spans of traces, by trace id, in the order the labelling reads them.
type LabelledTraces map[string][]LabelSpan

// SpanFloor says whether a labelling read hides the spans received before the retention floor.
type SpanFloor bool

const (
	// WithFloor hides the spans below the retention floor of the environment: every reader of the API.
	WithFloor SpanFloor = true
	// WholeLedger reads every span of the environment: the erasure search, which does not apply the retention floor.
	WholeLedger SpanFloor = false
)

// LoadLabelSpans reads the latest version of every span of the traces, in batches (a few traces, already narrowed;
// never a window). It is the one loader of the spans the per-trace labelling reads.
func LoadLabelSpans(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string, floor SpanFloor) (LabelledTraces, error) {
	out := LabelledTraces{}
	for start := 0; start < len(traceIDs); start += maxTracesPerLoad {
		loaded, err := loadTraceSpans(ctx, tx, env, traceIDs[start:min(start+maxTracesPerLoad, len(traceIDs))], floor)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, loaded)
	}
	return out, nil
}

// loadTraceSpans reads one batch of LoadLabelSpans.
func loadTraceSpans(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string, floor SpanFloor) (LabelledTraces, error) {
	floorAt := time.Unix(0, 0).UTC()
	if floor == WithFloor {
		floorAt = env.ReceivedFrom()
	}
	rows, err := New(db.Q(tx)).LabelSpans(ctx, LabelSpansParams{
		TenantID: env.TenantID, FloorAt: floorAt, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs,
	})
	if err != nil {
		return nil, readError("trace: label spans", err)
	}
	out := LabelledTraces{}
	for _, r := range rows {
		out[r.TraceID] = append(out[r.TraceID], LabelSpan(r))
	}
	return out, nil
}

// readPipelineNames are the names of the pipelines the spans of a trace name, by pipeline ref.
func readPipelineNames(ctx context.Context, tx db.TenantTx, env db.Environment, traceID string) (map[string]string, error) {
	rows, err := New(db.Q(tx)).PipelineNames(ctx, PipelineNamesParams{
		TenantID: env.TenantID, FloorAt: env.ReceivedFrom(), ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceID: traceID,
	})
	if err != nil {
		return nil, readError("trace: pipeline names", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.PipelineRef] = r.Name
	}
	return out, nil
}

// maxTracesPerLoad is the most traces one labelling read takes.
const maxTracesPerLoad = 100

// LabelTraces labels each of the traces (raw trace ids): the labels of the latest versions of its spans. A trace with
// no span in the environment has no entry. Run it on a few traces that are already narrowed, never on a window.
func LabelTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]Labels, error) {
	loaded, err := LoadLabelSpans(ctx, tx, env, traceIDs, WithFloor)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Labels, len(loaded))
	for id, spans := range loaded {
		out[id] = LabelTrace(spans)
	}
	return out, nil
}
