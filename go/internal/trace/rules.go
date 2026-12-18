package trace

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
