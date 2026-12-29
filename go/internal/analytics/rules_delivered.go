package analytics

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The delivered context of a window. SQL counts the turns that need no rule; the others (a selection step, or an item
// known only by the hash of its text) are read here one by one, through the delivery rule of rules_delivery.go, and
// their figures are added. Pure.

const topDocumentCount = 5

func isSelectionKind(toolKind *string) bool {
	return toolKind != nil && (*toolKind == semconv.ToolKindRerank || *toolKind == semconv.ToolKindSelect)
}

// parentChain are the span ids above a span; parentOf says the parent of a span, false when the span is not there.
func parentChain(spanID string, parent *string, parentOf func(string) (*string, bool)) map[string]bool {
	out := map[string]bool{}
	for parent != nil && *parent != spanID && !out[*parent] {
		spanID = *parent
		next, ok := parentOf(spanID)
		if !ok {
			break
		}
		out[spanID], parent = true, next
	}
	return out
}

// declaredRow is the document that one item row declares.
type declaredRow struct {
	key             itemKey
	sourceID, title string
	startedAt       *time.Time
}

// compareDeclared puts first the row that names its document best: with a source, with a title, of the latest call.
func compareDeclared(a, b declaredRow) int {
	missing := func(s string) int {
		if s == "" {
			return 1
		}
		return 0
	}
	latest := func() int {
		if a.startedAt == nil || b.startedAt == nil {
			return compareTimes(a.startedAt, b.startedAt)
		}
		return b.startedAt.Compare(*a.startedAt)
	}
	return cmp.Or(
		cmp.Compare(missing(a.sourceID), missing(b.sourceID)), cmp.Compare(missing(a.title), missing(b.title)),
		latest(), cmp.Compare(a.sourceID, b.sourceID))
}

// deliveredTurn is one turn as it is read; parents are those of its calls.
type deliveredTurn struct {
	spans    []deliverySpan
	parents  []*string
	declared []declaredRow
}

// add takes one row of the turn: the rows of a call come together, one per item.
func (t *deliveredTurn) add(r deliveredRow) {
	if n := len(t.spans); n == 0 || t.spans[n-1].SpanID != r.spanID {
		t.spans = append(t.spans, deliverySpan{
			SpanID: r.spanID, Seq: r.seq, StartedAt: r.startedAt, EndedAt: r.endedAt, Step: isSelectionKind(r.toolKind),
			Failed: r.failed, Received: r.received,
		})
		t.parents = append(t.parents, r.parentSpanID)
	}
	// A call without items has one row without an item.
	if r.rank == nil {
		return
	}
	span := &t.spans[len(t.spans)-1]
	row := deliveryRow{Key: itemKey{Kind: *r.kind, Ref: *r.itemRef}, Rank: int(*r.rank), TextHash: r.textHash, Dropped: *r.dropped}
	span.Rows = append(span.Rows, row)
	if !span.failedStep() {
		t.declared = append(t.declared, declaredRow{key: row.Key, sourceID: ptrx.Or(r.sourceID), title: ptrx.Or(r.sourceName), startedAt: r.startedAt})
	}
}

// chain sets the ancestors of every call: parents has those of the spans between the calls and their turn.
func (t *deliveredTurn) chain(parents map[string]*string) {
	ofCall := make(map[string]*string, len(t.spans))
	for i, s := range t.spans {
		ofCall[s.SpanID] = t.parents[i]
	}
	for i := range t.spans {
		t.spans[i].Ancestors = parentChain(t.spans[i].SpanID, t.parents[i], func(spanID string) (*string, bool) {
			if parent, ok := ofCall[spanID]; ok {
				return parent, true
			}
			parent, ok := parents[spanID]
			return parent, ok
		})
	}
}

// deliveredRead consumes the rows of the delivered read, holding the turns of one trace at a time: one turn, or the
// turns of a trace that is labelled.
type deliveredRead struct {
	sum     *deliveredSum
	totals  deliveredTotals
	docs    []deliveredDoc
	traceID string
	turn    deliveredTurn
	// turnSpan is that of turn; parents are those of the spans of traceID, latest version last.
	turnSpan string
	parents  map[string]*string
	labelled labelledTrace
}

// labelledTrace is a trace whose calls take their turn from its labels: its spans, then its turns by turn span id.
type labelledTrace struct {
	// counted are the turns of the trace that the totals have.
	counted map[string]bool
	spans   map[string]trace.LabelSpan
	// active are the LLM and tool spans received in the window.
	active map[string]bool
	labels *trace.Labels
	turns  map[string]*deliveredTurn
}

func newDeliveredRead() *deliveredRead {
	return &deliveredRead{sum: newDeliveredSum(), parents: map[string]*string{}}
}

// take takes the next row.
func (d *deliveredRead) take(r deliveredRow) error {
	switch r.part {
	case "totals":
		return json.Unmarshal(r.body, &d.totals)
	case "doc":
		var doc deliveredDoc
		if err := json.Unmarshal(r.body, &doc); err != nil {
			return err
		}
		d.docs = append(d.docs, doc)
		return nil
	}
	if traceID := ptrx.Or(r.traceID); traceID != d.traceID {
		d.endTrace()
		d.traceID = traceID
	}
	switch {
	case r.part == "turn":
		d.addCounted(r.turnSpan)
	case r.part == "parent":
		d.parents[r.spanID] = r.parentSpanID
	case r.part == "span":
		d.addSpan(r)
	case d.labelled.spans != nil:
		d.addLabelled(r)
	default:
		if r.turnSpan != d.turnSpan {
			d.endTurn()
			d.turnSpan = r.turnSpan
		}
		d.turn.add(r)
	}
	return nil
}

// addCounted takes a turn that the totals have of a trace to label.
func (d *deliveredRead) addCounted(turnSpan string) {
	if d.labelled.counted == nil {
		d.labelled.counted = map[string]bool{}
	}
	d.labelled.counted[turnSpan] = true
}

// addSpan takes one span of a trace to label.
func (d *deliveredRead) addSpan(r deliveredRow) {
	if d.labelled.spans == nil {
		d.labelled.spans, d.labelled.active = map[string]trace.LabelSpan{}, map[string]bool{}
	}
	d.labelled.active[r.spanID] = r.inRange && (r.llmOperation != nil || r.toolKind != nil)
	d.parents[r.spanID] = r.parentSpanID
	d.labelled.spans[r.spanID] = trace.LabelSpan{
		TraceID: d.traceID, SpanID: r.spanID, ParentSpanID: r.parentSpanID, StartedAt: r.startedAt, EndedAt: r.endedAt,
		TurnKind: r.turnKind, ToolKind: r.toolKind, StepName: r.stepName, LlmOperation: r.llmOperation,
	}
}

// addLabelled takes one row of a call into the turn that the labels give it; a call with no turn is in none.
func (d *deliveredRead) addLabelled(r deliveredRow) {
	l := &d.labelled
	turnSpan := l.label().Spans[r.spanID].Turn.Value
	if turnSpan == nil {
		return
	}
	turn := l.turns[*turnSpan]
	if turn == nil {
		turn = &deliveredTurn{}
		l.turns[*turnSpan] = turn
	}
	turn.add(r)
}

// label labels the trace, once all its spans are in.
func (l *labelledTrace) label() *trace.Labels {
	if l.labels == nil {
		labels := trace.LabelTrace(slices.Collect(maps.Values(l.spans)))
		l.labels, l.turns = &labels, map[string]*deliveredTurn{}
	}
	return l.labels
}

// uncounted is the number of turns that the totals do not have: those with a call, and the steps that are a turn and
// have activity in the window.
func (l *labelledTrace) uncounted() int {
	labels := l.label()
	found := map[string]bool{}
	for turnSpan := range l.turns {
		found[turnSpan] = true
	}
	steps := map[string]bool{}
	for _, t := range labels.Turns {
		steps[t.TurnSpanID] = t.StepTurn
	}
	for spanID, active := range l.active {
		if turnSpan := labels.Spans[spanID].Turn.Value; active && turnSpan != nil && steps[*turnSpan] {
			found[*turnSpan] = true
		}
	}
	n := 0
	for turnSpan := range found {
		if !l.counted[turnSpan] {
			n++
		}
	}
	return n
}

// count counts one turn.
func (d *deliveredRead) count(t *deliveredTurn) {
	t.chain(d.parents)
	d.sum.count(*t)
}

// endTurn counts the turn being read, if any.
func (d *deliveredRead) endTurn() {
	if len(d.turn.spans) == 0 {
		return
	}
	d.count(&d.turn)
	d.turn = deliveredTurn{}
}

// endTrace counts what is left of the trace being read.
func (d *deliveredRead) endTrace() {
	d.endTurn()
	if d.labelled.spans != nil {
		d.sum.turns += d.labelled.uncounted()
		for _, turn := range d.labelled.turns {
			d.count(turn)
		}
	}
	d.labelled = labelledTrace{}
	clear(d.parents)
}

// figures are the totals and the documents delivered most, once every row is in.
func (d *deliveredRead) figures() (deliveredTotals, []deliveredDoc) {
	d.endTrace()
	docs := d.sum.addTo(&d.totals, d.docs)
	return d.totals, docs
}

// deliveredSum adds up the figures of turns.
type deliveredSum struct {
	// turns are those of the labelled traces that the totals of the read do not have (a step that is a turn).
	turns   int
	chunks  int
	buckets []int
	docs    map[string]*deliveredDoc
}

func newDeliveredSum() *deliveredSum {
	return &deliveredSum{buckets: make([]int, len(deliveredBuckets)), docs: map[string]*deliveredDoc{}}
}

// count adds one turn: its delivered items, and those of each document.
func (s *deliveredSum) count(t deliveredTurn) {
	result := deliveryOf(t.spans)
	n := len(result.Delivered)
	if n == 0 {
		return
	}
	s.chunks += n
	s.buckets[slices.IndexFunc(deliveredBuckets, func(b deliveredBucket) bool { return n >= b.min && (b.max < 0 || n <= b.max) })]++
	s.countDocuments(t.documentsOf(result))
}

// documentsOf is what names the document of each delivered item: the best of the rows of the turn, delivered or not.
func (t deliveredTurn) documentsOf(result deliveryResult) map[itemKey]declaredRow {
	delivered := make(map[itemKey]bool, len(result.Delivered))
	for _, item := range result.Delivered {
		delivered[item.Key] = true
	}
	best := map[itemKey]declaredRow{}
	for _, d := range t.declared {
		key := result.canonical(d.key)
		if have, ok := best[key]; delivered[key] && (!ok || compareDeclared(d, have) < 0) {
			best[key] = d
		}
	}
	return best
}

// countDocuments adds the chunks of one turn to their documents.
func (s *deliveredSum) countDocuments(items map[itemKey]declaredRow) {
	inTurn := map[string]bool{}
	for key, d := range items {
		if key.Kind != "chunk" || d.sourceID == "" {
			continue
		}
		doc := s.docs[d.sourceID]
		if doc == nil {
			doc = &deliveredDoc{SourceID: d.sourceID}
			s.docs[d.sourceID] = doc
		}
		if d.title != "" && (doc.Title == nil || d.title < *doc.Title) {
			doc.Title = &d.title
		}
		doc.Delivered++
		if !inTurn[d.sourceID] {
			inTurn[d.sourceID] = true
			doc.Turns++
		}
	}
}

// addTo adds these figures to those of the other turns and keeps the documents delivered most.
func (s *deliveredSum) addTo(totals *deliveredTotals, docs []deliveredDoc) []deliveredDoc {
	totals.Turns += s.turns
	totals.Chunks += s.chunks
	// The turns that delivered nothing are the ones in no other bucket.
	rest := totals.Turns
	for i := 1; i < len(totals.Buckets); i++ {
		totals.Buckets[i] += s.buckets[i]
		rest -= totals.Buckets[i]
	}
	totals.Buckets[0] = rest
	// A turn is counted on one side only, so both counts of a document add up.
	for i := range docs {
		if more := s.docs[docs[i].SourceID]; more != nil {
			docs[i].Delivered += more.Delivered
			docs[i].Turns += more.Turns
			docs[i].Title = cmp.Or(docs[i].Title, more.Title)
			delete(s.docs, docs[i].SourceID)
		}
	}
	for _, doc := range s.docs {
		docs = append(docs, *doc)
	}
	slices.SortFunc(docs, func(a, b deliveredDoc) int {
		return cmp.Or(cmp.Compare(b.Delivered, a.Delivered), cmp.Compare(a.SourceID, b.SourceID))
	})
	return docs[:min(len(docs), topDocumentCount)]
}
