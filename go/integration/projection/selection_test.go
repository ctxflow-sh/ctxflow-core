//go:build integration

package projection

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The span labels of the selection steps; the turn that holds them is 1.
const (
	nativeRerank = iota + 2
	openinferenceRerank
	incompleteRerank
	selectUnsaid
	selectNothing
	selectFailed
	selectRecords
	selectRepeated
	textRerank
	selectByHash
)

const selectionTrace = 1

// storedSelection is what the span row of a step says about its selection.
type storedSelection struct {
	Name     *string `db:"selection_name"`
	Reason   *string `db:"selection_reason"`
	Received *int    `db:"selection_received"`
}

// storedItem is a span_document row.
type storedItem struct {
	Ref     string   `db:"item_ref"`
	Score   *float64 `db:"score"`
	Dropped bool     `db:"dropped"`
}

func kept(ref string, score float64) storedItem { return storedItem{Ref: ref, Score: &score} }

func dropped(ref string, score float64) storedItem {
	return storedItem{Ref: ref, Score: &score, Dropped: true}
}

// The texts of the documents that have no id.
const textV, textW = "the second passage", "the third passage"

// textRef is the ref of an item without id: the hash of its text.
func textRef(text string) string { return fmt.Sprintf("hash:%x", sha256.Sum256([]byte(text))) }

// selectionSpans is one agent turn with a selection step per case.
func selectionSpans() []harness.OTLPSpan {
	at := func(span int) harness.SpanOptions {
		return harness.SpanOptions{Trace: selectionTrace, Span: span, Parent: 1, From: span * 100, To: span*100 + 50}
	}
	failed := at(selectFailed)
	failed.Failed = true
	doc := func(id string, score float64) harness.RerankedDocument {
		return harness.RerankedDocument{ID: id, Score: score}
	}
	return []harness.OTLPSpan{
		harness.AgentSpan("picker", harness.SpanOptions{Trace: selectionTrace, Span: 1, To: 5000, Attributes: []harness.KeyValue{
			harness.Attribute("session.id", "selection-session"),
		}}),
		harness.SelectionSpan(at(nativeRerank), harness.Selection{
			Kind: "rerank", Name: "model-r", Reason: "top 2",
			Input: []string{"a", "b", "c", "d"}, InputScores: []float64{0.5, 0.25, 0.125, 0.0625},
			Kept: []string{"b", "a"}, KeptScores: []float64{0.75, 0.375},
		}),
		harness.RerankerSpan(at(openinferenceRerank), "model-oi",
			[]harness.RerankedDocument{doc("e", 0.5), doc("f", 0.25), doc("g", 0.125), doc("h", 0.0625)},
			[]harness.RerankedDocument{doc("g", 0.875), doc("e", 0.625)}),
		harness.SelectionSpan(at(incompleteRerank), harness.Selection{
			Kind: "rerank", Input: []string{"i", "j"}, InputScores: []float64{0.5, 0.25},
			Kept: []string{"i", "stranger"}, KeptScores: []float64{0.75, 0.375},
		}),
		harness.SelectionSpan(at(selectUnsaid), harness.Selection{Kind: "select", Input: []string{"k", "l"}}),
		harness.SelectionSpan(at(selectNothing), harness.Selection{
			Kind: "select", Input: []string{"m", "n"}, InputScores: []float64{0.5, 0.25}, Kept: []string{},
		}),
		harness.SelectionSpan(failed, harness.Selection{
			Kind: "select", Status: "ERROR", Input: []string{"o", "p"}, Kept: []string{"o"}, KeptScores: []float64{0.75},
		}),
		harness.SelectionSpan(at(selectRecords), harness.Selection{
			Kind: "select", Source: "crm", Input: []string{"r-1", "r-2"}, InputScores: []float64{0.5, 0.25},
			Kept: []string{"r-1"}, KeptScores: []float64{0.75},
		}),
		harness.SelectionSpan(at(selectRepeated), harness.Selection{
			Kind: "select", Input: []string{"s", "t", "s"}, InputScores: []float64{0.5, 0.25, 0.5},
			Kept: []string{"t"}, KeptScores: []float64{0.75},
		}),
		harness.RerankerSpan(at(textRerank), "model-text",
			[]harness.RerankedDocument{{ID: "u", Score: 0.5}, {Text: textV, Score: 0.25}, {Text: textW, Score: 0.125}},
			[]harness.RerankedDocument{{ID: "u", Score: 0.875}, {Text: textV, Score: 0.625}}),
		harness.SelectionSpan(at(selectByHash), harness.Selection{
			Kind: "select", InputHashes: []string{harness.HexHash("1"), harness.HexHash("2"), harness.HexHash("3")},
			InputScores: []float64{0.5, 0.25, 0.125}, KeptHashes: []string{harness.HexHash("1")}, KeptScores: []float64{0.75},
		}),
	}
}

