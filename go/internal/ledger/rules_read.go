package ledger

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// The pure rules of the ledger reads: the query of an events page, its cursors, the timeline buckets and how a stored
// row becomes an event. No I/O.

// InvalidReadError is a read query, cursor or hash that does not parse or does not match the request (a 400).
type InvalidReadError struct {
	// Field is the query or path parameter at fault.
	Field  string
	Reason string
}

func (e *InvalidReadError) Error() string { return e.Field + ": " + e.Reason }

func invalid(field, reason string) error { return &InvalidReadError{Field: field, Reason: reason} }

// DefaultEventsLimit is the events of a page when the query names no limit.
const DefaultEventsLimit = 50

// DefaultTimelineBuckets is the buckets of a timeline when the query names no count.
const DefaultTimelineBuckets = 100

var (
	hashPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	cursorPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// maxTime stands for no upper bound of a received-time window.
var maxTime = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// EventsQuery is the validated query of an events page.
type EventsQuery struct {
	Limit int32
	// At and AtTime are where the page starts (at most one of them); Cursor continues a previous page.
	At       *int64
	AtTime   *time.Time
	From, To *time.Time
	Cursor   string
}

// RawEventsQuery is the query of an events page as it arrives: times as text, and an empty text for an absent value.
type RawEventsQuery struct {
	Limit    int32
	At       *int64
	AtTime   string
	From, To string
	Cursor   string
}

// ParseEventsQuery checks the query: the times parse, `from` is before `to`, and a cursor excludes `at` and `atTime`,
// which exclude each other.
func ParseEventsQuery(raw RawEventsQuery) (EventsQuery, error) {
	q := EventsQuery{Limit: raw.Limit, At: raw.At, Cursor: raw.Cursor}
	if q.Limit == 0 {
		q.Limit = DefaultEventsLimit
	}
	var err error
	for _, f := range []struct {
		field, text string
		into        **time.Time
	}{{"atTime", raw.AtTime, &q.AtTime}, {"from", raw.From, &q.From}, {"to", raw.To, &q.To}} {
		if *f.into, err = parseOptionalTime(f.field, f.text); err != nil {
			return EventsQuery{}, err
		}
	}
	starts := 0
	for _, set := range []bool{q.At != nil, q.AtTime != nil, q.Cursor != ""} {
		if set {
			starts++
		}
	}
	if starts > 1 {
		return EventsQuery{}, invalid(conflictField(q), "at, atTime and cursor exclude each other")
	}
	return q, CheckWindow(q.From, q.To)
}

// CheckWindow is an error when both bounds are set and `from` is not before `to`.
func CheckWindow(from, to *time.Time) error {
	if from != nil && to != nil && !from.Before(*to) {
		return invalid("from", "must be before to")
	}
	return nil
}

// parseOptionalTime reads an ISO 8601 date-time as UTC microseconds (the precision of the database); nil for no text.
func parseOptionalTime(field, text string) (*time.Time, error) {
	if text == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return nil, invalid(field, "must be an ISO 8601 date-time")
	}
	t = t.UTC().Truncate(time.Microsecond)
	return &t, nil
}

// ParseTime is parseOptionalTime for a time that must be there.
func ParseTime(field, text string) (time.Time, error) {
	t, err := parseOptionalTime(field, text)
	if err != nil {
		return time.Time{}, err
	}
	if t == nil {
		return time.Time{}, invalid(field, "is required")
	}
	return *t, nil
}

// Direction is which way a page goes from its cursor seq.
type Direction string

// The directions of a cursor: Older goes toward the floor, Newer toward the head.
const (
	Older Direction = "older"
	Newer Direction = "newer"
)

// cursor is what an opaque cursor holds: the environment it is for, the window it was made for, the way it goes and
// the seq it goes from (excluded).
type cursor struct {
	Version       int       `json:"v"`
	EnvironmentID string    `json:"e"`
	Window        string    `json:"w"`
	Direction     Direction `json:"d"`
	Seq           int64     `json:"s"`
}

