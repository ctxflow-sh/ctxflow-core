package harness

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// KeyValue is an OTLP/JSON attribute.
type KeyValue = map[string]any

// OTLPSpan is an OTLP/JSON span.
type OTLPSpan = map[string]any

// Attribute makes a scalar attribute: a string, a bool, an integer (sent as decimal text) or a float (sent as a double
// unless it is a whole number).
func Attribute(key string, value any) KeyValue {
	switch v := value.(type) {
	case string:
		return KeyValue{"key": key, "value": map[string]any{"stringValue": v}}
	case bool:
		return KeyValue{"key": key, "value": map[string]any{"boolValue": v}}
	case int:
		return KeyValue{"key": key, "value": map[string]any{"intValue": strconv.Itoa(v)}}
	case int64:
		return KeyValue{"key": key, "value": map[string]any{"intValue": strconv.FormatInt(v, 10)}}
	case float64:
		if v == float64(int64(v)) {
			return KeyValue{"key": key, "value": map[string]any{"intValue": strconv.FormatInt(int64(v), 10)}}
		}
		return KeyValue{"key": key, "value": map[string]any{"doubleValue": v}}
	}
	panic(fmt.Sprintf("integration: no OTLP attribute for %T", value))
}

func arrayAttribute(key string, values []any) KeyValue {
	return KeyValue{"key": key, "value": map[string]any{"arrayValue": map[string]any{"values": values}}}
}

// StringList makes an OTLP string-array attribute.
func StringList(key string, values []string) KeyValue {
	items := make([]any, len(values))
	for i, v := range values {
		items[i] = map[string]any{"stringValue": v}
	}
	return arrayAttribute(key, items)
}

// IntList makes an OTLP int-array attribute (the integers travel as decimal text).
func IntList(key string, values []int) KeyValue {
	items := make([]any, len(values))
	for i, v := range values {
		items[i] = map[string]any{"intValue": strconv.Itoa(v)}
	}
	return arrayAttribute(key, items)
}

// DoubleList makes an OTLP double-array attribute (to write a value an integer list must refuse).
func DoubleList(key string, values []float64) KeyValue {
	items := make([]any, len(values))
	for i, v := range values {
		items[i] = map[string]any{"doubleValue": v}
	}
	return arrayAttribute(key, items)
}

// scenarioDay is the date of the scenarios that give a bare wall-clock time.
const scenarioDay = "2027-01-15"

// Nano returns the time as OTLP nanoseconds since the epoch: a bare "HH:MM:SS" is on 2027-01-15 (UTC), a full
// RFC 3339 time keeps its own date. plusMs shifts it by milliseconds.
func Nano(at string, plusMs int) string { return NanoMicros(at, plusMs, 0) }

// NanoMicros is Nano with a further shift in microseconds.
func NanoMicros(at string, plusMs, plusMicros int) string {
	if !strings.Contains(at, "T") {
		at = scenarioDay + "T" + at + "Z"
	}
	ts, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic("integration: bad time " + at)
	}
	ns := ts.UnixMilli()*1_000_000 + int64(plusMs)*1_000_000 + int64(plusMicros)*1_000
	return strconv.FormatInt(ns, 10)
}

// TraceOf is the trace id of the label n: the same label is the same trace in every call.
func TraceOf(n int) string { return padLeft(strconv.FormatInt(int64(n), 16), 32, 'a') }

// SpanOf is the span id of the label n.
func SpanOf(n int) string { return padLeft(strconv.FormatInt(int64(n), 16), 16, 'b') }

// padLeft pads s on the left with c up to width.
func padLeft(s string, width int, c byte) string {
	if len(s) >= width {
		return s
	}
	return strings.Repeat(string(c), width-len(s)) + s
}

