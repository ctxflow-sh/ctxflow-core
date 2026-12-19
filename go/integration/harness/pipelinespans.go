package harness

import (
	"strconv"
	"strings"
)

// DoubleList makes an OTLP double-array attribute (to write a value an integer list must refuse).
func DoubleList(key string, values []float64) KeyValue {
	items := make([]any, len(values))
	for i, v := range values {
		items[i] = map[string]any{"doubleValue": v}
	}
	return arrayAttribute(key, items)
}

// PipelineSpan is what an ingest.* or data.write span declares: the span of a worker that parses, chunks, embeds,
// upserts or deletes a source, or writes records. Its trace and span are labels (TraceOf, SpanOf).
type PipelineSpan struct {
	// Name is ingest.parse, ingest.chunk, ingest.embed, ingest.upsert, ingest.delete or data.write.
	Name string
	// Service is the service.name of the writer: the index and source name.
	Service     string
	Trace, Span int
	// At is the end of the span (HH:MM:SS or a full time); it starts one second before.
	At string
	// AtMicros is added to the end (and the start) of the span, in microseconds.
	AtMicros int
	Failed   bool
	// SourceID, SourceVersion and SourceHash are the ctxflow.source_* keys; empty leaves one out.
	SourceID, SourceVersion, SourceHash string
	// IDs and Hashes are the chunk ids and the text hash of each, in the same order; nil leaves the list out.
	IDs, Hashes []string
	// Record is the source and the records a data.write span wrote, with their versions.
	Record *RecordWrite
}

// RecordWrite is what a data.write span declares: the source and the records it wrote, with their versions.
type RecordWrite struct {
	Source        string
	IDs, Versions []string
}

// attributes lists the ctxflow.* keys of the span, in the order the SDK writes them.
func (p PipelineSpan) attributes() []KeyValue {
	var attrs []KeyValue
	if op, isIngest := strings.CutPrefix(p.Name, "ingest."); isIngest {
		attrs = append(attrs, Attribute("ctxflow.ingest.operation", op))
	}
	for _, kv := range [][2]string{
		{"ctxflow.source_id", p.SourceID}, {"ctxflow.source_version", p.SourceVersion}, {"ctxflow.source_hash", p.SourceHash},
	} {
		if kv[1] != "" {
			attrs = append(attrs, Attribute(kv[0], kv[1]))
		}
	}
	if p.IDs != nil {
		attrs = append(attrs, StringList("ctxflow.chunks.ids", p.IDs))
	}
	if p.Hashes != nil {
		attrs = append(attrs, StringList("ctxflow.chunks.text_hashes", p.Hashes))
	}
	if r := p.Record; r != nil {
		attrs = append(attrs, Attribute("ctxflow.data.operation", "write"), Attribute("ctxflow.data.source", r.Source),
			StringList("ctxflow.data.record_ids", r.IDs), StringList("ctxflow.data.record_versions", r.Versions))
	}
	return attrs
}

// PipelineBody is one OTLP request with the spans, grouped by service in the order the services first appear.
func PipelineBody(spans ...PipelineSpan) map[string]any {
	var services []string
	bySvc := map[string][]OTLPSpan{}
	for _, p := range spans {
		if _, seen := bySvc[p.Service]; !seen {
			services = append(services, p.Service)
		}
		status := 0
		if p.Failed {
			status = 2
		}
		bySvc[p.Service] = append(bySvc[p.Service], WireSpan(WireSpanOptions{
			TraceID: TraceOf(p.Trace), SpanID: SpanOf(p.Span), Name: p.Name,
			Start: nanoMicros(p.At, -1000, p.AtMicros), End: nanoMicros(p.At, 0, p.AtMicros),
			Attributes: p.attributes(), Status: map[string]any{"code": status},
		}))
	}
	groups := make([]map[string]any, 0, len(services))
	for _, service := range services {
		groups = append(groups, ResourceGroup(service, "ctxflow-otel", bySvc[service]))
	}
	return ResourceSpans(groups...)
}

