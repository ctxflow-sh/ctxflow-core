//go:build integration

package analytics

import (
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// chunkHash is the text hash of a chunk of the corpus: a sha256 as hex.
func chunkHash(chunk string) string {
	return harness.HexHash(map[string]string{"c1": "1", "c2": "2", "c3": "3", "d1": "d", "d2": "e"}[chunk])
}

// sourceOf is the metadata of an item of the document id.
func sourceOf(id string) string { return `{"ctxflow.source_id":"` + id + `"}` }

// droppedTitle is the source title that only a dropped item carries.
const droppedTitle = "Title only a dropped item carries"

var titledSource = `{"ctxflow.source_id":"doc-b","ctxflow.source_title":"` + droppedTitle + `"}`

// The day of the traffic, two weeks ago: the record views leave out what is dated after now. The month holds it and now,
// since the reads of records count by the time a span was received.
var (
	selectionDate  = harness.DateAgo(14)
	selectionDay   = selectionDate.Format(time.DateOnly)
	selectionMonth = daysAround(-13, 16)
)

// daysAround is the window between the midnights that many days from the day of the traffic.
func daysAround(from, to int) string {
	return "from=" + selectionDate.AddDate(0, 0, from).Format(time.RFC3339) + "&to=" + selectionDate.AddDate(0, 0, to).Format(time.RFC3339)
}

// daysBefore is a time of the day that many days before the day of the traffic, as an RFC 3339 text.
func daysBefore(days int, clock string) string {
	return selectionDate.AddDate(0, 0, -days).Format(time.DateOnly) + "T" + clock + "Z"
}

// selectionAt is a time of the day of the traffic as an RFC 3339 text; a text that holds its day stays as it is.
func selectionAt(clock string) string {
	if strings.Contains(clock, "T") {
		return clock
	}
	return selectionDay + "T" + clock + "Z"
}

// corpusBody is the ingestion of the three documents into the index (parse, chunk, upsert), the writes of two records and
// the delete of doc-old.
func corpusBody() map[string]any {
	ingest := func(name, service string, span int, at string, p harness.PipelineSpan) harness.PipelineSpan {
		p.Name, p.Service, p.Trace, p.Span, p.At = name, service, span, span, selectionAt(at)
		return p
	}
	var spans []harness.PipelineSpan
	for i, c := range [][2]string{{"c1", "doc-a"}, {"c2", "doc-a"}, {"c3", "doc-a"}, {"d1", "doc-old"}, {"d2", "doc-b"}} {
		p := harness.PipelineSpan{IDs: []string{c[0]}, Hashes: []string{chunkHash(c[0])}, SourceID: c[1], SourceVersion: "v1"}
		spans = append(spans, ingest("ingest.chunk", "splitter", 121+i, "08:00:01", p), ingest("ingest.upsert", "kb", 104+i, "08:00:02", p))
	}
	for i, doc := range []string{"doc-a", "doc-b", "doc-old"} {
		spans = append(spans, ingest("ingest.parse", "corpus", 101+i, "08:00:00", harness.PipelineSpan{SourceID: doc, SourceVersion: "v1"}))
	}
	for i, w := range [][3]string{{"08:00:00", "r-1", "v1"}, {"08:00:00", "r-2", "v1"}, {"08:30:00", "r-2", "v2"}} {
		spans = append(spans, ingest("data.write", "sync", 109+i, w[0], harness.PipelineSpan{
			Record: &harness.PipelineRecord{Source: "crm", IDs: []string{w[1]}, Versions: []string{w[2]}},
		}))
	}
	spans = append(spans, ingest("ingest.delete", "corpus", 112, "08:40:00", harness.PipelineSpan{SourceID: "doc-old"}))
	return harness.PipelineBody(spans...)
}

type spanMaker = func(harness.SpanOptions) harness.OTLPSpan

// turnBody is the agent turn n at the time of the day, in the conversation "sel-<n>", with the calls in order.
func turnBody(n int, at string, calls ...spanMaker) map[string]any {
	spans := []harness.OTLPSpan{harness.AgentSpan("picker", harness.SpanOptions{
		Trace: n, Span: n * 10, At: selectionAt(at), To: 5000, Attributes: []harness.KeyValue{
			harness.Attribute("session.id", "sel-"+strconv.Itoa(n)), harness.Attribute("user.id", "alice"),
		},
	})}
	for i, call := range calls {
		spans = append(spans, call(harness.SpanOptions{
			Trace: n, Span: n*10 + i + 1, Parent: n * 10, At: selectionAt(at), From: 100 * (i + 1), To: 100*(i+1) + 50,
		}))
	}
	return harness.RequestBody("picker", spans...)
}

// stepThatChose is the span of a selection step; without declared it says nothing about what it received.
func stepThatChose(declared bool, s harness.Selection) spanMaker {
	if !declared {
		s.Input, s.InputScores, s.InputHashes, s.InputMetadata = nil, nil, nil, nil
	}
	return func(o harness.SpanOptions) harness.OTLPSpan { return harness.SelectionSpan(o, s) }
}

// selectionTraffic is the same traffic for both environments, except that with declared each selection step also says what
// it received: chunks dropped before they are first retrieved (turn 6), unretrieved (d2), of a deleted source (d1),
// unknown to the index (ghost) or with no id and no text, and a dropped record that was written again before the turn (r-2).
func selectionTraffic(declared bool) []map[string]any {
	search := func(o harness.SpanOptions) harness.OTLPSpan {
		metadata := []string{sourceOf("doc-a"), sourceOf("doc-a")}
		o.Attributes = []harness.KeyValue{harness.StringList("ctxflow.retrieval.item_metadata", metadata)}
		return harness.RetrievalSpan("search", o, []string{"c3", "c2"}, []string{chunkHash("c3"), chunkHash("c2")})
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
			return harness.RerankedDocument{ID: id, Score: 0.5, Metadata: sourceOf(sourceID)}
		}
		var input []harness.RerankedDocument
		if declared {
			input = []harness.RerankedDocument{doc("c1", "doc-a"), doc("d1", "doc-old"), doc("d2", "doc-b")}
		}
		return harness.RerankerSpan(o, "RankerOI._postprocess_nodes", input, []harness.RerankedDocument{doc("c1", "doc-a")})
	}
	return []map[string]any{
		corpusBody(),
		turnBody(6, "08:50:00", stepThatChose(declared, harness.Selection{
			Kind: "select", Name: "early-filter", Kept: []string{}, Input: []string{"c1", "c3", "d2"},
			InputHashes:   []string{chunkHash("c1"), chunkHash("c3"), chunkHash("d2")},
			InputMetadata: []string{sourceOf("doc-a"), sourceOf("doc-a"), titledSource},
		})),
		// The rerank leaves out c3 of the search: declared with its input, deduced from what it kept (c2) without it.
		turnBody(1, "09:00:00", search, stepThatChose(declared, harness.Selection{
			Kind: "rerank", Name: "model-r", Kept: []string{"c1", "c2"}, KeptScores: []float64{0.75, 0.5},
			Input: []string{"c1", "c2", "c3", "d1", "d2", "ghost"}, InputScores: []float64{0.75, 0.5, 0.375, 0.25, 0.125, 0.0625},
			InputHashes: []string{chunkHash("c1"), chunkHash("c2"), chunkHash("c3"), chunkHash("d1"), chunkHash("d2"), ""},
			InputMetadata: []string{
				sourceOf("doc-a"), sourceOf("doc-a"), sourceOf("doc-a"), sourceOf("doc-old"), titledSource, sourceOf("doc-ghost"),
			},
		})),
		turnBody(2, "09:10:00", reranker),
		turnBody(3, "09:20:00", read,
			stepThatChose(declared, harness.Selection{
				Kind: "select", Source: "crm", Kept: []string{"r-1", "r-9"}, Input: []string{"r-1", "r-2", "r-9"},
			}),
			stepThatChose(declared, harness.Selection{
				Kind: "select", Kept: []string{}, Input: []string{""}, InputHashes: []string{""},
			})),
		turnBody(4, "09:30:00", stepThatChose(declared, harness.Selection{
			Kind: "select", Kept: []string{}, Input: []string{"d1", "d2"},
			InputHashes: []string{chunkHash("d1"), chunkHash("d2")}, InputMetadata: []string{sourceOf("doc-old"), titledSource},
		})),
		// The kept item is known only by the hash of its text; the dropped one has an id.
		turnBody(5, "09:40:00", stepThatChose(declared, harness.Selection{
			Kind: "rerank", Kept: []string{""}, KeptHashes: []string{harness.HexHash("a")}, KeptScores: []float64{0.75},
			Input: []string{"", "d2"}, InputHashes: []string{harness.HexHash("a"), chunkHash("d2")},
			InputScores: []float64{0.75, 0.25}, InputMetadata: []string{"", titledSource},
		})),
	}
}

