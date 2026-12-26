package ingest

import (
	"strconv"

	common "go.opentelemetry.io/proto/otlp/common/v1"
	trace "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// DecodeTraceRequest decodes a request body into the typed OTLP model. It returns a RejectionError when the body is
// malformed or invalid and TooLargeError when it holds too many elements. The shape of the decoded tree is not trusted: it
// is validated by parseTraceRequest, the only place an untrusted body becomes typed data.
func DecodeTraceRequest(body []byte, format WireFormat, limits Limits) (*TraceRequest, error) {
	// Before any object is built: the body size cap alone does not bound what a body decodes to.
	if err := assertElementBudget(body, format, limits); err != nil {
		return nil, err
	}
	raw, err := decodeTree(body, format)
	if err != nil {
		return nil, err
	}
	if err := assertRawCounts(raw, limits); err != nil {
		return nil, err
	}
	request, iss := parseTraceRequest(raw)
	if iss != nil {
		return nil, reject(iss.schemaMessage())
	}
	return request, nil
}

func decodeTree(body []byte, format WireFormat) (any, error) {
	if format == FormatJSON {
		tree, err := parseJSON(body)
		if err != nil {
			return nil, reject("malformed json request")
		}
		return tree, nil
	}
	spans, err := resourceSpansOfProto(body)
	if err != nil {
		return nil, reject("malformed protobuf request")
	}
	return protoTree(spans), nil
}

// resourceSpansOfProto reads the resource_spans (field 1) of an ExportTraceServiceRequest. The request message of
// the collector package is not used: it would pull gRPC into the binary for one repeated field.
func resourceSpansOfProto(body []byte) ([]*trace.ResourceSpans, error) {
	var out []*trace.ResourceSpans
	for len(body) > 0 {
		number, kind, n := protowire.ConsumeTag(body)
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		body = body[n:]
		if number != 1 || kind != protowire.BytesType {
			skipped := protowire.ConsumeFieldValue(number, kind, body)
			if skipped < 0 {
				return nil, protowire.ParseError(skipped)
			}
			body = body[skipped:]
			continue
		}
		value, n := protowire.ConsumeBytes(body)
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		body = body[n:]
		rs := &trace.ResourceSpans{}
		if err := proto.Unmarshal(value, rs); err != nil {
			return nil, err
		}
		out = append(out, rs)
	}
	return out, nil
}

// EncodeTraceResponse is the protobuf ExportTraceServiceResponse of an accepted request: every span accepted, and in
// partial_success the error_message (field 2) that says what was left out, empty for nothing.
func EncodeTraceResponse(message string) []byte {
	var partial []byte
	if message != "" {
		partial = protowire.AppendString(protowire.AppendTag(partial, 2, protowire.BytesType), message)
	}
	return protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), partial)
}

// EncodeRPCStatus is the protobuf google.rpc.Status, the body of an OTLP error response.
func EncodeRPCStatus(code uint32, message string) []byte {
	var b []byte
	if code != 0 {
		b = protowire.AppendTag(b, 1, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(code))
	}
	if message != "" {
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendString(b, message)
	}
	return b
}

// assertRawCounts counts spans, events and links of an untrusted decoded request before any schema validation, so an
// amplified body fails fast with TooLargeError.
func assertRawCounts(raw any, limits Limits) error {
	root, _ := raw.(map[string]any)
	spans, events, links := 0, 0, 0
	for _, rs := range records(root["resourceSpans"]) {
		for _, ss := range records(rs["scopeSpans"]) {
			list, _ := ss["spans"].([]any)
			spans += len(list)
			if spans > maxSpans {
				return tooLarge("too many spans")
			}
			for _, span := range records(list) {
				events += listLen(span["events"])
				links += listLen(span["links"])
			}
			if events > limits.MaxEvents {
				return tooLarge("too many span events")
			}
			if links > limits.MaxLinks {
				return tooLarge("too many span links")
			}
		}
	}
	return nil
}

func listLen(v any) int {
	list, _ := v.([]any)
	return len(list)
}

