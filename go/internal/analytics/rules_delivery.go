package analytics

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"
)

// Delivery: which items of a turn came out at the end, and which selection step left out the rest.
//
// The scope is one turn: only its spans are read, and a step consumes only occurrences of its own turn. An occurrence is
// an item in the output of a span: a retrieval, a data-reading tool or a selection step (a rerank or a select). Items
// match by ref and kind; an item known only by the hash of its text is the item of the turn with that hash and an id.
//
// A step consumes occurrences of the items it received, from its sources among the spans that precede it. An item is
// delivered when at least one of its occurrences is not consumed; otherwise it is discarded, by the last step that
// consumed it, or, when none of its occurrences is in the turn, by the last step that received it. Delivered says
// nothing of what the model did with the item, or of whether it is in the prompt. The turn counts every item that a span
// held (returned, received or passed on); one that no output passed on is not delivered. A failed step has no
// occurrences and adds none, and an item with neither an id nor a text hash cannot be identified and is not counted.
//
// Precedes. A span precedes another when it is its descendant in the parent chain, unless the ancestor ended more than a
// millisecond before the descendant started. Else, when only one of the two ended by the start of the other, that one
// does. Else one of the two is taken as the first: the earlier start; with the same start a search before a step, and
// between two steps or two searches the lower ledger position. It precedes the other when it ran past the start of the
// other by no more than a millisecond. Both tolerances are for the clock of a client: it may take a start in whole
// milliseconds and add a finer duration to it, so a child can seem to start after its parent ended, and the later of two
// short spans can show the earlier end; for that reason the end does not break a tie either. A known limit of this: two
// steps with the same start that were stored in the reverse order are read in that order, as no other fact tells which
// one was first. Else they ran in parallel: neither precedes and neither consumes the other. So a step that contains
// another consumes what the inner one produced, never the reverse, and a retrieval that contains a step keeps its own
// output, which is what the application got. Spans are applied in an order in which each comes after those that precede
// it.
//
// Sources. Every search (a span that is not a selection step) that precedes a step is consumed for the items the step
// received. The output of an earlier step is a source only when it supplies, unconsumed, a received item that no
// producer applied later explains: an item found again by another search was not taken from the earlier step. A
// producer that is an ancestor of the earlier step does not explain its items: it is the same output passed up.
//
// Known limits of this, as neither the clocks nor the items tell these apart:
//   - when a step that merges two branches receives nothing that only one of them supplies, that branch keeps its items as
//     delivered;
//   - two reranks that run one after the other, each on its own search, after both searches ended, are read as a series:
//     what the first kept and the second also received is taken as passed from the first to the second;
//   - a load by id of the same items between a rerank and a later step is taken as where that step got them, so the
//     rerank's output of them stays delivered;
//   - a step whose parent is a search, started within a millisecond of the search's end, is read as nested in it.
//
// What a step received is declared when it kept its input rows (kept and left out). A step that did not declare it but
// says what it kept is inferred, when at least one origin can be decided: the sources are chosen in the same way with the
// kept items in place of the received ones, and every unconsumed item of an origin was its input, so those missing from
// the output were left out. A preceding span that is no origin stays as it was, and the step is unsure about it.
// Inference is computed here, at read, and never stored.
//
// A failed step, and a step that did not say what it kept, consume nothing. A failed step does not make the count
// incomplete: what it received was returned before it. Pure.

// clockOverlap is the clock error that is tolerated: how far a span may run past the start of a later one, or an ancestor
// may seem to have ended before a descendant started.
const clockOverlap = time.Millisecond

// hashRefPrefix starts the ref of an item that has a text hash and no id, unidentifiedRefPrefix that of an item that
// has neither.
const (
	hashRefPrefix         = "hash:"
	unidentifiedRefPrefix = "unverifiable:"
)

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

