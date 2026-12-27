package projection

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsonx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The compatibility step of the projection: a span in its own words (OTel GenAI, OpenInference, OpenLLMetry,
// Langfuse, Vercel AI, MLflow, LiveKit, Google ADK, pydantic-ai, AgentCore, OTel core) becomes a span in ours
// (`ctxflow.*`). Pure and per span: no other span, no state, no arrival order. For one `ctxflow.*` attribute of one span, in order: ours always wins (when the span carries the attribute
// with a value no row runs), then the dialect order, then the row order inside a dialect; the first row that gives a
// value wins.

// canonical is a span in the `ctxflow.*` namespace, and which dialect gave each attribute that a row added.
type canonical struct {
	attributes *Attributes
	// sources maps a `ctxflow.*` key to the name of the dialect whose row gave it; keys the span carried are absent.
	sources map[string]string
	// listed holds the `ctxflow.*` keys whose value was put together from one attribute per member.
	listed map[string]bool
}

// hasValue is a value that says something: not an empty text, not a value with no member.
func hasValue(v *anyValue) bool {
	if v == nil {
		return false
	}
	if v.String != nil {
		return *v.String != ""
	}
	return v.Bool != nil || v.Int != nil || v.Double != nil || v.Array != nil || v.Kvlist != nil
}

// textOf is the non-empty string member of a value.
func textOf(v *anyValue) (string, bool) {
	if v == nil || v.String == nil || *v.String == "" {
		return "", false
	}
	return *v.String, true
}

// conditionText is the text a condition compares: a non-empty string, or a bool as `true` or `false`.
func conditionText(v *anyValue) (string, bool) {
	if v != nil && v.Bool != nil {
		return strconv.FormatBool(*v.Bool), true
	}
	return textOf(v)
}

// holds is true when the condition holds on the attributes of the span.
func holds(c semconv.Condition, attributes *Attributes) bool {
	value, ok := conditionText(attributes.raw(c.Key))
	switch {
	case c.Equals != nil:
		return ok && value == *c.Equals
	case c.Prefix != nil:
		return ok && strings.HasPrefix(value, *c.Prefix)
	case c.Present:
		return hasValue(attributes.raw(c.Key))
	}
	return !hasValue(attributes.raw(c.Key))
}

// scalarText is the text of a text or integer value.
func scalarText(v *anyValue) (string, bool) {
	if v.Int != nil {
		return *v.Int, true
	}
	return textOf(v)
}

// intOf is a number or a text of digits as a safe non-negative integer.
func intOf(v *anyValue) (int64, bool) {
	switch {
	case v.Int != nil:
		return tokenCount(jsNumber(*v.Int), true)
	case v.Double != nil:
		return tokenCount(*v.Double, true)
	}
	digits, ok := textOf(v)
	if !ok || !digitsRe.MatchString(digits) {
		return 0, false
	}
	return tokenCount(jsNumber(digits), true)
}

// objectText is the text of a value that holds a JSON object: its own text, or a key-value list as JSON.
func objectText(v *anyValue) (string, bool) {
	if v.String != nil {
		return textOf(v)
	}
	if v.Kvlist == nil {
		return "", false
	}
	type member struct {
		key   string
		value any
	}
	var members []member
	at := map[string]int{}
	for _, kv := range v.Kvlist.Values {
		var scalar any
		switch m := kv.Value; {
		case m.String != nil:
			scalar = *m.String
		case m.Bool != nil:
			scalar = *m.Bool
		case m.Double != nil:
			scalar = *m.Double
		case m.Int != nil:
			scalar = jsNumber(*m.Int)
		default:
			continue
		}
		if i, ok := at[kv.Key]; ok {
			members[i].value = scalar
			continue
		}
		at[kv.Key] = len(members)
		members = append(members, member{kv.Key, scalar})
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			b.WriteByte(',')
		}
		jsonx.WriteQuoted(&b, m.key)
		b.WriteByte(':')
		b.WriteString(jsonScalar(m.value))
	}
	b.WriteByte('}')
	return b.String(), true
}

// jsonScalar is JSON.stringify of a string, a bool or a number.
func jsonScalar(v any) string {
	switch s := v.(type) {
	case string:
		var b strings.Builder
		jsonx.WriteQuoted(&b, s)
		return b.String()
	case bool:
		return strconv.FormatBool(s)
	case float64:
		if math.IsNaN(s) || math.IsInf(s, 0) {
			return "null"
		}
		return jsNumberString(s)
	}
	return "null"
}

