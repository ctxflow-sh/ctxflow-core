package harness

import (
	"fmt"
	"strconv"
	"strings"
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

// intList makes an OTLP int-array attribute (the integers travel as decimal text).
func intList(key string, values []int) KeyValue {
	items := make([]any, len(values))
	for i, v := range values {
		items[i] = map[string]any{"intValue": strconv.Itoa(v)}
	}
	return arrayAttribute(key, items)
}

// scenarioDay is the date of the scenarios that give a bare wall-clock time.
const scenarioDay = "2027-01-15"

// Nano returns the time as OTLP nanoseconds since the epoch: a bare "HH:MM:SS" is on 2027-01-15 (UTC), a full
// RFC 3339 time keeps its own date. plusMs shifts it by milliseconds.
func Nano(at string, plusMs int) string { return nanoMicros(at, plusMs, 0) }

// nanoMicros is Nano with a further shift in microseconds.
func nanoMicros(at string, plusMs, plusMicros int) string {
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

// NewSpan makes one span with label ids and times: the base of the step, agent, LLM and HTTP spans of the tests.
func NewSpan(o SpanOptions) OTLPSpan {
	at, to, parent := o.At, o.To, ""
	if at == "" {
		at = "09:00:00"
	}
	if to == 0 {
		to = 1000
	}
	if o.Parent != 0 {
		parent = SpanOf(o.Parent)
	}
	status := 0
	if o.Failed {
		status = 2
	}
	return WireSpan(WireSpanOptions{
		TraceID: TraceOf(o.Trace), SpanID: SpanOf(o.Span), ParentSpanID: parent, Name: o.Name, Kind: o.Kind,
		Start: Nano(at, o.From), End: Nano(at, to), Attributes: o.Attributes, Status: map[string]any{"code": status},
	})
}

// RequestBody is one OTLP request with these spans under one resource (service.name) and the scope ctxflow-otel.
func RequestBody(service string, spans ...OTLPSpan) map[string]any {
	return ExportRequest(ExportOptions{
		Resource: []KeyValue{Attribute("service.name", service)}, Scope: map[string]any{"name": "ctxflow-otel"}, Spans: spans,
	})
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
		attrs = append(attrs, intList("ctxflow.step.output_derived_counts", counts), intList("ctxflow.step.output_derived_from", flat))
	}
	if o.Truncated {
		attrs = append(attrs, Attribute("ctxflow.step.truncated", true))
	}
	return NewSpan(SpanOptions{
		Name: "step " + o.Name, Trace: o.Trace, Span: o.Span, Parent: o.Parent, At: o.At, From: o.From, To: o.To,
		Kind: o.Kind, Failed: o.Failed, Attributes: append(attrs, o.Extra...),
	})
}

// SimpleTraceBody is an OTLP request with one root span of the trace and span labelled label (TraceOf, SpanOf), dated
// 2023-11-14 UTC, with the attributes. It is the smallest request the ingest accepts.
func SimpleTraceBody(name string, label int, attrs ...KeyValue) map[string]any {
	return RequestBody("it", NewSpan(SpanOptions{
		Name: name, Trace: label, Span: label, At: "2023-11-14T22:13:20Z", Attributes: attrs,
	}))
}

// RecentSpan is an OTLP request with one span that ended now, named name, with the attributes.
func RecentSpan(name string, attrs ...KeyValue) map[string]any {
	return RequestBody("it", NewSpan(SpanOptions{
		Name: name, Trace: 1, Span: 1, At: time.Now().Add(-time.Second).UTC().Format(time.RFC3339), Attributes: attrs,
	}))
}

// DefaultTrace is the trace id of the spans WireSpan makes when none is given.
const DefaultTrace = "0af7651916cd43dd8448eb211c80319c"

// WireSpanOptions is a span with explicit ids and the nanosecond texts as they travel. The zero value is the smallest
// valid span: trace DefaultTrace, name "work", kind 1, one second from 1700000000 s. Like a client that leaves out
// what it does not set, WireSpan writes parentSpanId, attributes, events, links and status only when the caller sets them
// (an empty non-nil list is written as an empty list).
type WireSpanOptions struct {
	TraceID, SpanID, ParentSpanID, Name string
	Kind                                int
	// Start and End are the OTLP nanosecond texts.
	Start, End string
	// Status is {code, message}; nil leaves it out.
	Status map[string]any
	// DroppedAttributes is droppedAttributesCount; nil leaves it out.
	DroppedAttributes *int
	Attributes        []KeyValue
	Events, Links     []any
}

// WireSpan makes the OTLP/JSON span of o, with the defaults of WireSpanOptions.
func WireSpan(o WireSpanOptions) OTLPSpan {
	orDefault := func(v, d string) string {
		if v == "" {
			return d
		}
		return v
	}
	kind := o.Kind
	if kind == 0 {
		kind = 1
	}
	span := OTLPSpan{
		"traceId": orDefault(o.TraceID, DefaultTrace), "spanId": o.SpanID, "name": orDefault(o.Name, "work"), "kind": kind,
		"startTimeUnixNano": orDefault(o.Start, "1700000000000000000"),
		"endTimeUnixNano":   orDefault(o.End, "1700000001000000000"),
	}
	if o.ParentSpanID != "" {
		span["parentSpanId"] = o.ParentSpanID
	}
	if o.Attributes != nil {
		span["attributes"] = o.Attributes
	}
	if o.Events != nil {
		span["events"] = o.Events
	}
	if o.Links != nil {
		span["links"] = o.Links
	}
	if o.Status != nil {
		span["status"] = o.Status
	}
	if o.DroppedAttributes != nil {
		span["droppedAttributesCount"] = *o.DroppedAttributes
	}
	return span
}

// orEmpty is items, or an empty list (never null) when there are none.
func orEmpty[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

// ExportOptions is one OTLP/JSON export request: one resource, one scope, the spans.
type ExportOptions struct {
	Resource []KeyValue
	// ResourceDropped is the resource droppedAttributesCount; nil leaves it out.
	ResourceDropped *int
	// Scope defaults to {name: "it"}.
	Scope map[string]any
	Spans []OTLPSpan
}

// ExportRequest makes the request body of o.
func ExportRequest(o ExportOptions) map[string]any {
	resource := map[string]any{"attributes": orEmpty(o.Resource)}
	if o.ResourceDropped != nil {
		resource["droppedAttributesCount"] = *o.ResourceDropped
	}
	scope := o.Scope
	if scope == nil {
		scope = map[string]any{"name": "it"}
	}
	return ExportOf(ResourceSpans(resource, ScopeSpans(scope, o.Spans)))
}

// ExportOf is an OTLP request of these resourceSpans entries.
func ExportOf(resourceSpans ...map[string]any) map[string]any {
	entries := make([]any, len(resourceSpans))
	for i, rs := range resourceSpans {
		entries[i] = rs
	}
	return map[string]any{"resourceSpans": entries}
}

// ResourceSpans is a resourceSpans entry: a resource object and its scopeSpans entries.
func ResourceSpans(resource map[string]any, scopeSpans ...map[string]any) map[string]any {
	entries := make([]any, len(scopeSpans))
	for i, ss := range scopeSpans {
		entries[i] = ss
	}
	return map[string]any{"resource": resource, "scopeSpans": entries}
}

// ScopeSpans is a scopeSpans entry: an instrumentation scope object and its spans.
func ScopeSpans(scope map[string]any, spans []OTLPSpan) map[string]any {
	return map[string]any{"scope": scope, "spans": spans}
}

// ServiceResource is the resource object of a service.name.
func ServiceResource(service string) map[string]any {
	return map[string]any{"attributes": []KeyValue{Attribute("service.name", service)}}
}

// SpansRequest is the export of the spans with the ids, all of DefaultTrace, under service.name service: the request
// the ledger tests write chains with.
func SpansRequest(service string, spanIDs ...string) map[string]any {
	spans := make([]OTLPSpan, len(spanIDs))
	for i, id := range spanIDs {
		spans[i] = WireSpan(WireSpanOptions{SpanID: id})
	}
	return ExportRequest(ExportOptions{Resource: []KeyValue{Attribute("service.name", service)}, Spans: spans})
}

// InputText is a span with an input text: its id and its input.value.
type InputText struct{ SpanID, Text string }

// InputTextRequest is one request with a span named name for each of the texts, each with its input.value, so that the
// environment gets span_text rows. The spans have no resource attribute, are in the scope it and are of DefaultTrace.
func InputTextRequest(name string, texts ...InputText) map[string]any {
	spans := make([]OTLPSpan, len(texts))
	for i, text := range texts {
		spans[i] = WireSpan(WireSpanOptions{SpanID: text.SpanID, Name: name, Attributes: []KeyValue{Attribute("input.value", text.Text)}})
	}
	return ExportRequest(ExportOptions{Spans: spans})
}
