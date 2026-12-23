package ingest

import (
	"math/big"
	"regexp"
	"strings"
	"unicode"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// Structural checks of OTLP attributes (keys, nesting, counts, storable values) and the content split: content
// attributes are taken off the span (splitContent) to be stored apart or dropped; in a resource or scope the core
// rejects them (assertNoContent). Pure functions.

var base64Re = regexp.MustCompile(`^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$`)

var (
	int64Min   = new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 63))
	int64Max   = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 63), big.NewInt(1))
	maxSafeInt = big.NewInt(jsnum.MaxSafeInteger)
)

// show caps what an error message repeats of an attacker-chosen key.
func show(key string) string {
	if wire.UTF16Len(key) > 120 {
		return wire.UTF16Prefix(key, 120) + "..."
	}
	return key
}

func filterKeyAllowed(key string) bool { return semconv.FilterAllowedKey(key) }

// normalizeKey is the NFKC-normalized, lower-cased key, the form the content patterns are tested on.
func normalizeKey(key string) string { return semconv.NormalizeKey(key) }

// kindOf is the content kind of an attribute: every suffix of its key path is tested, so a wrapper key cannot hide
// `input.value`. drop wins over filter. A compat identifier, by its exact top-level key as sent, is not content, but only in the span's own attribute
// list (raw is nil elsewhere: resource, scope, events and links): the lookup of the end user reads only that list, so
// an exempt id anywhere else would be sealed with no way to erase it.
func kindOf(normalized, raw []string) semconv.Kind {
	if semconv.IsContentException(raw) {
		return semconv.None
	}
	kind := semconv.None
	for i := range normalized {
		switch semconv.ContentKindFrom(normalized, i) {
		case semconv.Drop:
			return semconv.Drop
		case semconv.Filter:
			kind = semconv.Filter
		case semconv.None:
		}
	}
	return kind
}

// assertPlainKey refuses a key that is not plain ASCII (no format characters, no look-alike letters).
func assertPlainKey(key string) error {
	for _, r := range key {
		if r > unicode.MaxASCII || unicode.Is(unicode.Cf, r) {
			return reject("attribute key " + show(jsQuote(key)) + " must be plain ASCII without format characters")
		}
	}
	return nil
}

// filterMembers is the JSON object a string value holds, in the order of Object.entries; false when it holds none.
func filterMembers(value *AnyValue) (keys []string, members map[string]any, ok bool) {
	if value == nil || value.String == nil {
		return nil, nil, false
	}
	return parseObjectOrdered(*value.String)
}

func isScalar(v any) bool {
	switch v.(type) {
	case string, float64, bool:
		return true
	}
	return false
}

// filterProblem says why a `filter` value is refused, or "" when it is accepted: it must be a JSON object whose keys
// are on the allow-list and whose values are scalars.
func filterProblem(path string, value *AnyValue) string {
	keys, members, ok := filterMembers(value)
	if !ok {
		return "attribute " + show(path) + " must be a JSON object of allowed keys"
	}
	for _, k := range keys {
		if !filterKeyAllowed(k) {
			return "attribute " + show(path) + " holds a key that is not allowed: " + show(k)
		}
		if !isScalar(members[k]) {
			return "attribute " + show(path) + " holds a non-scalar value at " + show(k)
		}
	}
	return ""
}

// objectText is JSON.stringify of the given members, in order.
func objectText(keys []string, members map[string]any) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(jsQuote(k))
		b.WriteByte(':')
		switch v := members[k].(type) {
		case string:
			b.WriteString(jsQuote(v))
		case bool:
			if v {
				b.WriteString("true")
			} else {
				b.WriteString("false")
			}
		case float64:
			b.WriteString(numberText(v))
		}
	}
	b.WriteByte('}')
	return b.String()
}

// filteredValue is the allowed part of a `filter` value: its allow-listed members with scalar values, as JSON text;
// false when nothing is left (or the value is not a JSON object).
func filteredValue(value *AnyValue) (string, bool) {
	keys, members, ok := filterMembers(value)
	if !ok {
		return "", false
	}
	var kept []string
	for _, k := range keys {
		if filterKeyAllowed(k) && isScalar(members[k]) {
			kept = append(kept, k)
		}
	}
	if len(kept) == 0 {
		return "", false
	}
	return objectText(kept, members), true
}