// jsNumberString is String(n) for a finite number: the shortest digits that read back as n, in decimal notation
// between 1e-6 and 1e21 and in exponent notation outside it.
func jsNumberString(f float64) string {
	if f == 0 {
		return "0"
	}
	text := strconv.FormatFloat(math.Abs(f), 'e', -1, 64)
	mantissa, exponent, _ := strings.Cut(text, "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	e, _ := strconv.Atoi(exponent)
	n := e + 1 // the decimal point sits after n digits
	var out string
	switch {
	case len(digits) <= n && n <= 21:
		out = digits + strings.Repeat("0", n-len(digits))
	case 0 < n && n <= 21:
		out = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		out = "0." + strings.Repeat("0", -n) + digits
	default:
		sign := "+"
		if n-1 < 0 {
			sign = "-"
		}
		abs := n - 1
		if abs < 0 {
			abs = -abs
		}
		out = digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		out += "e" + sign + strconv.Itoa(abs)
	}
	if f < 0 {
		return "-" + out
	}
	return out
}

// jsonInt is an integer member of the JSON object a text holds.
func jsonInt(v *anyValue, field string) (int64, bool) {
	raw, ok := textOf(v)
	if !ok {
		return 0, false
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return 0, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return 0, false
	}
	object, ok := parsed.(map[string]any)
	if !ok {
		return 0, false
	}
	number, ok := object[field].(json.Number)
	if !ok {
		return 0, false
	}
	return tokenCount(jsNumber(number.String()), true)
}

// transformed is the value after a transform; nil when the value does not fit (the row gives nothing).
func transformed(value *anyValue, t *semconv.Transform, attributes *Attributes) *anyValue {
	if t == nil || t.Kind == "copy" {
		if hasValue(value) {
			return value
		}
		return nil
	}
	switch t.Kind {
	case "const":
		return stringValue(t.Value)
	case "join":
		left, ok := scalarText(value)
		other := attributes.raw(t.With)
		if !ok || other == nil {
			return nil
		}
		right, ok := scalarText(other)
		if !ok {
			return nil
		}
		return stringValue(left + t.Separator + right)
	case "to_int":
		return intResult(intOf(value))
	case "json_int":
		return intResult(jsonInt(value, t.Field))
	case "json_text":
		return stringResult(objectText(value))
	case "unquote":
		return unquoted(value)
	case "strip_prefix":
		found, ok := textOf(value)
		if !ok || !strings.HasPrefix(found, t.Prefix) {
			return nil
		}
		return stringResult(nonEmpty(found[len(t.Prefix):], true))
	case "enum":
		found, ok := textOf(value)
		if !ok {
			return nil
		}
		return stringResult(enumOf(found, t.Values))
	}
	return nil
}

// unquoted is the scalar that a string holding a JSON string, number or bool literal says, as text; any other value is
// given unchanged (as copy).
func unquoted(value *anyValue) *anyValue {
	if !hasValue(value) {
		return nil
	}
	if value.String == nil {
		return value
	}
	dec := json.NewDecoder(strings.NewReader(*value.String))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return value
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return value
	}
	switch s := parsed.(type) {
	case string:
		return stringValue(s)
	case bool:
		return stringValue(strconv.FormatBool(s))
	case json.Number:
		if f := jsNumber(s.String()); !math.IsNaN(f) && !math.IsInf(f, 0) {
			return stringValue(jsNumberString(f))
		}
	}
	return value
}

// enumOf is the text of an enum row for found: an exact key, else the first key that ends with `*` and prefixes it.
func enumOf(found string, values [][2]string) (string, bool) {
	for _, kv := range values {
		if kv[0] == found {
			return kv[1], true
		}
	}
	for _, kv := range values {
		if prefix, ok := strings.CutSuffix(kv[0], "*"); ok && strings.HasPrefix(found, prefix) {
			return kv[1], true
		}
	}
	return "", false
}

func stringResult(s string, ok bool) *anyValue {
	if !ok {
		return nil
	}
	return stringValue(s)
}

func intResult(n int64, ok bool) *anyValue {
	if !ok {
		return nil
	}
	return intValue(n)
}

