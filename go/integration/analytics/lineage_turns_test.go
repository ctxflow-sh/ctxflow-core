//go:build integration

package analytics

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// recordWriteBody is a data.write span of the pipeline: the writer declares the new version of its records. The span
// ends at endsAt plus endOffsetNs nanoseconds.
func (b *lineageBuilder) recordWriteBody(t testing.TB, source string, ids, versions []string, endsAt string, endOffsetNs int64) map[string]any {
	t.Helper()
	b.spans++
	id := fmt.Sprintf("%016x", b.spans)
	end, err := strconv.ParseInt(harness.Nano(endsAt, 0), 10, 64)
	if err != nil {
		t.Fatalf("bad time %s: %v", endsAt, err)
	}
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "orders-pipeline")},
		Scope:    map[string]any{"name": "ctxflow-otel"},
		Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
			TraceID: strings.Repeat("c", 16) + id, SpanID: id, Name: "data.write",
			Start: harness.Nano(endsAt, -50), End: strconv.FormatInt(end+endOffsetNs, 10),
			Attributes: []harness.KeyValue{
				harness.Attribute("ctxflow.data.source", source), harness.Attribute("ctxflow.data.operation", "write"),
				harness.StringList("ctxflow.data.record_ids", ids), harness.StringList("ctxflow.data.record_versions", versions),
			},
		})},
	})
}

// recordReadBody is one turn whose tool call read the records ids (at versions) from source, starting at t.
func (b *lineageBuilder) recordReadBody(label, t, source string, ids, versions []string) map[string]any {
	b.spans++
	turn := fmt.Sprintf("e%015d", b.spans)
	b.spans++
	call := fmt.Sprintf("f%015d", b.spans)
	trace := "8" + fmt.Sprintf("%031d", 0)
	identity := []harness.KeyValue{harness.Attribute("session.id", "s-"+label), harness.Attribute("user.id", "golden-user")}
	callAttrs := append(append([]harness.KeyValue{}, identity...),
		harness.Attribute("ctxflow.tool.name", "get_customer"), harness.Attribute("ctxflow.tool.kind", "tool"), harness.Attribute("ctxflow.tool.status", "OK"),
		harness.Attribute("ctxflow.data.kind", "api"), harness.Attribute("ctxflow.data.source", source),
		harness.StringList("ctxflow.data.record_ids", ids), harness.StringList("ctxflow.data.record_versions", versions))
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "records-agent")},
		Scope:    map[string]any{"name": "ctxflow-otel"},
		Spans: []harness.OTLPSpan{
			harness.WireSpan(harness.WireSpanOptions{TraceID: trace, SpanID: turn, Name: "agent.turn", Start: harness.Nano(t, -1000), End: harness.Nano(t, 3000), Attributes: identity}),
			harness.WireSpan(harness.WireSpanOptions{
				TraceID: trace, SpanID: call, ParentSpanID: turn, Name: "agent.tool_call",
				Start: harness.Nano(t, 0), End: harness.Nano(t, 2000), Attributes: callAttrs,
			}),
		},
	})
}

// onlyTurnRef is the ref of the turn of the environment's trace that has retrieved items, else of its only trace
// (<trace>-<turn span>): the earliest root span, which is the turn span of these scenarios.
func onlyTurnRef(t *testing.T, tenant harness.Tenant) string {
	t.Helper()
	refs := harness.Rows[string](t, `
		select distinct on (s.trace_id) s.trace_id || '-' || s.span_id as ref from span s
		where s.environment_id = $1
			and (not exists (select 1 from span_document d join span x on x.id = d.span_id
					where x.environment_id = s.environment_id and x.tool_kind = 'retrieval')
				or s.trace_id in (select x.trace_id from span_document d join span x on x.id = d.span_id
					where x.environment_id = s.environment_id and x.tool_kind = 'retrieval'))
		order by s.trace_id, (s.parent_span_id is not null), s.started_at, s.span_id`, tenant.EnvironmentID)
	if len(refs) != 1 {
		t.Fatalf("want one turn, got %v", refs)
	}
	return refs[0]
}

// itemNamed is the lineage of the item with the ref; the test fails when the turn has no such item.
func itemNamed(t *testing.T, lineages map[string]harness.Lineage, ref string) harness.Lineage {
	t.Helper()
	item, found := lineages[ref]
	if !found {
		t.Fatalf("no item %s among %d items", ref, len(lineages))
	}
	return item
}

