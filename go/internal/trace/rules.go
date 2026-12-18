package trace

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Rules of the trace and span reads: the sort options, the cursor, the time window, the page shape and the refs. No
// I/O: repo.go runs the SQL and service.go orchestrates.

// ErrInvalidQuery is a query or cursor that does not parse or does not match the request (a 400).
var ErrInvalidQuery = errors.New("invalid trace query")

// ErrSortWindowTooLong is a span sort that no index serves, asked over a window of more than a day. Trace sorts have no
// such limit: they order the newest SortScopeTraces traces.
var ErrSortWindowTooLong = errors.New("this sort needs a window of at most 1 day")

const (
	// MaxWindow is the longest received window a trace or span read accepts (the range picker offers up to 90 days).
	MaxWindow = 366 * 24 * time.Hour
	// MaxUnindexedSortWindow is the longest window accepted with a span sort that no index serves: only newest and oldest
	// follow the received-time index, every other span sort reads and sorts every row of the window.
	MaxUnindexedSortWindow = 24 * time.Hour
	// DefaultWindow is the window of a read with no from and to.
	DefaultWindow = 24 * time.Hour
)

// Type says what a page lists.
type Type string

// The two lists.
const (
	TypeSpan  Type = "span"
	TypeTrace Type = "trace"
)

// SpanSorts and TraceSorts are the values of the sort parameter, in the order of the contract.
var (
	SpanSorts = []string{
		"newest", "oldest", "duration_desc", "duration_asc", "name_asc", "name_desc", "service_asc", "service_desc",
		"status_asc", "status_desc",
	}
	TraceSorts = []string{
		"newest", "oldest", "duration_desc", "duration_asc", "name_asc", "name_desc", "service_asc", "service_desc",
		"spans_asc", "spans_desc", "errors_asc", "errors_desc",
	}
)

// Query is a validated spans or traces query as the transport read it.
type Query struct {
	Type    Type
	Sort    string
	From    string // RFC 3339 with an offset, or empty
	To      string
	Q       string
	Service string
	Status  string
	TraceID string
	SpanID  string // spans only
	Cursor  string
	Limit   int32
	// Which of the optional parameters were present: an empty value is a value (it changes the filter digest).
	HasQ, HasService, HasStatus, HasTraceID, HasSpanID bool
}

// Filters are the optional filters of a query as the SQL takes them; nil means no filter (an empty value is none).
type Filters struct {
	TraceID, SpanID, Service, Status, Term *string
}

var likeEscape = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Filters returns the filters of the query: the search text becomes an ILIKE pattern with its wildcards escaped.
func (q Query) Filters() Filters {
	var f Filters
	set := func(dst **string, v string) {
		if v != "" {
			*dst = &v
		}
	}
	set(&f.TraceID, q.TraceID)
	if q.Type == TypeSpan {
		set(&f.SpanID, q.SpanID)
	}
	set(&f.Service, q.Service)
	set(&f.Status, q.Status)
	if q.Q != "" {
		term := "%" + likeEscape.Replace(q.Q) + "%"
		f.Term = &term
	}
	return f
}

// Unfiltered is true when no filter narrows the spans of a trace page.
func (f Filters) Unfiltered() bool {
	return f.TraceID == nil && f.Service == nil && f.Status == nil && f.Term == nil
}

// KeyKind is the kind of value a sort orders by and its cursor holds.
type KeyKind string

// The kinds of sort key.
const (
	KeyTimestamp KeyKind = "timestamp"
	KeyNumber    KeyKind = "number"
	KeyStatus    KeyKind = "status"
	KeyText      KeyKind = "text"
)

// KindOf is the kind of cursor key a sort uses.
func KindOf(sort string) KeyKind {
	switch {
	case sort == "newest" || sort == "oldest":
		return KeyTimestamp
	case strings.HasPrefix(sort, "name_") || strings.HasPrefix(sort, "service_"):
		return KeyText
	case strings.HasPrefix(sort, "status_"):
		return KeyStatus
	}
	return KeyNumber
}

// Ascending is true for the sorts that read the rows from the lowest value up.
func Ascending(sort string) bool { return sort == "oldest" || strings.HasSuffix(sort, "_asc") }

// SortField is the field a sort orders by: received, duration, name, service, status, spans or errors.
func SortField(sort string) string {
	switch sort {
	case "newest", "oldest":
		return "received"
	}
	field, _, _ := strings.Cut(sort, "_")
	return field
}

// Indexed is true for the sorts that follow the received-time index.
func Indexed(sort string) bool { return sort == "newest" || sort == "oldest" }