// listSource are the source keys of a list row (`a.{i}.b`) in a span, by position: docIndex bounds the position.
func listSource(source string, attributes *Attributes) map[int]*anyValue {
	parts := strings.Split(source, "{i}")
	head, tail := parts[0], ""
	if len(parts) > 1 {
		tail = parts[1]
	}
	found := map[int]*anyValue{}
	for _, key := range attributes.keys {
		if !strings.HasPrefix(key, head) || !strings.HasSuffix(key, tail) || len(key) < len(head)+len(tail) {
			continue
		}
		if at, ok := docIndex(key[len(head) : len(key)-len(tail)]); ok {
			found[at] = attributes.raw(key)
		}
	}
	return found
}

// listValue is the list a row gives: position i holds the transformed value of the key at i; the gaps are empty.
func listValue(row semconv.CompatRow, attributes *Attributes) *anyValue {
	found := listSource(row.Source, attributes)
	if len(found) == 0 {
		return nil
	}
	items := map[int]*anyValue{}
	length := 0
	textual := false
	for at, value := range found {
		out := transformed(value, row.Transform, attributes)
		if out == nil {
			continue
		}
		items[at] = out
		length = max(length, at+1)
		textual = textual || out.String != nil
	}
	if len(items) == 0 {
		return nil
	}
	values := make([]anyValue, length)
	for i := range values {
		switch item, ok := items[i]; {
		case ok:
			values[i] = *item
		case textual:
			values[i] = *stringValue("")
		}
	}
	return &anyValue{Array: &arrayValue{Values: values}}
}

// apply is what one row gives for the span, or nil.
func apply(row semconv.CompatRow, attributes, resource *Attributes, scopeName, spanName string) *anyValue {
	for _, c := range row.When {
		if !holds(c, attributes) {
			return nil
		}
	}
	switch row.From {
	case "scope":
		return transformed(stringValue(scopeName), row.Transform, attributes)
	case "name":
		return transformed(stringValue(spanName), row.Transform, attributes)
	}
	if strings.Contains(row.Source, "{i}") {
		return listValue(row, attributes)
	}
	source := attributes
	if row.From == "resource" {
		source = resource
	}
	value := source.raw(row.Source)
	if value == nil {
		return nil
	}
	return transformed(value, row.Transform, attributes)
}

// toCanonical is the span in the `ctxflow.*` namespace: its own attributes, plus each `ctxflow.*` attribute that a
// row of the compatibility table gives and the span does not carry. scopeName is the name of the instrumentation
// scope.
func toCanonical(attributes, resource *Attributes, scopeName, spanName string) canonical {
	return canonicalOf(semconv.CompatTargets(), attributes, resource, scopeName, spanName)
}

// IsModelCall reports whether the projection will read a span as a call of a model. attributes are those the ledger
// keeps of it, in the form of its payload.
func IsModelCall(attributes any, scopeName, spanName string) (bool, error) {
	encoded, err := json.Marshal(attributes)
	if err != nil {
		return false, fmt.Errorf("span attributes: %w", err)
	}
	var list []keyValue
	if err := json.Unmarshal(encoded, &list); err != nil {
		return false, fmt.Errorf("span attributes: %w", err)
	}
	targets := slices.DeleteFunc(slices.Clone(semconv.CompatTargets()), func(t semconv.CompatTarget) bool { return t.Target != semconv.LlmOperation })
	c := canonicalOf(targets, newAttributes(list), newAttributes(nil), scopeName, spanName)
	return llmOperationOf(c.attributes) != nil, nil
}

// canonicalOf is toCanonical for the rows of these targets alone.
func canonicalOf(targets []semconv.CompatTarget, attributes, resource *Attributes, scopeName, spanName string) canonical {
	added := map[string]*anyValue{}
	var order []string
	sources, listed := map[string]string{}, map[string]bool{}
	for _, group := range targets {
		if hasValue(attributes.raw(group.Target)) {
			continue
		}
		for _, row := range group.Rows {
			value := apply(row, attributes, resource, scopeName, spanName)
			if value == nil {
				continue
			}
			added[group.Target] = value
			order = append(order, group.Target)
			sources[group.Target] = row.Dialect
			listed[group.Target] = strings.Contains(row.Source, "{i}")
			break
		}
	}
	if len(added) == 0 {
		return canonical{attributes: attributes, sources: sources, listed: listed}
	}
	return canonical{attributes: attributes.with(order, added), sources: sources, listed: listed}
}
