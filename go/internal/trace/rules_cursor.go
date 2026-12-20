package trace

import (
	"encoding/base64"
	"encoding/json"
	"math"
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
	if string(obj["v"]) != "2" {
		return nil, bad()
	}
	c := readV2(obj)
	if c == nil {
		return nil, bad()
	}
	if c.environmentID != environmentID || c.typ != q.Type || c.sort != q.Sort ||
		c.filterDigest != Digest(q) || c.key.Kind != KindOf(q.Sort) || (q.Type == TypeSpan) != (c.spanRef != "") {
		return nil, bad()
	}
	return c, nil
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

// readScope reads the environment, the type and the window of a cursor.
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

func readV2(obj map[string]json.RawMessage) *cursorFields {
	if !strictKeys(obj, []string{"v", "environmentId", "type", "window", "filterDigest", "sort", "key", "traceRef"}, "spanRef") {
		return nil
	}
	c := &cursorFields{}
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
