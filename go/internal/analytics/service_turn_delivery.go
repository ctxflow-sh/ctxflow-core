package analytics

import (
	"context"
	"slices"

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
	// Discarded are the items the step left out, UnsureOrigins the spans it could not decide on.
	Discarded     cappedList[ContextItemView]
	UnsureOrigins cappedList[string]
}

// cappedList is the first maxItemsPerCall entries of a list, and whether there are more.
type cappedList[T any] struct {
	Shown     []T
	Truncated bool
}

// turnDelivery is the delivery of a turn, with the spans it was computed from.
type turnDelivery struct {
	in     turnCallInput
	spans  []deliverySpan
	result deliveryResult
}

func isSelectionStep(s *DetailSpan) bool {
	return s.ToolKind != nil && (*s.ToolKind == semconv.ToolKindRerank || *s.ToolKind == semconv.ToolKindSelect)
}

// loadDelivery applies the rule to the tool spans of the turn (the calls). A turn without a selection step whose calls
// all show their items whole needs no further read: items are the rows already read.
func loadDelivery(ctx context.Context, tx db.TenantTx, env db.Environment, in turnCallInput, calls []*DetailSpan, items map[string][]ItemRow) (turnDelivery, error) {
	needsKeys := slices.ContainsFunc(calls, func(s *DetailSpan) bool { return isSelectionStep(s) || len(items[s.SpanID]) > maxItemsPerCall })
	var keys map[string][]deliveryRow
	if needsKeys {
		var err error
		if keys, err = loadItemKeys(ctx, tx, env, calls); err != nil {
			return turnDelivery{}, err
		}
	} else {
		keys = keysOfItems(items)
	}
	out := turnDelivery{in: in, spans: make([]deliverySpan, len(calls))}
	for i, s := range calls {
		out.spans[i] = deliverySpanOf(s, keys[s.SpanID])
		out.spans[i].Ancestors = ancestorsOf(in.trace, s)
	}
	out.result = deliveryOf(out.spans)
	return out, nil
}

// ancestorsOf are the span ids above a span in its parent chain.
func ancestorsOf(t *DetailTrace, s *DetailSpan) map[string]bool {
	out := map[string]bool{}
	for s.ParentSpanID != nil && *s.ParentSpanID != s.SpanID && !out[*s.ParentSpanID] {
		parent := t.ByID[*s.ParentSpanID]
		if parent == nil {
			break
		}
		out[parent.SpanID] = true
		s = parent
	}
	return out
}

// keysOfItems are the delivery rows of items that were all passed on.
func keysOfItems(items map[string][]ItemRow) map[string][]deliveryRow {
	out := make(map[string][]deliveryRow, len(items))
	for spanID, rows := range items {
		for _, r := range rows {
			out[spanID] = append(out[spanID], deliveryRow{Key: itemKey{Kind: r.Kind, Ref: r.ItemRef}, Rank: r.Rank, TextHash: r.TextHash})
		}
	}
	return out
}

func deliverySpanOf(s *DetailSpan, rows []deliveryRow) deliverySpan {
	return deliverySpan{
		SpanID: s.SpanID, Seq: s.Seq, StartedAt: s.StartedAt, EndedAt: s.EndedAt, Step: isSelectionStep(s), Failed: callFailed(s),
		Received: s.SelectionReceived, Rows: rows,
	}
}

// position is where the row a discarded item is described by is stored.
func (d turnDelivery) position(at rowRef) itemPosition {
	i := slices.IndexFunc(d.spans, func(s deliverySpan) bool { return s.SpanID == at.SpanID })
	return itemPosition{SpanRowID: d.in.trace.ByID[at.SpanID].ID, Rank: d.spans[i].Rows[at.Row].Rank}
}

// shownSources are the items shown beside those of the calls: what each step left out (the first maxItemsPerCall), step
// by step, then the delivered ones (the first maxItemsPerCall) of a turn with selection steps.
func (d turnDelivery) shownSources() []rowRef {
	var out []rowRef
	for _, step := range d.result.Steps {
		for _, item := range step.Discarded[:min(len(step.Discarded), maxItemsPerCall)] {
			out = append(out, item.Source)
		}
	}
	for _, item := range d.result.Delivered[:d.deliveredShown()] {
		out = append(out, item.Source)
	}
	return out
}

// deliveredShown is how many delivered items are listed: none without a selection step, as every context item is one then.
func (d turnDelivery) deliveredShown() int {
	if len(d.result.Steps) == 0 {
		return 0
	}
	return min(len(d.result.Delivered), maxItemsPerCall)
}

// itemsAt reads the rows of these items.
func (d turnDelivery) itemsAt(ctx context.Context, tx db.TenantTx, env db.Environment, sources []rowRef) ([]flatItem, error) {
	at := make([]itemPosition, len(sources))
	for i, source := range sources {
		at[i] = d.position(source)
	}
	rows, err := loadItemsAt(ctx, tx, env, at)
	if err != nil {
		return nil, err
	}
	out := make([]flatItem, len(at))
	for i, p := range at {
		out[i] = flatItem{ToolCall{ID: sources[i].SpanID}, rows[p]}
	}
	return out, nil
}

// turnViews are the items of a turn as they are shown.
type turnViews struct {
	byCall     map[string][]ContextItemView
	selections []SelectionView
	delivered  cappedList[ContextItemView]
}

// turnItemViews are the items of each call (by call id), the selection steps of the turn with what they left out, and the
// delivered items. The facts of all are read at once.
func turnItemViews(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView, calls []ToolCall, items map[string][]ItemRow, delivery turnDelivery) (turnViews, error) {
	flat := shownItems(calls, items)
	passedOn := len(flat)
	more, err := delivery.itemsAt(ctx, tx, env, delivery.shownSources())
	if err != nil {
		return turnViews{}, err
	}
	views, err := viewsOfItems(ctx, tx, env, view, append(flat, more...), delivery.result)
	if err != nil {
		return turnViews{}, err
	}
	out := turnViews{byCall: map[string][]ContextItemView{}, selections: make([]SelectionView, len(delivery.result.Steps))}
	for i, f := range flat[:passedOn] {
		out.byCall[f.call.ID] = append(out.byCall[f.call.ID], views[i])
	}
	rest := views[passedOn:]
	for i, step := range delivery.result.Steps {
		shown := min(len(step.Discarded), maxItemsPerCall)
		out.selections[i] = selectionViewOf(env.EnvironmentID, delivery.in.trace.ByID[step.SpanID], step)
		out.selections[i].Discarded.Shown, rest = rest[:shown:shown], rest[shown:]
	}
	out.delivered = cappedList[ContextItemView]{Shown: rest, Truncated: len(delivery.result.Steps) > 0 && len(delivery.result.Delivered) > len(rest)}
	return out, nil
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
		Kept: step.Kept, Discarded: cappedList[ContextItemView]{Truncated: len(step.Discarded) > maxItemsPerCall},
		UnsureOrigins: cappedList[string]{
			Shown: step.UnsureOrigins[:min(len(step.UnsureOrigins), maxItemsPerCall)], Truncated: len(step.UnsureOrigins) > maxItemsPerCall,
		},
	}
}
