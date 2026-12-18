package trace

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"time"
)

// parseCursor reads and checks a cursor of the query; nil without one.
func parseCursor(environmentID string, q Query) (*cursorFields, error) {
	if q.Cursor == "" {
		return nil, nil
	}
	if !cursorPattern.MatchString(q.Cursor) {
		return nil, bad()
	}
	raw, err := base64.RawURLEncoding.DecodeString(q.Cursor)
	if err != nil {
		return nil, bad()
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, bad()
	}
	var c *cursorFields
	switch string(obj["v"]) {
	case "1":
		c = readLegacy(obj)
	case "2":
		c = readV2(obj)
	}
	if c == nil {
		return nil, bad()
	}
	if c.environmentID != environmentID || c.typ != q.Type || c.sort != q.Sort {
		return nil, bad()
	}
	if c.version == 1 {
		if !c.validLegacyBinding(q) {
			return nil, bad()
		}
	} else if c.filterDigest != Digest(q) || c.key.Kind != KindOf(q.Sort) || (q.Type == TypeSpan) != (c.spanRef != "") {
		return nil, bad()
	}
	return c, nil
}

func (c *cursorFields) validLegacyBinding(q Query) bool {
	if c.filters != binding(q) {
		return false
	}
	if c.sort == "duration_desc" {
		if c.value == nil {
			return true
		}
		_, ok := c.value.(float64)
		return ok
	}
	s, ok := c.value.(string)
	if !ok {
		return false
	}
	_, ok = parseDate(s)
	return ok
}

// parseDate is Date.parse for the forms a cursor value takes.
func parseDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07", "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02T15:04:05.999999999", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// strictObject decodes obj into fields: exactly the keys of want (the optional ones may be absent).
func strictKeys(obj map[string]json.RawMessage, required []string, optional ...string) bool {
	seen := 0
	for _, k := range required {
		if _, ok := obj[k]; !ok {
			return false
		}
		seen++
	}
	for _, k := range optional {
		if _, ok := obj[k]; ok {
			seen++
		}
	}
	return seen == len(obj)
}

func str(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	return s, true
}

func readWindow(raw json.RawMessage) ([2]string, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil || !strictKeys(obj, []string{"from", "to"}) {
		return [2]string{}, false
	}
	from, hasFrom := str(obj["from"])
	to, hasTo := str(obj["to"])
	if !hasFrom || !hasTo {
		return [2]string{}, false
	}
	if _, ok := ParseDatetime(from); !ok {
		return [2]string{}, false
	}
	if _, ok := ParseDatetime(to); !ok {
		return [2]string{}, false
	}
	return [2]string{from, to}, true
}

func readType(raw json.RawMessage) (Type, bool) {
	s, ok := str(raw)
	if !ok || (s != "span" && s != "trace") {
		return "", false
	}
	return Type(s), true
}

// readScope reads the environment, the type and the window, which every cursor version carries.
func (c *cursorFields) readScope(obj map[string]json.RawMessage) bool {
	var ok bool
	if c.environmentID, ok = str(obj["environmentId"]); !ok {
		return false
	}
	if c.typ, ok = readType(obj["type"]); !ok {
		return false
	}
	c.window, ok = readWindow(obj["window"])
	return ok
}

func readLegacy(obj map[string]json.RawMessage) *cursorFields {
	if !strictKeys(obj, []string{"v", "environmentId", "type", "window", "filters", "sort", "value", "ref"}) {
		return nil
	}
	c := &cursorFields{version: 1}
	if !c.readScope(obj) {
		return nil
	}
	var ok bool
	if c.filters, ok = str(obj["filters"]); !ok {
		return nil
	}
	if c.sort, ok = str(obj["sort"]); !ok || (c.sort != "newest" && c.sort != "oldest" && c.sort != "duration_desc") {
		return nil
	}
	var v any
	if err := json.Unmarshal(obj["value"], &v); err != nil {
		return nil
	}
	switch x := v.(type) {
	case nil, string:
		c.value = x
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return nil
		}
		c.value = x
	default:
		return nil
	}
	if c.ref, ok = str(obj["ref"]); !ok || !IsRef(c.ref) {
		return nil
	}
	return c
}

func readV2(obj map[string]json.RawMessage) *cursorFields {
	if !strictKeys(obj, []string{"v", "environmentId", "type", "window", "filterDigest", "sort", "key", "traceRef"}, "spanRef") {
		return nil
	}
	c := &cursorFields{version: 2}
	if !c.readScope(obj) {
		return nil
	}
	var ok bool
	if c.filterDigest, ok = str(obj["filterDigest"]); !ok || !hexDigest.MatchString(c.filterDigest) {
		return nil
	}
	if c.sort, ok = str(obj["sort"]); !ok {
		return nil
	}
	if c.key, ok = readKey(obj["key"]); !ok {
		return nil
	}
	if c.traceRef, ok = str(obj["traceRef"]); !ok || !IsRef(c.traceRef) {
		return nil
	}
	if raw, present := obj["spanRef"]; present {
		if c.spanRef, ok = str(raw); !ok || !IsRef(c.spanRef) {
			return nil
		}
	}
	return c
}

func readKey(raw json.RawMessage) (Key, bool) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return Key{}, false
	}
	kind, ok := str(obj["kind"])
	if !ok {
		return Key{}, false
	}
	k := Key{Kind: KeyKind(kind)}
	switch k.Kind {
	case KeyTimestamp:
		return readTimestampKey(obj, k)
	case KeyNumber:
		return readNumberKey(obj, k)
	case KeyStatus:
		return readStatusKey(obj, k)
	case KeyText:
		return readTextKey(obj, k)
	}
	return Key{}, false
}

func readTimestampKey(obj map[string]json.RawMessage, k Key) (Key, bool) {
	if !strictKeys(obj, []string{"kind", "value"}) {
		return Key{}, false
	}
	var ok bool
	if k.Timestamp, ok = str(obj["value"]); !ok {
		return Key{}, false
	}
	_, ok = ParseDatetime(k.Timestamp)
	return k, ok
}

func readNumberKey(obj map[string]json.RawMessage, k Key) (Key, bool) {
	if !strictKeys(obj, []string{"kind", "value"}) {
		return Key{}, false
	}
	var v any
	if err := json.Unmarshal(obj["value"], &v); err != nil {
		return Key{}, false
	}
	switch x := v.(type) {
	case nil:
		k.NumberNull = true
	case float64:
		if math.IsInf(x, 0) || math.IsNaN(x) {
			return Key{}, false
		}
		k.Number = x
	default:
		return Key{}, false
	}
	return k, true
}

func readStatusKey(obj map[string]json.RawMessage, k Key) (Key, bool) {
	if !strictKeys(obj, []string{"kind", "value"}) {
		return Key{}, false
	}
	var ok bool
	if k.Status, ok = str(obj["value"]); !ok || (k.Status != "error" && k.Status != "ok" && k.Status != "unset") {
		return Key{}, false
	}
	return k, true
}

func readTextKey(obj map[string]json.RawMessage, k Key) (Key, bool) {
	if !strictKeys(obj, []string{"kind", "fingerprint"}) {
		return Key{}, false
	}
	if string(obj["fingerprint"]) == "null" {
		return k, true
	}
	fp, ok := str(obj["fingerprint"])
	if !ok || !hexDigest.MatchString(fp) {
		return Key{}, false
	}
	k.Fingerprint = &fp
	return k, true
}