// gatedOut is value without the `gated` members of the `filter` values it holds, walking the same paths as visit.
// It returns the same pointer when nothing changed, and nil when a `filter` value is left empty.
func gatedOut(key string, value *AnyValue, parents []string) *AnyValue {
	keys := append(append([]string{}, parents...), key)
	if kindOf(keys, nil) == semconv.Filter {
		return gatedFilter(value)
	}
	switch {
	case value != nil && value.KvList != nil:
		return gatedKvList(value, keys)
	case value != nil && value.Array != nil:
		return gatedArray(value, keys)
	}
	return value
}

func gatedFilter(value *AnyValue) *AnyValue {
	keys, members, ok := filterMembers(value)
	if !ok {
		return value
	}
	var rest []string
	gated := false
	for _, k := range keys {
		if semconv.IsGatedKey(k) {
			gated = true
		} else {
			rest = append(rest, k)
		}
	}
	if !gated {
		return value
	}
	if len(rest) == 0 {
		return nil
	}
	text := objectText(rest, members)
	return &AnyValue{String: &text}
}

func gatedKvList(value *AnyValue, keys []string) *AnyValue {
	entries := value.KvList.Values
	rewritten := make([]KeyValue, 0, len(entries))
	changed := false
	for _, child := range entries {
		next := gatedOut(child.Key, child.Value, keys)
		if next == nil {
			changed = true
			continue
		}
		if next != child.Value {
			changed = true
		}
		rewritten = append(rewritten, KeyValue{Key: child.Key, Value: next})
	}
	if !changed {
		return value
	}
	copied := *value
	copied.KvList = &KeyValueList{Values: rewritten}
	return &copied
}

func gatedArray(value *AnyValue, keys []string) *AnyValue {
	items := value.Array.Values
	rewritten := make([]*AnyValue, len(items))
	changed := false
	for i, item := range items {
		next := gatedOut(itoa(i), item, keys)
		if next == nil {
			next = &AnyValue{}
		}
		if next != item {
			changed = true
		}
		rewritten[i] = next
	}
	if !changed {
		return value
	}
	copied := *value
	copied.Array = &ValueList{Values: rewritten}
	return &copied
}

// WithoutGated is the list without the `gated` keys (semconv): top-level attributes marked gated, and the gated
// members of any `filter` value at any depth. Used when the project does not store text.
func WithoutGated(list []KeyValue) []KeyValue {
	out := make([]KeyValue, 0, len(list))
	for _, a := range list {
		if semconv.IsGatedKey(a.Key) {
			continue
		}
		value := gatedOut(a.Key, a.Value, nil)
		if value == nil {
			continue
		}
		out = append(out, KeyValue{Key: a.Key, Value: value})
	}
	return out
}

// attributeCounter is the running count of attribute entries in a request.
type attributeCounter struct{ count int }

// checkList rejects duplicate and non-ASCII keys of one key-value list, and `ctxflow.*` keys below the top level.
func checkList(list []KeyValue, nested bool) error {
	seen := make(map[string]struct{}, len(list))
	for _, kv := range list {
		if err := assertPlainKey(kv.Key); err != nil {
			return err
		}
		if _, dup := seen[kv.Key]; dup {
			return reject("attribute key " + show(kv.Key) + " is repeated")
		}
		seen[kv.Key] = struct{}{}
		if nested && strings.HasPrefix(strings.ToLower(kv.Key), "ctxflow.") {
			return reject("attribute key " + show(kv.Key) + " is reserved and only valid at the top level")
		}
	}
	return nil
}

// onContent is what the walk does with content: refuse it (return an error) or note it (text is stored apart).
type onContent func(message string) error

// visit walks one attribute. parents are the keys above it as received and normParents the same keys normalized.
// A key over keyChars is not looked into: the whole top-level attribute is left out later (trimValues).
func visit(key string, value *AnyValue, parents, normParents []string, depth int, counter *attributeCounter, found onContent, ownAttribute bool) error {
	if depth > maxValueDepth {
		return reject("attribute value is nested too deeply")
	}
	counter.count++
	if counter.count > maxAttributes {
		return tooLarge("too many attributes")
	}
	if wire.UTF16Len(key) > keyChars {
		return nil
	}
	keys := append(append([]string{}, parents...), key)
	normalized := append(append([]string{}, normParents...), normalizeKey(key))
	var raw []string // the exception applies to the span's own attributes only
	if ownAttribute {
		raw = keys
	}
	switch kindOf(normalized, raw) {
	case semconv.Drop:
		if err := found("attribute " + show(strings.Join(keys, ".")) + " carries content and is not accepted"); err != nil {
			return err
		}
		// Stored apart: its structure is still checked like any other value.
	case semconv.Filter:
		if problem := filterProblem(strings.Join(keys, "."), value); problem != "" {
			return found(problem)
		}
		return nil
	case semconv.None:
	}
	return visitChildren(value, keys, normalized, depth, counter, found)
}