// SpanOptions is what a span needs: labels of the trace, span and parent (TraceOf, SpanOf) and ms offsets from At.
// Labels start at 1: a zero Parent is a root.
type SpanOptions struct {
	Name  string
	Trace int
	Span  int
	// Parent is the label of the parent span; zero is a root.
	Parent int
	// At is the wall clock the offsets count from (HH:MM:SS); default 09:00:00.
	At string
	// From and To are the start and end in ms after At; To defaults to 1000 when zero.
	From, To int
	// Kind is the OTLP kind; default 1 (internal).
	Kind int
	// Failed sets the OTLP status to error.
	Failed     bool
	Attributes []KeyValue
}

// NewSpan makes one span with explicit labels and times: the base of the step, agent, LLM and HTTP spans of the tests.
func NewSpan(o SpanOptions) OTLPSpan {
	at, to, kind, parent := o.At, o.To, o.Kind, ""
	if at == "" {
		at = "09:00:00"
	}
	if to == 0 {
		to = 1000
	}
	if kind == 0 {
		kind = 1
	}
	if o.Parent != 0 {
		parent = SpanOf(o.Parent)
	}
	status := 0
	if o.Failed {
		status = 2
	}
	attrs := o.Attributes
	if attrs == nil {
		attrs = []KeyValue{}
	}
	return OTLPSpan{
		"traceId": TraceOf(o.Trace), "spanId": SpanOf(o.Span), "parentSpanId": parent, "name": o.Name, "kind": kind,
		"startTimeUnixNano": Nano(at, o.From), "endTimeUnixNano": Nano(at, to), "attributes": attrs,
		"status": map[string]any{"code": status},
	}
}

// RequestBody is one OTLP request with these spans under one resource (service.name).
func RequestBody(service string, spans ...OTLPSpan) map[string]any {
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []KeyValue{Attribute("service.name", service)}},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": "ctxflow-otel"}, "spans": spans}},
	}}}
}

// StepArtifact is an artifact a step names: a declared one {Kind, ID, Hash}, a plain value (no Kind), or a plain value
// known by its sha256.
type StepArtifact struct {
	ID   string
	Kind string
	Hash string
	// Basis is "declared", "value" or "value_hash"; default: declared with a kind, value without one.
	Basis string
}

// Pipeline is the pipeline keys of a step.
type Pipeline struct {
	ID string
	// Name and Parent are left out when empty.
	Name, Parent string
}

// StepOptions describes a `step <name>` span.
type StepOptions struct {
	// Name is the step name (ctxflow.step.name); the span is named "step <name>".
	Name string
	// Trace, Span, Parent, At, From, To, Kind and Failed are those of SpanOptions.
	Trace, Span, Parent int
	At                  string
	From, To, Kind      int
	Failed              bool
	Inputs, Outputs     []StepArtifact
	// Derived holds, per output, the indexes of the inputs it derives from; absent or empty: every input.
	Derived [][]int
	// Attempt is ctxflow.step.attempt; zero leaves it out.
	Attempt   int
	Truncated bool
	Pipeline  *Pipeline
	// Extra attributes are added as they are (to write a malformed list).
	Extra []KeyValue
}

// sideLists makes the lists of one side, with the omission rules of the SDK: kinds and hashes left out when all
// empty, basis always.
func sideLists(side string, items []StepArtifact) []KeyValue {
	if len(items) == 0 {
		return nil
	}
	key := func(suffix string) string { return "ctxflow.step." + side + "_" + suffix }
	var ids, kinds, hashes, basis []string
	noKinds, noHashes := true, true
	for _, i := range items {
		ids, kinds, hashes = append(ids, i.ID), append(kinds, i.Kind), append(hashes, i.Hash)
		noKinds, noHashes = noKinds && i.Kind == "", noHashes && i.Hash == ""
		b := i.Basis
		if b == "" {
			b = map[bool]string{true: "value", false: "declared"}[i.Kind == ""]
		}
		basis = append(basis, b)
	}
	out := []KeyValue{StringList(key("ids"), ids)}
	if !noKinds {
		out = append(out, StringList(key("kinds"), kinds))
	}
	if !noHashes {
		out = append(out, StringList(key("hashes"), hashes))
	}
	return append(out, StringList(key("basis"), basis))
}

