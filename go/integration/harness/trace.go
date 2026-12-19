package harness

// SimpleTraceBody is an OTLP request with one root span of the trace and span labelled label (TraceOf, SpanOf), dated
// 2023-11-14 UTC, with the attributes. It is the smallest request the ingest accepts.
func SimpleTraceBody(name string, label int, attrs ...KeyValue) map[string]any {
	return RequestBody("it", NewSpan(SpanOptions{
		Name: name, Trace: label, Span: label, At: "2023-11-14T22:13:20Z", Attributes: attrs,
	}))
}
