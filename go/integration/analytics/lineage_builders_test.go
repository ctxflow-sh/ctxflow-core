//go:build integration

package analytics

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The hashes of the lineage scenarios, and a source and chunk id longer than 256 characters (bounded by the ingest).
var (
	hash1 = strings.Repeat("11", 32)
	hash2 = strings.Repeat("22", 32)
	hash3 = strings.Repeat("33", 32)
	hash9 = strings.Repeat("99", 32)
	long  = strings.Repeat("L", 300)
)

// scenarioDay is the date of the lineage scenarios.
const scenarioDay = "2027-01-15"

// at is a time of the scenario day as an RFC 3339 text with microseconds.
func at(time string) string { return scenarioDay + "T" + time + ".000000Z" }

// ingestEvent is one event of a source or of an index, written as an ingestion span of the pipeline: a source event is
// an ingest.parse (insert, update) or a chunk-less ingest.delete of the source, an index event is an ingest.upsert or
// ingest.delete that names the chunk. A poll window, a resync baseline and the level of an event have no span form.
type ingestEvent struct {
	// index is true for an event of an index; false for an event of a source.
	index bool
	// name is the index or source name: the service.name of the writer.
	name, key string
	// op is insert, update or delete.
	op         string
	observedAt string
	hash       string
	// sourceID is the declared source of an index event.
	sourceID string
	// version is the declared version of a source event; default "v".
	version string
}

// versionOrDefault is the declared version of a source event; "v" when it declares none.
func (e ingestEvent) versionOrDefault() string {
	if e.version == "" {
		return "v"
	}
	return e.version
}

// src is an event of the source name: key is the source id.
func src(name, key, op, time, hash, version string) ingestEvent {
	return ingestEvent{name: name, key: key, op: op, observedAt: at(time), hash: hash, version: version}
}

// idx is an event of the index name: key is the chunk id, sourceID the declared source.
func idx(name, key, op, time, sourceID, hash string) ingestEvent {
	return ingestEvent{index: true, name: name, key: key, op: op, observedAt: at(time), sourceID: sourceID, hash: hash}
}

// lineageBuilder numbers the events and spans of a test so that each is its own trace.
type lineageBuilder struct {
	events, spans int
}

// ingestBody is the OTLP request with the pipeline spans of the events.
func (b *lineageBuilder) ingestBody(events ...ingestEvent) map[string]any {
	spans := make([]harness.PipelineSpan, len(events))
	for i, e := range events {
		b.events++
		p := harness.PipelineSpan{Service: e.name, Trace: b.events, Span: b.events, At: e.observedAt, SourceHash: e.hash}
		switch {
		case !e.index && e.op == "delete":
			p.Name, p.SourceID, p.SourceVersion = "ingest.delete", e.key, e.versionOrDefault()
		case !e.index:
			p.Name, p.SourceID, p.SourceVersion = "ingest.parse", e.key, e.versionOrDefault()
		case e.op == "delete":
			p.Name, p.IDs, p.SourceID = "ingest.delete", []string{e.key}, e.sourceID
		default:
			p.Name, p.IDs, p.SourceID = "ingest.upsert", []string{e.key}, e.sourceID
		}
		spans[i] = p
	}
	return harness.PipelineBody(spans...)
}

// retrieval is the turn of one retrieval: the turn starts one second before t, the tool call at t.
type retrieval struct {
	// label is the label of the turn, the key of the result.
	label string
	// t is the start of the retrieval tool call.
	t     string
	chunk string
	// sourceID and sourceHash are the declared source of the span.
	sourceID, sourceHash string
}

// metadata is the ctxflow.retrieval.item_metadata JSON text of the retrieval, or "" when it declares nothing.
func (r retrieval) metadata(t testing.TB) string {
	t.Helper()
	declared := map[string]string{}
	if r.sourceID != "" {
		declared["ctxflow.source_id"] = r.sourceID
	}
	if r.sourceHash != "" {
		declared["ctxflow.source_hash"] = r.sourceHash
	}
	if len(declared) == 0 {
		return ""
	}
	text, err := json.Marshal(declared)
	if err != nil {
		t.Fatalf("metadata: %v", err)
	}
	return string(text)
}