// windowDigest tells two windows apart: a cursor only continues the window it came from.
func windowDigest(from, to *time.Time) string {
	h := sha256.New()
	for _, t := range []*time.Time{from, to} {
		if t != nil {
			h.Write([]byte(t.UTC().Format(time.RFC3339Nano)))
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// EncodeCursor is the opaque cursor that continues the page of the window from seq in the direction.
func EncodeCursor(environmentID string, q EventsQuery, dir Direction, seq int64) string {
	raw, err := json.Marshal(cursor{Version: 1, EnvironmentID: environmentID, Window: windowDigest(q.From, q.To), Direction: dir, Seq: seq})
	if err != nil {
		panic("ledger: encode cursor: " + err.Error()) // a struct of plain fields cannot fail to marshal
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodeCursor reads a cursor of the query: the way and the seq it goes from. A cursor of another environment or
// window, or one that does not parse, is an *InvalidReadError.
func DecodeCursor(environmentID string, q EventsQuery) (Direction, int64, error) {
	bad := invalid("cursor", "is not a cursor of this environment and window")
	if !cursorPattern.MatchString(q.Cursor) {
		return "", 0, bad
	}
	raw, err := base64.RawURLEncoding.DecodeString(q.Cursor)
	if err != nil {
		return "", 0, bad
	}
	var c cursor
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || dec.More() {
		return "", 0, bad
	}
	if c.Version != 1 || c.EnvironmentID != environmentID || c.Window != windowDigest(q.From, q.To) ||
		(c.Direction != Older && c.Direction != Newer) || c.Seq < 1 {
		return "", 0, bad
	}
	return c.Direction, c.Seq, nil
}

// EventSummary is a ledger event without its payload.
type EventSummary struct {
	Seq         int64
	Kind        string
	Hash        string
	PrevHash    *string
	ContentHash string
	ReceivedAt  time.Time
	EventTime   *time.Time
	TraceID     *string
	SpanID      *string
	// Redacted is true for a tombstone: the payload was erased and so were the ids.
	Redacted bool
}

// Event is one ledger event with the links of its chain and the payload as stored.
type Event struct {
	EventSummary
	// NextHash is the hash of the event after this one; nil at the head.
	NextHash *string
	// ResourceHash and ScopeHash are the content hashes of the resource and scope events of a span event.
	ResourceHash *string
	ScopeHash    *string
	// TraceRef and SpanRef are the refs of the span of a span event, the ones the Traces reads use.
	TraceRef *string
	SpanRef  *string
	Payload  json.RawMessage
}

// EventsPage is a page of events newest first, with the cursors toward both ends and where the chain stands.
type EventsPage struct {
	Events        []EventSummary
	OlderCursor   *string
	NewerCursor   *string
	Head          Head
	Floor         *Floor
	RetentionFrom *time.Time
}

// TimelineBucket is the events received in [Start, End).
type TimelineBucket struct {
	Start  time.Time
	End    time.Time
	Events int64
}

// Timeline is the event density of a window of the chain.
type Timeline struct {
	From          time.Time
	To            time.Time
	Buckets       []TimelineBucket
	Head          Head
	Floor         *Floor
	RetentionFrom *time.Time
}

// summaryOf maps the columns of a stored row to a summary. A tombstone has no ids and no event time.
func summaryOf(seq int64, kind, hash string, prevHash *string, contentHash string, receivedAt time.Time, eventTime *time.Time, traceID, spanID *string, redactedAt *time.Time) EventSummary {
	s := EventSummary{
		Seq: seq, Kind: kind, Hash: hash, PrevHash: prevHash, ContentHash: contentHash, ReceivedAt: receivedAt,
		EventTime: eventTime, TraceID: traceID, SpanID: spanID, Redacted: redactedAt != nil,
	}
	if s.Redacted {
		s.EventTime, s.TraceID, s.SpanID = nil, nil, nil
	}
	return s
}

// NormalizeHash is the hash of a lookup as lower-case hex, or an *InvalidReadError when it is not 64 hex characters.
func NormalizeHash(hash string) (string, error) {
	h := strings.ToLower(hash)
	if !hashPattern.MatchString(h) {
		return "", invalid("hash", "must be 64 hexadecimal characters")
	}
	return h, nil
}

// contentLinks are the content hashes a span payload names.
type contentLinks struct {
	ResourceHash *string `json:"resource_hash"`
	ScopeHash    *string `json:"scope_hash"`
}

// spanLinks is the resource and scope content hashes of a span event; nil for both when the event is not a span or
// its payload was erased.
func spanLinks(kind string, redacted bool, payload []byte) (resource, scope *string) {
	if kind != KindSpan || redacted {
		return nil, nil
	}
	var links contentLinks
	if err := json.Unmarshal(payload, &links); err != nil {
		return nil, nil
	}
	return links.ResourceHash, links.ScopeHash
}

// BucketBounds are the start of each bucket of [from, to) cut in equal widths of whole milliseconds (the precision
// of the API's date-times), the remainder spread so the last bucket ends at `to`. A window of fewer milliseconds than
// n gets one bucket per millisecond; one shorter than a millisecond gets none. The arithmetic is on Unix
// milliseconds, so no window the date-time type allows overflows.
func BucketBounds(from, to time.Time, n int) []time.Time {
	start, span := from.UnixMilli(), to.UnixMilli()-from.UnixMilli()
	if span < 1 {
		return nil
	}
	count := min(int64(n), span)
	step, rest := span/count, span%count
	bounds := make([]time.Time, count)
	for i := range bounds {
		k := int64(i)
		bounds[i] = time.UnixMilli(start + k*step + k*rest/count).UTC()
	}
	return bounds
}

// TimelineBuckets builds the buckets from their starts and the counts by bucket number (from 1).
func TimelineBuckets(bounds []time.Time, to time.Time, counts map[int]int64) []TimelineBucket {
	out := make([]TimelineBucket, len(bounds))
	for i, start := range bounds {
		end := to
		if i+1 < len(bounds) {
			end = bounds[i+1]
		}
		out[i] = TimelineBucket{Start: start, End: end, Events: counts[i+1]}
	}
	return out
}

// conflictField is the parameter that clashes with another start of the page: the cursor when there is one, else
// atTime (given together with at).
func conflictField(q EventsQuery) string {
	if q.Cursor != "" {
		return "cursor"
	}
	return "atTime"
}
