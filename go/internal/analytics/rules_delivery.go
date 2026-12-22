package analytics

import (
	"cmp"
	"slices"
	"time"
)

// Delivery: which items of a turn came out at the end, and which selection step left out the rest.
//
// The scope is one turn: only its spans are read, and a step consumes only occurrences of its own turn. An occurrence is
// an item in the output of a span: a retrieval, a data-reading tool or a selection step (a rerank or a select). Items
// match by ref and kind; an item known only by the hash of its text is the item of the turn with that hash and an id.
//
// A step consumes an occurrence when the span that produced it precedes the step and the step received the item. An item
// is delivered when at least one of its occurrences is not consumed; otherwise it is discarded, by the last step that
// consumed it, or, when none of its occurrences is in the turn, by the last step that received it. Delivered says
// nothing of what the model did with the item, or of whether it is in the prompt.
//
// Precedes. Clocks: a client may take the start of a span with less precision than its end, so times are compared with
// a tolerance. A span precedes a step when it ended at or before the start of the step, or when it ran inside the step.
// When that holds both ways, the one with the lower ledger position precedes, as spans are exported in the order in which
// they end. Nesting: a step that contains another consumes what the inner one produced, never the reverse, and a
// retrieval that contains a step keeps its own output, which is what the application got. A step never consumes its own
// output, and two steps never consume each other.
//
// What a step received is declared when it kept its input rows (kept and left out). A step that did not declare it but
// says what it kept is inferred, when at least one span can be decided: among the spans that precede it with unconsumed
// occurrences, those that share an item with its output were its input, and their items missing from the output were
// left out. A span that shares none stays as it was, and the step is unsure about it. Inference is computed here, at
// read, and never stored.
//
// A failed step, and a step that did not say what it kept, consume nothing. Pure.

// clockTolerance is how much later than the start of a step a span may end and still precede it.
const clockTolerance = time.Millisecond

// hashRefPrefix starts the ref of an item that has a text hash and no id.
const hashRefPrefix = "hash:"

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
	Key      itemKey
	Rank     int
	TextHash *string
	Dropped  bool
}

// byHashOnly is whether the row names its item by the hash of its text.
func (r deliveryRow) byHashOnly() bool {
	return r.TextHash != nil && r.Key.Ref == hashRefPrefix+*r.TextHash
}