// pipelineAttributes makes the ctxflow.pipeline.* keys of a step.
func pipelineAttributes(p *Pipeline) []KeyValue {
	if p == nil {
		return nil
	}
	out := []KeyValue{Attribute("ctxflow.pipeline.id", p.ID)}
	if p.Name != "" {
		out = append(out, Attribute("ctxflow.pipeline.name", p.Name))
	}
	if p.Parent != "" {
		out = append(out, Attribute("ctxflow.pipeline.parent_id", p.Parent))
	}
	return out
}

// StepSpan makes a `step <name>` span as the SDK writes it (inputs, outputs, derivation, attempt, pipeline keys).
func StepSpan(o StepOptions) OTLPSpan {
	attrs := pipelineAttributes(o.Pipeline)
	attrs = append(attrs, Attribute("ctxflow.step.name", o.Name))
	if o.Attempt != 0 {
		attrs = append(attrs, Attribute("ctxflow.step.attempt", o.Attempt))
	}
	attrs = append(attrs, sideLists("input", o.Inputs)...)
	attrs = append(attrs, sideLists("output", o.Outputs)...)
	counts, flat, derived := make([]int, len(o.Outputs)), []int{}, false
	for i := range o.Outputs {
		if i < len(o.Derived) {
			counts[i] = len(o.Derived[i])
			flat = append(flat, o.Derived[i]...)
		}
		derived = derived || counts[i] != 0
	}
	if derived {
		attrs = append(attrs, IntList("ctxflow.step.output_derived_counts", counts), IntList("ctxflow.step.output_derived_from", flat))
	}
	if o.Truncated {
		attrs = append(attrs, Attribute("ctxflow.step.truncated", true))
	}
	return NewSpan(SpanOptions{
		Name: "step " + o.Name, Trace: o.Trace, Span: o.Span, Parent: o.Parent, At: o.At, From: o.From, To: o.To,
		Kind: o.Kind, Failed: o.Failed, Attributes: append(attrs, o.Extra...),
	})
}

// with returns o with the attributes put in front of its own.
func with(o SpanOptions, name string, attrs ...KeyValue) OTLPSpan {
	o.Name = name
	o.Attributes = append(attrs, o.Attributes...)
	return NewSpan(o)
}

// tokenAttributes makes the token usage of an LLM or chain span; a zero count is left out.
func tokenAttributes(in, out int) []KeyValue {
	var attrs []KeyValue
	if in != 0 {
		attrs = append(attrs, Attribute("llm.token_count.prompt", in))
	}
	if out != 0 {
		attrs = append(attrs, Attribute("llm.token_count.completion", out))
	}
	return attrs
}

// AgentSpan makes `invoke_agent <agent>` (GenAI): an agent turn as the SDK writes it.
func AgentSpan(o SpanOptions, agent string) OTLPSpan {
	return with(o, "invoke_agent "+agent, Attribute("gen_ai.operation.name", "invoke_agent"), Attribute("gen_ai.agent.name", agent))
}

// LLMSpan makes an LLM call (OpenInference LLM) with its token usage (a zero count is left out).
func LLMSpan(o SpanOptions, tokensIn, tokensOut int) OTLPSpan {
	attrs := append([]KeyValue{Attribute("openinference.span.kind", "LLM"), Attribute("llm.model_name", "test-model")},
		tokenAttributes(tokensIn, tokensOut)...)
	return with(o, "generate", attrs...)
}

