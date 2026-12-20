package ingest

import (
	"cmp"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A JSON parser with the semantics of JavaScript's JSON.parse, which the request schema was written against: a
// repeated key takes the last value, every number is a double, bytes that are not UTF-8 read as U+FFFD, and a
// lone surrogate escape (\ud800) survives as the WTF-8 bytes of that surrogate, so a later check can refuse it
// as a string that is not well-formed (Go's encoding/json would turn it into U+FFFD and hide it).
//
// The tree holds nil, bool, string, float64, []any and map[string]any.

var errJSON = errors.New("malformed json")

// maxJSONDepth bounds the recursion; the pre-scan refuses a body nested much less deeply than this.
const maxJSONDepth = 10_000

type jsonParser struct {
	b   []byte
	pos int
	// order, when set, collects the keys of the top-level object in the order of first appearance.
	order *[]string
}

// parseJSON parses a whole JSON text.
func parseJSON(body []byte) (any, error) {
	p := &jsonParser{b: body}
	p.skipSpace()
	v, err := p.value(0)
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.pos != len(p.b) {
		return nil, errJSON
	}
	return v, nil
}

func (p *jsonParser) skipSpace() {
	for p.pos < len(p.b) {
		switch p.b[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *jsonParser) value(depth int) (any, error) {
	if depth > maxJSONDepth || p.pos >= len(p.b) {
		return nil, errJSON
	}
	switch c := p.b[p.pos]; {
	case c == '{':
		return p.object(depth)
	case c == '[':
		return p.array(depth)
	case c == '"':
		return p.str()
	case c == '-' || (c >= '0' && c <= '9'):
		return p.number()
	}
	for _, lit := range []struct {
		text string
		val  any
	}{{"true", true}, {"false", false}, {"null", nil}} {
		if strings.HasPrefix(string(p.b[p.pos:min(len(p.b), p.pos+len(lit.text))]), lit.text) {
			p.pos += len(lit.text)
			return lit.val, nil
		}
	}
	return nil, errJSON
}

func (p *jsonParser) object(depth int) (any, error) {
	p.pos++
	out := map[string]any{}
	p.skipSpace()
	if p.pos < len(p.b) && p.b[p.pos] == '}' {
		p.pos++
		return out, nil
	}
	for {
		name, v, err := p.member(depth)
		if err != nil {
			return nil, err
		}
		if _, seen := out[name]; !seen && p.order != nil && depth == 0 {
			*p.order = append(*p.order, name)
		}
		out[name] = v
		p.skipSpace()
		if p.pos >= len(p.b) {
			return nil, errJSON
		}
		switch p.b[p.pos] {
		case ',':
			p.pos++
		case '}':
			p.pos++
			return out, nil
		default:
			return nil, errJSON
		}
	}
}

// member reads `"name": value` of an object.
func (p *jsonParser) member(depth int) (string, any, error) {
	p.skipSpace()
	if p.pos >= len(p.b) || p.b[p.pos] != '"' {
		return "", nil, errJSON
	}
	key, err := p.str()
	if err != nil {
		return "", nil, err
	}
	p.skipSpace()
	if p.pos >= len(p.b) || p.b[p.pos] != ':' {
		return "", nil, errJSON
	}
	p.pos++
	p.skipSpace()
	v, err := p.value(depth + 1)
	if err != nil {
		return "", nil, err
	}
	name, _ := key.(string)
	return name, v, nil
}

func (p *jsonParser) array(depth int) (any, error) {
	p.pos++
	out := []any{}
	p.skipSpace()
	if p.pos < len(p.b) && p.b[p.pos] == ']' {
		p.pos++
		return out, nil
	}
	for {
		p.skipSpace()
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.skipSpace()
		if p.pos >= len(p.b) {
			return nil, errJSON
		}
		switch p.b[p.pos] {
		case ',':
			p.pos++
		case ']':
			p.pos++
			return out, nil
		default:
			return nil, errJSON
		}
	}
}

func (p *jsonParser) number() (any, error) {
	start := p.pos
	if p.b[p.pos] == '-' {
		p.pos++
	}
	if p.pos >= len(p.b) {
		return nil, errJSON
	}
	if p.b[p.pos] == '0' {
		p.pos++
	} else if !p.digits() {
		return nil, errJSON
	}
	if !p.fraction() || !p.exponent() {
		return nil, errJSON
	}
	f, err := strconv.ParseFloat(string(p.b[start:p.pos]), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return nil, errJSON
	}
	return f, nil
}

// fraction consumes an optional `.digits`; false when the dot has no digits.
func (p *jsonParser) fraction() bool {
	if p.pos < len(p.b) && p.b[p.pos] == '.' {
		p.pos++
		return p.digits()
	}
	return true
}

// exponent consumes an optional `e[+-]digits`; false when it has no digits.
func (p *jsonParser) exponent() bool {
	if p.pos < len(p.b) && (p.b[p.pos] == 'e' || p.b[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.b) && (p.b[p.pos] == '+' || p.b[p.pos] == '-') {
			p.pos++
		}
		return p.digits()
	}
	return true
}

// digits consumes one or more digits and reports whether there was any.
func (p *jsonParser) digits() bool {
	start := p.pos
	for p.pos < len(p.b) && p.b[p.pos] >= '0' && p.b[p.pos] <= '9' {
		p.pos++
	}
	return p.pos > start
}

// str parses a string literal; the result is a string.
func (p *jsonParser) str() (any, error) {
	p.pos++
	var sb strings.Builder
	for {
		if p.pos >= len(p.b) {
			return nil, errJSON
		}
		c := p.b[p.pos]
		switch {
		case c == '"':
			p.pos++
			return sb.String(), nil
		case c < 0x20:
			return nil, errJSON
		case c == '\\':
			if err := p.escape(&sb); err != nil {
				return nil, err
			}
		case c < utf8.RuneSelf:
			sb.WriteByte(c)
			p.pos++
		default:
			r, size := utf8.DecodeRune(p.b[p.pos:])
			if r == utf8.RuneError && size == 1 {
				// The body is decoded as UTF-8 before it is parsed: an invalid byte reads as U+FFFD.
				sb.WriteRune(utf8.RuneError)
			} else {
				sb.Write(p.b[p.pos : p.pos+size])
			}
			p.pos += size
		}
	}
}

// escape handles the backslash sequence at p.pos.
func (p *jsonParser) escape(sb *strings.Builder) error {
	p.pos++
	if p.pos >= len(p.b) {
		return errJSON
	}
	c := p.b[p.pos]
	p.pos++
	switch c {
	case '"', '\\', '/':
		sb.WriteByte(c)
	case 'b':
		sb.WriteByte('\b')
	case 'f':
		sb.WriteByte('\f')
	case 'n':
		sb.WriteByte('\n')
	case 'r':
		sb.WriteByte('\r')
	case 't':
		sb.WriteByte('\t')
	case 'u':
		return p.unicode(sb)
	default:
		return errJSON
	}
	return nil
}

// hex4 reads four hex digits as their values; false when one is not a hex digit.
func (p *jsonParser) hex4() ([4]byte, bool) {
	var nibbles [4]byte
	if p.pos+4 > len(p.b) {
		return nibbles, false
	}
	for i, c := range p.b[p.pos : p.pos+4] {
		switch {
		case c >= '0' && c <= '9':
			nibbles[i] = c - '0'
		case c >= 'a' && c <= 'f':
			nibbles[i] = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			nibbles[i] = c - 'A' + 10
		default:
			return nibbles, false
		}
	}
	p.pos += 4
	return nibbles, true
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func codeUnit(n [4]byte) rune {
	return rune(n[0])<<12 | rune(n[1])<<8 | rune(n[2])<<4 | rune(n[3])
}

// unicode handles \uXXXX, joining a surrogate pair; a lone surrogate is written as its WTF-8 bytes.
func (p *jsonParser) unicode(sb *strings.Builder) error {
	nibbles, ok := p.hex4()
	if !ok {
		return errJSON
	}
	r := codeUnit(nibbles)
	if r >= 0xD800 && r <= 0xDBFF && p.pos+1 < len(p.b) && p.b[p.pos] == '\\' && p.b[p.pos+1] == 'u' {
		save := p.pos
		p.pos += 2
		if next, ok := p.hex4(); ok {
			if low := codeUnit(next); low >= 0xDC00 && low <= 0xDFFF {
				sb.WriteRune(0x10000 + (r-0xD800)<<10 + (low - 0xDC00))
				return nil
			}
		}
		p.pos = save
	}
	if r >= 0xD800 && r <= 0xDFFF {
		// The three bytes of the surrogate as if it were a code point: 1110xxxx 10xxxxxx 10xxxxxx.
		sb.WriteByte(0xED)
		sb.WriteByte(0xA0 | (nibbles[1]&7)<<2 | nibbles[2]>>2)
		sb.WriteByte(0x80 | (nibbles[2]&3)<<4 | nibbles[3])
		return nil
	}
	sb.WriteRune(r)
	return nil
}

// parseObjectOrdered parses text that must be a JSON object and returns its members in the order JavaScript's
// Object.entries lists them: integer-like keys ascending, then the others in the order they first appeared.
func parseObjectOrdered(text string) (keys []string, members map[string]any, ok bool) {
	var order []string
	p := &jsonParser{b: []byte(text), order: &order}
	p.skipSpace()
	v, err := p.value(0)
	p.skipSpace()
	obj, isObj := v.(map[string]any)
	if err != nil || p.pos != len(p.b) || !isObj {
		return nil, nil, false
	}
	return propertyOrder(order), obj, true
}

// propertyOrder sorts keys given in insertion order the way a JavaScript object lists them: the array indexes
// ascending first, then the other keys in insertion order.
func propertyOrder(order []string) []string {
	var indexed, named []string
	for _, k := range order {
		if _, isIndex := arrayIndex(k); isIndex {
			indexed = append(indexed, k)
		} else {
			named = append(named, k)
		}
	}
	slices.SortFunc(indexed, func(a, b string) int {
		x, _ := arrayIndex(a)
		y, _ := arrayIndex(b)
		return cmp.Compare(x, y)
	})
	return append(indexed, named...)
}

// arrayIndex reports whether key is a canonical array index (0 to 2^32-2 without leading zeros).
func arrayIndex(key string) (uint64, bool) {
	n, err := strconv.ParseUint(key, 10, 32)
	if err != nil || n == 0xffffffff || strconv.FormatUint(n, 10) != key {
		return 0, false
	}
	return n, true
}