// unidentified is whether the item has neither an id nor a text hash, so it cannot be matched.
func (k itemKey) unidentified() bool { return strings.HasPrefix(k.Ref, unidentifiedRefPrefix) }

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
	Seq int64
	// Ancestors are the span ids above the span in its parent chain.
	Ancestors map[string]bool
	StartedAt *time.Time
	EndedAt   *time.Time
	// Step is whether the span is a selection step; the fields below are read for steps only.
	Step   bool
	Failed bool
	// Received is how many distinct items the step said it received; nil when it did not say.
	Received *int32
	Rows     []deliveryRow
	// applied is set while the rule runs, once the span has had its turn.
	applied bool
}

// rowRef points at one row of one span of the input.
type rowRef struct {
	SpanID string
	Row    int
}

// sourcedItem is an item with the row that describes it. For one a step left out it is the first occurrence the step
// consumed, else the row of the step itself; a row with the id of the item when that one has only its hash.
type sourcedItem struct {
	Key    itemKey
	Source rowRef
	// Passed is the row that last passed on a delivered item: the copy that reached the model.
	Passed rowRef
}

// stepOutcome is what one selection step did.
type stepOutcome struct {
	SpanID    string
	Basis     string
	Kept      int
	Discarded []sourcedItem
	// UnsureOrigins are the spans an inferred step could not decide on.
	UnsureOrigins []string
}

// itemDelivery is the state of one item in the turn; By and Basis are empty for a delivered one.
type itemDelivery struct {
	State string
	By    string
	Basis string
}

// deliveryResult is the outcome of the rule over one turn: the steps in the order in which they were applied (a step
// after those that precede it) and the state of every item that was left out. An item that is absent is delivered.
type deliveryResult struct {
	Steps []stepOutcome
	// Retrieved is how many distinct items the turn held, Delivered the delivered ones, in the order of the output that
	// last passed them on. Complete is false when some step may have had items that no span of the turn records.
	Retrieved int
	Delivered []sourcedItem
	Complete  bool
	// Received is what reached the model: the delivered items and, in the same order, the ones that cannot be identified of
	// the outputs that no step took an item from. A step that took one item of an output was given all of it.
	Received []sourcedItem
	// Taken are the spans that some step received items from: a step consumed one of their items, or they recorded none and
	// precede a step that received an item no output before it holds.
	Taken map[string]bool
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
	// applied are the spans already applied, in that order.
	applied            []*deliverySpan
	consumer, receiver map[itemKey]itemDelivery
}

// failedStep is whether the span is a step that failed: its rows are no output.
func (s *deliverySpan) failedStep() bool { return s.Step && s.Failed }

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

// endedBy is whether p ended at or before the start of s.
func endedBy(p, s *deliverySpan) bool {
	return p.EndedAt != nil && s.StartedAt != nil && !p.EndedAt.After(*s.StartedAt)
}

// ranBrieflyPast is whether first, with known times, ran past the start of second by no more than clockOverlap.
func ranBrieflyPast(first, second *deliverySpan) bool {
	return first.EndedAt != nil && second.StartedAt != nil && first.EndedAt.Sub(*second.StartedAt) <= clockOverlap
}

// kindRank orders a search before a step.
func kindRank(s *deliverySpan) int {
	if s.Step {
		return 1
	}
	return 0
}

// endedLongBefore is whether p ended more than clockOverlap before the start of s.
func endedLongBefore(p, s *deliverySpan) bool {
	return p.EndedAt != nil && s.StartedAt != nil && s.StartedAt.Sub(*p.EndedAt) > clockOverlap
}

// precedes is whether p precedes s.
func precedes(p, s *deliverySpan) bool {
	switch {
	case p == s:
		return false
	case p.Ancestors[s.SpanID] && !endedLongBefore(s, p):
		return true
	case s.Ancestors[p.SpanID] && !endedLongBefore(p, s):
		return false
	case endedBy(p, s) != endedBy(s, p):
		return endedBy(p, s)
	}
	first := cmp.Or(compareTimes(p.StartedAt, s.StartedAt), cmp.Compare(kindRank(p), kindRank(s)), cmp.Compare(p.Seq, s.Seq))
	return first < 0 && ranBrieflyPast(p, s)
}