// ChainSpan makes an OpenInference CHAIN span, with the token usage it may carry (a turn of another dialect).
func ChainSpan(o SpanOptions, tokensIn, tokensOut int) OTLPSpan {
	attrs := append([]KeyValue{Attribute("openinference.span.kind", "CHAIN")}, tokenAttributes(tokensIn, tokensOut)...)
	return with(o, "chain", attrs...)
}

// DataWriteSpan makes a data.write span (a step) that wrote one record.
func DataWriteSpan(o SpanOptions) OTLPSpan {
	return with(o, "data.write", Attribute("ctxflow.data.source", "crm"),
		StringList("ctxflow.data.record_ids", []string{"r-1"}), StringList("ctxflow.data.record_versions", []string{"v1"}))
}

// RetrievedItems are the chunks a retrieval tool call returned: their ids and the text hash of each.
type RetrievedItems struct {
	IDs, Hashes []string
}

// ToolSpan makes a tool call of an agent (agent.tool_call); with items it returned those chunks by id.
func ToolSpan(o SpanOptions, tool string, items *RetrievedItems) OTLPSpan {
	kind := "tool"
	if items != nil {
		kind = "retrieval"
	}
	attrs := []KeyValue{Attribute("ctxflow.tool.name", tool), Attribute("ctxflow.tool.kind", kind), Attribute("ctxflow.tool.status", "OK")}
	if items != nil {
		attrs = append(attrs, StringList("ctxflow.retrieval.item_ids", items.IDs), StringList("ctxflow.retrieval.item_hashes", items.Hashes))
	}
	return with(o, "agent.tool_call", attrs...)
}

// HTTPSpan makes an HTTP client call; url is the url.template (default /v1/items).
func HTTPSpan(o SpanOptions, url string) OTLPSpan {
	if url == "" {
		url = "/v1/items"
	}
	o.Kind = 3
	return with(o, "GET", Attribute("http.request.method", "GET"), Attribute("server.address", "api.example.test"),
		Attribute("url.template", url), Attribute("http.response.status_code", 200))
}

// AgentsInSteps makes the spans of a trace with two steps and agents inside them: `extract` holds two sibling agents,
// each with a tool and an LLM call (the first tool returns two chunks and has an HTTP call under it), and an HTTP
// call outside the agents; `answer` holds one agent with a tool that returns a chunk. withKeys false gives the same
// tree with no step or pipeline key. Span labels: extract 1, agents 2, 6 and 11, tools 3, 7 and 12, LLM calls 5 and
// 8, HTTP 4 and 9, answer 10.
func AgentsInSteps(trace int, withKeys bool) []OTLPSpan {
	conversation := Attribute("gen_ai.conversation.id", fmt.Sprintf("conv-%d", trace))
	step := func(name string, span, from, to int) OTLPSpan {
		if withKeys {
			return StepSpan(StepOptions{Name: name, Trace: trace, Span: span, From: from, To: to,
				Pipeline: &Pipeline{ID: fmt.Sprintf("p-%d", trace), Name: "agents"}})
		}
		return NewSpan(SpanOptions{Name: "step " + name, Trace: trace, Span: span, From: from, To: to})
	}
	at := func(span, parent, from, to int, attrs ...KeyValue) SpanOptions {
		return SpanOptions{Trace: trace, Span: span, Parent: parent, From: from, To: to, Attributes: attrs}
	}
	hash := func(c string) string { return strings.Repeat(c, 64) }
	return []OTLPSpan{
		step("extract", 1, 0, 4000),
		AgentSpan(at(2, 1, 100, 1500, conversation), "researcher"),
		ToolSpan(at(3, 2, 200, 900), "search", &RetrievedItems{IDs: []string{"c-1", "c-2"}, Hashes: []string{hash("a"), hash("b")}}),
		HTTPSpan(at(4, 3, 300, 400), ""),
		LLMSpan(at(5, 2, 1000, 1400), 10, 20),
		AgentSpan(at(6, 1, 1600, 3000, conversation), "writer"),
		ToolSpan(at(7, 6, 1700, 2000), "lookup", nil),
		LLMSpan(at(8, 6, 2100, 2900), 3, 4),
		HTTPSpan(at(9, 1, 3200, 3300), ""),
		step("answer", 10, 4100, 6000),
		AgentSpan(at(11, 10, 4200, 5800, conversation), "checker"),
		ToolSpan(at(12, 11, 4300, 4800), "search", &RetrievedItems{IDs: []string{"c-3"}, Hashes: []string{hash("c")}}),
	}
}

