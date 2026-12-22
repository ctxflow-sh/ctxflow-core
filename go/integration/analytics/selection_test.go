//go:build integration

package analytics

import (
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// selectionTraffic is the same traffic for both environments, except that with declared each selection step also says what
// it received: dropped chunks that are unretrieved (d2), of a deleted source (d1) or unknown to the index (ghost), and a
// dropped record that was written again before the turn (r-2).
func selectionTraffic(declared bool) []map[string]any {
	source := func(id string) string { return `{"ctxflow.source_id":"` + id + `"}` }
	ingest := func(name, service string, span int, at string, p harness.PipelineSpan) harness.PipelineSpan {
		p.Name, p.Service, p.Trace, p.Span, p.At = name, service, span, span, at
		return p
	}
	upsert := func(span int, chunk, doc string) harness.PipelineSpan {
		return ingest("ingest.upsert", "kb", span, "08:00:02", harness.PipelineSpan{
			IDs: []string{chunk}, Hashes: []string{harness.HexHash(chunk)}, SourceID: doc, SourceVersion: "v1",
		})
	}
	parse := func(span int, doc string) harness.PipelineSpan {
		return ingest("ingest.parse", "corpus", span, "08:00:00", harness.PipelineSpan{SourceID: doc, SourceVersion: "v1"})
	}
	write := func(span int, at, id, version string) harness.PipelineSpan {
		return ingest("data.write", "sync", span, at, harness.PipelineSpan{
			Record: &harness.PipelineRecord{Source: "crm", IDs: []string{id}, Versions: []string{version}},
		})
	}
	corpus := harness.PipelineBody(
		parse(101, "doc-a"), parse(102, "doc-b"), parse(103, "doc-old"),
		upsert(104, "c1", "doc-a"), upsert(105, "c2", "doc-a"), upsert(106, "c3", "doc-a"),
		upsert(107, "d1", "doc-old"), upsert(108, "d2", "doc-b"),
		write(109, "08:00:00", "r-1", "v1"), write(110, "08:00:00", "r-2", "v1"), write(111, "08:30:00", "r-2", "v2"),
		ingest("ingest.delete", "corpus", 112, "08:40:00", harness.PipelineSpan{SourceID: "doc-old"}),
	)

	turn := func(n int, at string, calls ...func(harness.SpanOptions) harness.OTLPSpan) map[string]any {
		spans := []harness.OTLPSpan{harness.AgentSpan("picker", harness.SpanOptions{
			Trace: n, Span: n * 10, At: at, To: 5000, Attributes: []harness.KeyValue{
				harness.Attribute("session.id", "sel-"+strconv.Itoa(n)), harness.Attribute("user.id", "alice"),
			},
		})}
		for i, call := range calls {
			spans = append(spans, call(harness.SpanOptions{
				Trace: n, Span: n*10 + i + 1, Parent: n * 10, At: at, From: 100 * (i + 1), To: 100*(i+1) + 50,
			}))
		}
		return harness.RequestBody("picker", spans...)
	}
	selection := func(s harness.Selection) func(harness.SpanOptions) harness.OTLPSpan {
		if !declared {
			s.Input, s.InputScores, s.InputHashes, s.InputMetadata = nil, nil, nil, nil
		}
		return func(o harness.SpanOptions) harness.OTLPSpan { return harness.SelectionSpan(o, s) }
	}
	search := func(o harness.SpanOptions) harness.OTLPSpan {
		o.Attributes = []harness.KeyValue{harness.StringList("ctxflow.retrieval.item_metadata", []string{source("doc-a")})}
		return harness.RetrievalSpan("search", o, []string{"c3"}, []string{harness.HexHash("c3")})
	}
	read := func(o harness.SpanOptions) harness.OTLPSpan {
		o.Attributes = []harness.KeyValue{
			harness.Attribute("ctxflow.data.operation", "read"), harness.Attribute("ctxflow.data.source", "crm"),
			harness.StringList("ctxflow.data.record_ids", []string{"r-1"}), harness.StringList("ctxflow.data.record_versions", []string{"v1"}),
		}
		return harness.ToolSpan("load", o)
	}
	reranker := func(o harness.SpanOptions) harness.OTLPSpan {
		doc := func(id, sourceID string) harness.RerankedDocument {
			return harness.RerankedDocument{ID: id, Score: 0.5, Metadata: source(sourceID)}
		}
		var input []harness.RerankedDocument
		if declared {
			input = []harness.RerankedDocument{doc("c1", "doc-a"), doc("d1", "doc-old"), doc("d2", "doc-b")}
		}
		return harness.RerankerSpan(o, "model-oi", input, []harness.RerankedDocument{doc("c1", "doc-a")})
	}
	return []map[string]any{
		corpus,
		turn(1, "09:00:00", search, selection(harness.Selection{
			Kind: "rerank", Name: "model-r", Kept: []string{"c1", "c2"}, KeptScores: []float64{0.75, 0.5},
			Input: []string{"c1", "c2", "d1", "d2", "ghost"}, InputScores: []float64{0.75, 0.5, 0.25, 0.125, 0.0625},
			InputHashes:   []string{harness.HexHash("c1"), harness.HexHash("c2"), harness.HexHash("d1"), harness.HexHash("d2"), ""},
			InputMetadata: []string{source("doc-a"), source("doc-a"), source("doc-old"), source("doc-b"), source("doc-ghost")},
		})),
		turn(2, "09:10:00", reranker),
		turn(3, "09:20:00", read, selection(harness.Selection{
			Kind: "select", Source: "crm", Kept: []string{"r-1"}, Input: []string{"r-1", "r-2"},
		})),
		turn(4, "09:30:00", selection(harness.Selection{
			Kind: "select", Kept: []string{}, Input: []string{"d1", "d2"},
			InputMetadata: []string{source("doc-old"), source("doc-b")},
		})),
	}
}

// selectionView is one environment that received the traffic.
type selectionView struct {
	s *harness.Server
	a dataAccount
}

// answer is what a GET says, with what names the environment replaced, so that two environments compare.
type answer struct {
	Status int
	Body   any
}

// read gets the path and replaces the ids of the tenant and the refs that hash the environment by their natural keys.
func (v selectionView) read(t *testing.T, path string) answer {
	t.Helper()
	tn := v.a.tenant
	replacements := []string{tn.EnvironmentID, "ENV", tn.ProjectID, "PROJECT", tn.TenantID, "TENANT"}
	for _, key := range harness.Rows[string](t, `select distinct conversation_key from span
		where environment_id = $1 and conversation_key is not null order by 1`, tn.EnvironmentID) {
		replacements = append(replacements, harness.StableRef(tn.EnvironmentID, key), "CONVERSATION-"+key)
	}
	type spanRef struct {
		Ref  string `db:"span_ref"`
		Name string `db:"name"`
	}
	for _, r := range harness.Rows[spanRef](t, `select span_ref, trace_id || '-' || span_id as name from span
		where environment_id = $1 and span_ref is not null order by 2`, tn.EnvironmentID) {
		replacements = append(replacements, r.Ref, "SPAN-"+r.Name)
	}
	r := harness.Get(t, v.s, v.a.cred, strings.NewReplacer("{env}", tn.API(), "{project}", "/api/v1/projects/"+tn.ProjectID).Replace(path))
	replacements = append(replacements, artifactNames(harness.JSONValue(t, r.Body))...)
	return answer{r.Status, stripNoise(harness.JSONValue(t, []byte(strings.NewReplacer(replacements...).Replace(string(r.Body)))))}
}

// artifactNames are the replacements of the artifact node ids of a provenance graph, which hash the environment, by
// what each artifact is.
func artifactNames(doc any) []string {
	body, _ := doc.(map[string]any)
	nodes, _ := body["nodes"].([]any)
	var out []string
	for _, n := range nodes {
		node, ok := n.(map[string]any)
		if ok && node["type"] == "artifact" {
			out = append(out, fmt.Sprint(node["id"]), fmt.Sprintf("artifact:%v/%v/%v", node["kind"], node["ref"], node["versionKey"]))
		}
	}
	return out
}

// stripNoise removes what differs between two environments by construction, at any depth: database row ids (numeric
// "id" keys), trace refs (they hash the environment), receipt times and the order of graph nodes and edges (by hashed id).
func stripNoise(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return stripFields(v)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = stripNoise(item)
		}
		return out
	}
	return value
}

