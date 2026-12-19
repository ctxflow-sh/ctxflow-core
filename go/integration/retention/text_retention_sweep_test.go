//go:build integration

package retention

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// textDocumentIDPrefix starts the attribute of a retrieved document: retrieval.documents.<rank>.document.id.
const textDocumentIDPrefix = "retrieval.documents."

// addText adds text to an agent-traces request in place, as an SDK sends it: the prompt and the answer on each root
// span and the text of each retrieved document.
func addText(body any) {
	for _, span := range harness.FixtureSpans(body) {
		attributes, _ := span["attributes"].([]any)
		var texts []any
		if parent, _ := span["parentSpanId"].(string); parent == "" {
			texts = append(texts, harness.Attribute("input.value", "the question"), harness.Attribute("output.value", "the answer"))
		}
		for _, a := range attributes {
			attr, _ := a.(map[string]any)
			key, _ := attr["key"].(string)
			rank, ok := strings.CutPrefix(key, textDocumentIDPrefix)
			if !ok || !strings.HasSuffix(rank, ".document.id") {
				continue
			}
			rank = strings.TrimSuffix(rank, ".document.id")
			value, _ := attr["value"].(map[string]any)
			id, ok := value["stringValue"].(string)
			if !ok {
				id = "?"
			}
			texts = append(texts, harness.Attribute(textDocumentIDPrefix+rank+".document.content", "text of "+id))
		}
		span["attributes"] = append(attributes, texts...)
	}
}

// turnRead is what the sweep case reads of a turn, its metrics and its text and the text of the kept turn.
type turnRead struct {
	turnRaw map[string]any
	turn    struct {
		ToolCalls []struct {
			ContextItems []struct{ Lineage struct{ SourceState string } }
		}
	}
	metrics  map[string]any
	text     turnText
	keptText turnText
}

// sweepTurn is a turn of the fixture picked for the sweep case.
type sweepTurn struct {
	Ref     string `db:"ref"`
	TraceID string `db:"trace_id"`
}

func (f *textSuite) sweepKeepsMetrics(t *testing.T) {
	tenant := harness.IngestFixture(t, f.s, "ctxobs", harness.IngestOptions{Transform: addText})
	cookie := harness.SeedSession(t, tenant)
	f.patchSettings(t, harness.Credential{Cookie: cookie}, tenant.ProjectID, map[string]any{"textRetentionDays": 1}).
		RequireStatus(t, http.StatusOK)

	// Two turns with retrieved items: the text of the first expires, the second keeps it.
	turns := harness.Rows[sweepTurn](t, `select distinct on (t.trace_id) t.trace_id || '-' || t.span_id as ref, t.trace_id
		from span t
		where t.tenant_id = $1 and t.turn_kind = 'agent'
		  and exists (select 1 from span c join span_document d on d.span_id = c.id
		              where c.trace_id = t.trace_id and c.tenant_id = t.tenant_id)
		order by t.trace_id, t.started_at limit 2`, tenant.TenantID)
	if len(turns) < 2 {
		t.Fatalf("the fixture has %d turns with retrieved items, want 2", len(turns))
	}
	expiring, kept := turns[0], turns[1]
	read := func() turnRead { return f.readTurnText(t, cookie, tenant, expiring.Ref, kept.Ref) }

	before := read()
	ledgerBefore := textLedger(t, tenant.TenantID)
	assertStoredText(t, "prompt", before.text.Prompt, "the question")
	assertStoredText(t, "answer", before.text.Answer, "the answer")
	items := before.text.itemContents()
	if len(items) == 0 {
		t.Fatal("no retrieved item has text")
	}
	assertItemStates(t, items, "stored")
	harness.Equal(t, "state of the prompt of the kept turn", before.keptText.Prompt.State, "stored")
	// The ingest spans of the fixture give a known source state to the retrieved items.
	if !before.hasKnownSource() {
		t.Error("no retrieved item has a known source state")
	}

	// The text of every trace but `kept` arrived two days ago: past the retention of one day.
	harness.Exec(t, `update span_text set received_at = now() - interval '2 days' where tenant_id = $1 and trace_id <> $2`,
		tenant.TenantID, kept.TraceID)
	live := func() bool {
		return harness.One[int](t, `select count(*)::int from span_text where tenant_id = $1 and trace_id <> $2 and value is not null`,
			tenant.TenantID, kept.TraceID) == 0
	}
	harness.RunTaskUntil(t, f.s, harness.TaskTextSweep, live, 0)

	after := read()
	harness.Equal(t, "state of the prompt", after.text.Prompt.State, "expired")
	harness.Equal(t, "text of the prompt", after.text.Prompt.Text, (*string)(nil))
	harness.Equal(t, "state of the answer", after.text.Answer.State, "expired")
	assertItemStates(t, after.text.itemContents(), "expired")
	// Recent text stays.
	harness.Equal(t, "text of the kept turn", after.keptText, before.keptText)
	// Metrics, lineage and the ledger do not change.
	harness.Equal(t, "turn", after.turnRaw, before.turnRaw)
	harness.Equal(t, "metrics", after.metrics, before.metrics)
	harness.Equal(t, "ledger", textLedger(t, tenant.TenantID), ledgerBefore)
}

// hasKnownSource reports whether a retrieved item of the turn has a source state other than unknown.
func (r turnRead) hasKnownSource() bool {
	for _, c := range r.turn.ToolCalls {
		for _, i := range c.ContextItems {
			if i.Lineage.SourceState != "unknown" {
				return true
			}
		}
	}
	return false
}

// readTurnText reads the turn ref, the metrics of the environment and the text of the turns ref and keptRef.
func (f *textSuite) readTurnText(t *testing.T, cookie string, tenant harness.Tenant, ref, keptRef string) turnRead {
	t.Helper()
	cred := harness.Credential{Cookie: cookie}
	base := "/api/v1/environments/" + tenant.EnvironmentID
	turn := harness.Get(t, f.s, cred, base+"/turns/"+ref).RequireStatus(t, http.StatusOK)
	turn.ValidateContract(t)
	return turnRead{
		turnRaw: harness.Decode[map[string]any](t, turn),
		turn: harness.Decode[struct {
			ToolCalls []struct {
				ContextItems []struct{ Lineage struct{ SourceState string } }
			}
		}](t, turn),
		metrics:  harness.OK[map[string]any](t, harness.Get(t, f.s, cred, base+"/metrics?"+harness.Window)),
		text:     harness.OK[turnText](t, harness.Get(t, f.s, cred, base+"/turns/"+ref+"/text")),
		keptText: harness.OK[turnText](t, harness.Get(t, f.s, cred, base+"/turns/"+keptRef+"/text")),
	}
}

// assertStoredText checks that a text value is stored, with the text.
func assertStoredText(t *testing.T, what string, got textValue, text string) {
	t.Helper()
	harness.Equal(t, what+" state", got.State, "stored")
	harness.Equal(t, what+" text", got.Text, &text)
}

// assertItemStates checks that every text of items is in state.
func assertItemStates(t *testing.T, items []textValue, state string) {
	t.Helper()
	for i, item := range items {
		if item.State != state {
			t.Errorf("item %d is %s, want %s", i, item.State, state)
		}
	}
}