// ChunkReadBody is one turn whose retrieval tool call returned chunks by id and text hash (an empty string: not
// declared). The turn is in the conversation "s-<label>" of the user "golden-user"; the trace is 9<label>.
func ChunkReadBody(label, at string, ids, hashes []string) map[string]any {
	pad := func(prefix string, width int) string { return prefix + padLeft(label, width, '0') }
	trace, turn, call := pad("9", 32-1), pad("a", 16-1), pad("b", 16-1)
	identity := []KeyValue{Attribute("session.id", "s-"+label), Attribute("user.id", "golden-user")}
	span := func(id, parent, name string, from, to int, attrs []KeyValue) OTLPSpan {
		return WireSpan(WireSpanOptions{
			TraceID: trace, SpanID: id, ParentSpanID: parent, Name: name,
			Start: Nano(at, from), End: Nano(at, to), Attributes: attrs,
		})
	}
	turnAttrs := append(append([]KeyValue{}, identity...), Attribute("ctxflow.agent.operation", "invoke"))
	callAttrs := append(append([]KeyValue{}, identity...),
		Attribute("ctxflow.tool.name", "search"), Attribute("ctxflow.tool.kind", "retrieval"), Attribute("ctxflow.tool.status", "OK"),
		StringList("ctxflow.retrieval.item_ids", ids), StringList("ctxflow.retrieval.item_hashes", hashes))
	return ExportRequest(ExportOptions{
		Resource: []KeyValue{Attribute("service.name", "chunks-agent")},
		Scope:    map[string]any{"name": "ctxflow-otel"},
		Spans: []OTLPSpan{
			span(turn, "", "agent.turn", -1000, 3000, turnAttrs),
			span(call, turn, "agent.tool_call", 0, 2000, callAttrs),
		},
	})
}

// AgentOptions describes an invoke_agent span (GenAI): an agent turn as the SDK writes it.
type AgentOptions struct {
	// SpanOptions gives the labels and times; its Name is set to "invoke_agent <Agent>".
	SpanOptions
	Agent string
}

// AgentSpan makes an agent turn span.
func AgentSpan(o AgentOptions) OTLPSpan {
	o.Name = "invoke_agent " + o.Agent
	o.Attributes = append([]KeyValue{
		Attribute("gen_ai.operation.name", "invoke_agent"), Attribute("gen_ai.agent.name", o.Agent),
	}, o.Attributes...)
	return NewSpan(o.SpanOptions)
}

// UsageOptions describes a span that reports token usage: an LLM call or a chain.
type UsageOptions struct {
	// SpanOptions gives the labels and times; its Name is set by the builder.
	SpanOptions
	// TokensIn and TokensOut are the prompt and completion tokens; zero leaves the attribute out.
	TokensIn, TokensOut int
}

// usageAttributes makes the llm.token_count.* keys of the options that are set.
func (o UsageOptions) usageAttributes() []KeyValue {
	var attrs []KeyValue
	if o.TokensIn != 0 {
		attrs = append(attrs, Attribute("llm.token_count.prompt", o.TokensIn))
	}
	if o.TokensOut != 0 {
		attrs = append(attrs, Attribute("llm.token_count.completion", o.TokensOut))
	}
	return attrs
}

// LLMSpan makes an LLM call (OpenInference LLM) with its token usage.
func LLMSpan(o UsageOptions) OTLPSpan {
	o.Name = "generate"
	attrs := []KeyValue{Attribute("openinference.span.kind", "LLM"), Attribute("llm.model_name", "test-model")}
	o.Attributes = append(append(attrs, o.usageAttributes()...), o.Attributes...)
	return NewSpan(o.SpanOptions)
}

// ChainSpan makes an OpenInference CHAIN span, with the token usage it may carry (a turn of another dialect).
func ChainSpan(o UsageOptions) OTLPSpan {
	o.Name = "chain"
	attrs := []KeyValue{Attribute("openinference.span.kind", "CHAIN")}
	o.Attributes = append(append(attrs, o.usageAttributes()...), o.Attributes...)
	return NewSpan(o.SpanOptions)
}

// ToolItems are the chunks a retrieval tool call returned: their ids and the text hash of each.
type ToolItems struct {
	IDs, Hashes []string
}

// ToolOptions describes an agent.tool_call span.
type ToolOptions struct {
	// SpanOptions gives the labels and times; its Name is set to "agent.tool_call".
	SpanOptions
	Tool string
	// Items, when set, makes the call a retrieval that returned those chunks.
	Items *ToolItems
}

// ToolSpan makes a tool call of an agent.
func ToolSpan(o ToolOptions) OTLPSpan {
	o.Name = "agent.tool_call"
	kind := "tool"
	if o.Items != nil {
		kind = "retrieval"
	}
	attrs := []KeyValue{
		Attribute("ctxflow.tool.name", o.Tool), Attribute("ctxflow.tool.kind", kind), Attribute("ctxflow.tool.status", "OK"),
	}
	if o.Items != nil {
		attrs = append(attrs, StringList("ctxflow.retrieval.item_ids", o.Items.IDs),
			StringList("ctxflow.retrieval.item_hashes", o.Items.Hashes))
	}
	o.Attributes = append(attrs, o.Attributes...)
	return NewSpan(o.SpanOptions)
}