func visitChildren(value *AnyValue, keys, normalized []string, depth int, counter *attributeCounter, found onContent) error {
	if value == nil {
		return nil
	}
	if value.KvList != nil {
		if err := visitKvList(value.KvList.Values, keys, normalized, depth, counter, found); err != nil {
			return err
		}
	}
	if value.Array != nil {
		for i, item := range value.Array.Values {
			if err := visit(itoa(i), item, keys, normalized, depth+1, counter, found, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func visitKvList(values []KeyValue, keys, normalized []string, depth int, counter *attributeCounter, found onContent) error {
	if err := checkList(values, true); err != nil {
		return err
	}
	for _, child := range values {
		if err := visit(child.Key, child.Value, keys, normalized, depth+1, counter, found, false); err != nil {
			return err
		}
	}
	return nil
}

func refuseContent(message string) error { return reject(message) }

// assertNoContent rejects content at any depth: every suffix of each nested key path is tested, and duplicate,
// non-ASCII or nested `ctxflow.*` keys.
func assertNoContent(list []KeyValue, counter *attributeCounter) error {
	if err := checkList(list, false); err != nil {
		return err
	}
	for _, kv := range list {
		if err := visit(kv.Key, kv.Value, nil, nil, 1, counter, refuseContent, false); err != nil {
			return err
		}
	}
	return nil
}

// contentSplit is an attribute list split in what the ledger keeps and the content that is stored apart.
type contentSplit struct {
	kept []KeyValue
	// content are the top-level attributes that carry content, as received.
	content []KeyValue
}

// splitContent splits content off an attribute list (the project stores text). The same walk as assertNoContent: a
// top-level attribute with content at any depth (or a `filter` value that is not allowed) goes to content whole. A
// top-level `filter` key keeps its allowed members in the ledger. Every other check still rejects.
func splitContent(list []KeyValue, counter *attributeCounter, ownAttributes bool) (contentSplit, error) {
	if err := checkList(list, false); err != nil {
		return contentSplit{}, err
	}
	var out contentSplit
	for _, a := range list {
		hasContent := false
		note := func(string) error { hasContent = true; return nil }
		if err := visit(a.Key, a.Value, nil, nil, 1, counter, note, ownAttributes); err != nil {
			return contentSplit{}, err
		}
		if !hasContent {
			out.kept = append(out.kept, a)
			continue
		}
		out.content = append(out.content, a)
		if kindOf([]string{normalizeKey(a.Key)}, nil) == semconv.Filter {
			if allowed, ok := filteredValue(a.Value); ok {
				out.kept = append(out.kept, KeyValue{Key: a.Key, Value: &AnyValue{String: &allowed}})
			}
		}
	}
	return out, nil
}

// oneMember refuses a value that sets more than one member.
func oneMember(v *AnyValue) error {
	n := 0
	for _, set := range []bool{v.String != nil, v.Bool != nil, v.Int != nil, v.Double != nil, v.Array != nil, v.KvList != nil, v.Bytes != nil} {
		if set {
			n++
		}
	}
	if n > 1 {
		return reject("attribute value has more than one member")
	}
	return nil
}

// int64Text is the decimal text of n, refused when it does not fit an int64.
func int64Text(n *big.Int) (string, error) {
	if n.Cmp(int64Min) < 0 || n.Cmp(int64Max) > 0 {
		return "", reject("int64 value out of range")
	}
	return n.String(), nil
}

// base64Text is the canonical base64 of a bytesValue (JSON gives base64 text, protobuf gives bytes).
func base64Text(b *Bytes) (string, error) {
	if !b.Checked && !base64Re.MatchString(b.Text) {
		return "", reject("bytesValue is not valid base64")
	}
	return b.Text, nil
}

// anyValueToJSON is an AnyValue as a plain JSON value, for schema validation. An int64 beyond 2^53 stays a decimal
// string (so it fails an `integer` schema type instead of losing precision).
func anyValueToJSON(v *AnyValue, depth int) (any, error) {
	if depth > maxValueDepth {
		return nil, reject("attribute value is nested too deeply")
	}
	if v == nil {
		return nil, nil
	}
	switch {
	case v.String != nil:
		return *v.String, nil
	case v.Bool != nil:
		return *v.Bool, nil
	case v.Int != nil:
		return intToJSON(v.Int)
	case v.Double != nil:
		return *v.Double, nil
	case v.Array != nil:
		out := make([]any, 0, len(v.Array.Values))
		for _, item := range v.Array.Values {
			j, err := anyValueToJSON(item, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, j)
		}
		return out, nil
	case v.KvList != nil:
		return attributesToJSON(v.KvList.Values, depth+1)
	case v.Bytes != nil:
		return base64Text(v.Bytes)
	}
	return nil, nil
}

func intToJSON(n *big.Int) (any, error) {
	if n.IsInt64() && new(big.Int).Abs(n).Cmp(maxSafeInt) <= 0 {
		return float64(n.Int64()), nil
	}
	return int64Text(n)
}

// attributesToJSON is an attribute list as a plain object (the last duplicate key wins), for schema validation.
func attributesToJSON(list []KeyValue, depth int) (map[string]any, error) {
	out := make(map[string]any, len(list))
	for _, kv := range list {
		j, err := anyValueToJSON(kv.Value, depth)
		if err != nil {
			return nil, err
		}
		out[kv.Key] = j
	}
	return out, nil
}

// anyValueToPayload is an AnyValue in OTLP JSON form for the ledger payload, so the original type survives (string,
// bool, int as a decimal string, double, base64 bytes, array, key-value list). Exactly one member is set; an empty
// value is `{}`.
func anyValueToPayload(v *AnyValue, depth int) (any, error) {
	if depth > maxValueDepth {
		return nil, reject("attribute value is nested too deeply")
	}
	if v == nil {
		return map[string]any{}, nil
	}
	if err := oneMember(v); err != nil {
		return nil, err
	}
	switch {
	case v.String != nil:
		return map[string]any{"stringValue": *v.String}, nil
	case v.Bool != nil:
		return map[string]any{"boolValue": *v.Bool}, nil
	case v.Int != nil:
		text, err := int64Text(v.Int)
		return map[string]any{"intValue": text}, err
	case v.Double != nil:
		return map[string]any{"doubleValue": *v.Double}, nil
	case v.Array != nil:
		values := make([]any, 0, len(v.Array.Values))
		for _, item := range v.Array.Values {
			p, err := anyValueToPayload(item, depth+1)
			if err != nil {
				return nil, err
			}
			values = append(values, p)
		}
		return map[string]any{"arrayValue": map[string]any{"values": values}}, nil
	case v.KvList != nil:
		values, err := attributesToPayload(v.KvList.Values, depth+1)
		return map[string]any{"kvlistValue": map[string]any{"values": values}}, err
	case v.Bytes != nil:
		text, err := base64Text(v.Bytes)
		return map[string]any{"bytesValue": text}, err
	}
	return map[string]any{}, nil
}

// attributesToPayload is an attribute list for the ledger payload: order and duplicates kept, values typed.
func attributesToPayload(list []KeyValue, depth int) ([]any, error) {
	out := make([]any, 0, len(list))
	for _, kv := range list {
		value, err := anyValueToPayload(kv.Value, depth)
		if err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"key": kv.Key, "value": value})
	}
	return out, nil
}

// assertStorable refuses strings that jsonb cannot hold (U+0000) or that are not well-formed (lone surrogates, which
// UTF-8 cannot encode), in keys and values.
func assertStorable(value any) error {
	switch v := value.(type) {
	case string:
		return assertString(v)
	case []any:
		for _, item := range v {
			if err := assertStorable(item); err != nil {
				return err
			}
		}
	case map[string]any:
		for key, member := range v {
			if err := assertString(key); err != nil {
				return err
			}
			if err := assertStorable(member); err != nil {
				return err
			}
		}
	}
	return nil
}

func assertString(text string) error {
	if strings.ContainsRune(text, 0) || !wellFormed(text) {
		return reject("strings must be well-formed UTF-8 text without U+0000")
	}
	return nil
}
