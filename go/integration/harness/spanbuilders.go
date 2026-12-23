package harness

import (
	"strconv"
	"strings"
	"time"
)

// withAttributes returns o with the attributes put before its own.
func withAttributes(o SpanOptions, name string, attrs ...KeyValue) SpanOptions {
	o.Name = name
	o.Attributes = append(attrs, o.Attributes...)
	return o
}

// tokenAttributes are the OpenInference token counts; a zero count is left out.
func tokenAttributes(tokensIn, tokensOut int) []KeyValue {
	var attrs []KeyValue
	if tokensIn != 0 {
		attrs = append(attrs, Attribute("llm.token_count.prompt", tokensIn))
	}
	if tokensOut != 0 {
		attrs = append(attrs, Attribute("llm.token_count.completion", tokensOut))
	}
	return attrs
}

// AgentSpan is `invoke_agent <agent>` (GenAI): an agent turn as the SDK writes it. The Name of o is ignored.
func AgentSpan(agent string, o SpanOptions) OTLPSpan {
	return NewSpan(withAttributes(o, "invoke_agent "+agent,
		Attribute("gen_ai.operation.name", "invoke_agent"), Attribute("gen_ai.agent.name", agent)))
}

// LLMSpan is an LLM call (OpenInference LLM) with its token usage; a zero count is left out.
func LLMSpan(o SpanOptions, tokensIn, tokensOut int) OTLPSpan {
	attrs := append([]KeyValue{Attribute("openinference.span.kind", "LLM"), Attribute("llm.model_name", "test-model")},
		tokenAttributes(tokensIn, tokensOut)...)
	return NewSpan(withAttributes(o, "generate", attrs...))
}

// ChainSpan is an OpenInference CHAIN span with the token usage it may carry (a turn of another dialect); a zero count
// is left out.
func ChainSpan(o SpanOptions, tokensIn, tokensOut int) OTLPSpan {
	attrs := append([]KeyValue{Attribute("openinference.span.kind", "CHAIN")}, tokenAttributes(tokensIn, tokensOut)...)
	return NewSpan(withAttributes(o, "chain", attrs...))
}

// DataWriteSpan is a `data.write` span (a step) that wrote the record r-1 of the source crm.
func DataWriteSpan(o SpanOptions) OTLPSpan {
	return NewSpan(withAttributes(o, "data.write", Attribute("ctxflow.data.source", "crm"),
		StringList("ctxflow.data.record_ids", []string{"r-1"}), StringList("ctxflow.data.record_versions", []string{"v1"})))
}

// toolAttributes are the attributes of a tool call of an agent.
func toolAttributes(tool, kind string) []KeyValue {
	return []KeyValue{
		Attribute("ctxflow.tool.name", tool), Attribute("ctxflow.tool.kind", kind), Attribute("ctxflow.tool.status", "OK"),
	}
}

// ToolSpan is a tool call of an agent (`agent.tool_call`).
func ToolSpan(tool string, o SpanOptions) OTLPSpan {
	return NewSpan(withAttributes(o, "agent.tool_call", toolAttributes(tool, "tool")...))
}

// RetrievalSpan is a tool call of an agent that returned the chunks ids, with the text hash of each.
func RetrievalSpan(tool string, o SpanOptions, ids, hashes []string) OTLPSpan {
	attrs := append(toolAttributes(tool, "retrieval"),
		StringList("ctxflow.retrieval.item_ids", ids), StringList("ctxflow.retrieval.item_hashes", hashes))
	return NewSpan(withAttributes(o, "agent.tool_call", attrs...))
}

// HTTPSpan is an HTTP client call: GET /v1/items of api.example.test, answered 200. Its kind is client.
func HTTPSpan(o SpanOptions) OTLPSpan { return HTTPSpanTo(o, "/v1/items") }

// HTTPSpanTo is HTTPSpan with the url.template of the call.
func HTTPSpanTo(o SpanOptions, urlTemplate string) OTLPSpan {
	o.Kind = 3
	return NewSpan(withAttributes(o, "GET", Attribute("http.request.method", "GET"), Attribute("server.address", "api.example.test"),
		Attribute("url.template", urlTemplate), Attribute("http.response.status_code", 200)))
}