// stripFields is stripNoise of an object.
func stripFields(v map[string]any) map[string]any {
	out := map[string]any{}
	for k, item := range v {
		if _, number := item.(float64); (k == "id" && number) || k == "traceRef" || k == "receivedAt" {
			continue
		}
		out[k] = stripNoise(item)
		if list, ok := out[k].([]any); ok && (k == "nodes" || k == "edges") {
			slices.SortFunc(list, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		}
	}
	return out
}

// dropSelectionReport removes from a getTurn body the four fields that report what the selection steps did, which are
// meant to change when a step declares what it received: retrievedItems, deliveredItems, selections and the delivery of
// each context item. Every other field stays in the comparison.
func dropSelectionReport(body any) {
	turn, _ := body.(map[string]any)
	delete(turn, "retrievedItems")
	delete(turn, "deliveredItems")
	delete(turn, "selections")
	calls, _ := turn["toolCalls"].([]any)
	for _, c := range calls {
		call, _ := c.(map[string]any)
		items, _ := call["contextItems"].([]any)
		for _, i := range items {
			item, _ := i.(map[string]any)
			delete(item, "delivery")
		}
	}
}

// selectionPaths are the reads whose figures a dropped item must not change; {env} and {project} are the environment's.
func selectionPaths(t *testing.T, v selectionView) []string {
	t.Helper()
	window := "?" + harness.Window
	paths := []string{
		"{env}/conversations" + window, "{env}/conversations/issue-counts" + window,
		"{env}/omissions" + window, "{env}/omissions/summary" + window, "{env}/metrics" + window, "{env}/health" + window,
		"{env}/status", "{env}/capabilities", "{env}/agents" + window,
		"{env}/data/delivered" + window, "{env}/data/sources" + window, "{env}/data/index-health" + window,
		"{env}/data/never-retrieved" + window, "{env}/data/never-retrieved" + window + "&level=chunks",
		"{env}/data/records" + window, "{env}/data/record-versions?from=2027-01-01T00:00:00Z&to=2027-01-30T00:00:00Z",
		"{env}/data/record?source=crm&id=r-1", "{env}/data/record?source=crm&id=r-2",
		"{project}/catalog/documents" + window, "{project}/catalog/chunks?unknownSource=true",
		"{env}/provenance?start=artifact&kind=chunk&ref=d1&direction=forward",
		"{env}/provenance?start=artifact&kind=chunk&ref=d2&direction=forward",
		"{env}/provenance?start=artifact&kind=record&ref=" + url.QueryEscape("crm/r-2") + "&direction=forward",
		"{env}/provenance?start=artifact&kind=document&ref=doc-old&direction=forward",
	}
	for _, doc := range []string{"doc-a", "doc-b", "doc-old"} {
		paths = append(paths, "{env}/conversations"+window+"&document="+doc, "{project}/catalog/chunks?source="+doc)
	}
	for _, kind := range []string{"no_retrieval", "tool_failed", "retrieval_failed", "stale_context"} {
		paths = append(paths, "{env}/conversations"+window+"&kind="+kind)
	}
	for n := 1; n <= 4; n++ {
		key := "sel-" + strconv.Itoa(n)
		conversation := harness.StableRef(v.a.tenant.EnvironmentID, key)
		turnRef := harness.TraceOf(n) + "-" + harness.SpanOf(n*10)
		paths = append(paths, "{env}/conversations/"+conversation+"/turns", "{env}/turns/"+turnRef, "{env}/turns/"+turnRef+"/text")
	}
	for _, item := range []struct{ trace, span, rank int }{{1, 11, 0}, {1, 12, 0}, {1, 12, 1}, {2, 21, 0}, {3, 32, 0}} {
		call := harness.StableRef(v.a.tenant.EnvironmentID, harness.TraceOf(item.trace), harness.SpanOf(item.span))
		paths = append(paths, "{env}/provenance?start=item&turn="+harness.TraceOf(item.trace)+"-"+harness.SpanOf(item.trace*10)+
			"&call="+call+"&rank="+strconv.Itoa(item.rank))
	}
	return paths
}

func TestDroppedItemsChangeNoFigure(t *testing.T) {
	t.Parallel()
	s := harness.StartServer(t)
	views := [2]selectionView{{s, account(t, "selection-plain")}, {s, account(t, "selection-declared")}}
	for i, v := range views {
		harness.IngestAll(t, s, v.a.tenant.Secret, selectionTraffic(i == 1)...)
	}
	plain, declared := views[0], views[1]
	droppedRows := func(v selectionView) int {
		return harness.One[int](t, `select count(*)::int from span_document where environment_id = $1 and dropped`, v.a.tenant.EnvironmentID)
	}
	// The premise: only one environment holds dropped items (3 of the reranker, 2 of the OpenInference one, 1 record, 2 of
	// the step that kept nothing).
	harness.Equal(t, "dropped rows", [2]int{droppedRows(plain), droppedRows(declared)}, [2]int{0, 8})

	plainPaths, declaredPaths := selectionPaths(t, plain), selectionPaths(t, declared)
	for i, path := range declaredPaths {
		name := strings.ReplaceAll(plainPaths[i], plain.a.tenant.EnvironmentID, "ENV")
		t.Run("AC6 "+name, func(t *testing.T) {
			want, got := plain.read(t, plainPaths[i]), declared.read(t, path)
			if strings.HasPrefix(path, "{env}/turns/") && !strings.HasSuffix(path, "/text") {
				dropSelectionReport(want.Body)
				dropSelectionReport(got.Body)
			}
			harness.Equal(t, "answer", got, want)
		})
	}
	t.Run("AC6 the compared answers hold figures", func(t *testing.T) {
		var refused []string
		for _, path := range declaredPaths {
			if r := declared.read(t, path); r.Status != 200 {
				refused = append(refused, path)
				t.Logf("%d %s %v", r.Status, path, r.Body)
			}
		}
		harness.Equal(t, "reads that did not answer 200", refused, []string(nil))
		never := declared.read(t, "{env}/data/never-retrieved?"+harness.Window+"&level=chunks")
		ids := harness.Pluck(harness.JSONAt(t, never.Body, "result", "value", "page", "items").([]any),
			func(item any) string { return harness.JSONAt(t, item, "chunkId").(string) })
		slices.Sort(ids)
		harness.Equal(t, "chunks never retrieved", ids, []string{"d1", "d2"})
	})
}
