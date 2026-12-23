package projection

import (
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"
)

// anyValue is an OTLP AnyValue as the ledger keeps it: an int is a decimal string, a double a number.
type anyValue struct {
	String *string     `json:"stringValue,omitempty"`
	Bool   *bool       `json:"boolValue,omitempty"`
	Int    *string     `json:"intValue,omitempty"`
	Double *float64    `json:"doubleValue,omitempty"`
	Array  *arrayValue `json:"arrayValue,omitempty"`
	Kvlist *kvlist     `json:"kvlistValue,omitempty"`
	Bytes  *string     `json:"bytesValue,omitempty"`
}

type arrayValue struct {
	Values []anyValue `json:"values"`
}

type kvlist struct {
	Values []keyValue `json:"values"`
}

type keyValue struct {
	Key   string   `json:"key"`
	Value anyValue `json:"value"`
}

func stringValue(s string) *anyValue { return &anyValue{String: &s} }

func intValue(n int64) *anyValue {
	s := strconv.FormatInt(n, 10)
	return &anyValue{Int: &s}
}

// spanPayload is the payload of a `span` event of the ledger.
type spanPayload struct {
	TraceID           string     `json:"traceId"`
	SpanID            string     `json:"spanId"`
	ParentSpanID      string     `json:"parentSpanId"`
	Name              string     `json:"name"`
	Kind              int        `json:"kind"`
	StartTimeUnixNano string     `json:"startTimeUnixNano"`
	EndTimeUnixNano   string     `json:"endTimeUnixNano"`
	Attributes        []keyValue `json:"attributes"`
	// DroppedAttributes is how many attributes the client and the ingestion left out.
	DroppedAttributes float64     `json:"droppedAttributesCount"`
	Links             []linkEvent `json:"links"`
	Events            []spanEvent `json:"events"`
	Status            struct {
		Code int `json:"code"`
	} `json:"status"`
}

type linkEvent struct {
	TraceID    string     `json:"traceId"`
	SpanID     string     `json:"spanId"`
	TraceState string     `json:"traceState"`
	Attributes []keyValue `json:"attributes"`
}

type spanEvent struct {
	TimeUnixNano string     `json:"timeUnixNano"`
	Name         string     `json:"name"`
	Attributes   []keyValue `json:"attributes"`
}

// eventPayload is the payload of a `span` event: the span and the content hashes of its resource and scope.
type eventPayload struct {
	ResourceHash string      `json:"resource_hash"`
	ScopeHash    string      `json:"scope_hash"`
	Span         spanPayload `json:"span"`
}

// resourcePayload is the payload of a `resource` event.
type resourcePayload struct {
	Attributes []keyValue `json:"attributes"`
}

// scopePayload is the payload of a `scope` event.
type scopePayload struct {
	Name       string     `json:"name"`
	Version    string     `json:"version"`
	Attributes []keyValue `json:"attributes"`
}

// Attributes is a typed reader of an attribute list: the first occurrence of a key wins.
type Attributes struct {
	keys   []string
	values map[string]*anyValue
}

// newAttributes reads a list.
func newAttributes(list []keyValue) *Attributes {
	a := &Attributes{values: make(map[string]*anyValue, len(list))}
	for i := range list {
		if _, ok := a.values[list[i].Key]; !ok {
			a.keys = append(a.keys, list[i].Key)
			a.values[list[i].Key] = &list[i].Value
		}
	}
	return a
}

func (a *Attributes) has(key string) bool {
	_, ok := a.values[key]
	return ok
}

// raw is the value of a key as it arrived; nil when the key is absent.
func (a *Attributes) raw(key string) *anyValue { return a.values[key] }

// with is a copy with extra set: a key the copy already has takes the value of extra. keys is the order to add new
// keys in.
func (a *Attributes) with(keys []string, extra map[string]*anyValue) *Attributes {
	c := &Attributes{keys: append([]string(nil), a.keys...), values: make(map[string]*anyValue, len(a.values)+len(extra))}
	maps.Copy(c.values, a.values)
	for _, k := range keys {
		if _, ok := c.values[k]; !ok {
			c.keys = append(c.keys, k)
		}
		c.values[k] = extra[k]
	}
	return c
}

// str is the string value of a key; ok is false when the key is absent or not a string.
func (a *Attributes) str(key string) (string, bool) {
	if v := a.values[key]; v != nil && v.String != nil {
		return *v.String, true
	}
	return "", false
}

// boolean is the bool value of a key; false when it is absent.
func (a *Attributes) boolean(key string) bool {
	if v := a.values[key]; v != nil && v.Bool != nil {
		return *v.Bool
	}
	return false
}

// number is an int or a double as a number; an int outside the safe range is absent.
func (a *Attributes) number(key string) (float64, bool) {
	v := a.values[key]
	if v == nil {
		return 0, false
	}
	if v.Double != nil {
		return *v.Double, true
	}
	if v.Int == nil {
		return 0, false
	}
	n := jsNumber(*v.Int)
	if !isSafeInteger(n) {
		return 0, false
	}
	return n, true
}

// json is the AnyValue of a key as plain JSON: a string, a bool, a number (a double), a list, a map or nil (null). An
// int is its decimal text. ok is false when the key is absent.
func (a *Attributes) json(key string) (any, bool) {
	v := a.values[key]
	if v == nil {
		return nil, false
	}
	return anyValueJSON(v), true
}

func anyValueJSON(v *anyValue) any {
	switch {
	case v.String != nil:
		return *v.String
	case v.Bool != nil:
		return *v.Bool
	case v.Int != nil:
		return *v.Int
	case v.Double != nil:
		return *v.Double
	case v.Array != nil:
		list := make([]any, len(v.Array.Values))
		for i := range v.Array.Values {
			list[i] = anyValueJSON(&v.Array.Values[i])
		}
		return list
	case v.Kvlist != nil:
		m := make(map[string]any, len(v.Kvlist.Values))
		for i := range v.Kvlist.Values {
			m[v.Kvlist.Values[i].Key] = anyValueJSON(&v.Kvlist.Values[i].Value)
		}
		return m
	case v.Bytes != nil:
		return *v.Bytes
	}
	return nil
}

// jsNumber is Number(text): the number a decimal text stands for, NaN when it is not one.
func jsNumber(text string) float64 {
	if text == "" {
		return 0
	}
	if strings.Trim(text, "0123456789+-.eE") != "" {
		return math.NaN()
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil && !math.IsInf(f, 0) {
		return math.NaN()
	}
	return f
}

// isSafeInteger is Number.isSafeInteger.
func isSafeInteger(f float64) bool {
	return f == math.Trunc(f) && math.Abs(f) <= jsnum.MaxSafeInteger
}