var (
	refPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)
	hexDigest     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	cursorPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	datetimeRE    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$`)
)

// IsRef is true for a hashed ref (22 base64url characters).
func IsRef(s string) bool { return refPattern.MatchString(s) }

// ParseDatetime reads an ISO 8601 date-time with an optional offset, the way a JavaScript ISO date-time check does.
func ParseDatetime(s string) (time.Time, bool) {
	if !datetimeRE.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// ISOMicros is a timestamp as ISO 8601 UTC text with at least milliseconds and up to microseconds, trailing zeros
// beyond the third digit dropped: the form the cursors and the lists carry.
func ISOMicros(t time.Time) string {
	t = t.UTC()
	digits := fmt.Sprintf("%06d", t.Nanosecond()/1000)
	for len(digits) > 3 && strings.HasSuffix(digits, "0") {
		digits = digits[:len(digits)-1]
	}
	return t.Format("2006-01-02T15:04:05") + "." + digits + "Z"
}

// Window is the received-time range of a read: From inclusive, To exclusive.
type Window struct {
	From, To time.Time
}

// Strings are the window as the cursor and the page carry it.
func (w Window) Strings() (from, to string) { return wire.ISO(w.From), wire.ISO(w.To) }

// Cursor key and anchor ------------------------------------------------------------------------------------------

// Key is the sort value of the last row of a page, as a cursor holds it.
type Key struct {
	Kind KeyKind
	// Timestamp is the ISO text of a received time; Status the status; Fingerprint the sha256 of a text value (nil: null).
	Timestamp   string
	Status      string
	Fingerprint *string
	// Number is the value of a number key; NumberNull says it is null.
	Number     float64
	NumberNull bool
}

type cursorFields struct {
	version       int
	environmentID string
	typ           Type
	window        [2]string
	// v1
	filters string
	value   any // string, float64 or nil
	ref     string
	// v2
	filterDigest string
	sort         string
	key          Key
	traceRef     string
	spanRef      string
}

// Anchor is the position a cursor names: the sort value and the ref (the span ref, or the trace ref of a trace page)
// of the row the page continues after.
type Anchor struct {
	// Has is false without a cursor.
	Has bool
	Ref string
	// Null says the sort value is null.
	Null bool
	// At is the value of a timestamp sort, Num of a number sort, Txt of a status or text sort.
	At  time.Time
	Num float64
	Txt string
	// IsTime says that the value is a time (the sort is received-time based) and gives the bound on received_at.
	IsTime bool
}

// Plan is what is decided before any read: the cursor, the window and the filter digest.
type Plan struct {
	Type         Type
	Window       Window
	Limit        int32
	FilterDigest string
	cursor       *cursorFields
}

func bad() error { return ErrInvalidQuery }

// jsString quotes s as JSON.stringify does (no HTML escaping, U+2028 and U+2029 kept). Go's encoder always escapes
// those two, and replacing the escape in its output would also hit a literal backslash before "u2028", so they are cut
// out of the text and written as they are.
func jsString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	start := 0
	for i, r := range s {
		if r == '\u2028' || r == '\u2029' {
			b.WriteString(quoteBody(s[start:i]))
			b.WriteRune(r)
			start = i + utf8.RuneLen(r)
		}
	}
	b.WriteString(quoteBody(s[start:]))
	b.WriteByte('"')
	return b.String()
}

// quoteBody is s as the inside of a JSON string, without HTML escaping.
func quoteBody(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return ""
	}
	out := strings.TrimSuffix(b.String(), "\n")
	return out[1 : len(out)-1]
}

func jsOptional(present bool, s string) string {
	if !present {
		return "null"
	}
	return jsString(s)
}

// Digest is the hash of the filters of a query (the cursor is bound to it).
func Digest(q Query) string {
	text := "[" + jsString(string(q.Type)) + "," + jsOptional(q.HasQ, q.Q) + "," + jsOptional(q.HasService, q.Service) +
		"," + jsOptional(q.HasStatus, q.Status) + "," + jsOptional(q.HasTraceID, q.TraceID) + "," +
		jsOptional(q.Type == TypeSpan && q.HasSpanID, q.SpanID) + "]"
	return sha256Hex(text)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// binding is JSON.stringify of the query without the cursor, from, to and limit, in the key order clients already use in issued cursors.
func binding(q Query) string {
	var parts []string
	add := func(present bool, key, value string) {
		if present {
			parts = append(parts, jsString(key)+":"+jsString(value))
		}
	}
	add(q.HasQ, "q", q.Q)
	add(q.HasService, "service", q.Service)
	add(q.HasStatus, "status", q.Status)
	add(q.HasTraceID, "traceId", q.TraceID)
	add(true, "sort", q.Sort)
	add(q.Type == TypeSpan && q.HasSpanID, "spanId", q.SpanID)
	return "{" + strings.Join(parts, ",") + "}"
}

// PlanQuery validates the cursor and the window of a query. now is the clock.
func PlanQuery(environmentID string, q Query, now time.Time) (Plan, error) {
	parsed, err := parseCursor(environmentID, q)
	if err != nil {
		return Plan{}, err
	}
	var w Window
	if w.From, err = windowEdge(q.From, parsed, 0, now.Add(-DefaultWindow)); err != nil {
		return Plan{}, err
	}
	if w.To, err = windowEdge(q.To, parsed, 1, now); err != nil {
		return Plan{}, err
	}
	if parsed != nil {
		from, to := w.Strings()
		if from != parsed.window[0] || to != parsed.window[1] {
			return Plan{}, bad()
		}
	}
	delta := w.To.Sub(w.From)
	if delta <= 0 || delta > MaxWindow {
		return Plan{}, bad()
	}
	if q.Type == TypeSpan && !Indexed(q.Sort) && delta > MaxUnindexedSortWindow {
		return Plan{}, ErrSortWindowTooLong
	}
	return Plan{Type: q.Type, Window: w, Limit: q.Limit, FilterDigest: Digest(q), cursor: parsed}, nil
}

// windowEdge is one edge of the window: the query's own, else the cursor's (edge is 0 for from, 1 for to), else fallback.
func windowEdge(text string, parsed *cursorFields, edge int, fallback time.Time) (time.Time, error) {
	switch {
	case text != "":
		t, ok := ParseDatetime(text)
		if !ok {
			return time.Time{}, bad()
		}
		return t.UTC().Truncate(time.Millisecond), nil
	case parsed != nil:
		return mustTime(parsed.window[edge]), nil
	}
	return fallback.UTC().Truncate(time.Millisecond), nil
}

func mustTime(s string) time.Time {
	t, _ := ParseDatetime(s)
	return t.UTC()
}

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

// TextCursor is a cursor that anchors on a text sort value, which is read from the database.
type TextCursor struct {
	TraceRef, SpanRef string
	Fingerprint       *string
}

// TextCursorOf is the cursor of a plan when it anchors on a text sort value.
func (p Plan) TextCursorOf() (TextCursor, bool) {
	c := p.cursor
	if c == nil || c.version != 2 || c.key.Kind != KeyText {
		return TextCursor{}, false
	}
	return TextCursor{TraceRef: c.traceRef, SpanRef: c.spanRef, Fingerprint: c.key.Fingerprint}, true
}

// AnchorOf is the position the cursor of a plan names. text is the stored text sort value of a text-anchored cursor
// (zero or one row from the database, see TextCursorOf): its fingerprint must match the cursor's.
func (p Plan) AnchorOf(text []*string) (Anchor, error) {
	c := p.cursor
	if c == nil {
		return Anchor{}, nil
	}
	if c.version == 1 {
		return legacyAnchor(c), nil
	}
	a := Anchor{Has: true, Ref: c.traceRef}
	if p.Type == TypeSpan {
		a.Ref = c.spanRef
	}
	switch c.key.Kind {
	case KeyTimestamp:
		t, _ := ParseDatetime(c.key.Timestamp)
		a.At, a.IsTime = t.UTC(), true
	case KeyNumber:
		a.Num, a.Null = c.key.Number, c.key.NumberNull
	case KeyStatus:
		a.Txt = c.key.Status
	case KeyText:
		if err := anchorText(&a, c.key.Fingerprint, text); err != nil {
			return Anchor{}, err
		}
	}
	return a, nil
}

// legacyAnchor is the anchor of a version 1 cursor, which holds the sort value itself.
func legacyAnchor(c *cursorFields) Anchor {
	a := Anchor{Has: true, Ref: c.ref}
	switch v := c.value.(type) {
	case nil:
		a.Null = true
	case float64:
		a.Num = v
	case string:
		t, _ := parseDate(v)
		a.At, a.IsTime = t.UTC(), true
	}
	return a
}

// anchorText sets the text sort value of a on the stored one, after it checks the fingerprint of the cursor.
func anchorText(a *Anchor, want *string, text []*string) error {
	if len(text) != 1 {
		return bad()
	}
	stored := text[0]
	var fp *string
	if stored != nil {
		h := sha256Hex(*stored)
		fp = &h
	}
	if (fp == nil) != (want == nil) || (fp != nil && *fp != *want) {
		return bad()
	}
	if stored == nil {
		a.Null = true
	} else {
		a.Txt = *stored
	}
	return nil
}

// EncodeCursor is the cursor of the page after the row of the page's type that ends it: its sort key and its refs.
func EncodeCursor(environmentID string, typ Type, p Plan, sort string, key Key, traceRef, spanRef string) string {
	from, to := p.Window.Strings()
	var b strings.Builder
	b.WriteString(`{"v":2,"environmentId":` + jsString(environmentID) + `,"type":` + jsString(string(typ)))
	b.WriteString(`,"window":{"from":` + jsString(from) + `,"to":` + jsString(to) + `},"filterDigest":` + jsString(p.FilterDigest))
	b.WriteString(`,"sort":` + jsString(sort) + `,"key":` + key.json() + `,"traceRef":` + jsString(traceRef))
	if spanRef != "" {
		b.WriteString(`,"spanRef":` + jsString(spanRef))
	}
	b.WriteString("}")
	return base64.RawURLEncoding.EncodeToString([]byte(b.String()))
}

func (k Key) json() string {
	switch k.Kind {
	case KeyTimestamp:
		return `{"kind":"timestamp","value":` + jsString(k.Timestamp) + `}`
	case KeyStatus:
		return `{"kind":"status","value":` + jsString(k.Status) + `}`
	case KeyText:
		if k.Fingerprint == nil {
			return `{"kind":"text","fingerprint":null}`
		}
		return `{"kind":"text","fingerprint":` + jsString(*k.Fingerprint) + `}`
	}
	if k.NumberNull {
		return `{"kind":"number","value":null}`
	}
	return `{"kind":"number","value":` + jsNumber(k.Number) + `}`
}

// exponentPadding is the zero Go puts before a one-digit exponent (1e-07), which JavaScript does not write (1e-7).
var exponentPadding = regexp.MustCompile(`e([+-])0(\d)$`)

// jsNumber is a number as JavaScript's Number#toString writes it.
func jsNumber(f float64) string {
	out, _ := json.Marshal(f)
	return exponentPadding.ReplaceAllString(string(out), "e$1$2")
}

// SortValue is the sort value of the last row of a page, as the read returns it.
type SortValue struct {
	Time   time.Time
	Num    *float64
	Text   *string
	Status string
}

// MakeKey is the cursor key of the sort value of the last row of a page.
func MakeKey(sort string, v SortValue) Key {
	switch KindOf(sort) {
	case KeyTimestamp:
		return Key{Kind: KeyTimestamp, Timestamp: ISOMicros(v.Time)}
	case KeyNumber:
		if v.Num == nil {
			return Key{Kind: KeyNumber, NumberNull: true}
		}
		return Key{Kind: KeyNumber, Number: *v.Num}
	case KeyStatus:
		return Key{Kind: KeyStatus, Status: v.Status}
	}
	k := Key{Kind: KeyText}
	if v.Text != nil {
		h := sha256Hex(*v.Text)
		k.Fingerprint = &h
	}
	return k
}

// Refs ----------------------------------------------------------------------------------------------------------

// SpanLink is the pair of hashed refs that opens one received span in the trace explorer.
type SpanLink struct {
	TraceRef string `json:"traceRef"`
	SpanRef  string `json:"spanRef"`
}

// SpanLinkOf is the link of a span.
func SpanLinkOf(environmentID, traceID, spanID string) SpanLink {
	return SpanLink{TraceRef: wire.StableRef(environmentID, traceID), SpanRef: wire.StableRef(environmentID, traceID, spanID)}
}

// TurnRefOf is the ref of a turn: the natural key of its trace and root span.
func TurnRefOf(traceID, rootSpanID string) string { return traceID + "-" + rootSpanID }

// ConversationRefOf is the hashed ref of a conversation key.
func ConversationRefOf(environmentID, key string) string { return wire.StableRef(environmentID, key) }

// Read models (the wire shapes of the contract) --------------------------------------------------------------------

// SpanSummary is a received span as the lists show it.
type SpanSummary struct {
	TraceRef     string   `json:"traceRef"`
	SpanRef      string   `json:"spanRef"`
	TraceID      string   `json:"traceId"`
	SpanID       string   `json:"spanId"`
	ParentSpanID *string  `json:"parentSpanId" nullable:"true"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	ServiceName  *string  `json:"serviceName" nullable:"true"`
	ScopeName    *string  `json:"scopeName" nullable:"true"`
	ScopeVersion *string  `json:"scopeVersion" nullable:"true"`
	StartedAt    *string  `json:"startedAt" nullable:"true" format:"date-time"`
	EndedAt      *string  `json:"endedAt" nullable:"true" format:"date-time"`
	ReceivedAt   string   `json:"receivedAt" format:"date-time"`
	DurationMs   *float64 `json:"durationMs" nullable:"true"`
	Status       string   `json:"status"`
}

