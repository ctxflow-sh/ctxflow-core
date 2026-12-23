package analytics

import (
	"cmp"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The delivered context of a window. SQL counts the turns that need no rule; the others (a selection step, or an item
// known only by the hash of its text) are read here one by one, through the delivery rule of rules_delivery.go, and
// their figures are added. Pure.

const topDocumentCount = 5

// spanAt names a span of a trace.
type spanAt struct{ traceID, spanID string }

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

// callsOfRuledTurn are the calls of one turn as they are read.
type callsOfRuledTurn struct {
	turnSpan string
	calls    []DeliveredCallsRow
}

// chainedTraces are the traces with a call that hangs from a span which is neither its turn nor a call of the batch: to
// know which calls contain it, the parents of the other spans of its trace are needed. A call in the turn of a whole
// trace always counts as one.
func chainedTraces(turns []callsOfRuledTurn) []string {
	known := map[spanAt]bool{}
	for _, t := range turns {
		for _, c := range t.calls {
			known[spanAt{c.TraceID, c.SpanID}] = true
		}
	}
	var out []string
	for _, t := range turns {
		for _, c := range t.calls {
			if p := c.ParentSpanID; p != nil && *p != t.turnSpan && !known[spanAt{c.TraceID, *p}] {
				out = append(out, c.TraceID)
				break
			}
		}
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

// deliveredTurn is one turn as it is read.
type deliveredTurn struct {
	spans    []deliverySpan
	declared []declaredRow
}

// add takes one call of the turn with its item rows.
func (t *deliveredTurn) add(c DeliveredCallsRow, items []DeliveredItemsRow, parents map[spanAt]*string) {
	span := deliverySpan{
		SpanID: c.SpanID, Seq: c.Seq, StartedAt: c.StartedAt, EndedAt: c.EndedAt, Step: isSelectionKind(c.ToolKind),
		Failed: failedCall(c.ToolStatus, c.Status), Received: c.SelectionReceived, Rows: make([]deliveryRow, len(items)),
		Ancestors: parentChain(c.SpanID, c.ParentSpanID, func(spanID string) (*string, bool) {
			parent, ok := parents[spanAt{c.TraceID, spanID}]
			return parent, ok
		}),
	}
	for i, r := range items {
		span.Rows[i] = deliveryRow{Key: itemKey{Kind: r.Kind, Ref: r.ItemRef}, Rank: int(r.Rank), TextHash: r.TextHash, Dropped: r.Dropped}
		if !span.failedStep() {
			t.declared = append(t.declared, declaredRow{key: span.Rows[i].Key, sourceID: r.SourceID, title: r.Title, startedAt: c.StartedAt})
		}
	}
	t.spans = append(t.spans, span)
}

// deliveredSum adds up the figures of turns.
type deliveredSum struct {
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
	totals.Chunks += s.chunks
	// The turns that delivered nothing are the ones in no other bucket.
	rest := totals.Turns
	for i := 1; i < len(totals.Buckets); i++ {
		totals.Buckets[i] += s.buckets[i]
		rest -= totals.Buckets[i]
	}
	totals.Buckets[0] = rest
	// A turn is counted on one side only, so both counts of a document add up.
	added := len(s.docs) > 0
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
	if added {
		slices.SortFunc(docs, func(a, b deliveredDoc) int {
			return cmp.Or(cmp.Compare(b.Delivered, a.Delivered), cmp.Compare(a.SourceID, b.SourceID))
		})
	}
	return docs[:min(len(docs), topDocumentCount)]
}
