package ingest

import (
	"encoding/hex"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The request schema: a decoded request tree (JSON or protobuf, with the field names of the JSON mapping) becomes
// the typed model, or the first problem is reported with its path. It follows server/ingest/otlp-schema.ts, which
// reads a tree as the JSON mapping says: unknown fields are dropped, absent fields take their default, ids are hex
// text (JSON) or bytes (protobuf), 64-bit integers are decimal text or numbers.
//
// The tree holds nil, bool, string, []byte, float64, []any and map[string]any.

// issue is the first problem of a tree: where, and what.
type issue struct {
	path []string
	msg  string
}

func (i *issue) under(segment string) *issue {
	i.path = append([]string{segment}, i.path...)
	return i
}

func bad(msg string) *issue { return &issue{msg: msg} }

// schemaMessage is the message of a request that fails the schema, as the TypeScript core writes it.
func (i *issue) schemaMessage() string {
	return "invalid ExportTraceServiceRequest at " + strings.Join(i.path, ".")
}

// object is a tree node that must be an object: fields are read with get.
type object map[string]any

func asObject(v any) (object, *issue) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, bad("expected object")
	}
	return m, nil
}

// field reads a member that may be absent; present reports whether it was there (and not undefined).
func (o object) field(name string) (any, bool) {
	v, ok := o[name]
	return v, ok
}

// maxSafeInteger is Number.MAX_SAFE_INTEGER: zod's int() accepts no integer beyond it.
const maxSafeInteger = 1<<53 - 1

// isInteger is Number.isSafeInteger.
func isInteger(f float64) bool { return math.Abs(f) <= maxSafeInteger && f == math.Trunc(f) }

const maxUint32 = 0xffffffff

// uint32Field reads an optional uint32 member (default 0).
func (o object) uint32Field(name string) (uint32, *issue) {
	v, ok := o.field(name)
	if !ok {
		return 0, nil
	}
	f, isNum := v.(float64)
	if !isNum || !isInteger(f) || f < 0 || f > maxUint32 {
		return 0, bad("expected uint32").under(name)
	}
	return uint32(f), nil
}

// numberField reads an optional integer member of any size (default 0).
func (o object) intField(name string) (float64, *issue) {
	v, ok := o.field(name)
	if !ok {
		return 0, nil
	}
	f, isNum := v.(float64)
	if !isNum || !isInteger(f) {
		return 0, bad("expected int").under(name)
	}
	return f, nil
}

func (o object) stringField(name string) (string, *issue) {
	v, ok := o.field(name)
	if !ok {
		return "", nil
	}
	s, isStr := v.(string)
	if !isStr {
		return "", bad("expected string").under(name)
	}
	return s, nil
}

var decimalRe = regexp.MustCompile(`^\d+$`)

var maxUnixNano = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))

// unixNanoField reads an optional fixed64: decimal text or a non-negative integer number, in 0..2^64-1 (default "0").
func (o object) unixNanoField(name string) (string, *issue) {
	v, ok := o.field(name)
	if !ok {
		return "0", nil
	}
	var text string
	switch t := v.(type) {
	case string:
		if !decimalRe.MatchString(t) {
			return "", bad("invalid input").under(name)
		}
		text = t
	case float64:
		if !isInteger(t) || t < 0 {
			return "", bad("invalid input").under(name)
		}
		text = numberText(t)
	default:
		return "", bad("invalid input").under(name)
	}
	n, isInt := new(big.Int).SetString(text, 10)
	if !isInt || n.Cmp(maxUnixNano) > 0 {
		return "", bad("timestamp out of range").under(name)
	}
	return text, nil
}