// records are the object entries of a decoded list; anything else in it is skipped.
func records(v any) []map[string]any {
	list, _ := v.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// protoTree turns a protobuf message into the tree the JSON mapping describes: camelCase names, 64-bit integers as
// decimal text, bytes as bytes, and only the fields the message sets.
func protoTree(spans []*trace.ResourceSpans) map[string]any {
	out := map[string]any{}
	if len(spans) == 0 {
		return out
	}
	list := make([]any, 0, len(spans))
	for _, rs := range spans {
		list = append(list, resourceSpansTree(rs))
	}
	out["resourceSpans"] = list
	return out
}

func resourceSpansTree(rs *trace.ResourceSpans) map[string]any {
	out := map[string]any{"schemaUrl": rs.GetSchemaUrl()}
	if r := rs.GetResource(); r != nil {
		out["resource"] = map[string]any{
			"attributes": attributesTree(r.GetAttributes()), "droppedAttributesCount": float64(r.GetDroppedAttributesCount()),
		}
	}
	scopes := make([]any, 0, len(rs.GetScopeSpans()))
	for _, ss := range rs.GetScopeSpans() {
		scope := map[string]any{"schemaUrl": ss.GetSchemaUrl()}
		if s := ss.GetScope(); s != nil {
			scope["scope"] = map[string]any{
				"name": s.GetName(), "version": s.GetVersion(), "attributes": attributesTree(s.GetAttributes()),
				"droppedAttributesCount": float64(s.GetDroppedAttributesCount()),
			}
		}
		spans := make([]any, 0, len(ss.GetSpans()))
		for _, sp := range ss.GetSpans() {
			spans = append(spans, spanTree(sp))
		}
		scope["spans"] = spans
		scopes = append(scopes, scope)
	}
	out["scopeSpans"] = scopes
	return out
}

func spanTree(sp *trace.Span) map[string]any {
	events := make([]any, 0, len(sp.GetEvents()))
	for _, e := range sp.GetEvents() {
		events = append(events, map[string]any{
			"timeUnixNano": strconv.FormatUint(e.GetTimeUnixNano(), 10), "name": e.GetName(),
			"attributes": attributesTree(e.GetAttributes()), "droppedAttributesCount": float64(e.GetDroppedAttributesCount()),
		})
	}
	links := make([]any, 0, len(sp.GetLinks()))
	for _, l := range sp.GetLinks() {
		links = append(links, map[string]any{
			"traceId": l.GetTraceId(), "spanId": l.GetSpanId(), "traceState": l.GetTraceState(),
			"attributes": attributesTree(l.GetAttributes()), "droppedAttributesCount": float64(l.GetDroppedAttributesCount()),
			"flags": float64(l.GetFlags()),
		})
	}
	out := map[string]any{
		"traceId": sp.GetTraceId(), "spanId": sp.GetSpanId(), "parentSpanId": sp.GetParentSpanId(),
		"traceState": sp.GetTraceState(), "flags": float64(sp.GetFlags()), "name": sp.GetName(),
		"kind":              float64(sp.GetKind()),
		"startTimeUnixNano": strconv.FormatUint(sp.GetStartTimeUnixNano(), 10),
		"endTimeUnixNano":   strconv.FormatUint(sp.GetEndTimeUnixNano(), 10),
		"attributes":        attributesTree(sp.GetAttributes()), "droppedAttributesCount": float64(sp.GetDroppedAttributesCount()),
		"events": events, "droppedEventsCount": float64(sp.GetDroppedEventsCount()),
		"links": links, "droppedLinksCount": float64(sp.GetDroppedLinksCount()),
	}
	if st := sp.GetStatus(); st != nil {
		out["status"] = map[string]any{"message": st.GetMessage(), "code": float64(st.GetCode())}
	}
	return out
}

func attributesTree(list []*common.KeyValue) []any {
	out := make([]any, 0, len(list))
	for _, kv := range list {
		item := map[string]any{"key": kv.GetKey()}
		if v := kv.GetValue(); v != nil {
			item["value"] = anyValueTree(v)
		}
		out = append(out, item)
	}
	return out
}

func anyValueTree(v *common.AnyValue) map[string]any {
	out := map[string]any{}
	switch t := v.GetValue().(type) {
	case *common.AnyValue_StringValue:
		out["stringValue"] = t.StringValue
	case *common.AnyValue_BoolValue:
		out["boolValue"] = t.BoolValue
	case *common.AnyValue_IntValue:
		out["intValue"] = strconv.FormatInt(t.IntValue, 10)
	case *common.AnyValue_DoubleValue:
		out["doubleValue"] = t.DoubleValue
	case *common.AnyValue_ArrayValue:
		values := make([]any, 0, len(t.ArrayValue.GetValues()))
		for _, item := range t.ArrayValue.GetValues() {
			values = append(values, anyValueTree(item))
		}
		out["arrayValue"] = map[string]any{"values": values}
	case *common.AnyValue_KvlistValue:
		out["kvlistValue"] = map[string]any{"values": attributesTree(t.KvlistValue.GetValues())}
	case *common.AnyValue_BytesValue:
		out["bytesValue"] = t.BytesValue
	}
	return out
}