// Summary is a trace as the lists show it.
type Summary struct {
	TraceRef       string   `json:"traceRef"`
	TraceID        string   `json:"traceId"`
	FirstStartedAt *string  `json:"firstStartedAt" nullable:"true" format:"date-time"`
	LastEndedAt    *string  `json:"lastEndedAt" nullable:"true" format:"date-time"`
	LastReceivedAt string   `json:"lastReceivedAt" format:"date-time"`
	DurationMs     *float64 `json:"durationMs" nullable:"true"`
	SpanCount      int      `json:"spanCount"`
	ErrorCount     int      `json:"errorCount"`
	RootCount      int      `json:"rootCount"`
	ServiceNames   []string `json:"serviceNames" nullable:"false"`
	// SpanNames are the sorted distinct span names (not the title: see Name).
	SpanNames []string `json:"spanNames" nullable:"false"`
	// Name is the title of the trace: its root span's name, else its earliest span's.
	Name string `json:"name"`
}

// Indexing is where the span projection of a chain stands.
type Indexing struct {
	State string `json:"state" enum:"ready,building"`
}

// WindowOut is the window of a page.
type WindowOut struct {
	From string `json:"from" format:"date-time"`
	To   string `json:"to" format:"date-time"`
}

// SpanPage is a page of spans.
type SpanPage struct {
	Items      []SpanSummary `json:"items" nullable:"false"`
	NextCursor *string       `json:"nextCursor" nullable:"true" minLength:"1"`
	Indexing   Indexing      `json:"indexing"`
	Window     WindowOut     `json:"window"`
}