// AgentsInSteps is the spans of a trace with two steps and agents inside them: extract holds two sibling agents, each
// with a tool and an LLM call (the first tool returns two chunks and has an HTTP call under it), and an HTTP call
// outside the agents; answer holds one agent with a tool that returns a chunk. withKeys false gives the same tree with
// no step or pipeline key. Span labels: extract 1, agents 2, 6 and 11, tools 3, 7 and 12, LLM calls 5 and 8, HTTP 4
// and 9, answer 10.
func AgentsInSteps(trace int, withKeys bool) []OTLPSpan {
	conversation := Attribute("gen_ai.conversation.id", "conv-"+strconv.Itoa(trace))
	step := func(name string, span, from, to int) OTLPSpan {
		if withKeys {
			return StepSpan(StepOptions{
				Name: name, Trace: trace, Span: span, From: from, To: to, Pipeline: &Pipeline{ID: "p-" + strconv.Itoa(trace), Name: "agents"},
			})
		}
		return NewSpan(SpanOptions{Name: "step " + name, Trace: trace, Span: span, From: from, To: to})
	}
	at := func(span, parent, from, to int, attrs ...KeyValue) SpanOptions {
		return SpanOptions{Trace: trace, Span: span, Parent: parent, From: from, To: to, Attributes: attrs}
	}
	return []OTLPSpan{
		step("extract", 1, 0, 4000),
		AgentSpan("researcher", at(2, 1, 100, 1500, conversation)),
		RetrievalSpan("search", at(3, 2, 200, 900), []string{"c-1", "c-2"}, []string{HexHash("a"), HexHash("b")}),
		HTTPSpan(at(4, 3, 300, 400)),
		LLMSpan(at(5, 2, 1000, 1400), 10, 20),
		AgentSpan("writer", at(6, 1, 1600, 3000, conversation)),
		ToolSpan("lookup", at(7, 6, 1700, 2000)),
		LLMSpan(at(8, 6, 2100, 2900), 3, 4),
		HTTPSpan(at(9, 1, 3200, 3300)),
		step("answer", 10, 4100, 6000),
		AgentSpan("checker", at(11, 10, 4200, 5800, conversation)),
		RetrievalSpan("search", at(12, 11, 4300, 4800), []string{"c-3"}, []string{HexHash("c")}),
	}
}

// PipelineSpan is what an `ingest.*` or `data.write` span declares.
type PipelineSpan struct {
	// Name is ingest.parse, ingest.chunk, ingest.embed, ingest.upsert, ingest.delete or data.write.
	Name string
	// Service is the service.name of the writer: the index and source name.
	Service string
	// Trace and Span are the labels of the trace and the span (TraceOf, SpanOf).
	Trace, Span int
	// At is the end of the span (HH:MM:SS, or a full RFC 3339 time); it starts one second before.
	At string
	// Instant, when not empty, is the exact start and end of the span, in OTLP nanoseconds, instead of At.
	Instant string
	// AtMicros is added to the end and the start, in microseconds.
	AtMicros int
	Failed   bool
	// SourceID, SourceVersion and SourceHash are left out when empty.
	SourceID, SourceVersion, SourceHash string
	// PipelineID is the pipeline run and IDMode how the chunk ids are produced; left out when empty.
	PipelineID, IDMode string
	// SourceModifiedAt is when the document changed in its source (RFC 3339), on ingest.parse; left out when empty.
	SourceModifiedAt string
	// IDs and Hashes are the chunk ids and the text hash of each, same order; left out when nil.
	IDs, Hashes []string
	// Record is, for data.write, the source and the records it wrote.
	Record *PipelineRecord
}

// PipelineRecord is the records a data.write span wrote: ids and their versions, in the same order.
type PipelineRecord struct {
	Source        string
	IDs, Versions []string
}

// attributes are the ctxflow keys of the span.
func (p PipelineSpan) attributes() []KeyValue {
	var attrs []KeyValue
	if op, ok := strings.CutPrefix(p.Name, "ingest."); ok {
		attrs = append(attrs, Attribute("ctxflow.ingest.operation", op))
	}
	for _, kv := range [][2]string{
		{"ctxflow.source_id", p.SourceID},
		{"ctxflow.source_version", p.SourceVersion},
		{"ctxflow.source_hash", p.SourceHash},
		{"ctxflow.source_modified_at", p.SourceModifiedAt},
		{"ctxflow.pipeline.id", p.PipelineID},
		{"ctxflow.id_mode", p.IDMode},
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
	bySpan := map[string][]OTLPSpan{}
	for _, p := range spans {
		if _, seen := bySpan[p.Service]; !seen {
			services = append(services, p.Service)
		}
		status := 0
		if p.Failed {
			status = 2
		}
		start, end := nanoMicros(p.At, -1000, p.AtMicros), nanoMicros(p.At, 0, p.AtMicros)
		if p.Instant != "" {
			start, end = p.Instant, p.Instant
		}
		bySpan[p.Service] = append(bySpan[p.Service], WireSpan(WireSpanOptions{
			TraceID: TraceOf(p.Trace), SpanID: SpanOf(p.Span), Name: p.Name, Kind: 1, Start: start, End: end,
			Attributes: p.attributes(), Status: map[string]any{"code": status},
		}))
	}
	return ServicesExport(services, bySpan)
}

// ServiceResourceSpans is a resourceSpans entry of the spans of one service, under the instrumentation scope of the
// SDK (ctxflow-otel).
func ServiceResourceSpans(service string, spans ...OTLPSpan) map[string]any {
	return ResourceSpans(ServiceResource(service), ScopeSpans(map[string]any{"name": "ctxflow-otel"}, spans))
}

// ServicesExport is one OTLP request with a resourceSpans entry per service, in the order given, holding the spans of
// the service.
func ServicesExport(services []string, bySpan map[string][]OTLPSpan) map[string]any {
	entries := make([]map[string]any, len(services))
	for i, service := range services {
		entries[i] = ServiceResourceSpans(service, bySpan[service]...)
	}
	return ExportOf(entries...)
}

// RecentWindow is a window from the epoch to 60 days from now, as the date: the from and to query parameters that
// cover the data a test sends now.
func RecentWindow() string {
	return "from=1970-01-01T00:00:00Z&to=" + time.Now().Add(60*24*time.Hour).UTC().Format("2006-01-02") + "T00:00:00Z"
}