// numberText is String(number) of JavaScript.
func numberText(f float64) string {
	text, err := ledger.CanonicalJSON(f)
	if err != nil {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return text
}

// hexIDField reads an optional id of n bytes: hex text (case kept) or n bytes (or none) as hex.
func (o object) hexIDField(name string, n int) (string, *issue) {
	v, ok := o.field(name)
	if !ok {
		return "", nil
	}
	switch t := v.(type) {
	case string:
		if len(t) != 0 && len(t) != 2*n {
			return "", bad("invalid input").under(name)
		}
		for i := range len(t) {
			if !isHex(t[i]) {
				return "", bad("invalid input").under(name)
			}
		}
		return t, nil
	case []byte:
		if len(t) != 0 && len(t) != n {
			return "", bad("invalid input").under(name)
		}
		return hex.EncodeToString(t), nil
	}
	return "", bad("invalid input").under(name)
}

// listField reads an optional list member: each item is parsed by item, stopping at the first problem.
func listField[T any](o object, name string, item func(any) (T, *issue)) ([]T, *issue) {
	v, ok := o.field(name)
	if !ok {
		return nil, nil
	}
	items, isList := v.([]any)
	if !isList {
		return nil, bad("expected array").under(name)
	}
	out := make([]T, 0, len(items))
	for i, raw := range items {
		parsed, iss := item(raw)
		if iss != nil {
			return nil, iss.under(strconv.Itoa(i)).under(name)
		}
		out = append(out, parsed)
	}
	return out, nil
}

// objectField reads an optional object member; absent is an empty object (the defaults).
func objectField(o object, name string) (object, *issue) {
	v, ok := o.field(name)
	if !ok {
		return object{}, nil
	}
	child, iss := asObject(v)
	if iss != nil {
		return nil, iss.under(name)
	}
	return child, nil
}

// parseTraceRequest turns a decoded tree into the typed request, or reports the first issue.
func parseTraceRequest(raw any) (*TraceRequest, *issue) {
	root, iss := asObject(raw)
	if iss != nil {
		return nil, iss
	}
	rs, iss := listField(root, "resourceSpans", resourceSpansOf)
	if iss != nil {
		return nil, iss
	}
	return &TraceRequest{ResourceSpans: rs}, nil
}

func resourceSpansOf(raw any) (ResourceSpans, *issue) {
	o, iss := asObject(raw)
	if iss != nil {
		return ResourceSpans{}, iss
	}
	var out ResourceSpans
	res, iss := objectField(o, "resource")
	if iss != nil {
		return out, iss
	}
	if out.Resource.Attributes, iss = attributesField(res, "attributes"); iss != nil {
		return out, iss.under("resource")
	}
	if out.Resource.DroppedAttributes, iss = res.uint32Field("droppedAttributesCount"); iss != nil {
		return out, iss.under("resource")
	}
	if out.ScopeSpans, iss = listField(o, "scopeSpans", scopeSpansOf); iss != nil {
		return out, iss
	}
	out.SchemaURL, iss = o.stringField("schemaUrl")
	return out, iss
}

func scopeSpansOf(raw any) (ScopeSpans, *issue) {
	o, iss := asObject(raw)
	if iss != nil {
		return ScopeSpans{}, iss
	}
	var out ScopeSpans
	scope, iss := objectField(o, "scope")
	if iss != nil {
		return out, iss
	}
	if out.Scope, iss = scopeOf(scope); iss != nil {
		return out, iss.under("scope")
	}
	if out.Spans, iss = listField(o, "spans", spanOf); iss != nil {
		return out, iss
	}
	out.SchemaURL, iss = o.stringField("schemaUrl")
	return out, iss
}

func scopeOf(o object) (Scope, *issue) {
	var out Scope
	var iss *issue
	if out.Name, iss = o.stringField("name"); iss != nil {
		return out, iss
	}
	if out.Version, iss = o.stringField("version"); iss != nil {
		return out, iss
	}
	if out.Attributes, iss = attributesField(o, "attributes"); iss != nil {
		return out, iss
	}
	out.DroppedAttributes, iss = o.uint32Field("droppedAttributesCount")
	return out, iss
}

func attributesField(o object, name string) ([]KeyValue, *issue) {
	return listField(o, name, keyValueOf)
}

func spanOf(raw any) (Span, *issue) {
	o, iss := asObject(raw)
	if iss != nil {
		return Span{}, iss
	}
	var s Span
	steps := []func() *issue{
		func() (i *issue) { s.TraceID, i = o.hexIDField("traceId", 16); return },
		func() (i *issue) { s.SpanID, i = o.hexIDField("spanId", 8); return },
		func() (i *issue) { s.ParentSpanID, i = o.hexIDField("parentSpanId", 8); return },
		func() (i *issue) { s.TraceState, i = o.stringField("traceState"); return },
		func() (i *issue) { s.Flags, i = o.uint32Field("flags"); return },
		func() (i *issue) { s.Name, i = o.stringField("name"); return },
		func() (i *issue) { s.Kind, i = o.intField("kind"); return },
		func() (i *issue) { s.StartTimeUnixNano, i = o.unixNanoField("startTimeUnixNano"); return },
		func() (i *issue) { s.EndTimeUnixNano, i = o.unixNanoField("endTimeUnixNano"); return },
		func() (i *issue) { s.Attributes, i = attributesField(o, "attributes"); return },
		func() (i *issue) { s.DroppedAttributes, i = o.uint32Field("droppedAttributesCount"); return },
		func() (i *issue) { s.Events, i = listField(o, "events", eventOf); return },
		func() (i *issue) { s.DroppedEvents, i = o.uint32Field("droppedEventsCount"); return },
		func() (i *issue) { s.Links, i = listField(o, "links", linkOf); return },
		func() (i *issue) { s.DroppedLinks, i = o.uint32Field("droppedLinksCount"); return },
		func() (i *issue) { return statusOf(o, &s) },
	}
	for _, step := range steps {
		if iss := step(); iss != nil {
			return s, iss
		}
	}
	return s, nil
}

func statusOf(o object, s *Span) *issue {
	status, iss := objectField(o, "status")
	if iss != nil {
		return iss
	}
	if s.StatusMessage, iss = status.stringField("message"); iss != nil {
		return iss.under("status")
	}
	if s.StatusCode, iss = status.intField("code"); iss != nil {
		return iss.under("status")
	}
	return nil
}

func eventOf(raw any) (Event, *issue) {
	o, iss := asObject(raw)
	if iss != nil {
		return Event{}, iss
	}
	var e Event
	if e.TimeUnixNano, iss = o.unixNanoField("timeUnixNano"); iss != nil {
		return e, iss
	}
	if e.Name, iss = o.stringField("name"); iss != nil {
		return e, iss
	}
	if e.Attributes, iss = attributesField(o, "attributes"); iss != nil {
		return e, iss
	}
	e.DroppedAttributes, iss = o.uint32Field("droppedAttributesCount")
	return e, iss
}

func linkOf(raw any) (Link, *issue) {
	o, iss := asObject(raw)
	if iss != nil {
		return Link{}, iss
	}
	var l Link
	if l.TraceID, iss = o.hexIDField("traceId", 16); iss != nil {
		return l, iss
	}
	if l.SpanID, iss = o.hexIDField("spanId", 8); iss != nil {
		return l, iss
	}
	if l.TraceState, iss = o.stringField("traceState"); iss != nil {
		return l, iss
	}
	if l.Attributes, iss = attributesField(o, "attributes"); iss != nil {
		return l, iss
	}
	if l.DroppedAttributes, iss = o.uint32Field("droppedAttributesCount"); iss != nil {
		return l, iss
	}
	l.Flags, iss = o.uint32Field("flags")
	return l, iss
}

func keyValueOf(raw any) (KeyValue, *issue) {
	o, iss := asObject(raw)
	if iss != nil {
		return KeyValue{}, iss
	}
	key, isStr := o["key"].(string)
	if !isStr {
		return KeyValue{}, bad("expected string").under("key")
	}
	kv := KeyValue{Key: key}
	if v, ok := o.field("value"); ok {
		value, iss := anyValueOf(v)
		if iss != nil {
			return kv, iss.under("value")
		}
		kv.Value = value
	}
	return kv, nil
}

var intTextRe = regexp.MustCompile(`^-?\d+$`)

func anyValueOf(raw any) (*AnyValue, *issue) {
	o, iss := asObject(raw)
	if iss != nil {
		return nil, iss
	}
	v := &AnyValue{}
	steps := []func() *issue{
		func() *issue { return setString(o, "stringValue", &v.String) },
		func() *issue { return setBool(o, "boolValue", &v.Bool) },
		func() *issue { return setInt(o, "intValue", &v.Int) },
		func() *issue { return setDouble(o, "doubleValue", &v.Double) },
		func() *issue { return setArray(o, &v.Array) },
		func() *issue { return setKvList(o, &v.KvList) },
		func() *issue { return setBytes(o, "bytesValue", &v.Bytes) },
	}
	for _, step := range steps {
		if iss := step(); iss != nil {
			return nil, iss
		}
	}
	return v, nil
}

func setString(o object, name string, dst **string) *issue {
	raw, ok := o.field(name)
	if !ok {
		return nil
	}
	s, isStr := raw.(string)
	if !isStr {
		return bad("expected string").under(name)
	}
	*dst = &s
	return nil
}

func setBool(o object, name string, dst **bool) *issue {
	raw, ok := o.field(name)
	if !ok {
		return nil
	}
	b, isBool := raw.(bool)
	if !isBool {
		return bad("expected boolean").under(name)
	}
	*dst = &b
	return nil
}

func setInt(o object, name string, dst **big.Int) *issue {
	raw, ok := o.field(name)
	if !ok {
		return nil
	}
	switch t := raw.(type) {
	case string:
		n, isInt := new(big.Int).SetString(t, 10)
		if !intTextRe.MatchString(t) || !isInt {
			return bad("invalid input").under(name)
		}
		*dst = n
		return nil
	case float64:
		if isInteger(t) {
			n, _ := new(big.Float).SetFloat64(t).Int(nil)
			*dst = n
			return nil
		}
	}
	return bad("invalid input").under(name)
}

func setDouble(o object, name string, dst **float64) *issue {
	raw, ok := o.field(name)
	if !ok {
		return nil
	}
	f, isNum := raw.(float64)
	if !isNum || math.IsInf(f, 0) || math.IsNaN(f) {
		return bad("expected number").under(name)
	}
	*dst = &f
	return nil
}

func setArray(o object, dst **ValueList) *issue {
	raw, ok := o.field("arrayValue")
	if !ok {
		return nil
	}
	inner, iss := asObject(raw)
	if iss != nil {
		return iss.under("arrayValue")
	}
	values, iss := listField(inner, "values", anyValueOf)
	if iss != nil {
		return iss.under("arrayValue")
	}
	*dst = &ValueList{Values: values}
	return nil
}

func setKvList(o object, dst **KeyValueList) *issue {
	raw, ok := o.field("kvlistValue")
	if !ok {
		return nil
	}
	inner, iss := asObject(raw)
	if iss != nil {
		return iss.under("kvlistValue")
	}
	values, iss := listField(inner, "values", keyValueOf)
	if iss != nil {
		return iss.under("kvlistValue")
	}
	*dst = &KeyValueList{Values: values}
	return nil
}

func setBytes(o object, name string, dst **Bytes) *issue {
	raw, ok := o.field(name)
	if !ok {
		return nil
	}
	switch t := raw.(type) {
	case string:
		*dst = &Bytes{Text: t, Chars: wire.UTF16Len(t)}
		return nil
	case []byte:
		text := base64Std(t)
		*dst = &Bytes{Text: text, Chars: len(text), Checked: true}
		return nil
	}
	return bad("invalid input").under(name)
}