// SortScopeTraces is the most traces a sort other than newest and oldest orders: the newest ones of the window, by
// their latest receipt.
const SortScopeTraces = 10_000

// SortScope tells how much of the window the sort of a page of traces covered.
type SortScope struct {
	// Limited is true when the sort ordered only some of the traces of the window: the newest Among of them (by the
	// latest receipt; with filters, by the latest receipt of a span that matches), or fewer when Truncated is also true.
	// It is false when the sort ordered every trace of the window, and always for the newest and oldest sorts.
	Limited bool `json:"limited" doc:"The sort ordered only the newest 'among' traces of the window, or fewer when truncated is also true."`
	// Among is the most traces a sort other than newest and oldest orders (SortScopeTraces).
	Among int `json:"among" doc:"The most traces a sort other than newest and oldest orders."`
	// Truncated is true when the read stopped at its row budget. For newest and oldest the page may be shorter than
	// asked: the items are correct and in order, and the cursor continues. For another sort (with Limited) the sort
	// ordered only the traces the budget allowed reading, fewer than Among.
	Truncated bool `json:"truncated" doc:"The read hit its row budget. Newest and oldest: the page may be shorter than asked, nextCursor continues. Other sorts (limited is true too): only the traces read were ordered, fewer than 'among'."`
}

