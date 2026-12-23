package licensestub

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"unicode/utf16"
)

// jcs encodes v as canonical JSON (RFC 8785, JCS). It must produce the same bytes as the verifier of the core
// (internal/license, `canonical`): this module does not import the core, so the rules are repeated here. Keys sort
// by UTF-16 code units, there is no whitespace, integers have no exponent, and strings are escaped as JavaScript
// JSON.stringify does (U+2028 and U+2029 are not escaped, no HTML escaping). A cert holds only strings, booleans,
// safe integers, null, arrays and objects.
func jcs(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic("licensestub: " + err.Error())
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var generic any
	if err := dec.Decode(&generic); err != nil {
		panic("licensestub: " + err.Error())
	}
	var buf bytes.Buffer
	canonical(&buf, generic)
	return buf.Bytes()
}

// canonical writes v, a value decoded from JSON with UseNumber, as JCS text.
func canonical(buf *bytes.Buffer, v any) {
	switch t := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		buf.WriteString(strconv.FormatBool(t))
	case json.Number:
		n, err := t.Int64()
		if err != nil {
			panic("licensestub: the cert holds a number that is not an integer: " + t.String())
		}
		buf.WriteString(strconv.FormatInt(n, 10))
	case string:
		quote(buf, t)
	case []any:
		buf.WriteByte('[')
		for i, item := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			canonical(buf, item)
		}
		buf.WriteByte(']')
	case map[string]any:
		canonicalObject(buf, t)
	default:
		panic("licensestub: unsupported value in a cert")
	}
}

// canonicalObject writes an object with its keys sorted by UTF-16 code units.
func canonicalObject(buf *bytes.Buffer, t map[string]any) {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return slices.Compare(utf16.Encode([]rune(keys[i])), utf16.Encode([]rune(keys[j]))) < 0
	})
	buf.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		quote(buf, k)
		buf.WriteByte(':')
		canonical(buf, t[k])
	}
	buf.WriteByte('}')
}

const hexDigits = "0123456789abcdef"

// quote writes s as JSON.stringify does: only the quote, the backslash and the control characters are escaped.
func quote(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			buf.WriteString(`\"`)
		case r == '\\':
			buf.WriteString(`\\`)
		case r == '\b':
			buf.WriteString(`\b`)
		case r == '\f':
			buf.WriteString(`\f`)
		case r == '\n':
			buf.WriteString(`\n`)
		case r == '\r':
			buf.WriteString(`\r`)
		case r == '\t':
			buf.WriteString(`\t`)
		case r < 0x20:
			buf.WriteString(`\u00`)
			buf.WriteByte(hexDigits[r>>4])
			buf.WriteByte(hexDigits[r&0xf])
		default:
			buf.WriteRune(r)
		}
	}
	buf.WriteByte('"')
}
