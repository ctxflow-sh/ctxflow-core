//go:build integration

package analytics

import (
	"cmp"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// deliveryItem is a context item of a turn: its ref and whether it was delivered. Delivery is the whole object, so that
// a delivered item with a "by" or a "basis" fails the comparison.
type deliveryItem struct {
	Ref      string            `json:"ref"`
	Delivery map[string]string `json:"delivery"`
}

// deliverySelection is a selection step of a turn.
type deliverySelection struct {
	ID                 string         `json:"id"`
	Name               string         `json:"name"`
	Kind               string         `json:"kind"`
	Reason             *string        `json:"reason"`
	Status             string         `json:"status"`
	Basis              string         `json:"basis"`
	Received           *int           `json:"received"`
	Kept               int            `json:"kept"`
	Discarded          []deliveryItem `json:"discarded"`
	DiscardedTruncated bool           `json:"discardedTruncated"`
	UnsureOrigins      []string       `json:"unsureOrigins"`
}

// turnDelivery is what getTurn says about the delivery of a turn.
type turnDelivery struct {
	RetrievedItems    int                 `json:"retrievedItems"`
	RetrievedComplete bool                `json:"retrievedComplete"`
	DeliveredItems    int                 `json:"deliveredItems"`
	DeliveredList     []deliveryItem      `json:"delivered"`
	Selections        []deliverySelection `json:"selections"`
	ToolCalls         []struct {
		SpanRef      string         `json:"spanRef"`
		ContextItems []deliveryItem `json:"contextItems"`
	} `json:"toolCalls"`
}

// deliveryView is a turnDelivery with its tool calls keyed by span id and every list in a stable order.
type deliveryView struct {
	Retrieved, Delivered int
	// Complete says that no step may have held more items than Retrieved counts.
	Complete bool
	// List is the delivered items of a turn with steps, in the order of the outputs that last passed them on.
	List       []deliveryItem
	Selections []deliverySelection
	Calls      map[string][]deliveryItem
}

// deliveryRoot is the span label of the agent turn; the calls of a case are its children.
const deliveryRoot = 1

// deliveryCase is one turn: the calls under its agent span and what getTurn must answer.
type deliveryCase struct {
	name  string
	calls func(at deliveryAt) []harness.OTLPSpan
	want  deliveryView
}

// deliveryAt places the call with the span label from one time to another, in ms after the start of the turn.
type deliveryAt func(span, from, to int) harness.SpanOptions

func delivered(ref string) deliveryItem {
	return deliveryItem{ref, map[string]string{"state": "delivered"}}
}

// leftOut is an item discarded by the step with the span label.
func leftOut(ref string, by int, basis string) deliveryItem {
	return deliveryItem{ref, map[string]string{"state": "discarded", "by": harness.SpanOf(by), "basis": basis}}
}

func items(list ...deliveryItem) []deliveryItem { return append([]deliveryItem{}, list...) }

// declaredStep is a successful step that declared what it received.
func declaredStep(span int, kind, name string, received, kept int, discarded ...deliveryItem) deliverySelection {
	return deliverySelection{
		ID: harness.SpanOf(span), Name: name, Kind: kind, Status: "ok", Basis: "declared",
		Received: &received, Kept: kept, Discarded: items(discarded...), UnsureOrigins: []string{},
	}
}

// inferredStep is a successful reranker that did not declare what it received.
func inferredStep(span int, name string, kept int, unsure []int, discarded ...deliveryItem) deliverySelection {
	origins := []string{}
	for _, origin := range unsure {
		origins = append(origins, harness.SpanOf(origin))
	}
	return deliverySelection{
		ID: harness.SpanOf(span), Name: name, Kind: "rerank", Status: "ok", Basis: "inferred",
		Kept: kept, Discarded: items(discarded...), UnsureOrigins: origins,
	}
}

func search(o harness.SpanOptions, ids ...string) harness.OTLPSpan {
	hashes := harness.Pluck(ids, func(id string) string { return harness.HexHash(id[:1]) })
	return harness.RetrievalSpan("search", o, ids, hashes)
}

func selectionStep(o harness.SpanOptions, kind, name string, input []string, kept ...string) harness.OTLPSpan {
	return harness.SelectionSpan(o, harness.Selection{Kind: kind, Name: name, Input: input, Kept: append([]string{}, kept...)})
}

func openinferenceAlone() deliveryCase {
	doc := func(id string) harness.RerankedDocument { return harness.RerankedDocument{ID: id, Score: 0.5} }
	return deliveryCase{
		name: "a reranker alone (OpenInference) discards what it left out of the search",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{
				search(at(2, 100, 200), "a", "b", "c"),
				harness.RerankerSpan(at(3, 300, 400), "RankerOI._postprocess_nodes",
					[]harness.RerankedDocument{doc("a"), doc("b"), doc("c")}, []harness.RerankedDocument{doc("a")}),
			}
		},
		want: deliveryView{
			Retrieved: 3, Delivered: 1,
			Complete: true, List: items(delivered("a")),
			Selections: []deliverySelection{
				declaredStep(3, "rerank", "RankerOI", 3, 1, leftOut("b", 3, "declared"), leftOut("c", 3, "declared")),
			},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), leftOut("b", 3, "declared"), leftOut("c", 3, "declared")),
				harness.SpanOf(3): items(delivered("a")),
			},
		},
	}
}

