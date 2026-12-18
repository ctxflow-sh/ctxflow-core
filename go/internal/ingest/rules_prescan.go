package ingest

import (
	"bytes"
	"math"
)

// Allocation-free scans of a request body, run before decoding. A message costs 2 bytes in protobuf and an object 2
// in JSON, but decoding turns each into several objects, so the body size cap alone does not bound memory. The scans
// count the elements, in total (MaxElements) and by kind (the caps below), and stop at the first one over; they do
// not validate (the decoder does). The reference is server/ingest/prescan.ts.

// WireFormat is how a request body is encoded.
type WireFormat string

// The wire formats of OTLP/HTTP.
const (
	FormatProtobuf WireFormat = "protobuf"
	FormatJSON     WireFormat = "json"
)

// kinds of element the scans count.
const (
	kindContainers = iota // resource spans and scope spans
	kindSpans
	kindEvents
	kindLinks
	kindEntries // key-values; in JSON also the items of an array
	kindHeaders // resource and scope
	kindValues  // AnyValue
	kindLists   // ArrayValue and KeyValueList
	kindStatuses
	kindOther // JSON only: items of a list under a field this core does not read
	kindTotal // index of the total in the counters
)

// kindLimits are the most of each kind in one request: what a request inside the limits of rules_config.go can hold.
func kindLimits(l Limits) [kindTotal]int {
	return [kindTotal]int{
		maxResourceScopes, maxSpans, l.MaxEvents, l.MaxLinks, maxAttributes,
		maxResourceScopes, maxAttributes, maxAttributes, maxSpans, 10_000,
	}
}

type counters struct {
	counts [kindTotal + 1]int
	limits [kindTotal]int
	max    int
}

func tooMany() error { return tooLarge("request has too many elements") }

// countTotal counts one element in the total; TooLarge over the element limit.
func (c *counters) countTotal() error {
	c.counts[kindTotal]++
	if c.counts[kindTotal] > c.max {
		return tooMany()
	}
	return nil
}

// count counts one element of kind and of the total; TooLarge over a cap.
func (c *counters) count(kind int) error {
	c.counts[kind]++
	if c.counts[kind] > c.limits[kind] {
		return tooMany()
	}
	return c.countTotal()
}

// maxJSONNesting is the deepest container nesting of a JSON body: four per AnyValue level for 32 levels, the outer
// levels and some margin. Deeper is refused later anyway.
const maxJSONNesting = 200

var jsonLists = []struct {
	name string
	kind int
}{
	{"resourceSpans", kindContainers}, {"scopeSpans", kindContainers}, {"spans", kindSpans}, {"events", kindEvents},
	{"links", kindLinks}, {"attributes", kindEntries}, {"values", kindEntries},
}

func listKind(name []byte) int {
	for _, l := range jsonLists {
		if l.name == string(name) {
			return l.kind
		}
	}
	return kindOther
}

// closingQuote is the index of the closing quote of the string that starts at start (len(body) if unclosed).
func closingQuote(body []byte, start int) int {
	i := start
	for i < len(body) && body[i] != '"' {
		if body[i] == '\\' {
			i++
		}
		i++
	}
	return i
}

// isKey reports whether the next non-whitespace byte at or after from is a colon: the string was a key.
func isKey(body []byte, from int) bool {
	next := from
	for next < len(body) && (body[next] == ' ' || body[next] == '\n' || body[next] == '\r' || body[next] == '\t') {
		next++
	}
	return next < len(body) && body[next] == ':'
}

// openContainer counts a container opened at depth and records the kind of its items in stack.
func openContainer(c *counters, stack *[maxJSONNesting]int, depth int, isList bool, pending int) error {
	// The parent's item kind when it is a list (an item is counted by kind), -1 when an object.
	parent := -1
	if depth > 0 {
		parent = stack[depth-1]
	}
	var err error
	if parent >= 0 {
		err = c.count(parent)
	} else {
		err = c.countTotal()
	}
	if err != nil {
		return err
	}
	if depth >= maxJSONNesting {
		return reject("attribute value is nested too deeply")
	}
	// A list under an object key holds the items of that key; a list inside a list, kindOther.
	items := pending
	if parent >= 0 {
		items = kindOther
	}
	if isList {
		stack[depth] = items
	} else {
		stack[depth] = -1
	}
	return nil
}

// scanJSON counts the objects and arrays of a JSON body outside strings, and the items of each list field of the
// OTLP mapping by kind. An object key written with an escape is refused: the fields of OTLP are plain ASCII names,
// and an escaped spelling would hide a list from the count.
func scanJSON(body []byte, l Limits) error {
	c := &counters{limits: kindLimits(l), max: l.MaxElements}
	var stack [maxJSONNesting]int
	depth, pending := 0, kindOther
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '"':
			end := closingQuote(body, i+1)
			if isKey(body, end+1) {
				name := body[i+1 : min(end, len(body))]
				if bytes.IndexByte(name, '\\') >= 0 {
					return reject("malformed json request")
				}
				pending = listKind(name)
			}
			i = end
		case '{', '[':
			if err := openContainer(c, &stack, depth, body[i] == '[', pending); err != nil {
				return err
			}
			depth++
			pending = kindOther
		case '}', ']':
			depth = max(depth-1, 0)
		}
	}
	return nil
}