// onlyDroppedTraffic is the corpus and one select that keeps nothing: with declared, the only items of the environment are
// dropped ones.
func onlyDroppedTraffic(declared bool) []map[string]any {
	return []map[string]any{
		corpusBody(),
		turnBody(4, "09:30:00", stepThatChose(declared, harness.Selection{
			Kind: "select", Kept: []string{}, Input: []string{"d1", "d2"},
			InputHashes: []string{chunkHash("d1"), chunkHash("d2")}, InputMetadata: []string{sourceOf("doc-old"), titledSource},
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

// dropSelectionReport removes from a getTurn body the five fields that report what the selection steps did, which are
// meant to change when a step declares what it received: retrievedItems, retrievedComplete, deliveredItems, selections
// and the delivery of each context item. Every other field stays in the comparison.
func dropSelectionReport(body any) {
	turn, _ := body.(map[string]any)
	delete(turn, "retrievedItems")
	delete(turn, "retrievedComplete")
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

// itemAt is the item at rank of the call with the span label in the turn of the trace label.
type itemAt struct{ trace, span, rank int }

// selectionScenario is a traffic with the turns it holds, the items it delivered and the ranks where only a declaring step
// has something: a dropped item.
type selectionScenario struct {
	traffic                 func(declared bool) []map[string]any
	turns                   []int
	delivered, droppedRanks []itemAt
	// droppedRows counts the rows of the declaring environment, those of the item with no id and no text left out.
	droppedRows int
	// complete is retrievedComplete of each turn in the declaring environment. In the plain one no turn is complete: each
	// holds a step that says nothing of what it received and whose input cannot be deduced.
	complete map[int]bool
	// filtered are, by catalog path, the chunks that the declaring environment says were filtered out. The plain
	// environment says so of none.
	filtered map[string]map[string]filtering
}

// filtering is the two figures of a catalog chunk that change by design when a step drops an item.
type filtering struct {
	out int
	by  string
}

// selectionPaths are the reads whose figures a dropped item must not change; {env} and {project} are the environment's.
func selectionPaths(v selectionView, sc selectionScenario) []string {
	window, month := "?"+harness.Window, "?"+selectionMonth
	paths := []string{
		"{env}/conversations" + window, "{env}/conversations/issue-counts" + window,
		"{env}/omissions" + window, "{env}/omissions/summary" + window, "{env}/metrics" + window, "{env}/health" + window,
		"{env}/status", "{env}/capabilities", "{env}/agents" + window,
		"{env}/data/delivered" + window, "{env}/data/sources" + window, "{env}/data/index-health" + window,
		"{env}/data/never-retrieved" + window, "{env}/data/never-retrieved" + window + "&level=chunks",
		"{env}/data/records" + month, "{env}/data/record-versions" + month,
		"{env}/data/record?source=crm&id=r-1", "{env}/data/record?source=crm&id=r-2",
		"{project}/catalog/documents" + window, "{project}/catalog/chunks?unknownSource=true",
		"{env}/provenance?start=artifact&kind=chunk&ref=d1&direction=forward",
		"{env}/provenance?start=artifact&kind=chunk&ref=d2&direction=forward",
		"{env}/provenance?start=artifact&kind=record&ref=" + url.QueryEscape("crm/r-2") + "&direction=forward",
		"{env}/provenance?start=artifact&kind=document&ref=doc-old&direction=forward",
	}
	// doc-b, doc-old and doc-ghost have dropped items that no other step retrieved.
	for _, doc := range []string{"doc-a", "doc-b", "doc-old", "doc-ghost"} {
		paths = append(paths, "{env}/conversations"+window+"&document="+doc,
			"{env}/conversations/issue-counts"+window+"&document="+doc, "{project}/catalog/chunks?source="+doc)
	}
	for _, kind := range []string{"no_retrieval", "tool_failed", "retrieval_failed", "stale_context"} {
		paths = append(paths, "{env}/conversations"+window+"&kind="+kind)
	}
	for _, n := range sc.turns {
		conversation := harness.StableRef(v.a.tenant.EnvironmentID, "sel-"+strconv.Itoa(n))
		turnRef := turnRefOf(n)
		paths = append(paths, "{env}/conversations/"+conversation+"/turns", "{env}/turns/"+turnRef, "{env}/turns/"+turnRef+"/text")
	}
	return append(paths, itemPaths(v, sc.delivered)...)
}

func turnRefOf(n int) string { return harness.TraceOf(n) + "-" + harness.SpanOf(n*10) }

// itemPaths are the provenance reads that start from the items.
func itemPaths(v selectionView, items []itemAt) []string {
	paths := make([]string, len(items))
	for i, item := range items {
		call := harness.StableRef(v.a.tenant.EnvironmentID, harness.TraceOf(item.trace), harness.SpanOf(item.span))
		paths[i] = "{env}/provenance?start=item&turn=" + turnRefOf(item.trace) + "&call=" + call + "&rank=" + strconv.Itoa(item.rank)
	}
	return paths
}

func TestDroppedItemsChangeNoFigure(t *testing.T) {
	t.Parallel()
	s := harness.StartServer(t)
	t.Run("mixed traffic", func(t *testing.T) {
		declared := assertNoFigureChanges(t, s, "selection", selectionScenario{
			traffic: selectionTraffic, turns: []int{1, 2, 3, 4, 5, 6},
			delivered:    []itemAt{{1, 11, 0}, {1, 11, 1}, {1, 12, 0}, {1, 12, 1}, {2, 21, 0}, {3, 32, 0}},
			droppedRanks: []itemAt{{1, 12, 2}, {2, 21, 1}, {3, 32, 2}, {4, 41, 0}, {5, 51, 1}, {6, 61, 0}},
			droppedRows:  13,
			// Turn 3 holds a step that received an item with no id and no text: it cannot be identified, so no figure counts it
			// and it does not make the count incomplete.
			complete: map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true},
			filtered: map[string]map[string]filtering{
				"{project}/catalog/chunks?source=doc-a": {"c3": {1, "model-r"}},
			},
		})
		t.Run("a dropped item and a record a select names are not retrievals or reads", declared.absoluteFigures)
	})
	t.Run("an environment whose only items are dropped", func(t *testing.T) {
		assertNoFigureChanges(t, s, "selection-only", selectionScenario{
			traffic: onlyDroppedTraffic, turns: []int{4}, droppedRanks: []itemAt{{4, 41, 0}}, droppedRows: 2,
			complete: map[int]bool{4: true},
		})
	})
	for _, d := range discardScenarios() {
		t.Run(d.name, func(t *testing.T) { assertDiscardAlone(t, s, d) })
	}
}

// assertNoFigureChanges sends the traffic of the scenario to two environments, one with what the steps received, compares
// every read, and returns the declaring one.
func assertNoFigureChanges(t *testing.T, s *harness.Server, label string, sc selectionScenario) selectionView {
	t.Helper()
	views := [2]selectionView{{s, account(t, label+"-plain")}, {s, account(t, label+"-declared")}}
	for i, v := range views {
		harness.IngestAll(t, s, v.a.tenant.Secret, sc.traffic(i == 1)...)
	}
	plain, declared := views[0], views[1]
	assertPremise(t, plain, declared, sc.droppedRows)

	plainPaths, declaredPaths := selectionPaths(plain, sc), selectionPaths(declared, sc)
	plainRefused, declaredRefused := itemPaths(plain, sc.droppedRanks), itemPaths(declared, sc.droppedRanks)
	plainAll, declaredAll := slices.Concat(plainPaths, plainRefused), slices.Concat(declaredPaths, declaredRefused)
	for i, path := range declaredAll {
		name := strings.ReplaceAll(plainAll[i], plain.a.tenant.EnvironmentID, "ENV")
		t.Run(name, func(t *testing.T) { assertSameAnswer(t, plain, plainAll[i], declared, path, sc.filtered[path]) })
	}
	t.Run("every read answers 200, and provenance from the rank of a dropped item is refused", func(t *testing.T) {
		var refused []string
		for _, path := range declaredAll {
			if r := declared.read(t, path); r.Status != 200 {
				refused = append(refused, path)
				t.Logf("%d %s %v", r.Status, path, r.Body)
			}
		}
		harness.Equal(t, "reads that did not answer 200", refused, declaredRefused)
	})
	t.Run("retrievedComplete of each turn", func(t *testing.T) { assertCompleteness(t, plain, declared, sc) })
	return declared
}

// assertCompleteness checks, apart from the comparison of getTurn, which turns say that their count is complete.
func assertCompleteness(t *testing.T, plain, declared selectionView, sc selectionScenario) {
	t.Helper()
	of := func(v selectionView, turn int) any {
		return harness.JSONAt(t, v.read(t, "{env}/turns/"+turnRefOf(turn)).Body, "retrievedComplete")
	}
	got, want := map[int][2]any{}, map[int][2]any{}
	for _, turn := range sc.turns {
		got[turn], want[turn] = [2]any{of(plain, turn), of(declared, turn)}, [2]any{false, sc.complete[turn]}
	}
	harness.Equal(t, "retrievedComplete {plain, declared} by turn", got, want)
}

func assertSameAnswer(
	t *testing.T, plain selectionView, plainPath string, declared selectionView, declaredPath string, filtered map[string]filtering,
) {
	t.Helper()
	want, got := plain.read(t, plainPath), declared.read(t, declaredPath)
	if strings.HasPrefix(declaredPath, "{env}/turns/") && !strings.HasSuffix(declaredPath, "/text") {
		dropSelectionReport(want.Body)
		dropSelectionReport(got.Body)
	}
	if strings.HasPrefix(declaredPath, "{project}/catalog/chunks") {
		harness.Equal(t, "filtered without a declared step", takeFiltering(t, want.Body), map[string]filtering{})
		expected := map[string]filtering{}
		maps.Copy(expected, filtered)
		harness.Equal(t, "filtered with the declared steps", takeFiltering(t, got.Body), expected)
	}
	harness.Equal(t, "answer", got, want)
}

// takeFiltering removes filteredOut and filteredMostlyBy from the chunks of a catalog body and returns, by item ref,
// those that say the chunk was filtered out or give a step name that is not null.
func takeFiltering(t *testing.T, body any) map[string]filtering {
	t.Helper()
	found := map[string]filtering{}
	for _, item := range harness.JSONAt(t, body, "items").([]any) {
		by := harness.JSONAt(t, item, "filteredMostlyBy")
		out, _ := harness.JSONAt(t, item, "filteredOut").(float64)
		if out != 0 || by != nil {
			found[fmt.Sprint(harness.JSONAt(t, item, "itemRef"))] = filtering{int(out), fmt.Sprint(by)}
		}
		chunk, _ := item.(map[string]any)
		delete(chunk, "filteredOut")
		delete(chunk, "filteredMostlyBy")
	}
	return found
}

// assertPremise fails unless only the declaring environment holds dropped items, with their hashes and the title.
func assertPremise(t *testing.T, plain, declared selectionView, want int) {
	t.Helper()
	count := func(v selectionView, needle string) int {
		// The step of the item with no id and no text (span 33) is left out: the spec does not say what it stores.
		return harness.One[int](t, `select count(*)::int from span_document d join span s on s.id = d.span_id
			where d.environment_id = $1 and d.dropped and s.span_id <> $2 and strpos(d::text, $3) > 0`,
			v.a.tenant.EnvironmentID, harness.SpanOf(33), needle)
	}
	harness.Equal(t, "dropped rows", [2]int{count(plain, ""), count(declared, "")}, [2]int{0, want})
	harness.Equal(t, "dropped rows with the hash of d2", count(declared, chunkHash("d2")) > 0, true)
	harness.Equal(t, "dropped rows with the title", count(declared, droppedTitle) > 0, true)
}

// absoluteFigures checks, in the declaring environment, figures that a fault present in both environments would change.
func (v selectionView) absoluteFigures(t *testing.T) {
	never := v.read(t, "{env}/data/never-retrieved?"+harness.Window+"&level=chunks")
	ids := harness.Pluck(harness.JSONAt(t, never.Body, "result", "value", "page", "items").([]any),
		func(item any) string { return harness.JSONAt(t, item, "chunkId").(string) })
	slices.Sort(ids)
	harness.Equal(t, "chunks never retrieved", ids, []string{"d1", "d2"})
	// Retrievals, reranks and record reads: the search, the two rerankers with ids, the load of a record and the rerank that
	// kept an item known only by its text, which has no id. No select adds to it.
	harness.AssertJSONEqual(t, "retrievalIdCoverage",
		harness.JSONAt(t, never.Body, "result", "value", "guard", "retrievalIdCoverage"), ratioText(4, 5))

	// A select over records is not another read: the load read one record of the two that were written. The reads of the
	// month are on the time a span was received, so the past traffic is dated as received when it ran.
	harness.AlignReceived(t, v.a.tenant.EnvironmentID)
	records := v.read(t, "{env}/data/records?"+selectionMonth)
	harness.AssertJSONEqual(t, "records read", harness.JSONAt(t, records.Body, "items"),
		`[{"dataSource":"crm","records":1,"written":2}]`)
	harness.Equal(t, "lastSeen of record_reads", v.capability(t, "derived", "id", "record_reads", "lastSeen"),
		any(selectionAt("09:20:00.100")))

	// r-1 was loaded once and then selected: one read, by the load.
	detail := v.read(t, "{env}/data/record?source=crm&id=r-1")
	harness.Equal(t, "status of r-1", detail.Status, 200)
	harness.Equal(t, "reads of r-1", harness.JSONAt(t, detail.Body, "summary", "reads", "total"), any(float64(1)))
	items := harness.JSONAt(t, detail.Body, "summary", "reads", "items").([]any)
	reads := harness.Pluck(items, func(r any) [2]any {
		return [2]any{harness.JSONAt(t, r, "tool"), harness.JSONAt(t, r, "turnRef")}
	})
	harness.Equal(t, "who read r-1", reads, [][2]any{{"load", turnRefOf(3)}})

	versions, _ := readData[recordVersionsPage](t, v.s, v.a, "record-versions", selectionMonth)
	r1 := harness.Find(t, versions.Items, "r-1 in record versions", func(r recordVersion) bool { return r.ID == "r-1" })
	harness.Equal(t, "reads of r-1 in record versions", r1.Reads, 1)

	// r-9 is named by a select only: nothing read or wrote it.
	harness.Equal(t, "status of r-9", v.read(t, "{env}/data/record?source=crm&id=r-9").Status, 404)
	harness.Equal(t, "r-9 in record versions", harness.Select(versions.Items, func(r recordVersion) bool { return r.ID == "r-9" }),
		[]recordVersion(nil))
}

// capability is the field of the entry of the capabilities list whose key is value.
func (v selectionView) capability(t *testing.T, list, key, value, field string) any {
	t.Helper()
	entries := harness.JSONAt(t, v.read(t, "{env}/capabilities").Body, list).([]any)
	entry := harness.Find(t, entries, list+" "+value, func(e any) bool { return harness.JSONAt(t, e, key) == value })
	return harness.JSONAt(t, entry, field)
}

// discardScenario is a small traffic where counting the one dropped item as evidence would change the reads in paths.
type discardScenario struct {
	name    string
	traffic func(declared bool) []map[string]any
	paths   []string
	// premise fails unless the plain environment is in the state that the dropped item must leave as it is.
	premise func(t *testing.T, plain selectionView)
}

// discards is a select that keeps nothing and, with declared, says that it received the chunk of the document.
func discards(declared bool, chunk, doc string) spanMaker {
	return stepThatChose(declared, harness.Selection{
		Kind: "select", Kept: []string{}, Input: []string{chunk},
		InputHashes: []string{harness.HexHash("b")}, InputMetadata: []string{sourceOf(doc)},
	})
}

// retrieves is a retrieval of the chunk of the document, with its hash.
func retrieves(chunk, doc string) spanMaker {
	return func(o harness.SpanOptions) harness.OTLPSpan {
		o.Attributes = []harness.KeyValue{harness.StringList("ctxflow.retrieval.item_metadata", []string{sourceOf(doc)})}
		return harness.RetrievalSpan("search", o, []string{chunk}, []string{harness.HexHash("a")})
	}
}

// writtenDocs is the parse of each document and the upsert of its chunk {chunk, document}, then the delete of the sources.
func writtenDocs(chunks [][2]string, deleted ...string) map[string]any {
	var spans []harness.PipelineSpan
	add := func(name, service, at string, p harness.PipelineSpan) {
		p.Name, p.Service, p.At, p.Trace, p.Span = name, service, selectionAt(at), 201+len(spans), 201+len(spans)
		spans = append(spans, p)
	}
	for _, c := range chunks {
		add("ingest.parse", "corpus", "08:00:00", harness.PipelineSpan{SourceID: c[1], SourceVersion: "v1"})
		add("ingest.upsert", "kb", "08:00:02", harness.PipelineSpan{
			IDs: []string{c[0]}, Hashes: []string{harness.HexHash("b")}, SourceID: c[1], SourceVersion: "v1",
		})
	}
	for _, doc := range deleted {
		add("ingest.delete", "corpus", "08:40:00", harness.PipelineSpan{SourceID: doc})
	}
	return harness.PipelineBody(spans...)
}

func discardScenarios() []discardScenario {
	window := "?" + harness.Window
	return []discardScenario{
		{
			name: "a signal that stopped stays stopped",
			traffic: func(declared bool) []map[string]any {
				return []map[string]any{
					turnBody(1, daysBefore(13, "09:00:00"), retrieves("s1", "doc-s")),
					turnBody(2, "09:00:00", discards(declared, "s2", "doc-s")),
				}
			},
			paths: []string{"{env}/status", "{env}/capabilities", "{env}/health" + window},
			premise: func(t *testing.T, plain selectionView) {
				for _, signal := range []string{"retrieval-ids", "item-metadata", "item-hash"} {
					harness.Equal(t, "state of "+signal, plain.capability(t, "signals", "signal", signal, "state"), any("stopped"))
				}
				stopped := harness.JSONAt(t, plain.read(t, "{env}/status").Body, "stopped").([]any)
				signals := harness.Pluck(stopped, func(e any) any { return harness.JSONAt(t, e, "signal") })
				harness.Equal(t, "status lists retrieval-ids as stopped", slices.Contains(signals, any("retrieval-ids")), true)
			},
		},
		{
			name: "a dropped chunk does not make the stale turn count for its document",
			traffic: func(declared bool) []map[string]any {
				return []map[string]any{
					writtenDocs([][2]string{{"g1", "doc-gone"}, {"o1", "doc-other"}}, "doc-gone"),
					turnBody(1, "09:00:00", retrieves("g1", "doc-gone"), discards(declared, "o1", "doc-other")),
				}
			},
			paths: []string{"{env}/conversations/issue-counts" + window + "&document=doc-other"},
			premise: func(t *testing.T, plain selectionView) {
				all := plain.read(t, "{env}/conversations/issue-counts?"+harness.Window)
				harness.Equal(t, "stale conversations", harness.JSONAt(t, all.Body, "byKind", "stale_context"), any(float64(1)))
			},
		},
		{
			name: "the source state of a dropped chunk is not known to the environment",
			traffic: func(declared bool) []map[string]any {
				return []map[string]any{
					writtenDocs([][2]string{{"k1", "doc-written"}}),
					turnBody(1, "09:00:00", retrieves("x1", "doc-unwritten"), discards(declared, "k1", "doc-written")),
				}
			},
			paths: []string{"{env}/omissions" + window, "{env}/omissions/summary" + window},
			premise: func(t *testing.T, plain selectionView) {
				summary := plain.read(t, "{env}/omissions/summary?"+harness.Window)
				kinds := harness.JSONAt(t, summary.Body, "kinds").([]any)
				stale := harness.Find(t, kinds, "stale_context", func(k any) bool { return harness.JSONAt(t, k, "kind") == "stale_context" })
				// No delivered item has a known source state, so there is no stale figure.
				harness.Equal(t, "stale_context count", harness.JSONAt(t, stale, "count"), nil)
			},
		},
	}
}

// assertDiscardAlone sends the traffic of the scenario to two environments, one with what the select received, and
// compares the reads of the scenario.
func assertDiscardAlone(t *testing.T, s *harness.Server, d discardScenario) {
	t.Helper()
	views := [2]selectionView{{s, account(t, "discard-plain")}, {s, account(t, "discard-declared")}}
	for i, v := range views {
		harness.IngestAll(t, s, v.a.tenant.Secret, d.traffic(i == 1)...)
	}
	plain, declared := views[0], views[1]
	dropped := func(v selectionView) int {
		return harness.One[int](t, `select count(*)::int from span_document d
			where d.environment_id = $1 and d.dropped and strpos(d::text, $2) > 0`, v.a.tenant.EnvironmentID, harness.HexHash("b"))
	}
	harness.Equal(t, "dropped rows with their hash", [2]int{dropped(plain), dropped(declared)}, [2]int{0, 1})
	d.premise(t, plain)
	for _, path := range d.paths {
		t.Run(path, func(t *testing.T) {
			want, got := plain.read(t, path), declared.read(t, path)
			harness.Equal(t, "status of the plain read", want.Status, 200)
			harness.Equal(t, "answer", got, want)
		})
	}
}

// stepRow is a row of GET .../data/selections.
type stepRow struct {
	Step               string   `json:"step"`
	Reason             *string  `json:"reason"`
	Calls              int      `json:"calls"`
	FailedCalls        int      `json:"failedCalls"`
	CallsWithoutInput  int      `json:"callsWithoutInput"`
	CallsWithoutOutput int      `json:"callsWithoutOutput"`
	Received           int      `json:"received"`
	Discarded          int      `json:"discarded"`
	Rate               *float64 `json:"rate"`
}

// stepsBody is GET .../data/selections.
type stepsBody struct {
	EnvironmentID string    `json:"environmentId"`
	Range         viewRange `json:"range"`
	Result        figureOf[struct {
		Items      []stepRow `json:"items"`
		NextCursor *string   `json:"nextCursor"`
	}] `json:"result"`
}

// stepCall is one call of a selection step: n items received and the first kept of them passed on. A negative number
// leaves that list out of the span.
type stepCall struct {
	name, reason   string
	received, kept int
	rerank, failed bool
}

// selection is the declaration of the call.
func (c stepCall) selection() harness.Selection {
	s := harness.Selection{Kind: "select", Name: c.name, Reason: c.reason}
	if c.rerank {
		s.Kind = "rerank"
	}
	if c.failed {
		s.Status = "ERROR"
	}
	ids := func(n int) []string {
		if n < 0 {
			return nil
		}
		out := make([]string, n)
		for i := range out {
			out[i] = "item-" + strconv.Itoa(i)
		}
		return out
	}
	s.Input, s.Kept = ids(c.received), ids(c.kept)
	return s
}

// stepCallsBody is the agent turn of the trace at the instant (RFC 3339) with the calls under it. The same trace and
// instant give the same span ids, so a second body sends the spans again.
func stepCallsBody(trace int, at string, calls ...stepCall) map[string]any {
	spans := []harness.OTLPSpan{harness.AgentSpan("picker", harness.SpanOptions{Trace: trace, Span: 1, At: at, To: 5000})}
	for i, c := range calls {
		o := harness.SpanOptions{Trace: trace, Span: i + 2, Parent: 1, At: at, From: 100 * (i + 1), To: 100*(i+1) + 50, Failed: c.failed}
		spans = append(spans, harness.SelectionSpan(o, c.selection()))
	}
	return harness.RequestBody("picker", spans...)
}

// stepWindow is the day of the traffic of the step figures.
var stepWindow = daysAround(0, 1)

// stepSuite is the environment whose step figures are read, and the scopes around it that must not add to them.
type stepSuite struct {
	s                           *harness.Server
	main, sibling, far, foreign dataAccount
}

func newStepSuite(t *testing.T) *stepSuite {
	t.Helper()
	x := &stepSuite{s: harness.StartServer(t), main: account(t, "steps-a"), foreign: account(t, "steps-b")}
	x.sibling = dataAccount{harness.SeedEnvironment(t, x.main.tenant, "steps-sibling"), x.main.cred}
	otherProject := x.main.tenant
	otherProject.ProjectID = uuid.NewString()
	harness.Exec(t, `insert into project (id, tenant_id, name, slug) values ($1, $2, 'other', 'other')`,
		otherProject.ProjectID, otherProject.TenantID)
	x.far = dataAccount{harness.SeedEnvironment(t, otherProject, "steps-far"), x.main.cred}

	top2 := func(received, kept int) stepCall {
		return stepCall{name: "model-r", reason: "top 2", received: received, kept: kept, rerank: true}
	}
	failed := func(c stepCall) stepCall {
		c.failed = true
		return c
	}
	harness.IngestAll(t, x.s, x.main.tenant.Secret,
		stepCallsBody(1, selectionAt("09:00:00"),
			top2(4, 2), top2(3, 3), failed(top2(6, 1)), failed(top2(-1, 1)), top2(-1, 2), top2(5, -1),
			stepCall{name: "model-r", reason: "threshold", received: 2, kept: 1, rerank: true},
			stepCall{name: "budget", reason: "tokens", received: 4, kept: 2},
			stepCall{received: 2, kept: 0},
			stepCall{received: 5, kept: 4, rerank: true},
			stepCall{name: "keeps-all", received: 2, kept: 2},
			stepCall{name: "blind", received: -1, kept: 1},
			failed(stepCall{name: "broken", received: 3, kept: 1}),
		),
		// The same span twice: the second version is the one that counts.
		stepCallsBody(2, selectionAt("10:00:00"), stepCall{name: "resent", received: 3, kept: 3}),
		stepCallsBody(2, selectionAt("10:00:00"), stepCall{name: "resent", received: 3, kept: 1}),
		// Five days before the others.
		stepCallsBody(3, daysBefore(5, "09:00:00"), stepCall{name: "earlier", received: 2, kept: 1}),
	)
	for i, other := range []dataAccount{x.sibling, x.far, x.foreign} {
		harness.IngestAll(t, x.s, other.tenant.Secret,
			stepCallsBody(1, selectionAt("09:00:00"), top2(10+i, 1), stepCall{name: "elsewhere", received: 1, kept: 0}))
	}
	// The range is on the time a span was received, so the past traffic is dated as received when it ran.
	for _, a := range []dataAccount{x.main, x.sibling, x.far, x.foreign} {
		harness.AlignReceived(t, a.tenant.EnvironmentID)
	}
	return x
}

// read gets the steps of the account over the query: the rows with their rates rounded to 9 decimals.
func (x *stepSuite) read(t *testing.T, a dataAccount, query string) []stepRow {
	t.Helper()
	out, _ := readData[stepsBody](t, x.s, a, "selections", query)
	harness.Equal(t, "environmentId", out.EnvironmentID, a.tenant.EnvironmentID)
	harness.Equal(t, "status", out.Result.Status, "available")
	value := harness.Deref(t, out.Result.Value, "result value")
	harness.Equal(t, "nextCursor", value.NextCursor, nil)
	for i, row := range value.Items {
		if row.Rate != nil {
			value.Items[i].Rate = new(roundRate(*row.Rate))
		}
	}
	return value.Items
}

func roundRate(rate float64) float64 { return math.Round(rate*1e9) / 1e9 }

// byStep sorts the rows by step and reason, to compare them as a set.
func byStep(rows []stepRow) []stepRow {
	key := func(r stepRow) string {
		if r.Reason == nil {
			return r.Step
		}
		return r.Step + "/" + *r.Reason
	}
	out := slices.Clone(rows)
	slices.SortFunc(out, func(a, b stepRow) int { return strings.Compare(key(a), key(b)) })
	return out
}

// ratedRow is a row of calls that all reported both lists.
func ratedRow(step string, received, discarded int) stepRow {
	return stepRow{Step: step, Calls: 1, Received: received, Discarded: discarded, Rate: new(roundRate(float64(discarded) / float64(received)))}
}

func withStepReason(r stepRow, reason string) stepRow {
	r.Reason = &reason
	return r
}

// mainRated are the rows of the main environment that have a rate, highest rate first, then most received.
func mainRated() []stepRow {
	top2 := withStepReason(ratedRow("model-r", 7, 2), "top 2")
	top2.Calls, top2.FailedCalls, top2.CallsWithoutInput, top2.CallsWithoutOutput = 4, 2, 1, 1
	return []stepRow{
		ratedRow("select", 2, 2),
		ratedRow("resent", 3, 2),
		withStepReason(ratedRow("budget", 4, 2), "tokens"),
		withStepReason(ratedRow("model-r", 2, 1), "threshold"),
		top2,
		ratedRow("rerank", 5, 1),
		ratedRow("keeps-all", 2, 0),
	}
}

// mainUnrated are the rows of the main environment with nothing received, so no rate.
func mainUnrated() []stepRow {
	return []stepRow{
		{Step: "blind", Calls: 1, CallsWithoutInput: 1},
		{Step: "broken", FailedCalls: 1},
	}
}

func TestSelectionStepFigures(t *testing.T) {
	t.Parallel()
	x := newStepSuite(t)
	t.Run("one row per step and reason, with the figures of the calls of the range", x.figures)
	t.Run("another environment, project or organization adds nothing", x.isolation)
	t.Run("an environment of another organization answers 404", x.foreignEnvironment)
	t.Run("the range decides which calls count, up to 30 days", x.ranges)
	t.Run("without from and to the range is the last 24 hours", x.defaultRange)
	t.Run("is unavailable, with a reason, when the range has no steps", x.unavailable)
	t.Run("a walk of the pages lists each step once when a span of a later page arrives again", x.pagesOverResend)
}

// walkAfterResend reads the steps of the account two at a time over the query, following the cursor, and sends again
// after the first page. It returns the step of each row, page after page.
func (x *stepSuite) walkAfterResend(t *testing.T, a dataAccount, query string, again map[string]any) [][]string {
	t.Helper()
	var pages [][]string
	cursor := ""
	for range 10 {
		out, _ := readData[stepsBody](t, x.s, a, "selections", query+"limit=2"+cursor)
		value := harness.Deref(t, out.Result.Value, "result value")
		pages = append(pages, harness.Pluck(value.Items, func(r stepRow) string { return r.Step }))
		if value.NextCursor == nil {
			return pages
		}
		if cursor == "" {
			harness.IngestAll(t, x.s, a.tenant.Secret, again)
		}
		cursor = "&cursor=" + url.QueryEscape(*value.NextCursor)
	}
	t.Fatalf("the walk did not end: %v", pages)
	return nil
}

func (x *stepSuite) pagesOverResend(t *testing.T) {
	for _, c := range []struct {
		name string
		// query is what the client sends on every page, from the moment it starts the walk.
		query func(now time.Time) string
	}{
		{"the default window", func(time.Time) string { return "" }},
		{"a window that ends when the walk starts", func(now time.Time) string {
			return "from=" + now.Add(-time.Hour).Format(time.RFC3339Nano) + "&to=" + now.Format(time.RFC3339Nano) + "&"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := account(t, "steps-walk")
			at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
			// Step n of 1 to 5 discards 6 - n of 5 items, so the steps are listed in the order of n.
			bodies := make([]map[string]any, 5)
			for i := range bodies {
				bodies[i] = stepCallsBody(i+1, at, stepCall{name: "step-" + strconv.Itoa(i+1), received: 5, kept: i})
			}
			harness.IngestAll(t, x.s, a.tenant.Secret, bodies...)
			pages := x.walkAfterResend(t, a, c.query(time.Now().UTC()), bodies[3])
			harness.Equal(t, "steps of each page", pages, [][]string{{"step-1", "step-2"}, {"step-3", "step-4"}, {"step-5"}})
		})
	}
}

func (x *stepSuite) figures(t *testing.T) {
	rows := x.read(t, x.main, stepWindow)
	rated := harness.Select(rows, func(r stepRow) bool { return r.Rate != nil })
	unrated := harness.Select(rows, func(r stepRow) bool { return r.Rate == nil })
	harness.Equal(t, "rows with a rate, in order", rated, mainRated())
	harness.Equal(t, "rows without a rate", byStep(unrated), mainUnrated())
}

func (x *stepSuite) isolation(t *testing.T) {
	for i, other := range []dataAccount{x.sibling, x.far, x.foreign} {
		harness.Equal(t, "rows of scope "+strconv.Itoa(i), byStep(x.read(t, other, stepWindow)), []stepRow{
			ratedRow("elsewhere", 1, 1),
			withStepReason(ratedRow("model-r", 10+i, 9+i), "top 2"),
		})
	}
}

func (x *stepSuite) foreignEnvironment(t *testing.T) {
	r := harness.Get(t, x.s, x.foreign.cred, x.main.dataPath("selections", stepWindow))
	harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
}

func (x *stepSuite) ranges(t *testing.T) {
	want := byStep(append(append(mainRated(), mainUnrated()...), ratedRow("earlier", 2, 1)))
	// exactly 30 days
	harness.Equal(t, "rows of 30 days", byStep(x.read(t, x.main, daysAround(-29, 1))), want)
	harness.Equal(t, "rows of the earlier day", x.read(t, x.main, daysAround(-5, -4)),
		[]stepRow{ratedRow("earlier", 2, 1)})
}

func (x *stepSuite) defaultRange(t *testing.T) {
	a := dataAccount{harness.SeedEnvironment(t, x.main.tenant, "steps-recent"), x.main.cred}
	ago := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }
	harness.IngestAll(t, x.s, a.tenant.Secret,
		stepCallsBody(1, ago(time.Hour), stepCall{name: "recent", received: 2, kept: 1}),
		stepCallsBody(2, ago(48*time.Hour), stepCall{name: "old", received: 2, kept: 1}))
	harness.AlignReceived(t, a.tenant.EnvironmentID)
	harness.Equal(t, "rows", x.read(t, a, ""), []stepRow{ratedRow("recent", 2, 1)})
	out, _ := readData[stepsBody](t, x.s, a, "selections", "")
	harness.Equal(t, "range is the default", out.Range.Defaulted, true)
}

func (x *stepSuite) unavailable(t *testing.T) {
	empty := dataAccount{harness.SeedEnvironment(t, x.main.tenant, "steps-empty"), x.main.cred}
	for _, c := range []struct {
		name  string
		a     dataAccount
		query string
	}{
		{"an environment without spans", empty, stepWindow},
		{"a range without steps", x.main, daysAround(-14, -13)},
	} {
		out, _ := readData[stepsBody](t, x.s, c.a, "selections", c.query)
		assertUnavailable(t, c.name, out.Result, "")
		if reason := out.Result.Reason; reason == nil || *reason == "" {
			t.Errorf("%s: no reason", c.name)
		}
	}
}