func stepsInSeries() deliveryCase {
	b, c, d := leftOut("b", 4, "declared"), leftOut("c", 4, "declared"), leftOut("d", 3, "declared")
	return deliveryCase{
		name: "two steps in series: each item is discarded by the last step that received it",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{
				search(at(2, 100, 200), "a", "b", "c", "d"),
				selectionStep(at(3, 300, 400), "rerank", "model-r", []string{"a", "b", "c", "d"}, "a", "b", "c"),
				harness.SelectionSpan(at(4, 500, 600), harness.Selection{
					Kind: "select", Name: "budget", Reason: "token budget", Input: []string{"a", "b", "c"}, Kept: []string{"a"},
				}),
			}
		},
		want: deliveryView{
			Retrieved: 4, Delivered: 1,
			Complete: true, List: items(delivered("a")),
			Selections: []deliverySelection{
				declaredStep(3, "rerank", "model-r", 4, 3, d),
				withReason(declaredStep(4, "select", "budget", 3, 1, b, c), "token budget"),
			},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), b, c, d),
				harness.SpanOf(3): items(delivered("a"), b, c),
				harness.SpanOf(4): items(delivered("a")),
			},
		},
	}
}

func withReason(s deliverySelection, reason string) deliverySelection {
	s.Reason = &reason
	return s
}

func parallelSearches() deliveryCase {
	return deliveryCase{
		name: "parallel searches: a step does not consume the output of a search that had not ended when it started",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{
				search(at(2, 100, 150), "a", "b"),
				search(at(3, 100, 500), "b", "c"),
				selectionStep(at(4, 200, 250), "rerank", "model-r", []string{"a", "b"}, "a"),
			}
		},
		want: deliveryView{
			Retrieved: 3, Delivered: 3,
			Complete: true, List: items(delivered("a"), delivered("b"), delivered("c")),
			Selections: []deliverySelection{declaredStep(4, "rerank", "model-r", 2, 1, delivered("b"))},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), delivered("b")),
				harness.SpanOf(3): items(delivered("b"), delivered("c")),
				harness.SpanOf(4): items(delivered("a")),
			},
		},
	}
}