// selectionSuite is the server and the tenant that received the selection steps.
type selectionSuite struct {
	s      *harness.Server
	tenant harness.Tenant
	cred   harness.Credential
}

func newSelectionSuite(t *testing.T, s *harness.Server, label string) selectionSuite {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	harness.IngestSpans(t, s, tenant, selectionSpans()...)
	return selectionSuite{s, tenant, harness.OwnerCredential(t, tenant)}
}

func (x selectionSuite) selection(t *testing.T, span int) storedSelection {
	t.Helper()
	return harness.One[storedSelection](t, `select selection_name, selection_reason, selection_received from span
		where environment_id = $1 and span_id = $2`, x.tenant.EnvironmentID, harness.SpanOf(span))
}

// items are the rows of the step: the kept ones first, each group by ref.
func (x selectionSuite) items(t *testing.T, span int) []storedItem {
	t.Helper()
	return harness.Rows[storedItem](t, `select d.item_ref, d.score::float8 as score, d.dropped
		from span_document d join span s on s.id = d.span_id
		where s.environment_id = $1 and s.span_id = $2 order by d.dropped, d.item_ref`, x.tenant.EnvironmentID, harness.SpanOf(span))
}

// assertStep fails unless the span row and the item rows of the step are these.
func (x selectionSuite) assertStep(t *testing.T, span int, want storedSelection, items ...storedItem) {
	t.Helper()
	harness.Equal(t, "span row", x.selection(t, span), want)
	harness.Equal(t, "items", x.items(t, span), append([]storedItem{}, items...))
}

func (x selectionSuite) toolKind(t *testing.T, span int) string {
	t.Helper()
	return harness.One[string](t, `select coalesce(tool_kind, '') from span where environment_id = $1 and span_id = $2`,
		x.tenant.EnvironmentID, harness.SpanOf(span))
}

func TestSelectionSteps(t *testing.T) {
	x := newSelectionSuite(t, harness.StartServer(t), "selection")
	t.Run("a reranker keeps 2 of 4: 2 kept rows, 2 dropped rows with their input scores (native keys)", x.nativeReranker)
	t.Run("the same from an OpenInference RERANKER span", x.openinferenceReranker)
	t.Run("a kept item that was not received: the list is incomplete, no dropped rows", x.incompleteList)
	t.Run("select: absent item_ids drops nothing, empty item_ids drops everything", x.selectKept)
	t.Run("a step with status error drops nothing and keeps what it kept", x.failedStep)
	t.Run("a select on the source crm handles the records crm/<id>", x.records)
	t.Run("selection_received counts the distinct received items", x.repeated)
	t.Run("a reranker: a document without id is known by the hash of its text", x.textDocuments)
	t.Run("a select by item_hashes alone keeps and drops by hash", x.hashes)
	t.Run("the turn delivers only what each step passed on", x.turnReadBack)
}

func (x selectionSuite) nativeReranker(t *testing.T) {
	harness.Equal(t, "tool kind", x.toolKind(t, nativeRerank), "rerank")
	x.assertStep(t, nativeRerank, storedSelection{new("model-r"), new("top 2"), new(4)},
		kept("a", 0.375), kept("b", 0.75), dropped("c", 0.125), dropped("d", 0.0625))
}

func (x selectionSuite) openinferenceReranker(t *testing.T) {
	x.assertStep(t, openinferenceRerank, storedSelection{Name: new("model-oi"), Received: new(4)},
		kept("e", 0.625), kept("g", 0.875), dropped("f", 0.25), dropped("h", 0.0625))
}

func (x selectionSuite) incompleteList(t *testing.T) {
	x.assertStep(t, incompleteRerank, storedSelection{}, kept("i", 0.75), kept("stranger", 0.375))
}

func (x selectionSuite) selectKept(t *testing.T) {
	harness.Equal(t, "tool kind", x.toolKind(t, selectUnsaid), "select")
	x.assertStep(t, selectUnsaid, storedSelection{Received: new(2)})
	x.assertStep(t, selectNothing, storedSelection{Received: new(2)}, dropped("m", 0.5), dropped("n", 0.25))
}