// Page is a page of traces.
type Page struct {
	Items      []Summary `json:"items" nullable:"false"`
	NextCursor *string   `json:"nextCursor" nullable:"true" minLength:"1"`
	Indexing   Indexing  `json:"indexing"`
	Window     WindowOut `json:"window"`
	SortScope  SortScope `json:"sortScope"`
}

// TurnLink is a turn that came from a span of the trace, for the way back.
type TurnLink struct {
	Ref             string  `json:"ref"`
	SpanRef         string  `json:"spanRef"`
	ConversationRef *string `json:"conversationRef" nullable:"true"`
	Seq             *int    `json:"seq" nullable:"true"`
}

// StepLink is a pipeline step that came from a span of the trace.
type StepLink struct {
	SpanRef string  `json:"spanRef"`
	RunRef  string  `json:"runRef"`
	RunName *string `json:"runName" nullable:"true"`
}

// Links are the turns and pipeline steps that came from spans of one trace.
type Links struct {
	Turns []TurnLink `json:"turns" nullable:"false"`
	Steps []StepLink `json:"steps" nullable:"false"`
}

// Detail is one trace with its bounded spans.
type Detail struct {
	Summary            Summary       `json:"summary"`
	Spans              []SpanSummary `json:"spans" nullable:"false"`
	Truncated          bool          `json:"truncated"`
	MissingParentCount int           `json:"missingParentCount"`
	Observation        string        `json:"observation" enum:"observed"`
	Links              Links         `json:"links"`
}
