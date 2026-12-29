package export

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/operationaccess"
)

// FormatVersion is the version of the export format; it changes when a line changes in a way readers must know.
const FormatVersion = 1

// PageSize is the rows of one page: one short read-only transaction each.
const PageSize = 1000

// PageBytes is the text of one page of stored values: it ends with the value that reaches it, so that values rebuilt
// from their contents cannot make a page of any size.
const PageBytes = 8 << 20

// sizesBatch is the values of a page whose sizes are read at a time.
const sizesBatch = 100

// TombstonePayload is the payload of a ledger row that was erased, or that is shown as erased.
const TombstonePayload = `{"redacted":true}`

// ProjectRef is the project the manifest names.
type ProjectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// EnvironmentRef is an environment the manifest names.
type EnvironmentRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ManifestLine is the first line: the format version, the project, its environments and when the export started.
type ManifestLine struct {
	Type          string           `json:"type"`
	FormatVersion int              `json:"format_version"`
	Project       ProjectRef       `json:"project"`
	Environments  []EnvironmentRef `json:"environments"`
	ExportedAt    string           `json:"exported_at"`
}

// EventLine is one row of the evidence ledger, as stored (hashes included, so the chain can be verified). A tombstone,
// or a row of an erasure that is still in its grace period, has the payload `{"redacted":true}` and no ids or time.
type EventLine struct {
	Type          string          `json:"type"`
	EnvironmentID string          `json:"environment_id"`
	Seq           int64           `json:"seq"`
	Kind          string          `json:"kind"`
	ReceivedAt    string          `json:"received_at"`
	EventTime     *string         `json:"event_time"`
	TraceID       *string         `json:"trace_id"`
	SpanID        *string         `json:"span_id"`
	Payload       json.RawMessage `json:"payload"`
	Hash          string          `json:"hash"`
	PrevHash      *string         `json:"prev_hash"`
	ContentHash   string          `json:"content_hash"`
	RedactedAt    *string         `json:"redacted_at"`
}

// TextLine is one stored value: a row of span_text or, for a split value, its contents put back together. Value is null
// once the text expired or was not kept.
type TextLine struct {
	Type          string  `json:"type"`
	EnvironmentID string  `json:"environment_id"`
	Seq           int64   `json:"seq"`
	TraceID       string  `json:"trace_id"`
	SpanID        string  `json:"span_id"`
	Location      string  `json:"location"`
	Position      int32   `json:"position"`
	Key           string  `json:"key"`
	Value         *string `json:"value"`
	Bytes         int32   `json:"bytes"`
	Truncated     bool    `json:"truncated"`
	ReceivedAt    string  `json:"received_at"`
	ExpiredAt     *string `json:"expired_at"`
}

// Counts are the lines of each type that were written.
type Counts struct {
	Event      int `json:"event"`
	Text       int `json:"text"`
	ScoreField int `json:"score_field"`
	Score      int `json:"score"`
}

// EndLine is the last line: a file without it is incomplete.
type EndLine struct {
	Type   string `json:"type"`
	Counts Counts `json:"counts"`
}

// EventColumns is the CSV header of `type=events`: the fields of an event line, in order.
var EventColumns = []string{
	"environment_id", "seq", "kind", "received_at", "event_time", "trace_id", "span_id",
	"hash", "prev_hash", "content_hash", "redacted_at", "payload",
}

// TextColumns is the CSV header of `type=text`: the fields of a text line, in order.
var TextColumns = []string{
	"environment_id", "seq", "trace_id", "span_id", "location", "position", "key", "value",
	"bytes", "truncated", "received_at", "expired_at",
}

// EventCells are the CSV values of an event line, in EventColumns order. The payload is its compact JSON text.
func EventCells(l EventLine) []any {
	var payload bytes.Buffer
	if json.Compact(&payload, l.Payload) != nil {
		payload.Reset()
		payload.Write(l.Payload)
	}
	return []any{
		l.EnvironmentID, l.Seq, l.Kind, l.ReceivedAt, l.EventTime, l.TraceID, l.SpanID,
		l.Hash, l.PrevHash, l.ContentHash, l.RedactedAt, payload.String(),
	}
}

// TextCells are the CSV values of a text line, in TextColumns order.
func TextCells(l TextLine) []any {
	return []any{
		l.EnvironmentID, l.Seq, l.TraceID, l.SpanID, l.Location, l.Position, l.Key, l.Value,
		l.Bytes, l.Truncated, l.ReceivedAt, l.ExpiredAt,
	}
}

// csvField is one CSV field (RFC 4180): quoted when it holds a quote, comma, CR or LF; nil is empty. A text that
// starts with `=`, `+`, `-`, `@`, TAB or CR, after any leading white space, is prefixed with `'` so a spreadsheet does
// not run it as a formula (CSV injection). Numbers are exported as they are. The prefix changes the value, so CSV is
// for reading and NDJSON is the lossless format.
func csvField(value any) string {
	var text string
	switch v := value.(type) {
	case nil:
		return ""
	case *string:
		if v == nil {
			return ""
		}
		text = *v
	case string:
		text = v
	case int64:
		return strconv.FormatInt(v, 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case *float64:
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'g', -1, 64)
	case bool:
		text = strconv.FormatBool(v)
	default:
		return ""
	}
	if formulaLike(text) {
		text = "'" + text
	}
	if strings.ContainsAny(text, "\",\r\n") {
		return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
	}
	return text
}

// formulaLike reports whether a spreadsheet could read text as a formula.
func formulaLike(text string) bool {
	if text == "" {
		return false
	}
	if strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		return true
	}
	trimmed := operationaccess.JSTrim(text) // the white space of String#trimStart, not unicode.IsSpace
	return trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))
}

// CSVRecord is one CSV record of cells, CRLF-terminated.
func CSVRecord(cells []any) string {
	fields := make([]string, len(cells))
	for i, c := range cells {
		fields[i] = csvField(c)
	}
	return strings.Join(fields, ",") + "\r\n"
}

// Query is the validated query of the export.
type Query struct {
	// CSV is true for `format=csv`; the default is NDJSON.
	CSV bool
	// Type is "events", "text", "score_fields" or "scores" (required for CSV, empty otherwise).
	Type string
}

// QueryIssue is one problem with the query string.
type QueryIssue struct {
	Field   string
	Message string
}

// ParseQuery validates `format` and `type`. A repeated or unknown value is an issue, as is `format=csv` without a type.
func ParseQuery(values map[string][]string) (Query, []QueryIssue) {
	var q Query
	var issues []QueryIssue
	one := func(name string, allowed ...string) (string, bool) {
		vs, ok := values[name]
		if !ok {
			return "", true
		}
		if len(vs) == 1 {
			if slices.Contains(allowed, vs[0]) {
				return vs[0], true
			}
		}
		issues = append(issues, QueryIssue{name, `expected value to be one of "` + strings.Join(allowed, ", ") + `"`})
		return "", false
	}
	format, formatOK := one("format", "ndjson", "csv")
	typ, typeOK := one("type", "events", "text", "score_fields", "scores")
	q.CSV, q.Type = format == "csv", typ
	if formatOK && typeOK && q.CSV && q.Type == "" {
		issues = append(issues, QueryIssue{"type", "format=csv requires type=events|text|score_fields|scores"})
	}
	return q, issues
}