func failedStep() deliveryCase {
	return deliveryCase{
		name: "a step with status error consumes nothing",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			o := at(3, 300, 400)
			o.Failed = true
			return []harness.OTLPSpan{
				search(at(2, 100, 200), "a", "b"),
				harness.SelectionSpan(o, harness.Selection{
					Kind: "select", Name: "broken", Status: "ERROR", Input: []string{"a", "b"}, Kept: []string{},
				}),
			}
		},
		want: deliveryView{
			Retrieved: 2, Delivered: 2,
			Complete: true, List: items(delivered("a"), delivered("b")),
			Selections: []deliverySelection{{
				ID: harness.SpanOf(3), Name: "broken", Kind: "select", Status: "error", Basis: "unknown",
				Received: new(2), Discarded: items(), UnsureOrigins: []string{},
			}},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), delivered("b")),
				harness.SpanOf(3): items(),
			},
		},
	}
}

func retrievedAgain() deliveryCase {
	return deliveryCase{
		name: "an item retrieved again after being left out is delivered",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{
				search(at(2, 100, 200), "a", "b"),
				selectionStep(at(3, 300, 400), "rerank", "model-r", []string{"a", "b"}, "a"),
				search(at(4, 500, 600), "b"),
			}
		},
		want: deliveryView{
			Retrieved: 2, Delivered: 2,
			Complete: true, List: items(delivered("a"), delivered("b")),
			Selections: []deliverySelection{declaredStep(3, "rerank", "model-r", 2, 1, delivered("b"))},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), delivered("b")),
				harness.SpanOf(3): items(delivered("a")),
				harness.SpanOf(4): items(delivered("b")),
			},
		},
	}
}

func inferred() deliveryCase {
	b, c := leftOut("b", 3, "inferred"), leftOut("c", 3, "inferred")
	return deliveryCase{
		name: "a step that did not declare what it received is compared with the search before it",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{
				search(at(2, 100, 200), "a", "b", "c"),
				selectionStep(at(3, 300, 400), "rerank", "model-r", nil, "a"),
			}
		},
		want: deliveryView{
			Retrieved: 3, Delivered: 1,
			Complete: true, List: items(delivered("a")),
			Selections: []deliverySelection{inferredStep(3, "model-r", 1, nil, b, c)},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), b, c),
				harness.SpanOf(3): items(delivered("a")),
			},
		},
	}
}

func inferredUnsure() deliveryCase {
	b := leftOut("b", 4, "inferred")
	return deliveryCase{
		name: "a search that shares no item stays delivered and is an unsure origin",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{
				search(at(2, 100, 200), "a", "b"),
				search(at(3, 100, 200), "x", "y"),
				selectionStep(at(4, 300, 400), "rerank", "model-r", nil, "a"),
			}
		},
		want: deliveryView{
			Retrieved: 4, Delivered: 3,
			Complete: true, List: items(delivered("x"), delivered("y"), delivered("a")),
			Selections: []deliverySelection{inferredStep(4, "model-r", 1, []int{3}, b)},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), b),
				harness.SpanOf(3): items(delivered("x"), delivered("y")),
				harness.SpanOf(4): items(delivered("a")),
			},
		},
	}
}

func noSearch() deliveryCase {
	b, c := leftOut("b", 2, "declared"), leftOut("c", 2, "declared")
	return deliveryCase{
		name: "no search instrumented: what a step declared and left out is discarded and listed",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{selectionStep(at(2, 100, 200), "select", "pick", []string{"a", "b", "c"}, "a")}
		},
		want: deliveryView{
			Retrieved: 3, Delivered: 1,
			Complete: true, List: items(delivered("a")),
			Selections: []deliverySelection{declaredStep(2, "select", "pick", 3, 1, b, c)},
			Calls:      map[string][]deliveryItem{harness.SpanOf(2): items(delivered("a"))},
		},
	}
}

