package analytics

import (
	"cmp"
	"slices"
	"time"
)

// Delivery: which items of a trace came out at the end, and which step left out the rest.
//
// An occurrence is an item in the output of a span: a retrieval, a data-reading tool or a selection step (a rerank or a
// select). Items match by ref and kind. A step consumes an occurrence when it started at or after the end of the span
// that produced it and the step received the item. An item is delivered when at least one of its occurrences is not
// consumed; otherwise it is discarded, by the last step that received it. Delivered says nothing of what the model did
// with the item, or of whether it is in the prompt.
//
// What a step received is declared when it kept its input rows (kept and left out). A step that did not declare it but
// says what it kept is inferred, when at least one span can be decided: among the spans with unconsumed occurrences that ended before it started, those that
// share an item with its output were its input, and their items missing from the output were left out. A span that
// shares none stays as it was, and the step is unsure about it. Inference is computed here, at read, and never stored.
//
// A failed step, and a step that did not say what it kept, consume nothing. Pure.

// The states of an item and the bases of what a step received.
const (
	deliveryDelivered = "delivered"
	deliveryDiscarded = "discarded"

	basisDeclared = "declared"
	basisInferred = "inferred"
	basisUnknown  = "unknown"
)

// itemKey is what two items match by.
type itemKey struct{ Kind, Ref string }

// deliveryRow is one item of a span: passed on, or (on a selection step) received and left out.
type deliveryRow struct {
	Key     itemKey
	Dropped bool
}

// deliverySpan is a span of a trace with the items it holds.
type deliverySpan struct {
	SpanID    string
	StartedAt *time.Time
	EndedAt   *time.Time
	// Step is whether the span is a selection step; the fields below are read for steps only.
	Step   bool
	Failed bool
	// Received is how many distinct items the step said it received; nil when it did not say.
	Received *int32
	Rows     []deliveryRow
}

// rowRef points at one row of one span of the input.
type rowRef struct {
	SpanID string
	Row    int
}

// discardedItem is an item a step left out, with the row that describes it best: the first occurrence the step consumed,
// else the row of the step itself.
type discardedItem struct {
	Key    itemKey
	Source rowRef
}

// stepOutcome is what one selection step did.
type stepOutcome struct {
	SpanID    string
	Basis     string
	Kept      int
	Discarded []discardedItem
	// UnsureOrigins are the spans an inferred step could not decide on.
	UnsureOrigins []string
}

// itemDelivery is the state of one item in the trace; By and Basis are empty for a delivered one.
type itemDelivery struct {
	State string
	By    string
	Basis string
}

// deliveryResult is the outcome of the rule over one trace: the steps in time order and the state of every item that was
// left out. An item that is absent is delivered.
type deliveryResult struct {
	Steps []stepOutcome
	items map[itemKey]itemDelivery
}

// of is the state of an item.
func (r deliveryResult) of(k itemKey) itemDelivery {
	if d, ok := r.items[k]; ok {
		return d
	}
	return itemDelivery{State: deliveryDelivered}
}

// occurrence is one item in the output of a span.
type occurrence struct {
	span     *deliverySpan
	row      int
	consumed bool
}

// deliveryRun is the state of the rule while the steps are applied in time order.
type deliveryRun struct {
	// occurrences are in time order of their spans, per item and per span.
	byKey    map[itemKey][]*occurrence
	bySpan   map[string][]*occurrence
	spans    []*deliverySpan
	receiver map[itemKey]itemDelivery
}

// compareSpans is the deterministic order of spans: start (none last), then span id.
func compareSpans(a, b *deliverySpan) int {
	switch {
	case a.StartedAt != nil && b.StartedAt != nil:
		return cmp.Or(a.StartedAt.Compare(*b.StartedAt), cmp.Compare(a.SpanID, b.SpanID))
	case a.StartedAt != nil:
		return -1
	case b.StartedAt != nil:
		return 1
	}
	return cmp.Compare(a.SpanID, b.SpanID)
}

// endedBefore is whether the span that produced an occurrence ended when the step started, or earlier.
func endedBefore(producer, step *deliverySpan) bool {
	return producer != step && producer.EndedAt != nil && step.StartedAt != nil && !producer.EndedAt.After(*step.StartedAt)
}

// deliveryOf applies the rule to the spans of one trace (latest versions).
func deliveryOf(spans []deliverySpan) deliveryResult {
	run := newDeliveryRun(spans)
	out := deliveryResult{Steps: []stepOutcome{}, items: map[itemKey]itemDelivery{}}
	for _, s := range run.spans {
		if s.Step {
			out.Steps = append(out.Steps, run.apply(s))
		}
	}
	for key, last := range run.receiver {
		if !slices.ContainsFunc(run.byKey[key], func(o *occurrence) bool { return !o.consumed }) {
			out.items[key] = last
		}
	}
	return out
}