// deliveryOf applies the rule to the spans of one turn (latest versions).
func deliveryOf(spans []deliverySpan) deliveryResult {
	run := newDeliveryRun(spans)
	for _, s := range inOrder(run.spans) {
		if s.Step {
			run.result.Steps = append(run.result.Steps, run.apply(s))
		}
		run.applied = append(run.applied, s)
		s.applied = true
	}
	run.settle()
	run.take()
	run.count()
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

// inOrder are the spans so that each comes after those that precede it; ties, and a cycle that the tolerance or odd
// clocks could make, go by end, start, ledger position and span id.
func inOrder(spans []*deliverySpan) []*deliverySpan {
	rest := slices.Clone(spans)
	slices.SortFunc(rest, func(a, b *deliverySpan) int {
		return cmp.Or(compareTimes(a.EndedAt, b.EndedAt), compareTimes(a.StartedAt, b.StartedAt), cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.SpanID, b.SpanID))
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
		result: deliveryResult{Steps: []stepOutcome{}, Delivered: []sourcedItem{}, Complete: true, Taken: map[string]bool{}, items: map[itemKey]itemDelivery{}, aliases: map[itemKey]itemKey{}},
		byKey:  map[itemKey][]*occurrence{}, bySpan: map[string][]*occurrence{}, named: map[itemKey]rowRef{},
		consumer: map[itemKey]itemDelivery{}, receiver: map[itemKey]itemDelivery{},
	}
	for i := range spans {
		// A missing start or end takes the value of the other one.
		s := spans[i]
		s.StartedAt, s.EndedAt = cmp.Or(s.StartedAt, s.EndedAt), cmp.Or(s.EndedAt, s.StartedAt)
		run.spans = append(run.spans, &s)
	}
	slices.SortFunc(run.spans, compareSpans)
	run.nameByHash()
	for _, s := range run.spans {
		for i, row := range s.Rows {
			if row.Dropped || s.failedStep() {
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
			if row.TextHash == nil || row.byHashOnly() || s.failedStep() {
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

// consumable is whether a step may consume what a span produced: the span precedes it and was applied before it.
func (r *deliveryRun) consumable(producer, step *deliverySpan) bool {
	return producer.applied && precedes(producer, step)
}

// unconsumed are the occurrences of a span that no step has consumed.
func (r *deliveryRun) unconsumed(s *deliverySpan) []*occurrence {
	var out []*occurrence
	for _, o := range r.bySpan[s.SpanID] {
		if !o.consumed {
			out = append(out, o)
		}
	}
	return out
}

// sourcesOf are the spans a step took the wanted items from, going from the last applied producer to the first: a
// search that supplies one of them, and an earlier step that supplies one that no later producer supplies.
func (r *deliveryRun) sourcesOf(step *deliverySpan, wanted map[itemKey]bool) map[*deliverySpan]bool {
	sources, explainers := map[*deliverySpan]bool{}, map[itemKey][]*deliverySpan{}
	for _, p := range slices.Backward(r.applied) {
		if !precedes(p, step) {
			continue
		}
		var supplies []itemKey
		for _, o := range r.unconsumed(p) {
			if key := r.keyOf(o); wanted[key] {
				supplies = append(supplies, key)
			}
		}
		if p.Step && !slices.ContainsFunc(supplies, func(k itemKey) bool { return !explains(explainers[k], p) }) {
			continue
		}
		for _, key := range supplies {
			explainers[key], sources[p] = append(explainers[key], p), true
		}
	}
	return sources
}

// explains is whether a later producer of an item accounts for it instead of an earlier step: one that is not an
// ancestor of the step, as an ancestor only passes up the output of the step.
func explains(later []*deliverySpan, step *deliverySpan) bool {
	return slices.ContainsFunc(later, func(p *deliverySpan) bool { return !step.Ancestors[p.SpanID] })
}

// keyOf is the canonical key of the item of an occurrence.
func (r *deliveryRun) keyOf(o *occurrence) itemKey { return r.result.canonical(o.span.Rows[o.row].Key) }

// discard lists an item under the key it is shown with, described by the row at `at` unless that one has only its hash.
func (r *deliveryRun) discard(out *stepOutcome, key itemKey, at rowRef, row deliveryRow) {
	if named, ok := r.named[key]; ok && row.Key != key {
		at = named
	}
	out.Discarded = append(out.Discarded, sourcedItem{Key: key, Source: at})
}

// apply consumes what one step received and says what it left out.
func (r *deliveryRun) apply(s *deliverySpan) stepOutcome {
	out := stepOutcome{SpanID: s.SpanID, Basis: basisUnknown, Discarded: []sourcedItem{}, UnsureOrigins: []string{}}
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
	if !s.Failed && (out.Basis == basisUnknown || out.Basis == basisInferred && !r.allEarlier(s, kept)) {
		r.result.Complete = false
	}
	return out
}

// allEarlier is whether every one of these items that can be identified is in the output of a span that precedes the step.
func (r *deliveryRun) allEarlier(step *deliverySpan, items map[itemKey]bool) bool {
	for key := range items {
		if !key.unidentified() && !slices.ContainsFunc(r.byKey[key], func(o *occurrence) bool { return precedes(o.span, step) }) {
			return false
		}
	}
	return true
}

// declared applies a step that kept the rows of its input: it received its kept and left-out rows.
func (r *deliveryRun) declared(s *deliverySpan, kept map[itemKey]bool, out *stepOutcome) {
	out.Basis = basisDeclared
	received := map[itemKey]bool{}
	for _, row := range s.Rows {
		received[r.result.canonical(row.Key)] = true
	}
	sources := r.sourcesOf(s, received)
	by := itemDelivery{State: deliveryDiscarded, By: s.SpanID, Basis: basisDeclared}
	for i, row := range s.Rows {
		key := r.result.canonical(row.Key)
		if !received[key] {
			continue
		}
		delete(received, key)
		at, source := rowRef{SpanID: s.SpanID, Row: i}, row
		if first := r.consume(key, s, sources); first != nil {
			r.consumer[key] = by
			at, source = rowRef{SpanID: first.span.SpanID, Row: first.row}, first.span.Rows[first.row]
		}
		r.receiver[key] = by
		if !kept[key] {
			r.discard(out, key, at, source)
		}
	}
}

// consume consumes the occurrences of an item that a declared step takes: those of every preceding search and of the
// steps that are its sources. It returns the first one in time, nil when there is none.
func (r *deliveryRun) consume(key itemKey, step *deliverySpan, sources map[*deliverySpan]bool) *occurrence {
	var first *occurrence
	for _, o := range r.byKey[key] {
		if r.consumable(o.span, step) && (!o.span.Step || sources[o.span]) {
			o.consumed = true
			first = cmp.Or(first, o)
		}
	}
	return first
}

// inferred applies a step that only says what it kept. It stays unknown when it has no origin.
func (r *deliveryRun) inferred(s *deliverySpan, kept map[itemKey]bool, out *stepOutcome) {
	sources := r.sourcesOf(s, kept)
	var input []*occurrence
	for _, p := range r.applied {
		if !precedes(p, s) {
			continue
		}
		open := r.unconsumed(p)
		switch {
		case sources[p]:
			out.Basis = basisInferred
			input = append(input, open...)
		case len(open) > 0:
			out.UnsureOrigins = append(out.UnsureOrigins, p.SpanID)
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

// place is where an item was last passed on: the output, in application order, and the rank in it.
type place struct{ output, rank int }

// tally is what the turn held and passed on: the last retrieval or read that returned each item, and the last output that
// passed it on with no step taking it afterwards.
type tally struct {
	held            map[itemKey]bool
	returned, after map[itemKey]rowRef
	at              map[itemKey]place
	spans           map[string]*deliverySpan
}

// count fills the items the turn held and lists the delivered ones. A failed step and an unidentified item add none.
func (r *deliveryRun) count() {
	t := tally{held: map[itemKey]bool{}, returned: map[itemKey]rowRef{}, after: map[itemKey]rowRef{}, at: map[itemKey]place{}, spans: map[string]*deliverySpan{}}
	for output, s := range r.applied {
		t.spans[s.SpanID] = s
		if s.failedStep() {
			continue
		}
		for _, row := range s.Rows {
			if key := r.result.canonical(row.Key); !key.unidentified() {
				t.held[key] = true
			}
		}
		r.passedOn(&t, s, output)
	}
	r.result.Retrieved = len(t.held)
	keys := slices.Collect(maps.Keys(t.at))
	slices.SortFunc(keys, func(a, b itemKey) int {
		return cmp.Or(cmp.Compare(t.at[a].output, t.at[b].output), cmp.Compare(t.at[a].rank, t.at[b].rank), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Ref, b.Ref))
	})
	for _, key := range keys {
		item := r.describe(&t, key)
		if !key.unidentified() {
			r.result.Delivered = append(r.result.Delivered, item)
		} else if r.result.Taken[item.Source.SpanID] {
			continue
		}
		r.result.Received = append(r.result.Received, item)
	}
}

// take fills the spans that a step received from. A failed step took nothing.
func (r *deliveryRun) take() {
	for _, p := range r.applied {
		if slices.ContainsFunc(r.bySpan[p.SpanID], func(o *occurrence) bool { return o.consumed }) {
			r.result.Taken[p.SpanID] = true
		}
	}
	for _, step := range r.applied {
		if !step.Step || step.Failed || !r.receivedUnseen(step) {
			continue
		}
		for _, p := range r.applied {
			if len(p.Rows) == 0 && !p.Step && precedes(p, step) {
				r.result.Taken[p.SpanID] = true
			}
		}
	}
}

// receivedUnseen is whether a step received an item that no output before it holds. One that cannot be identified, or that
// the step only counted, is unseen when no output before it has any item it could be.
func (r *deliveryRun) receivedUnseen(step *deliverySpan) bool {
	held := func(match func(itemKey) bool) bool {
		return slices.ContainsFunc(r.applied, func(p *deliverySpan) bool {
			return precedes(p, step) && slices.ContainsFunc(r.bySpan[p.SpanID], func(o *occurrence) bool { return match(r.keyOf(o)) })
		})
	}
	if len(step.Rows) == 0 {
		return step.Received != nil && *step.Received > 0 && !held(func(itemKey) bool { return true })
	}
	return slices.ContainsFunc(step.Rows, func(row deliveryRow) bool {
		key := r.result.canonical(row.Key)
		if key.unidentified() {
			return !held(itemKey.unidentified)
		}
		return !held(func(k itemKey) bool { return k == key })
	})
}

// passedOn notes the occurrences of one output.
func (r *deliveryRun) passedOn(t *tally, s *deliverySpan, output int) {
	for _, o := range r.bySpan[s.SpanID] {
		key, row := r.keyOf(o), rowRef{SpanID: s.SpanID, Row: o.row}
		if !s.Step {
			t.returned[key] = row
		}
		if at, seen := t.at[key]; !o.consumed && (!seen || at.output != output) {
			t.at[key], t.after[key] = place{output, s.Rows[o.row].Rank}, row
		}
	}
}

// describe is a delivered item with the row that describes it: that of the last retrieval or read that returned it, else
// of the step that passed it on; a row with the id of the item when that one has only its hash.
func (r *deliveryRun) describe(t *tally, key itemKey) sourcedItem {
	at, ok := t.returned[key]
	if !ok {
		at = t.after[key]
	}
	if named, ok := r.named[key]; ok && t.spans[at.SpanID].Rows[at.Row].Key != key {
		at = named
	}
	return sourcedItem{Key: key, Source: at, Passed: t.after[key]}
}