// msgType is a protobuf message type of the OTLP trace request: its message-typed fields, by number.
type msgType struct {
	// kind is the cap that counts its messages.
	kind     int
	children map[uint64]*msgType
}

// The message types follow otlp.proto; children are filled after creation to close the AnyValue cycles.
var (
	tAnyValue     = &msgType{kind: kindValues}
	tKeyValue     = &msgType{kind: kindEntries}
	tArrayValue   = &msgType{kind: kindLists}
	tKeyValueList = &msgType{kind: kindLists}
	tResource     = &msgType{kind: kindHeaders}
	tScope        = &msgType{kind: kindHeaders}
	tEvent        = &msgType{kind: kindEvents}
	tLink         = &msgType{kind: kindLinks}
	tStatus       = &msgType{kind: kindStatuses}
	tSpan         = &msgType{kind: kindSpans}
	tScopeSpans   = &msgType{kind: kindContainers}
	tResourceSpan = &msgType{kind: kindContainers}
	tRequest      = &msgType{kind: kindTotal}
)

func init() {
	link := func(t *msgType, fields map[uint64]*msgType) { t.children = fields }
	link(tKeyValue, map[uint64]*msgType{2: tAnyValue})
	link(tAnyValue, map[uint64]*msgType{5: tArrayValue, 6: tKeyValueList})
	link(tArrayValue, map[uint64]*msgType{1: tAnyValue})
	link(tKeyValueList, map[uint64]*msgType{1: tKeyValue})
	link(tResource, map[uint64]*msgType{1: tKeyValue})
	link(tScope, map[uint64]*msgType{3: tKeyValue})
	link(tEvent, map[uint64]*msgType{3: tKeyValue})
	link(tLink, map[uint64]*msgType{4: tKeyValue})
	link(tSpan, map[uint64]*msgType{9: tKeyValue, 11: tEvent, 13: tLink, 15: tStatus})
	link(tScopeSpans, map[uint64]*msgType{1: tScope, 2: tSpan})
	link(tResourceSpan, map[uint64]*msgType{1: tResource, 2: tScopeSpans})
	link(tRequest, map[uint64]*msgType{1: tResourceSpan})
}

// maxMessageDepth is the deepest message nesting followed. A legal request has at most about 105 levels.
const maxMessageDepth = 120

type cursor struct {
	body []byte
	pos  int
	c    *counters
}

func malformedProto() error { return reject("malformed protobuf request") }

// readVarint reads a varint; a value past 2^53 only needs to be "large".
func (c *cursor) readVarint() (uint64, error) {
	var result uint64
	for i := 0; i < 10; i++ {
		if c.pos >= len(c.body) {
			return 0, malformedProto()
		}
		b := c.body[c.pos]
		c.pos++
		result |= uint64(b&0x7f) << (7 * uint(i))
		if b < 0x80 {
			return result, nil
		}
	}
	return 0, malformedProto()
}

// scanLengthDelimited skips one length-delimited field, or counts and recurses when it is a known message.
func (c *cursor) scanLengthDelimited(t *msgType, field uint64, end, depth int) error {
	length, err := c.readVarint()
	if err != nil {
		return err
	}
	if length > math.MaxInt32 {
		return malformedProto()
	}
	size := int(length)
	if size > end-c.pos {
		return malformedProto()
	}
	child, ok := t.children[field]
	if !ok {
		c.pos += size
		return nil
	}
	if err := c.c.count(child.kind); err != nil {
		return err
	}
	return c.scanMessage(child, c.pos+size, depth+1)
}

// scanMessage scans the fields of one message in [c.pos, end), recursing into the known message fields.
func (c *cursor) scanMessage(t *msgType, end, depth int) error {
	if depth > maxMessageDepth {
		return reject("attribute value is nested too deeply")
	}
	for c.pos < end {
		tag, err := c.readVarint()
		if err != nil {
			return err
		}
		switch tag % 8 {
		case 0:
			_, err = c.readVarint()
		case 1:
			c.pos += 8
		case 5:
			c.pos += 4
		case 2:
			err = c.scanLengthDelimited(t, tag/8, end, depth)
		default:
			err = malformedProto()
		}
		if err != nil {
			return err
		}
		if c.pos > end {
			return malformedProto()
		}
	}
	return nil
}

// scanProtobuf counts the messages of a protobuf ExportTraceServiceRequest by its wire format.
func scanProtobuf(body []byte, l Limits) error {
	c := &cursor{body: body, c: &counters{limits: kindLimits(l), max: l.MaxElements}}
	return c.scanMessage(tRequest, len(body), 1)
}

// assertElementBudget returns TooLarge over MaxElements elements or a per-kind cap, and a Rejection for malformed
// protobuf. It is linear in the body size, with no allocation per element.
func assertElementBudget(body []byte, format WireFormat, l Limits) error {
	if format == FormatJSON {
		return scanJSON(body, l)
	}
	return scanProtobuf(body, l)
}