func (x selectionSuite) failedStep(t *testing.T) {
	x.assertStep(t, selectFailed, storedSelection{Received: new(2)}, kept("o", 0.75))
}

func (x selectionSuite) textDocuments(t *testing.T) {
	// The rows are ordered by ref: a hash sorts before "u".
	x.assertStep(t, textRerank, storedSelection{Name: new("model-text"), Received: new(3)},
		kept(textRef(textV), 0.625), kept("u", 0.875), dropped(textRef(textW), 0.125))
}

func (x selectionSuite) hashes(t *testing.T) {
	x.assertStep(t, selectByHash, storedSelection{Received: new(3)}, kept("hash:"+harness.HexHash("1"), 0.75),
		dropped("hash:"+harness.HexHash("2"), 0.25), dropped("hash:"+harness.HexHash("3"), 0.125))
}

func (x selectionSuite) records(t *testing.T) {
	x.assertStep(t, selectRecords, storedSelection{Received: new(2)}, kept("crm/r-1", 0.75), dropped("crm/r-2", 0.25))
}

func (x selectionSuite) repeated(t *testing.T) {
	x.assertStep(t, selectRepeated, storedSelection{Received: new(2)}, kept("t", 0.75), dropped("s", 0.5))
}

func (x selectionSuite) turnReadBack(t *testing.T) {
	turns := harness.TraceTurns[harness.TurnDetail](t, x.s, x.cred, x.tenant, harness.TraceOf(selectionTrace))
	if len(turns) != 1 {
		t.Fatalf("%d turns, want 1", len(turns))
	}
	var refs []string
	for _, call := range turns[0].ToolCalls {
		for _, item := range call.ContextItems {
			refs = append(refs, item.Ref)
		}
	}
	slices.Sort(refs)
	harness.Equal(t, "delivered items", refs, slices.Sorted(slices.Values([]string{
		"a", "b", "crm/r-1", "e", "g", "i", "o", "stranger", "t", "u", textRef(textV), "hash:" + harness.HexHash("1"),
	})))
}

// selectionFacts are the selection columns and item rows of every step, as the two builds compare them.
func (x selectionSuite) selectionFacts(t *testing.T) (steps []storedSelection, items [][]storedItem) {
	t.Helper()
	for span := nativeRerank; span <= selectByHash; span++ {
		steps = append(steps, x.selection(t, span))
		items = append(items, x.items(t, span))
	}
	return steps, items
}

// assertRebuilt runs `ctxflow span rebuild` and fails unless the selection facts are those of the ingest.
func (x selectionSuite) assertRebuilt(t *testing.T, steps []storedSelection, items [][]storedItem) {
	t.Helper()
	x.s.SpanRebuild(t, x.tenant.EnvironmentID)
	gotSteps, gotItems := x.selectionFacts(t)
	harness.Equal(t, "span rows after the rebuild", gotSteps, steps)
	harness.Equal(t, "items after the rebuild", gotItems, items)
}

func TestSelectionAfterRebuild(t *testing.T) {
	x := newSelectionSuite(t, harness.StartServer(t), "selection-rebuild")
	env := x.tenant.EnvironmentID
	steps, items := x.selectionFacts(t)
	harness.Equal(t, "dropped rows of the ingest", harness.One[int](t,
		`select count(*)::int from span_document where environment_id = $1 and dropped`, env) > 0, true)

	t.Run("spans stored by an earlier projection get their received and dropped items back", func(t *testing.T) {
		// A state the API cannot reach: the rows as a server that did not read the received items left them.
		harness.Exec(t, `delete from span_document where environment_id = $1 and dropped`, env)
		harness.Exec(t, `update span set selection_received = null, selection_name = null, selection_reason = null
			where environment_id = $1`, env)
		harness.Exec(t, `update span_rebuild_cursor set projection_tag = 'span-projection@earlier' where environment_id = $1`, env)
		x.assertRebuilt(t, steps, items)
	})
	t.Run("a rebuild from the ledger alone reads the same", func(t *testing.T) {
		harness.Exec(t, `delete from span where environment_id = $1`, env)
		harness.Exec(t, `delete from span_rebuild_cursor where environment_id = $1`, env)
		x.assertRebuilt(t, steps, items)
	})
}