// itemLineages is the lineage of every item of the turn, by item ref.
func itemLineages(t *testing.T, turn harness.TurnDetail) map[string]harness.Lineage {
	t.Helper()
	out := map[string]harness.Lineage{}
	for _, c := range turn.ToolCalls {
		for _, i := range c.ContextItems {
			out[i.Ref] = i.Lineage
		}
	}
	return out
}

func (l *verdictSuite) recordWrite(t *testing.T) {
	e := newLineageEnv(t, l.s, "lineage-record-write")
	b := &lineageBuilder{}
	source := "GET /customers/{id}"
	// The writer says it changed records 1003 and 1004 to v8; the read (1003 at v7, 1004 at v8) comes after it.
	e.ingest(t, b.recordWriteBody(t, source, []string{"1003", "1004"}, []string{"8", "8"}, "08:00:00", 0))
	e.ingest(t, b.recordReadBody("rec", "08:05:00", source, []string{"1003", "1004"}, []string{"7", "8"}))
	detail := harness.TurnOf(t, l.s, e.cred, e.tenant, onlyTurnRef(t, e.tenant))
	lineages := itemLineages(t, detail)
	harness.Equal(t, "items", len(lineages), 2)
	assertVerdict(t, "1003", itemNamed(t, lineages, source+"/1003"), "stale", "version_mismatch")
	assertVerdict(t, "1004", itemNamed(t, lineages, source+"/1004"), "current", "version_match")
	stale := e.staleOmissions(t)
	harness.Equal(t, "omissions", len(stale.Items), 1)
	o := harness.First(t, stale.Items, "omissions")
	harness.Equal(t, "omission", [3]string{o.Kind, o.ReasonCode, o.TurnRef}, [3]string{"stale_context", "version_mismatch", detail.Ref})

	// The provenance graph, on the span rows: the write is a step whose outputs are the record versions, and an item
	// resolves to the version it declares when a step names it.
	steps := harness.Rows[string](t, `select coalesce(step_name, name) || '/' || step_status from span
		where environment_id = $1 and step_kind is not null`, e.tenant.EnvironmentID)
	harness.Equal(t, "steps", steps, []string{"data.write/ok"})
	outputs := harness.Rows[string](t, `select r.artifact_ref || ' ' || 'v:' || r.version_label from span_artifact_ref r
		where r.environment_id = $1 and r.direction = 'output' and r.artifact_kind = 'record' order by r.artifact_ref`, e.tenant.EnvironmentID)
	harness.Equal(t, "outputs", outputs, []string{source + "/1003 v:8", source + "/1004 v:8"})
	resolved := harness.Rows[string](t, `
		select i.item_ref || ' ' ||
			exists (select 1 from span_artifact_ref r where r.environment_id = x.environment_id
				and r.artifact_kind = 'record' and r.artifact_ref = i.item_ref)::text || ' ' ||
			coalesce((select 'v:' || r.version_label from span_artifact_ref r
				where r.environment_id = x.environment_id and r.direction = 'output'
					and r.artifact_kind = 'record' and r.artifact_ref = i.item_ref
					and r.version_label = (i.declared ->> 'ctxflow.source_version') limit 1), 'null')
		from span_document i join span x on x.id = i.span_id
		where x.environment_id = $1 order by i.item_ref`, e.tenant.EnvironmentID)
	harness.Equal(t, "resolved items", resolved, []string{source + "/1003 true null", source + "/1004 true v:8"})
}

func (l *verdictSuite) recordMsTie(t *testing.T) {
	e := newLineageEnv(t, l.s, "lineage-record-ms-tie")
	b := &lineageBuilder{}
	source := "GET /orders/{id}"
	// v8 was written earlier, so a read judged before the v9 write would find v8 and be stale.
	e.ingest(t, b.recordWriteBody(t, source, []string{"2001"}, []string{"8"}, "08:09:00", 0))
	// The write ends at T + 0.010384 ms; the read starts at T (the OTel SDK floors a start to the ms), so its start is
	// before the end of the write although the read came after it.
	e.ingest(t, b.recordWriteBody(t, source, []string{"2001"}, []string{"9"}, "08:10:00", 10_384))
	e.ingest(t, b.recordReadBody("tie", "08:10:00", source, []string{"2001"}, []string{"9"}))
	lineages := itemLineages(t, harness.TurnOf(t, l.s, e.cred, e.tenant, onlyTurnRef(t, e.tenant)))
	item := itemNamed(t, lineages, source+"/2001")
	assertVerdict(t, "2001", item, "current", "version_match")
	harness.Equal(t, "omissions", len(e.staleOmissions(t).Items), 0)
}