// SpanSpec is a short spec of one span of SpansBody.
type SpanSpec struct {
	ID     string
	Parent string
	Name   string
	Scope  string
	Kind   int
	// From and To are ms after the instant 1_800_000_000_000 ms.
	From, To int
	// Attrs are string or int attributes; they are written sorted by key.
	Attrs map[string]any
	// Status is the OTLP status code: 0 unset (default), 1 ok, 2 error.
	Status int
}

// specEpochMs is the instant From and To of a SpanSpec count from.
const specEpochMs = 1_800_000_000_000

// SpansBody makes one OTLP request with every span of one trace, grouped by instrumentation scope.
func SpansBody(traceID string, spans []SpanSpec, service string) map[string]any {
	var scopes []string
	bySpec := map[string][]any{}
	for _, s := range spans {
		if _, seen := bySpec[s.Scope]; !seen {
			scopes = append(scopes, s.Scope)
		}
		kind := s.Kind
		if kind == 0 {
			kind = 1
		}
		var attrs []KeyValue
		for _, k := range slices.Sorted(maps.Keys(s.Attrs)) {
			attrs = append(attrs, Attribute(k, s.Attrs[k]))
		}
		bySpec[s.Scope] = append(bySpec[s.Scope], map[string]any{
			"traceId": traceID, "spanId": s.ID, "parentSpanId": s.Parent, "name": s.Name, "kind": kind,
			"startTimeUnixNano": strconv.FormatInt((specEpochMs+int64(s.From))*1_000_000, 10),
			"endTimeUnixNano":   strconv.FormatInt((specEpochMs+int64(s.To))*1_000_000, 10),
			"attributes":        attrs, "status": map[string]any{"code": s.Status},
		})
	}
	scopeSpans := make([]any, 0, len(scopes))
	for _, scope := range scopes {
		scopeSpans = append(scopeSpans, map[string]any{"scope": map[string]any{"name": scope}, "spans": bySpec[scope]})
	}
	return map[string]any{"resourceSpans": []any{map[string]any{
		"resource": map[string]any{"attributes": []KeyValue{Attribute("service.name", service)}}, "scopeSpans": scopeSpans,
	}}}
}

// IngestedTrace is an environment that holds one ingested trace, and a signed-in session on it.
type IngestedTrace struct {
	Tenant  Tenant
	Cookie  string
	TraceID string
}

// IngestTrace seeds a tenant, ingests one trace of service (e.g. "merge-agent") through the OTLP route (expecting 200)
// and signs in.
func IngestTrace(t testing.TB, s *Server, label, traceID string, spans []SpanSpec, service string) IngestedTrace {
	t.Helper()
	tenant := SeedTenant(t, label)
	if r := PostTraces(t, s, tenant.Secret, SpansBody(traceID, spans, service)); r.Status != 200 {
		t.Fatalf("POST /v1/traces -> %d: %s", r.Status, r.Body)
	}
	return IngestedTrace{Tenant: tenant, Cookie: SeedSession(t, tenant), TraceID: traceID}
}

// PostOneSpan posts a request with one span to /v1/traces with the ingest key secret and returns the HTTP status.
func PostOneSpan(t testing.TB, s *Server, secret string) int {
	t.Helper()
	body := RequestBody("it", NewSpan(SpanOptions{Name: "one-span", Trace: 1, Span: 1}))
	return PostTraces(t, s, secret, body).Status
}
