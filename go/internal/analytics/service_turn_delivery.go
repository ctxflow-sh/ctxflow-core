package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The selection steps of a turn and the delivery of its items. The rule is in rules_delivery.go.

// SelectionView is one selection step of a turn: what it received, kept and left out.
type SelectionView struct {
	ID       string
	Span     trace.SpanLink
	Name     string
	Kind     string
	Reason   *string
	Status   *string
	Basis    string
	Received *int32
	Kept     int
	// Discarded are the first maxItemsPerCall items the step left out.
	Discarded          []ContextItemView
	DiscardedTruncated bool
	UnsureOrigins      []string
}

// turnDelivery is the delivery of the trace of a turn, with the rows it was computed from.
type turnDelivery struct {
	in     turnCallInput
	rows   map[string][]ItemRow
	spans  []deliverySpan
	result deliveryResult
}

func isSelectionStep(s *DetailSpan) bool {
	return s.ToolKind != nil && (*s.ToolKind == semconv.ToolKindRerank || *s.ToolKind == semconv.ToolKindSelect)
}

// loadDelivery reads the items of the tool spans of the trace and applies the rule. Without a selection step nothing can
// be left out, so only the spans of the turn are read.
func loadDelivery(ctx context.Context, tx db.TenantTx, env db.Environment, in turnCallInput) (turnDelivery, error) {
	var all, own []*DetailSpan
	hasStep := false
	for i := range in.trace.Spans {
		s := &in.trace.Spans[i]
		if s.ToolKind == nil {
			continue
		}
		hasStep = hasStep || isSelectionStep(s)
		all = append(all, s)
		if in.inTurn(s) {
			own = append(own, s)
		}
	}
	if !hasStep {
		all = own
	}
	rows, err := loadSpanItems(ctx, tx, env, all)
	if err != nil {
		return turnDelivery{}, err
	}
	out := turnDelivery{in: in, rows: rows, spans: make([]deliverySpan, len(all))}
	for i, s := range all {
		out.spans[i] = deliverySpanOf(s, rows[s.SpanID])
	}
	out.result = deliveryOf(out.spans)
	return out, nil
}

func deliverySpanOf(s *DetailSpan, rows []ItemRow) deliverySpan {
	out := deliverySpan{
		SpanID: s.SpanID, StartedAt: s.StartedAt, EndedAt: s.EndedAt, Step: isSelectionStep(s), Failed: callFailed(s),
		Received: s.SelectionReceived, Rows: make([]deliveryRow, len(rows)),
	}
	for i, r := range rows {
		out.Rows[i] = deliveryRow{Key: itemKey{Kind: r.Kind, Ref: r.ItemRef}, Dropped: r.Dropped}
	}
	return out
}

func (d turnDelivery) inTurn(spanID string) bool {
	s := d.in.trace.ByID[spanID]
	return s != nil && d.in.inTurn(s)
}

// contextRows are the items each call passed on, one more than a call shows so that a cut list is known.
func (d turnDelivery) contextRows(calls []*DetailSpan) map[string][]ItemRow {
	out := map[string][]ItemRow{}
	for _, c := range calls {
		for _, r := range d.rows[c.SpanID] {
			if !r.Dropped && len(out[c.SpanID]) <= maxItemsPerCall {
				out[c.SpanID] = append(out[c.SpanID], r)
			}
		}
	}
	return out
}

// turnSteps are the outcomes of the selection steps of the turn, in time order.
func (d turnDelivery) turnSteps() []stepOutcome {
	var out []stepOutcome
	for _, s := range d.result.Steps {
		if d.inTurn(s.SpanID) {
			out = append(out, s)
		}
	}
	return out
}

// turnItemViews are the items of each call (by call id) and the selection steps of the turn with what they left out. The
// facts of both are read at once.
func turnItemViews(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView, calls []ToolCall, items map[string][]ItemRow, delivery turnDelivery) (map[string][]ContextItemView, []SelectionView, error) {
	flat := shownItems(calls, items)
	passedOn := len(flat)
	steps := delivery.turnSteps()
	for _, step := range steps {
		for _, item := range step.Discarded[:min(len(step.Discarded), maxItemsPerCall)] {
			source := item.Source
			flat = append(flat, flatItem{ToolCall{ID: source.SpanID}, delivery.rows[source.SpanID][source.Row]})
		}
	}
	views, err := viewsOfItems(ctx, tx, env, view, flat, delivery.result)
	if err != nil {
		return nil, nil, err
	}
	byCall := map[string][]ContextItemView{}
	for i, f := range flat[:passedOn] {
		byCall[f.call.ID] = append(byCall[f.call.ID], views[i])
	}
	selections := make([]SelectionView, len(steps))
	rest := views[passedOn:]
	for i, step := range steps {
		shown := min(len(step.Discarded), maxItemsPerCall)
		selections[i] = selectionViewOf(env.EnvironmentID, delivery.in.trace.ByID[step.SpanID], step)
		selections[i].Discarded, rest = rest[:shown:shown], rest[shown:]
	}
	return byCall, selections, nil
}

// selectionViewOf is a step as the turn shows it, without its items. Its name is the selection name, else the tool name,
// else the span name.
func selectionViewOf(environmentID string, s *DetailSpan, step stepOutcome) SelectionView {
	name := s.Name
	if s.ToolName != nil && *s.ToolName != "" {
		name = *s.ToolName
	}
	if s.SelectionName != nil && *s.SelectionName != "" {
		name = *s.SelectionName
	}
	return SelectionView{
		ID: s.SpanID, Span: trace.SpanLinkOf(environmentID, s.TraceID, s.SpanID, s.Seq), Name: name, Kind: *s.ToolKind,
		Reason: s.SelectionReason, Status: shownStatus(s.ToolStatus, s.EndedAt), Basis: step.Basis, Received: s.SelectionReceived,
		Kept: step.Kept, DiscardedTruncated: len(step.Discarded) > maxItemsPerCall, UnsureOrigins: step.UnsureOrigins,
	}
}