func sourceRecords() deliveryCase {
	left := leftOut("crm/r-2", 3, "declared")
	return deliveryCase{
		name: "records of a source: a data read and a step on the same source",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			read := at(2, 100, 200)
			read.Attributes = []harness.KeyValue{
				harness.Attribute("ctxflow.data.operation", "read"), harness.Attribute("ctxflow.data.source", "crm"),
				harness.StringList("ctxflow.data.record_ids", []string{"r-1", "r-2"}),
				harness.StringList("ctxflow.data.record_versions", []string{"v1", "v1"}),
			}
			return []harness.OTLPSpan{
				harness.ToolSpan("load", read),
				harness.SelectionSpan(at(3, 300, 400), harness.Selection{
					Kind: "select", Name: "pick", Source: "crm", Input: []string{"r-1", "r-2"}, Kept: []string{"r-1"},
				}),
			}
		},
		want: deliveryView{
			Retrieved: 2, Delivered: 1,
			Complete: true, List: items(delivered("crm/r-1")),
			Selections: []deliverySelection{declaredStep(3, "select", "pick", 2, 1, left)},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("crm/r-1"), left),
				harness.SpanOf(3): items(delivered("crm/r-1")),
			},
		},
	}
}

func withoutSteps() deliveryCase {
	return deliveryCase{
		name: "a turn without steps has no selections and delivers everything",
		calls: func(at deliveryAt) []harness.OTLPSpan {
			return []harness.OTLPSpan{search(at(2, 100, 200), "a", "b"), search(at(3, 300, 400), "b", "c")}
		},
		want: deliveryView{
			Retrieved: 3, Delivered: 3,
			Complete: true, List: items(),
			Selections: []deliverySelection{},
			Calls: map[string][]deliveryItem{
				harness.SpanOf(2): items(delivered("a"), delivered("b")),
				harness.SpanOf(3): items(delivered("b"), delivered("c")),
			},
		},
	}
}

func byRef(list []deliveryItem) {
	slices.SortFunc(list, func(a, b deliveryItem) int { return cmp.Compare(a.Ref, b.Ref) })
}

// view keys the calls of a turn by their span id, sorts the items and lowers the case of the statuses.
func (d turnDelivery) view(environment, traceID string) deliveryView {
	spans := map[string]string{}
	for label := range 10 {
		spans[harness.StableRef(environment, traceID, harness.SpanOf(label))] = harness.SpanOf(label)
	}
	calls := map[string][]deliveryItem{}
	for _, call := range d.ToolCalls {
		byRef(call.ContextItems)
		calls[cmp.Or(spans[call.SpanRef], call.SpanRef)] = call.ContextItems
	}
	for i := range d.Selections {
		byRef(d.Selections[i].Discarded)
		d.Selections[i].Status = strings.ToLower(d.Selections[i].Status)
	}
	return deliveryView{d.RetrievedItems, d.DeliveredItems, d.RetrievedComplete, d.DeliveredList, d.Selections, calls}
}

func TestTurnDelivery(t *testing.T) {
	t.Parallel()
	s := harness.StartServer(t)
	tenant := harness.SeedTenant(t, "turn-delivery")
	cred := harness.OwnerCredential(t, tenant)
	cases := []deliveryCase{
		openinferenceAlone(), stepsInSeries(), parallelSearches(), failedStep(), retrievedAgain(), inferred(),
		inferredUnsure(), noSearch(), sourceRecords(), withoutSteps(),
	}
	for i, c := range cases {
		trace := i + 1
		t.Run(c.name, func(t *testing.T) {
			at := func(span, from, to int) harness.SpanOptions {
				return harness.SpanOptions{Trace: trace, Span: span, Parent: deliveryRoot, From: from, To: to}
			}
			root := harness.AgentSpan("picker", harness.SpanOptions{Trace: trace, Span: deliveryRoot, To: 5000})
			harness.IngestSpans(t, s, tenant, append([]harness.OTLPSpan{root}, c.calls(at)...)...)
			path := tenant.API() + "/turns/" + harness.TraceOf(trace) + "-" + harness.SpanOf(deliveryRoot)
			got := harness.OK[turnDelivery](t, harness.Get(t, s, cred, path))
			harness.Equal(t, "delivery of the turn", got.view(tenant.EnvironmentID, harness.TraceOf(trace)), c.want)
		})
	}
}
