package harness

// DoubleList makes an OTLP double-array attribute (to write a value an integer list must refuse).
func DoubleList(key string, values []float64) KeyValue {
	items := make([]any, len(values))
	for i, v := range values {
		items[i] = map[string]any{"doubleValue": v}
	}
	return arrayAttribute(key, items)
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