// retrievalBody is the request of one retrieval turn in the trace.
func retrievalBody(t testing.TB, r retrieval, trace string) map[string]any {
	t.Helper()
	turn, call := "a"+trace[len(trace)-15:], "b"+trace[len(trace)-15:]
	identity := []harness.KeyValue{harness.Attribute("ctxflow.conversation.id", "s-"+r.label), harness.Attribute("ctxflow.end_user.id", "golden-user")}
	callAttrs := append(append([]harness.KeyValue{}, identity...),
		harness.Attribute("ctxflow.tool.name", "search"), harness.Attribute("ctxflow.tool.kind", "retrieval"), harness.Attribute("ctxflow.tool.status", "OK"),
		harness.StringList("ctxflow.retrieval.item_ids", []string{r.chunk}))
	if m := r.metadata(t); m != "" {
		callAttrs = append(callAttrs, harness.StringList("ctxflow.retrieval.item_metadata", []string{m}))
	}
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "golden-agent")},
		Scope:    map[string]any{"name": "ctxflow-otel"},
		Spans: []harness.OTLPSpan{
			harness.WireSpan(harness.WireSpanOptions{
				TraceID: trace, SpanID: turn, Name: "agent.turn", Start: harness.Nano(r.t, -1000), End: harness.Nano(r.t, 3000),
				Attributes: append(append([]harness.KeyValue{}, identity...), harness.Attribute("ctxflow.agent.operation", "invoke")),
			}),
			harness.WireSpan(harness.WireSpanOptions{
				TraceID: trace, SpanID: call, ParentSpanID: turn, Name: "agent.tool_call",
				Start: harness.Nano(r.t, 100), End: harness.Nano(r.t, 2000), Attributes: callAttrs,
			}),
		},
	})
}

// lineageEnv is a tenant with a session and the turns the retrievals made.
type lineageEnv struct {
	s      *harness.Server
	tenant harness.Tenant
	cred   harness.Credential
	// turns is the turn ref of each retrieval label.
	turns map[string]string
}

// newLineageEnv seeds a tenant for a lineage test.
func newLineageEnv(t *testing.T, s *harness.Server, label string) *lineageEnv {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	return &lineageEnv{s: s, tenant: tenant, cred: harness.OwnerCredential(t, tenant)}
}

// ingest posts the request, requiring 200.
func (e *lineageEnv) ingest(t *testing.T, body map[string]any) {
	t.Helper()
	harness.IngestOK(t, e.s, e.tenant.Secret, body)
}

// retrieve posts the retrievals as one turn each and remembers the turn ref of each label.
func (e *lineageEnv) retrieve(t *testing.T, retrievals ...retrieval) {
	t.Helper()
	e.turns = map[string]string{}
	for i, r := range retrievals {
		trace := fmt.Sprintf("7%031d", i)
		e.turns[r.label] = trace + "-a" + trace[len(trace)-15:]
		e.ingest(t, retrievalBody(t, r, trace))
	}
}

// lineage is the lineage of the only retrieved item of the turn of the label, read from the turn detail.
func (e *lineageEnv) lineage(t *testing.T, label string) harness.Lineage {
	t.Helper()
	ref, known := e.turns[label]
	if !known {
		t.Fatalf("no turn %s", label)
	}
	var items []harness.ContextItem
	for _, c := range harness.TurnOf(t, e.s, e.cred, e.tenant, ref).ToolCalls {
		items = append(items, c.ContextItems...)
	}
	if len(items) != 1 {
		t.Fatalf("turn %s has %d items, want 1", label, len(items))
	}
	return items[0].Lineage
}
