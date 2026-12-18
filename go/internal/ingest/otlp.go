package ingest

import "math/big"

// The decoded and validated model of an ExportTraceServiceRequest. Field names follow the OTLP JSON mapping.
// A member of AnyValue is set when its pointer is not nil, as `!== undefined` reads it in the TypeScript core.

// AnyValue is one OTLP AnyValue: at most one member should be set.
type AnyValue struct {
	String *string
	Bool   *bool
	// Int is the int64 as the producer sent it (any integer: the range is checked when it is used).
	Int    *big.Int
	Double *float64
	Array  *ValueList
	KvList *KeyValueList
	Bytes  *Bytes
}

// Bytes is a bytesValue: base64 text from JSON (checked when used), or the bytes of protobuf.
type Bytes struct {
	// Text is the base64 text (JSON) or the canonical base64 of the bytes (protobuf).
	Text string
	// Chars is the length that counts against the value limit: the text length (JSON) or the base64 length of the bytes.
	Chars int
	// Checked is true when Text is known to be canonical base64 (it came from bytes).
	Checked bool
}

// ValueList is an arrayValue.
type ValueList struct{ Values []*AnyValue }

// KeyValueList is a kvlistValue.
type KeyValueList struct{ Values []KeyValue }

// KeyValue is one attribute; Value is nil when the producer sent none.
type KeyValue struct {
	Key   string
	Value *AnyValue
}

// Event is a span event.
type Event struct {
	TimeUnixNano      string
	Name              string
	Attributes        []KeyValue
	DroppedAttributes uint32
}

// Link is a span link.
type Link struct {
	TraceID           string
	SpanID            string
	TraceState        string
	Attributes        []KeyValue
	DroppedAttributes uint32
	Flags             uint32
}

// Span is one span, ids as received (hex text, any case).
type Span struct {
	TraceID           string
	SpanID            string
	ParentSpanID      string
	TraceState        string
	Flags             uint32
	Name              string
	Kind              float64
	StartTimeUnixNano string
	EndTimeUnixNano   string
	Attributes        []KeyValue
	DroppedAttributes uint32
	Events            []Event
	DroppedEvents     uint32
	Links             []Link
	DroppedLinks      uint32
	StatusMessage     string
	StatusCode        float64
}

// Scope is an instrumentation scope.
type Scope struct {
	Name              string
	Version           string
	Attributes        []KeyValue
	DroppedAttributes uint32
}

// ScopeSpans is the spans of one scope.
type ScopeSpans struct {
	Scope     Scope
	Spans     []Span
	SchemaURL string
}

// Resource is the resource of a batch of spans.
type Resource struct {
	Attributes        []KeyValue
	DroppedAttributes uint32
}

// ResourceSpans is the scopes of one resource.
type ResourceSpans struct {
	Resource   Resource
	ScopeSpans []ScopeSpans
	SchemaURL  string
}

// TraceRequest is a decoded ExportTraceServiceRequest.
type TraceRequest struct{ ResourceSpans []ResourceSpans }
