package harness

import (
	"cmp"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The read scenarios are small OTLP traces with known counts, dated in November 2026: conversations with retrieval and
// LLM calls, tool calls with HTTP and database operations, records read by tools and written by sync jobs, a pipeline
// run, and the observer events of an index. ReadCases and SeedReadWorld run the read API over them.

// scenarioSpan is one span of a scenario: trace labels the trace, label the span inside it, and the times are ms after at.
type scenarioSpan struct {
	trace, label int
	// parent is the label of the parent span inside the trace; zero is a root.
	parent int
	name   string
	// kind is the OTLP kind; default 1 (internal).
	kind int
	// at is the RFC 3339 time that from and to count from.
	at       string
	from, to int
	// attrs hold a scalar (string or int) or a []string.
	attrs map[string]any
	// status is the OTLP status code: 0 unset, 1 ok, 2 error.
	status  int
	service string
}

// ReadDay1 and ReadDay2 are the first and second day of the read scenarios.
var (
	ReadDay1 = Day(-56)
	ReadDay2 = Day(-55)
)

// The window that holds both days of the scenarios, as the two parameters and as the query.
var (
	rangeFrom = ReadDay1 + "T00:00:00.000Z"
	rangeTo   = Day(-54) + "T00:00:00.000Z"
	rangeAll  = "from=" + rangeFrom + "&to=" + rangeTo
)

// DayRange is a time window of the scenarios.
type DayRange struct{ From, To string }

// The windows of the scenarios: both days, the first day, the second day and a day with no data.
var (
	RangeAll  = DayRange{rangeFrom, rangeTo}
	RangeD1   = DayRange{rangeFrom, ReadDay2 + "T00:00:00.000Z"}
	RangeD2   = DayRange{ReadDay2 + "T00:00:00.000Z", rangeTo}
	RangeNone = DayRange{Day(-45) + "T00:00:00.000Z", Day(-44) + "T00:00:00.000Z"}
)

// Query is the from and to query parameters of the window.
func (r DayRange) Query() string { return "from=" + r.From + "&to=" + r.To }

// ScenarioTraceID is the trace id of the label n.
func ScenarioTraceID(n int) string { return padLeft(strconv.FormatInt(int64(n), 16), 32, 'c') }

// ScenarioSpanID is the span id of the label k of the trace n.
func ScenarioSpanID(n, k int) string { return padLeft(strconv.FormatInt(int64(n*100+k), 16), 16, 'e') }

func scenarioAttribute(key string, value any) KeyValue {
	if list, ok := value.([]string); ok {
		return StringList(key, list)
	}
	return Attribute(key, value)
}

// otlpSpan is the OTLP/JSON form of a scenario span.
func (s scenarioSpan) otlpSpan() OTLPSpan {
	attrs := make([]KeyValue, 0, len(s.attrs))
	for _, k := range slices.Sorted(maps.Keys(s.attrs)) {
		attrs = append(attrs, scenarioAttribute(k, s.attrs[k]))
	}
	parent := ""
	if s.parent != 0 {
		parent = ScenarioSpanID(s.trace, s.parent)
	}
	return WireSpan(WireSpanOptions{
		TraceID: ScenarioTraceID(s.trace), SpanID: ScenarioSpanID(s.trace, s.label), ParentSpanID: parent, Name: s.name,
		Kind: s.kind, Start: Nano(s.at, s.from), End: Nano(s.at, s.to), Attributes: attrs, Status: map[string]any{"code": s.status},
	})
}

// scenarioRequest is one OTLP request with the spans, grouped by service (default "reads-agent").
func scenarioRequest(spans []scenarioSpan) map[string]any {
	var services []string
	bySpan := map[string][]OTLPSpan{}
	for _, s := range spans {
		service := cmp.Or(s.service, "reads-agent")
		if !slices.Contains(services, service) {
			services = append(services, service)
		}
		bySpan[service] = append(bySpan[service], s.otlpSpan())
	}
	return ServicesExport(services, bySpan)
}

// ingestScenario posts the spans with the ingest key secret; each trace goes in its own request.
func ingestScenario(t testing.TB, s *Server, secret string, spans []scenarioSpan) {
	t.Helper()
	var traces []int
	for _, sp := range spans {
		if !slices.Contains(traces, sp.trace) {
			traces = append(traces, sp.trace)
		}
	}
	for _, n := range traces {
		var own []scenarioSpan
		for _, sp := range spans {
			if sp.trace == n {
				own = append(own, sp)
			}
		}
		IngestOK(t, s, secret, scenarioRequest(own))
	}
}

// ---- scenario 1: conversations, retrieval and LLM calls ----

// chunkTurn is one turn of the chunk scenario; a retrieval is its item ids, and the source of each ("" declares none).
type chunkTurn struct {
	n                   int
	at                  string
	conversation        string
	user                string
	model               string
	tokensIn, tokensOut int
	retrievals          [][][2]string
}

// chunkTurnSpans are the spans of a turn: the agent turn, one LLM call and one retrieval tool call per retrieval.
func chunkTurnSpans(c chunkTurn) []scenarioSpan {
	turnAttrs := map[string]any{
		"ctxflow.agent.operation": "invoke", "ctxflow.agent.name": "support", "ctxflow.conversation.id": c.conversation,
	}
	if c.user != "" {
		turnAttrs["user.id"] = c.user
	}
	spans := []scenarioSpan{
		{trace: c.n, label: 1, name: "agent.turn", at: c.at, from: 0, to: 5000, service: "chunk-agent", attrs: turnAttrs},
		{trace: c.n, label: 2, parent: 1, name: "chat", at: c.at, from: 100, to: 900, service: "chunk-agent", attrs: map[string]any{
			"gen_ai.operation.name": "chat", "gen_ai.request.model": c.model,
			"gen_ai.usage.input_tokens": c.tokensIn, "gen_ai.usage.output_tokens": c.tokensOut,
		}},
	}
	for i, items := range c.retrievals {
		ids, metadata := make([]string, len(items)), make([]string, len(items))
		for j, item := range items {
			ids[j] = item[0]
			if item[1] != "" {
				metadata[j] = fmt.Sprintf(`{"ctxflow.source_id":%q}`, item[1])
			}
		}
		spans = append(spans, scenarioSpan{
			trace: c.n, label: 10 + i, parent: 1, name: "agent.tool_call", at: c.at, from: 1000 + i*100, to: 1050 + i*100,
			service: "chunk-agent", attrs: map[string]any{
				"ctxflow.tool.name": "search", "ctxflow.tool.kind": "retrieval", "ctxflow.tool.status": "OK",
				"ctxflow.retrieval.item_ids": ids, "ctxflow.retrieval.item_metadata": metadata,
			},
		})
	}
	return spans
}

// ChunkTurnRequest is the OTLP request of a turn of the trace label n that starts at the instant at (RFC 3339): an agent
// turn, one LLM call and one retrieval tool call per entry of retrievals, each returning its items as {id, source} ("" as
// the source declares none).
func ChunkTurnRequest(n int, at time.Time, retrievals ...[][2]string) map[string]any {
	return scenarioRequest(chunkTurnSpans(chunkTurn{
		n: n, at: at.UTC().Format("2006-01-02T15:04:05.000Z"), conversation: "s-" + strconv.Itoa(n), model: "test-model", retrievals: retrievals,
	}))
}

// The trace labels of the turns of the chunk scenario.
const (
	ChunkTurn1 = 1
	ChunkTurn2 = 2
	ChunkTurn3 = 3
	ChunkTurn4 = 4
)

// The turns of the chunk scenario: label and start.
var (
	chunkT1 = chunkTurn{n: ChunkTurn1, at: ReadDay1 + "T09:00:00.000Z"}
	chunkT2 = chunkTurn{n: ChunkTurn2, at: ReadDay1 + "T09:10:00.000Z"}
	chunkT3 = chunkTurn{n: ChunkTurn3, at: ReadDay1 + "T09:20:00.000Z"}
	chunkT4 = chunkTurn{n: ChunkTurn4, at: ReadDay2 + "T10:00:00.000Z"}
)

// chunkScenario is four turns: three in conversation c-alice (user alice) on day 1 and one in c-bob (user bob) on day 2.
// Items delivered per turn (distinct): T1 a1 a2 b1 (a1 again in a second retrieval), T2 a1 b1, T3 a1 x1 (x1 declares no
// source), T4 none. Documents: doc://a (a1 a2), doc://b (b1).
func chunkScenario() []scenarioSpan {
	a := func(id string) [2]string { return [2]string{id, "doc://a"} }
	b := func(id string) [2]string { return [2]string{id, "doc://b"} }
	turn := func(base chunkTurn, conversation, user, model string, in, out int, retrievals ...[][2]string) []scenarioSpan {
		base.conversation, base.user, base.model, base.tokensIn, base.tokensOut, base.retrievals = conversation, user, model, in, out, retrievals
		return chunkTurnSpans(base)
	}
	var spans []scenarioSpan
	spans = append(spans, turn(chunkT1, "c-alice", "alice", "gpt-4o", 100, 20, [][2]string{a("a1"), a("a2"), b("b1")}, [][2]string{a("a1")})...)
	spans = append(spans, turn(chunkT2, "c-alice", "alice", "gpt-4o", 50, 10, [][2]string{a("a1"), b("b1")})...)
	spans = append(spans, turn(chunkT3, "c-alice", "alice", "gpt-4o", 30, 5, [][2]string{a("a1"), {"x1", ""}})...)
	return append(spans, turn(chunkT4, "c-bob", "bob", "gpt-4o-mini", 10, 2)...)
}

// ---- scenario 2: tool calls with their HTTP and database operations ----

// toolCall is a tool call of a turn; ops are the operations under it: "http-post", "http-get" or "db-update".
type toolCall struct {
	label    int
	tool     string
	from, to int
	failed   bool
	ops      []string
}

// toolSpans are the spans of a turn of user (none when empty) in conversation, with its tool calls.
func toolSpans(n int, at, user, conversation string, tools ...toolCall) []scenarioSpan {
	turnAttrs := map[string]any{
		"ctxflow.agent.operation": "invoke", "ctxflow.agent.name": "ops", "ctxflow.conversation.id": conversation,
	}
	if user != "" {
		turnAttrs["user.id"] = user
	}
	spans := []scenarioSpan{{trace: n, label: 1, name: "agent.turn", at: at, from: 0, to: 5000, service: "ops-agent", attrs: turnAttrs}}
	for _, c := range tools {
		status, toolStatus := 0, "OK"
		if c.failed {
			status, toolStatus = 2, "ERROR"
		}
		spans = append(spans, scenarioSpan{
			trace: n, label: c.label, parent: 1, name: "agent.tool_call", at: at, from: c.from, to: c.to, status: status,
			service: "ops-agent", attrs: map[string]any{
				"ctxflow.tool.name": c.tool, "ctxflow.tool.kind": "tool", "ctxflow.tool.status": toolStatus,
			},
		})
		for i, op := range c.ops {
			spans = append(spans, toolOperation(n, at, c, i, op))
		}
	}
	return spans
}

// toolOperation is the operation number i under the tool call c.
func toolOperation(n int, at string, c toolCall, i int, op string) scenarioSpan {
	span := scenarioSpan{
		trace: n, label: c.label*10 + i, parent: c.label, kind: 3, at: at, from: c.from + 10, to: c.from + 40, service: "ops-agent",
	}
	if op == "db-update" {
		span.name = "UPDATE client.orders"
		span.attrs = map[string]any{
			"db.system.name": "postgresql", "db.operation.name": "UPDATE", "db.collection.name": "client.orders",
		}
		return span
	}
	method, template, status := "GET", "/orders/{id}", 200
	if op == "http-post" {
		method, template, status = "POST", "/customers/{id}", 201
	}
	span.name = method
	span.attrs = map[string]any{
		"http.request.method": method, "url.template": template, "server.address": "api.example.com",
		"http.response.status_code": status,
	}
	return span
}

// The trace labels of the turns of the action scenario.
const (
	ActionTurn1 = 11
	ActionTurn2 = 12
	ActionTurn3 = 13
)

// actionScenario is three turns and five tool calls. A1 (conversation ca, user alice): update_order (HTTP POST and a
// database UPDATE) at +100 ms, get_order (HTTP GET, 100 ms) at +1000, get_order failed (500 ms, no operation) at +2000.
// A2 (cb, bob): get_order (HTTP GET, 300 ms) at +1000. A3 (cc, no user, day 2): update_order (HTTP POST) at +1000.
func actionScenario() []scenarioSpan {
	var spans []scenarioSpan
	spans = append(spans, toolSpans(ActionTurn1, ReadDay1+"T09:00:00.000Z", "alice", "ca",
		toolCall{label: 3, tool: "update_order", from: 100, to: 400, ops: []string{"http-post", "db-update"}},
		toolCall{label: 4, tool: "get_order", from: 1000, to: 1100, ops: []string{"http-get"}},
		toolCall{label: 5, tool: "get_order", from: 2000, to: 2500, failed: true})...)
	spans = append(spans, toolSpans(ActionTurn2, ReadDay1+"T10:00:00.000Z", "bob", "cb",
		toolCall{label: 3, tool: "get_order", from: 1000, to: 1300, ops: []string{"http-get"}})...)
	return append(spans, toolSpans(ActionTurn3, ReadDay2+"T09:00:00.000Z", "", "cc",
		toolCall{label: 3, tool: "update_order", from: 1000, to: 1100, ops: []string{"http-post"}})...)
}

// ---- scenario 3: records read by tools and written by a sync job ----

// recordWrite is a data.write span of a sync job, in its own trace.
func recordWrite(n int, service, at, source string, ids, versions []string) scenarioSpan {
	return scenarioSpan{
		trace: n, label: 1, service: service, name: "data.write", at: at, from: -1000, to: 0, attrs: map[string]any{
			"ctxflow.data.operation": "write", "ctxflow.data.source": source,
			"ctxflow.data.record_ids": ids, "ctxflow.data.record_versions": versions,
		},
	}
}

// recordRead is one tool call of a record turn: the records of source it read.
type recordRead struct {
	source        string
	ids, versions []string
}

// recordReadTurn is one turn whose tools read records.
func recordReadTurn(n int, at, conversation string, reads ...recordRead) []scenarioSpan {
	spans := []scenarioSpan{{trace: n, label: 1, name: "agent.turn", at: at, from: 0, to: 5000, service: "records-agent", attrs: map[string]any{
		"ctxflow.agent.operation": "invoke", "ctxflow.conversation.id": conversation, "user.id": "alice",
	}}}
	for i, r := range reads {
		spans = append(spans, scenarioSpan{
			trace: n, label: 2 + i, parent: 1, name: "agent.tool_call", at: at, from: 100, to: 600, service: "records-agent",
			attrs: map[string]any{
				"ctxflow.tool.name": "get_" + r.source, "ctxflow.tool.kind": "tool", "ctxflow.tool.status": "OK",
				"ctxflow.data.kind": "api", "ctxflow.data.source": r.source,
				"ctxflow.data.record_ids": r.ids, "ctxflow.data.record_versions": r.versions,
			},
		})
	}
	return spans
}

// recordScenario is the reads R1 crm c1 c2 (v1); R2 crm c1 (v1); R3 (day 2) crm c3 (v2) and kv k1 (va), and the writes
// crm-sync crm c1 v2 (day 1 12:00) and crm c9 v1 (day 2 08:00), kv-sync kv k7 v1 (day 2 08:30). Distinct records read:
// crm 3 (c1 c2 c3), kv 1; written: crm 2 (c1 c9), kv 1.
func recordScenario() []scenarioSpan {
	var spans []scenarioSpan
	spans = append(spans, recordReadTurn(21, ReadDay1+"T09:00:00.000Z", "rc-1", recordRead{"crm", []string{"c1", "c2"}, []string{"1", "1"}})...)
	spans = append(spans, recordReadTurn(22, ReadDay1+"T09:10:00.000Z", "rc-1", recordRead{"crm", []string{"c1"}, []string{"1"}})...)
	spans = append(spans, recordReadTurn(23, ReadDay2+"T10:00:00.000Z", "rc-2",
		recordRead{"crm", []string{"c3"}, []string{"2"}}, recordRead{"kv", []string{"k1"}, []string{"va"}})...)
	return append(spans,
		recordWrite(31, "crm-sync", ReadDay1+"T12:00:00.000Z", "crm", []string{"c1"}, []string{"2"}),
		recordWrite(32, "crm-sync", ReadDay2+"T08:00:00.000Z", "crm", []string{"c9"}, []string{"1"}),
		recordWrite(33, "kv-sync", ReadDay2+"T08:30:00.000Z", "kv", []string{"k7"}, []string{"1"}))
}

// pipelineScenario is a pipeline run run-nightly with two steps, day 1 06:00.
func pipelineScenario() []scenarioSpan {
	run := func(step string) map[string]any {
		return map[string]any{"ctxflow.pipeline.id": "run-nightly", "ctxflow.pipeline.name": "nightly", "ctxflow.step.name": step}
	}
	at := ReadDay1 + "T06:00:00.000Z"
	return []scenarioSpan{
		{trace: 41, label: 1, name: "load", at: at, from: 0, to: 1000, service: "etl", attrs: run("load")},
		{trace: 41, label: 2, name: "transform", at: at, from: 1100, to: 2000, service: "etl", attrs: run("transform")},
	}
}

// ---- span versions: a first (wrong) version of some spans, sent before the final one ----

// spanPatch is the attributes a first version of the span label of the trace trace changes.
type spanPatch struct {
	trace, label int
	attrs        map[string]any
}

// revision is the first version of the spans the patches name: the same span ids with other attributes. A read keeps
// the latest version of each span, so after the final scenario is sent on top, no figure may show anything of these.
func revision(t testing.TB, spans []scenarioSpan, patches ...spanPatch) []scenarioSpan {
	t.Helper()
	var out []scenarioSpan
	for _, p := range patches {
		span := Find(t, spans, fmt.Sprintf("span %d/%d", p.trace, p.label), func(s scenarioSpan) bool {
			return s.trace == p.trace && s.label == p.label
		})
		attrs := map[string]any{}
		maps.Copy(attrs, span.attrs)
		maps.Copy(attrs, p.attrs)
		span.attrs = attrs
		out = append(out, span)
	}
	return out
}

// ingestVersions sends the first versions, then the final spans: each span exists twice in the ledger.
func ingestVersions(t testing.TB, s *Server, secret string, drafts, finals []scenarioSpan) {
	t.Helper()
	ingestScenario(t, s, secret, drafts)
	ingestScenario(t, s, secret, finals)
}

// chunkDrafts are wrong first versions of the LLM call and a retrieval of T1 (tokens, model, items).
func chunkDrafts(t testing.TB) []scenarioSpan {
	t.Helper()
	zz := `{"ctxflow.source_id":"doc://zzz"}`
	return revision(t, chunkScenario(),
		spanPatch{1, 2, map[string]any{
			"gen_ai.request.model": "gpt-draft", "gen_ai.usage.input_tokens": 999, "gen_ai.usage.output_tokens": 999,
		}},
		spanPatch{1, 10, map[string]any{
			"ctxflow.retrieval.item_ids":      []string{"zz1", "zz2", "zz3"},
			"ctxflow.retrieval.item_metadata": []string{zz, zz, zz},
		}})
}

// actionDrafts are wrong first versions of two tool calls (names).
func actionDrafts(t testing.TB) []scenarioSpan {
	t.Helper()
	return revision(t, actionScenario(),
		spanPatch{ActionTurn1, 3, map[string]any{"ctxflow.tool.name": "draft_tool"}},
		spanPatch{ActionTurn2, 3, map[string]any{"ctxflow.tool.name": "draft_tool"}})
}

// recordDrafts are wrong first versions of a record read of R1 and of two record writes.
func recordDrafts(t testing.TB) []scenarioSpan {
	t.Helper()
	return revision(t, recordScenario(),
		spanPatch{21, 2, map[string]any{
			"ctxflow.data.record_ids": []string{"c1", "c2", "cz"}, "ctxflow.data.record_versions": []string{"9", "9", "9"},
		}},
		spanPatch{31, 1, map[string]any{"ctxflow.data.record_ids": []string{"cX"}, "ctxflow.data.record_versions": []string{"9"}}},
		spanPatch{33, 1, map[string]any{"ctxflow.data.record_ids": []string{"kX"}, "ctxflow.data.record_versions": []string{"9"}}})
}

// ---- the index and its sources: observer events of the chunk scenario ----

// indexChunks are the chunks the index kb-main holds: id and document ("" declares none).
var indexChunks = [][2]string{{"a1", "doc://a"}, {"a2", "doc://a"}, {"a3", "doc://a"}, {"b1", "doc://b"}, {"d1", "doc://d"}, {"x1", ""}}

// indexSources are the sources the index was built from: document, hash label and time of the read.
var indexSources = [][3]string{{"doc://a", "ha", "08:00:00"}, {"doc://b", "hb", "08:10:00"}, {"doc://d", "hd", "08:20:00"}}

// hash64 is a 64-hex hash of a label, as the observers send them.
func hash64(label string) string {
	return (hex.EncodeToString([]byte(label)) + strings.Repeat("0", 64))[:64]
}

// indexScenario is the observer events: one ingest.parse per source (08:00, 08:10, 08:20) and one ingest.upsert per
// chunk of indexChunks (08:30), all on day 1. Retrieved by the turns: a1 a2 b1 x1. Never retrieved: a3 and d1 (so
// doc://a has 1 of 3 live chunks never retrieved, doc://d 1 of 1).
func indexScenario() []scenarioSpan {
	hashOf := map[string]string{}
	var spans []scenarioSpan
	for i, src := range indexSources {
		hashOf[src[0]] = hash64(src[1])
		spans = append(spans, scenarioSpan{
			trace: 80 + i, label: 1, service: "kb-git", name: "ingest.parse", at: ReadDay1 + "T" + src[2] + ".000Z", from: -1000, to: 0,
			attrs: map[string]any{
				"ctxflow.ingest.operation": "parse", "ctxflow.source_id": src[0], "ctxflow.source_hash": hashOf[src[0]],
				"ctxflow.source_version": "v1",
			},
		})
	}
	for i, chunk := range indexChunks {
		attrs := map[string]any{
			"ctxflow.ingest.operation": "upsert", "ctxflow.id_mode": "default",
			"ctxflow.chunks.ids": []string{chunk[0]}, "ctxflow.chunks.text_hashes": []string{hash64("t-" + chunk[0])},
		}
		if chunk[1] != "" {
			attrs["ctxflow.source_id"], attrs["ctxflow.source_version"], attrs["ctxflow.source_hash"] = chunk[1], "v1", hashOf[chunk[1]]
		}
		spans = append(spans, scenarioSpan{
			trace: 70 + i, label: 1, service: "kb-main", name: "ingest.upsert", at: ReadDay1 + "T08:30:00.000Z", from: -1000, to: 0, attrs: attrs,
		})
	}
	return spans
}

// ---- what the tests of the read API send on their own ----

// IngestChunkScenario sends the chunk scenario to the environment of tenant, after a wrong first version of the LLM
// call and of a retrieval of turn 1 (those spans exist twice in the ledger), then makes the receipt time of its spans
// their event time.
func IngestChunkScenario(t testing.TB, s *Server, tenant Tenant) {
	t.Helper()
	ingestAligned(t, s, tenant, chunkDrafts(t), chunkScenario())
}

// ingestAligned is ingestVersions into the environment of tenant, then the receipt time of its spans made their event time.
func ingestAligned(t testing.TB, s *Server, tenant Tenant, drafts, finals []scenarioSpan) {
	t.Helper()
	ingestVersions(t, s, tenant.Secret, drafts, finals)
	AlignReceived(t, tenant.EnvironmentID)
}

// IngestIndexScenario is IngestChunkScenario with the observer events of the index (the sources, their chunks and the
// writes) in the same environment.
func IngestIndexScenario(t testing.TB, s *Server, tenant Tenant) {
	t.Helper()
	ingestAligned(t, s, tenant, chunkDrafts(t), append(chunkScenario(), indexScenario()...))
}

// IngestActionScenario sends the action scenario to the environment of tenant, after a wrong first version of two tool
// calls, and aligns the receipt time of its spans.
func IngestActionScenario(t testing.TB, s *Server, tenant Tenant) {
	t.Helper()
	ingestAligned(t, s, tenant, actionDrafts(t), actionScenario())
}

// IngestRecordScenario sends the record scenario to the environment of tenant, after wrong first versions of a record
// read and two record writes, and aligns the receipt time of its spans.
func IngestRecordScenario(t testing.TB, s *Server, tenant Tenant) {
	t.Helper()
	ingestAligned(t, s, tenant, recordDrafts(t), recordScenario())
}

// IngestChunkTurn sends only the turn n (ChunkTurn1 to ChunkTurn4) of the chunk scenario to the environment of tenant.
// The spans are received now, whatever their event time.
func IngestChunkTurn(t testing.TB, s *Server, tenant Tenant, n int) {
	t.Helper()
	var turn []scenarioSpan
	for _, sp := range chunkScenario() {
		if sp.trace == n {
			turn = append(turn, sp)
		}
	}
	ingestScenario(t, s, tenant.Secret, turn)
}

// The trace labels of the two users of the erasure scenario.
const (
	ErasureDave  = 61
	ErasureCarol = 62
)

// IngestErasureScenario sends two users to the environment of tenant, dated three and two hours before now, so that
// the spans are received inside a window around now: dave (trace ErasureDave, conversation c-dave, tool t_dave) and
// carol (trace ErasureCarol, conversation c-carol, tool t_carol with an HTTP GET). The HTTP span of carol's tool call
// names no user, so it is sent before the rest of her trace.
func IngestErasureScenario(t testing.TB, s *Server, tenant Tenant, now time.Time) {
	t.Helper()
	ago := func(hours time.Duration) string {
		return ISOText(now.Add(-hours * time.Hour))
	}
	tool := func(name string) toolCall {
		return toolCall{label: 3, tool: name, from: 100, to: 400, ops: []string{"http-get"}}
	}
	dave := toolSpans(ErasureDave, ago(3), "dave", "c-dave", tool("t_dave"))
	var httpSpans, carol []scenarioSpan
	for _, sp := range toolSpans(ErasureCarol, ago(2), "carol", "c-carol", tool("t_carol")) {
		if sp.label == 30 {
			httpSpans = append(httpSpans, sp)
		} else {
			carol = append(carol, sp)
		}
	}
	for _, spans := range [][]scenarioSpan{dave, httpSpans, carol} {
		ingestScenario(t, s, tenant.Secret, spans)
	}
}
