package main

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strconv"
)

// attrValue is an attribute value: a scalar or a list of strings or numbers.
type attrValue struct {
	kind  valueKind
	text  string
	num   float64
	flag  bool
	items []attrValue
}

type valueKind int

const (
	kindText valueKind = iota
	kindNumber
	kindFlag
	kindList
)

// attrs are the attributes of a span. A key that is not set is left out.
type attrs map[string]attrValue

func text(s string) attrValue     { return attrValue{kind: kindText, text: s} }
func whole(n int) attrValue       { return attrValue{kind: kindNumber, num: float64(n)} }
func decimal(f float64) attrValue { return attrValue{kind: kindNumber, num: f} }
func boolValue(b bool) attrValue  { return attrValue{kind: kindFlag, flag: b} }

func textList(list []string) attrValue {
	items := make([]attrValue, len(list))
	for i, s := range list {
		items[i] = text(s)
	}
	return attrValue{kind: kindList, items: items}
}

func decimalList(list []float64) attrValue {
	items := make([]attrValue, len(list))
	for i, f := range list {
		items[i] = decimal(f)
	}
	return attrValue{kind: kindList, items: items}
}

// plus returns a copy of a with the keys of extra added; extra wins on a clash.
func (a attrs) plus(extra attrs) attrs {
	merged := make(attrs, len(a)+len(extra))
	for k, v := range a {
		merged[k] = v
	}
	for k, v := range extra {
		merged[k] = v
	}
	return merged
}

// isWhole mirrors JavaScript's Number.isInteger.
func isWhole(f float64) bool {
	return f == math.Trunc(f) && !math.IsInf(f, 0)
}

func anyValue(v attrValue) node {
	switch v.kind {
	case kindText:
		return object{{"stringValue", str(v.text)}}
	case kindFlag:
		return object{{"boolValue", boolean(v.flag)}}
	case kindList:
		values := make(array, len(v.items))
		for i, item := range v.items {
			values[i] = anyValue(item)
		}
		return object{{"arrayValue", object{{"values", values}}}}
	default:
		if isWhole(v.num) {
			return object{{"intValue", str(strconv.FormatFloat(v.num, 'f', -1, 64))}}
		}
		return object{{"doubleValue", number(v.num)}}
	}
}

// keyValues is the OTLP key-value list of a, in key order. An empty list is left out.
func keyValues(a attrs) array {
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	list := array{}
	for _, k := range keys {
		v := a[k]
		if v.kind == kindList && len(v.items) == 0 {
			continue
		}
		list = append(list, object{{"key", str(k)}, {"value", anyValue(v)}})
	}
	return list
}

// OTLP span kinds the sample uses.
const (
	kindInternal = 1
	kindServer   = 2
	kindClient   = 3
)

// failure is the exception event of a failed span.
type failure struct {
	typ     string
	message string
}

// span is one span of the sample; times are milliseconds from the start of the fixture.
type span struct {
	service      string
	traceID      string
	spanID       string
	parentSpanID string
	name         string
	kind         int
	startMs      float64
	endMs        float64
	attrs        attrs
	// errMsg is set on a failed span: the status message.
	errMsg string
	// exception is the exception event of a failed span.
	exception *failure
}

// failedWith marks the span as failed with an exception event.
func (s span) failedWith(f failure) span {
	s.errMsg = f.message
	s.exception = &f
	return s
}

// failedWithMessage marks the span as failed with a status message and no event.
func (s span) failedWithMessage(message string) span {
	s.errMsg = message
	return s
}

// nanos writes a time in milliseconds as nanoseconds, the way OTLP/JSON carries it.
func nanos(ms float64) string {
	return strconv.FormatInt(int64(math.Round(ms*1000))*1000, 10)
}

// resourceAttrs are shared by every service of the sample.
var resourceAttrs = attrs{
	"telemetry.sdk.name":     text("opentelemetry"),
	"telemetry.sdk.language": text("python"),
}

func encodeSpan(s span) node {
	status := object{{"code", raw("0")}}
	if s.errMsg != "" {
		status = object{{"code", raw("2")}, {"message", str(s.errMsg)}}
	}
	events := array{}
	if s.exception != nil {
		events = append(events, object{
			{"timeUnixNano", str(nanos(s.endMs))},
			{"name", str("exception")},
			{"attributes", keyValues(attrs{
				"exception.type":    text(s.exception.typ),
				"exception.message": text(s.exception.message),
			})},
		})
	}
	return object{
		{"traceId", str(s.traceID)},
		{"spanId", str(s.spanID)},
		{"parentSpanId", str(s.parentSpanID)},
		{"name", str(s.name)},
		{"kind", raw(strconv.Itoa(s.kind))},
		{"startTimeUnixNano", str(nanos(s.startMs))},
		{"endTimeUnixNano", str(nanos(s.endMs))},
		{"attributes", keyValues(s.attrs)},
		{"status", status},
		{"events", events},
	}
}

// compareSpans orders by start time, then by span id.
func compareSpans(a, b span) int {
	return cmp.Or(cmp.Compare(a.startMs, b.startMs), cmp.Compare(a.spanID, b.spanID))
}

// toRequest groups the spans by service into one ExportTraceServiceRequest (OTLP/JSON).
func toRequest(spans []span, semconvVersion string) node {
	sorted := slices.Clone(spans)
	slices.SortStableFunc(sorted, compareSpans)
	var order []string
	byService := map[string][]span{}
	for _, s := range sorted {
		if _, seen := byService[s.service]; !seen {
			order = append(order, s.service)
		}
		byService[s.service] = append(byService[s.service], s)
	}
	resources := make(array, 0, len(order))
	for _, service := range order {
		resources = append(resources, resourceSpans(service, byService[service], semconvVersion))
	}
	return object{{"resourceSpans", resources}}
}

func resourceSpans(service string, list []span, semconvVersion string) node {
	encoded := make(array, len(list))
	for i, s := range list {
		encoded[i] = encodeSpan(s)
	}
	resource := resourceAttrs.plus(attrs{
		"service.name":            text(service),
		"ctxflow.semconv.version": text(semconvVersion),
	})
	return object{
		{"resource", object{{"attributes", keyValues(resource)}}},
		{"scopeSpans", array{object{
			{"scope", object{{"name", str("ctxflow-otel")}}},
			{"spans", encoded},
		}}},
	}
}