// HTTPOptions describes an HTTP client call.
type HTTPOptions struct {
	// SpanOptions gives the labels and times; its Name and Kind are set by the builder.
	SpanOptions
	// URL is the url.template; default /v1/items.
	URL string
}

// HTTPSpan makes an HTTP GET client call to api.example.test.
func HTTPSpan(o HTTPOptions) OTLPSpan {
	o.Name, o.Kind = "GET", 3
	if o.URL == "" {
		o.URL = "/v1/items"
	}
	o.Attributes = append([]KeyValue{
		Attribute("http.request.method", "GET"), Attribute("server.address", "api.example.test"),
		Attribute("url.template", o.URL), Attribute("http.response.status_code", 200),
	}, o.Attributes...)
	return NewSpan(o.SpanOptions)
}

// agentsConversation is the conversation id the three agents of AgentsInSteps name.
const agentsConversation = "conv-"

// AgentsInSteps makes the spans of a trace with two steps and agents inside them: extract holds two sibling agents,
// each with a tool and an LLM call (the first tool returns two chunks and has an HTTP call under it), and an HTTP call
// outside the agents; answer holds one agent with a tool that returns a chunk. withKeys false gives the same tree with
// no step or pipeline key. Span labels: extract 1, agents 2, 6 and 11, tools 3, 7 and 12, LLM calls 5 and 8, HTTP 4
// and 9, answer 10.
func AgentsInSteps(trace int, withKeys bool) []OTLPSpan {
	conversation := Attribute("gen_ai.conversation.id", agentsConversation+strconv.Itoa(trace))
	step := func(name string, span, from, to int) OTLPSpan {
		if !withKeys {
			return NewSpan(SpanOptions{Name: "step " + name, Trace: trace, Span: span, From: from, To: to})
		}
		return StepSpan(StepOptions{
			Name: name, Trace: trace, Span: span, From: from, To: to,
			Pipeline: &Pipeline{ID: "p-" + strconv.Itoa(trace), Name: "agents"},
		})
	}
	at := func(span, parent, from, to int) SpanOptions {
		return SpanOptions{Trace: trace, Span: span, Parent: parent, From: from, To: to}
	}
	agent := func(name string, span, parent, from, to int) OTLPSpan {
		return AgentSpan(AgentOptions{SpanOptions: with(at(span, parent, from, to), conversation), Agent: name})
	}
	return []OTLPSpan{
		step("extract", 1, 0, 4000),
		agent("researcher", 2, 1, 100, 1500),
		ToolSpan(ToolOptions{
			SpanOptions: at(3, 2, 200, 900), Tool: "search",
			Items: &ToolItems{IDs: []string{"c-1", "c-2"}, Hashes: []string{strings.Repeat("a", 64), strings.Repeat("b", 64)}},
		}),
		HTTPSpan(HTTPOptions{SpanOptions: at(4, 3, 300, 400)}),
		LLMSpan(UsageOptions{SpanOptions: at(5, 2, 1000, 1400), TokensIn: 10, TokensOut: 20}),
		agent("writer", 6, 1, 1600, 3000),
		ToolSpan(ToolOptions{SpanOptions: at(7, 6, 1700, 2000), Tool: "lookup"}),
		LLMSpan(UsageOptions{SpanOptions: at(8, 6, 2100, 2900), TokensIn: 3, TokensOut: 4}),
		HTTPSpan(HTTPOptions{SpanOptions: at(9, 1, 3200, 3300)}),
		step("answer", 10, 4100, 6000),
		agent("checker", 11, 10, 4200, 5800),
		ToolSpan(ToolOptions{
			SpanOptions: at(12, 11, 4300, 4800), Tool: "search",
			Items: &ToolItems{IDs: []string{"c-3"}, Hashes: []string{strings.Repeat("c", 64)}},
		}),
	}
}

// with returns the options with the attributes added.
func with(o SpanOptions, attrs ...KeyValue) SpanOptions {
	o.Attributes = append(o.Attributes, attrs...)
	return o
}

// ResourceGroup is the spans of one service under one instrumentation scope, as one entry of resourceSpans.
func ResourceGroup(service, scope string, spans any) map[string]any {
	return map[string]any{
		"resource":   map[string]any{"attributes": []KeyValue{Attribute("service.name", service)}},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": scope}, "spans": spans}},
	}
}

// ResourceSpans is the export request of the groups, each made by ResourceGroup.
func ResourceSpans(groups ...map[string]any) map[string]any {
	out := make([]any, len(groups))
	for i, g := range groups {
		out[i] = g
	}
	return map[string]any{"resourceSpans": out}
}