// deliverySpan is a span of a turn with the items it holds.
type deliverySpan struct {
	SpanID string
	// Seq is the ledger position of the span.
	Seq       int64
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

// discardedItem is an item a step left out, with the row that describes it: the first occurrence the step consumed, else
// the row of the step itself; a row with the id of the item when that one has only its hash.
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

// itemDelivery is the state of one item in the turn; By and Basis are empty for a delivered one.
type itemDelivery struct {
	State string
	By    string
	Basis string
}

// deliveryResult is the outcome of the rule over one turn: the steps in time order and the state of every item that was
// left out. An item that is absent is delivered.
type deliveryResult struct {
	Steps []stepOutcome
	items map[itemKey]itemDelivery
	// aliases are the hash-only keys that are an item with an id.
	aliases map[itemKey]itemKey
}

// canonical is the key an item is counted and shown under.
func (r deliveryResult) canonical(k itemKey) itemKey {
	if id, ok := r.aliases[k]; ok {
		return id
	}
	return k
}

// of is the state of an item.
func (r deliveryResult) of(k itemKey) itemDelivery {
	if d, ok := r.items[r.canonical(k)]; ok {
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

// deliveryRun is the state of the rule while the steps are applied.
type deliveryRun struct {
	result deliveryResult
	// spans are in time order; the occurrences of byKey and bySpan follow it.
	spans  []*deliverySpan
	byKey  map[itemKey][]*occurrence
	bySpan map[string][]*occurrence
	// named is the first row that gives each item its id.
	named map[itemKey]rowRef
	// applied are the steps already applied.
	applied            map[*deliverySpan]bool
	consumer, receiver map[itemKey]itemDelivery
}

// compareSpans is the deterministic order of spans: start (none last), then span id.
func compareSpans(a, b *deliverySpan) int {
	return cmp.Or(compareTimes(a.StartedAt, b.StartedAt), cmp.Compare(a.SpanID, b.SpanID))
}

// compareTimes orders two times, a missing one last.
func compareTimes(a, b *time.Time) int {
	switch {
	case a != nil && b != nil:
		return a.Compare(*b)
	case a != nil:
		return -1
	case b != nil:
		return 1
	}
	return 0
}

// noLaterThan is whether both times are known and a is at most the tolerance after b.
func noLaterThan(a, b *time.Time) bool {
	return a != nil && b != nil && !a.After(b.Add(clockTolerance))
}

// ranBefore is whether p ended when s started, or p ran inside s, within the tolerance.
func ranBefore(p, s *deliverySpan) bool {
	return noLaterThan(p.EndedAt, s.StartedAt) || (noLaterThan(s.StartedAt, p.StartedAt) && noLaterThan(p.EndedAt, s.EndedAt))
}

// precedes is whether p precedes s; of two spans that each ran before the other, the lower ledger position does.
func precedes(p, s *deliverySpan) bool {
	return p != s && ranBefore(p, s) && (!ranBefore(s, p) || p.Seq < s.Seq)
}

// deliveryOf applies the rule to the spans of one turn (latest versions).
func deliveryOf(spans []deliverySpan) deliveryResult {
	run := newDeliveryRun(spans)
	outcomes := map[string]stepOutcome{}
	for _, s := range stepsInOrder(run.spans) {
		outcomes[s.SpanID] = run.apply(s)
		run.applied[s] = true
	}
	for _, s := range run.spans {
		if s.Step {
			run.result.Steps = append(run.result.Steps, outcomes[s.SpanID])
		}
	}
	run.settle()
	return run.result
}

// settle marks as discarded the received items that have no occurrence left.
func (r *deliveryRun) settle() {
	for key, last := range r.receiver {
		if slices.ContainsFunc(r.byKey[key], func(o *occurrence) bool { return !o.consumed }) {
			continue
		}
		if consumed, ok := r.consumer[key]; ok {
			last = consumed
		}
		r.result.items[key] = last
	}
}

// stepsInOrder are the steps so that each comes after the steps that precede it; ties, and a cycle that the tolerance
// could make among three spans, go by end, ledger position and span id.
func stepsInOrder(spans []*deliverySpan) []*deliverySpan {
	var rest []*deliverySpan
	for _, s := range spans {
		if s.Step {
			rest = append(rest, s)
		}
	}
	slices.SortFunc(rest, func(a, b *deliverySpan) int {
		return cmp.Or(compareTimes(a.EndedAt, b.EndedAt), cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.SpanID, b.SpanID))
	})
	waiting := map[*deliverySpan]int{}
	for _, p := range rest {
		for _, s := range rest {
			if precedes(p, s) {
				waiting[s]++
			}
		}
	}
	out := make([]*deliverySpan, 0, len(rest))
	for len(rest) > 0 {
		at := max(0, slices.IndexFunc(rest, func(s *deliverySpan) bool { return waiting[s] == 0 }))
		next := rest[at]
		rest = slices.Delete(rest, at, at+1)
		for _, s := range rest {
			if precedes(next, s) {
				waiting[s]--
			}
		}
		out = append(out, next)
	}
	return out
}

func newDeliveryRun(spans []deliverySpan) *deliveryRun {
	run := &deliveryRun{
		result: deliveryResult{Steps: []stepOutcome{}, items: map[itemKey]itemDelivery{}, aliases: map[itemKey]itemKey{}},
		byKey:  map[itemKey][]*occurrence{}, bySpan: map[string][]*occurrence{}, named: map[itemKey]rowRef{},
		applied: map[*deliverySpan]bool{}, consumer: map[itemKey]itemDelivery{}, receiver: map[itemKey]itemDelivery{},
	}
	for i := range spans {
		run.spans = append(run.spans, &spans[i])
	}
	slices.SortFunc(run.spans, compareSpans)
	run.nameByHash()
	for _, s := range run.spans {
		for i, row := range s.Rows {
			if row.Dropped {
				continue
			}
			key := run.result.canonical(row.Key)
			o := &occurrence{span: s, row: i}
			run.byKey[key] = append(run.byKey[key], o)
			run.bySpan[s.SpanID] = append(run.bySpan[s.SpanID], o)
		}
	}
	return run
}

// hashed is what an item known only by hash is matched by.
type hashed struct{ kind, hash string }

// nameByHash finds the hash-only keys of the turn that have an id on another row with the same text hash and kind.
func (r *deliveryRun) nameByHash() {
	ids := r.idsByHash()
	for _, s := range r.spans {
		for _, row := range s.Rows {
			if !row.byHashOnly() {
				continue
			}
			if id, ok := ids[hashed{row.Key.Kind, *row.TextHash}]; ok {
				r.result.aliases[row.Key] = id
			}
		}
	}
}

// idsByHash is the item of each text hash that a row names by id, the first in time order; it notes that row too.
func (r *deliveryRun) idsByHash() map[hashed]itemKey {
	ids := map[hashed]itemKey{}
	for _, s := range r.spans {
		for i, row := range s.Rows {
			if row.TextHash == nil || row.byHashOnly() {
				continue
			}
			at := hashed{row.Key.Kind, *row.TextHash}
			if _, ok := ids[at]; !ok {
				ids[at], r.named[row.Key] = row.Key, rowRef{SpanID: s.SpanID, Row: i}
			}
		}
	}
	return ids
}

// consumable is whether a step may consume what a span produced: the span precedes it and, when it is a step, was
// applied before it.
func (r *deliveryRun) consumable(producer, step *deliverySpan) bool {
	return precedes(producer, step) && (!producer.Step || r.applied[producer])
}

// keyOf is the canonical key of the item of an occurrence.
func (r *deliveryRun) keyOf(o *occurrence) itemKey { return r.result.canonical(o.span.Rows[o.row].Key) }

// discard lists an item under the key it is shown with, described by the row at `at` unless that one has only its hash.
func (r *deliveryRun) discard(out *stepOutcome, key itemKey, at rowRef, row deliveryRow) {
	if named, ok := r.named[key]; ok && row.Key != key {
		at = named
	}
	out.Discarded = append(out.Discarded, discardedItem{Key: key, Source: at})
}

// apply consumes what one step received and says what it left out.
func (r *deliveryRun) apply(s *deliverySpan) stepOutcome {
	out := stepOutcome{SpanID: s.SpanID, Basis: basisUnknown, Discarded: []discardedItem{}, UnsureOrigins: []string{}}
	kept := map[itemKey]bool{}
	// rows are counted by their own refs: that is how the step counted what it received.
	rows := map[itemKey]bool{}
	for _, row := range s.Rows {
		rows[row.Key] = true
		if !row.Dropped {
			kept[r.result.canonical(row.Key)] = true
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
	by := itemDelivery{State: deliveryDiscarded, By: s.SpanID, Basis: basisDeclared}
	seen := map[itemKey]bool{}
	for i, row := range s.Rows {
		key := r.result.canonical(row.Key)
		if seen[key] {
			continue
		}
		seen[key] = true
		at, source := rowRef{SpanID: s.SpanID, Row: i}, row
		found := false
		for _, o := range r.byKey[key] {
			if !r.consumable(o.span, s) {
				continue
			}
			o.consumed = true
			r.consumer[key] = by
			if !found {
				at, source, found = rowRef{SpanID: o.span.SpanID, Row: o.row}, o.span.Rows[o.row], true
			}
		}
		r.receiver[key] = by
		if !kept[key] {
			r.discard(out, key, at, source)
		}
	}
}

// inferred applies a step that only says what it kept. It stays unknown when no span shares an item with its output.
func (r *deliveryRun) inferred(s *deliverySpan, kept map[itemKey]bool, out *stepOutcome) {
	var input []*occurrence
	for _, origin := range r.spans {
		if !r.consumable(origin, s) {
			continue
		}
		var open []*occurrence
		shares := false
		for _, o := range r.bySpan[origin.SpanID] {
			if !o.consumed {
				open = append(open, o)
				shares = shares || kept[r.keyOf(o)]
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
	by := itemDelivery{State: deliveryDiscarded, By: s.SpanID, Basis: basisInferred}
	listed := map[itemKey]bool{}
	for _, o := range input {
		key := r.keyOf(o)
		o.consumed = true
		r.consumer[key], r.receiver[key] = by, by
		if !kept[key] && !listed[key] {
			listed[key] = true
			r.discard(out, key, rowRef{SpanID: o.span.SpanID, Row: o.row}, o.span.Rows[o.row])
		}
	}
}

// turnItemTotals counts the distinct items of a turn and how many of them are delivered. The items of a turn are those
// its retrievals and reads returned, and those its declared steps received that none of them returned (the search was not
// instrumented).
func turnItemTotals(spans []deliverySpan, result deliveryResult) (retrieved, delivered int) {
	items := itemsOfTurn(spans, result)
	for key := range items {
		if result.of(key).State == deliveryDelivered {
			delivered++
		}
	}
	return len(items), delivered
}

// itemsOfTurn are the items turnItemTotals counts.
func itemsOfTurn(spans []deliverySpan, result deliveryResult) map[itemKey]bool {
	declared := map[string]bool{}
	for _, s := range result.Steps {
		declared[s.SpanID] = s.Basis == basisDeclared
	}
	returned := map[itemKey]bool{}
	for _, s := range spans {
		for _, row := range s.Rows {
			key := result.canonical(row.Key)
			returned[key] = returned[key] || !s.Step
		}
	}
	items := map[itemKey]bool{}
	for _, s := range spans {
		// An inferred step says nothing of items no retrieval returned.
		counted := !s.Step || declared[s.SpanID]
		for _, row := range s.Rows {
			if key := result.canonical(row.Key); counted && (!s.Step || !returned[key]) {
				items[key] = true
			}
		}
	}
	return items
}