func newDeliveryRun(spans []deliverySpan) *deliveryRun {
	run := &deliveryRun{byKey: map[itemKey][]*occurrence{}, bySpan: map[string][]*occurrence{}, receiver: map[itemKey]itemDelivery{}}
	for i := range spans {
		run.spans = append(run.spans, &spans[i])
	}
	slices.SortFunc(run.spans, compareSpans)
	for _, s := range run.spans {
		for i, row := range s.Rows {
			if row.Dropped {
				continue
			}
			o := &occurrence{span: s, row: i}
			run.byKey[row.Key] = append(run.byKey[row.Key], o)
			run.bySpan[s.SpanID] = append(run.bySpan[s.SpanID], o)
		}
	}
	return run
}

// apply consumes what one step received and says what it left out.
func (r *deliveryRun) apply(s *deliverySpan) stepOutcome {
	out := stepOutcome{SpanID: s.SpanID, Basis: basisUnknown, Discarded: []discardedItem{}, UnsureOrigins: []string{}}
	kept := map[itemKey]bool{}
	rows := map[itemKey]bool{}
	for _, row := range s.Rows {
		rows[row.Key] = true
		if !row.Dropped {
			kept[row.Key] = true
		}
	}
	out.Kept = len(kept)
	switch {
	case s.Failed:
	// Fewer rows than it said it received: it did not say what it kept.
	case s.Received != nil:
		if len(rows) >= int(*s.Received) {
			r.declared(s, kept, &out)
		}
	case len(kept) > 0:
		r.inferred(s, kept, &out)
	}
	return out
}

// declared applies a step that kept the rows of its input: it received its kept and left-out rows.
func (r *deliveryRun) declared(s *deliverySpan, kept map[itemKey]bool, out *stepOutcome) {
	out.Basis = basisDeclared
	seen := map[itemKey]bool{}
	for i, row := range s.Rows {
		if seen[row.Key] {
			continue
		}
		seen[row.Key] = true
		var source *occurrence
		for _, o := range r.byKey[row.Key] {
			if endedBefore(o.span, s) {
				o.consumed = true
				source = cmp.Or(source, o)
			}
		}
		r.receive(row.Key, s, basisDeclared)
		if kept[row.Key] {
			continue
		}
		item := discardedItem{Key: row.Key, Source: rowRef{SpanID: s.SpanID, Row: i}}
		if source != nil {
			item.Source = rowRef{SpanID: source.span.SpanID, Row: source.row}
		}
		out.Discarded = append(out.Discarded, item)
	}
}

// inferred applies a step that only says what it kept. It stays unknown when no span shares an item with its output.
func (r *deliveryRun) inferred(s *deliverySpan, kept map[itemKey]bool, out *stepOutcome) {
	listed := map[itemKey]bool{}
	var input []*occurrence
	for _, origin := range r.spans {
		if !endedBefore(origin, s) {
			continue
		}
		var open []*occurrence
		shares := false
		for _, o := range r.bySpan[origin.SpanID] {
			if !o.consumed {
				open = append(open, o)
				shares = shares || kept[origin.Rows[o.row].Key]
			}
		}
		switch {
		case shares:
			out.Basis = basisInferred
			input = append(input, open...)
		case len(open) > 0:
			out.UnsureOrigins = append(out.UnsureOrigins, origin.SpanID)
		}
	}
	for _, o := range input {
		key := o.span.Rows[o.row].Key
		o.consumed = true
		r.receive(key, s, basisInferred)
		if !kept[key] && !listed[key] {
			listed[key] = true
			out.Discarded = append(out.Discarded, discardedItem{Key: key, Source: rowRef{SpanID: o.span.SpanID, Row: o.row}})
		}
	}
}

// turnItemTotals counts the distinct items of a turn and how many of them are delivered. The items of a turn are those
// its retrievals and reads returned, and those its declared steps received that no retrieval or read of the trace
// returned (the search was not instrumented).
func turnItemTotals(spans []deliverySpan, result deliveryResult, inTurn func(spanID string) bool) (retrieved, delivered int) {
	items := itemsOfTurn(spans, result, inTurn)
	for key := range items {
		if result.of(key).State == deliveryDelivered {
			delivered++
		}
	}
	return len(items), delivered
}

// itemsOfTurn are the items turnItemTotals counts.
func itemsOfTurn(spans []deliverySpan, result deliveryResult, inTurn func(spanID string) bool) map[itemKey]bool {
	declared := map[string]bool{}
	for _, s := range result.Steps {
		declared[s.SpanID] = s.Basis == basisDeclared
	}
	returned := map[itemKey]bool{}
	for _, s := range spans {
		for _, row := range s.Rows {
			returned[row.Key] = returned[row.Key] || !s.Step
		}
	}
	items := map[itemKey]bool{}
	for _, s := range spans {
		// An inferred step says nothing of items no retrieval returned.
		counted := inTurn(s.SpanID) && (!s.Step || declared[s.SpanID])
		for _, row := range s.Rows {
			if counted && (!s.Step || !returned[row.Key]) {
				items[row.Key] = true
			}
		}
	}
	return items
}

// receive records that a step is, so far, the last one that received an item: steps are applied in time order.
func (r *deliveryRun) receive(key itemKey, s *deliverySpan, basis string) {
	r.receiver[key] = itemDelivery{State: deliveryDiscarded, By: s.SpanID, Basis: basis}
}
