package harness

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// ExportFormatVersion is the version of the export format the lines declare in their manifest.
const ExportFormatVersion = 1

// ExportLine is a line of the NDJSON export of a project (GET /api/v1/projects/{id}/export): the union of the fields of
// the six types (manifest, event, text, score_field, score, end). A field of another type than the line's stays at its zero value. A
// nullable field is a pointer, and Payload is the raw JSON of an event line.
type ExportLine struct {
	Type string `json:"type"`

	// manifest
	FormatVersion int              `json:"format_version"`
	Project       ExportProject    `json:"project"`
	Environments  []ExportEnvEntry `json:"environments"`
	ExportedAt    string           `json:"exported_at"`

	// event and text
	EnvironmentID string  `json:"environment_id"`
	Seq           int     `json:"seq"`
	TraceID       *string `json:"trace_id"`
	SpanID        *string `json:"span_id"`
	ReceivedAt    string  `json:"received_at"`

	// event
	Kind        string          `json:"kind"`
	EventTime   *string         `json:"event_time"`
	Payload     json.RawMessage `json:"payload"`
	Hash        string          `json:"hash"`
	PrevHash    *string         `json:"prev_hash"`
	ContentHash string          `json:"content_hash"`
	RedactedAt  *string         `json:"redacted_at"`

	// text
	Location  string  `json:"location"`
	Position  int     `json:"position"`
	Key       string  `json:"key"`
	Value     *string `json:"value"`
	Bytes     int     `json:"bytes"`
	Truncated bool    `json:"truncated"`
	ExpiredAt *string `json:"expired_at"`

	// score_field and score (both have an id; a score also has an environment_id, a trace_id and a span_id)
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	FieldID       string   `json:"field_id"`
	ValueNum      *float64 `json:"value_num"`
	ValueText     *string  `json:"value_text"`
	Comment       *string  `json:"comment"`
	Source        string   `json:"source"`
	Author        *string  `json:"author"`
	CreatedAt     string   `json:"created_at"`
	SupersededAt  *string  `json:"superseded_at"`
	TextExpiredAt *string  `json:"text_expired_at"`

	// ConversationRef is set, and TraceID null, on the score line of a whole conversation.
	ConversationRef *string `json:"conversation_ref"`

	// end
	Counts ExportCounts `json:"counts"`
}

// ExportProject is the project of the manifest line.
type ExportProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// ExportEnvEntry is an environment of the manifest line.
type ExportEnvEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ExportCounts is the number of lines of each type the end line says were written.
type ExportCounts struct {
	Event      int `json:"event"`
	Text       int `json:"text"`
	ScoreField int `json:"score_field"`
	Score      int `json:"score"`
}

// fieldKind is the JSON type a field of an export line has.
type fieldKind int

const (
	kindString fieldKind = iota
	kindInt
	kindBool
	kindTime
	kindAny
)

// field is a required field of an export line; a nullable one may be null.
type field struct {
	name     string
	kind     fieldKind
	nullable bool
}

// exportLineSpecs is the shape of every type of line, written from the spec of the export (the project export route):
// the fields a line must have, as "name:kind" with the kinds s (string), i (whole number), b (boolean), t (UTC time) and
// a (any value), and a trailing ? on a nullable field. A line may hold more fields.
var exportLineSpecs = map[string]string{
	"manifest": "format_version:i project:a environments:a exported_at:t",
	"event": "environment_id:s seq:i kind:s received_at:t event_time:t? trace_id:s? span_id:s? payload:a? hash:s prev_hash:s? " +
		"content_hash:s redacted_at:t?",
	"text": "environment_id:s seq:i trace_id:s span_id:s location:s position:i key:s value:s? bytes:i truncated:b received_at:t " +
		"expired_at:t?",
	"score_field": "id:s name:s value_type:s description:s position:i annotatable:b created_by:s? created_at:t archived_at:t?",
	"score": "environment_id:s id:s field_id:s trace_id:s? span_id:s? item_ref:s? value_num:a? value_text:s? comment:s? source:s " +
		"author:s? created_at:t superseded_at:t? text_expired_at:t?",
	"end": "counts:a",
}

// specKinds maps the kind letter of a spec to its kind.
var specKinds = map[string]fieldKind{"s": kindString, "i": kindInt, "b": kindBool, "t": kindTime, "a": kindAny}

// specFields parses the spec of a type of line.
func specFields(spec string) []field {
	var fields []field
	for item := range strings.FieldsSeq(spec) {
		name, kind, _ := strings.Cut(item, ":")
		kind, nullable := strings.CutSuffix(kind, "?")
		fields = append(fields, field{name: name, kind: specKinds[kind], nullable: nullable})
	}
	return fields
}

// isoTime is z.iso.datetime(): a UTC time with a Z, with optional fractional seconds.
var isoTime = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z$`)

// valueFits reports whether the JSON value raw is of the kind.
func valueFits(raw json.RawMessage, k fieldKind) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch k {
	case kindString:
		_, ok := v.(string)
		return ok
	case kindInt:
		n, ok := v.(float64)
		return ok && n == math.Trunc(n)
	case kindAny:
		return true
	case kindBool:
		_, ok := v.(bool)
		return ok
	case kindTime:
		s, ok := v.(string)
		return ok && isoTime.MatchString(s)
	}
	return true
}

// checkLine fails the test when the line does not have the shape of its type.
func checkLine(t testing.TB, text string, fields map[string]json.RawMessage, typ string) {
	t.Helper()
	spec, known := exportLineSpecs[typ]
	if !known {
		t.Fatalf("export line of an unknown type %q: %s", typ, text)
	}
	for _, f := range specFields(spec) {
		raw, present := fields[f.name]
		switch {
		case !present:
			t.Errorf("export %s line without %q: %s", typ, f.name, text)
		case bytes.Equal(raw, []byte("null")):
			if !f.nullable {
				t.Errorf("export %s line: %q is null: %s", typ, f.name, text)
			}
		case !valueFits(raw, f.kind):
			t.Errorf("export %s line: %q is not of its type: %s", typ, f.name, text)
		}
	}
	switch typ {
	case "manifest":
		checkManifest(t, text)
	case "end":
		checkCounts(t, text, fields)
	}
}

// checkManifest checks the nested objects of a manifest line: the format version, the project and the environments.
func checkManifest(t testing.TB, text string) {
	t.Helper()
	var m struct {
		Version      int                          `json:"format_version"`
		Project      map[string]json.RawMessage   `json:"project"`
		Environments []map[string]json.RawMessage `json:"environments"`
	}
	DecodeJSON(t, text, &m)
	if m.Version != ExportFormatVersion {
		t.Errorf("manifest format_version %d, want %d", m.Version, ExportFormatVersion)
	}
	checkStrings(t, text, "project", m.Project, "id", "name", "slug")
	if m.Environments == nil {
		t.Errorf("manifest without the environments list: %s", text)
	}
	for _, env := range m.Environments {
		checkStrings(t, text, "environment", env, "id", "name")
	}
}

// checkStrings fails the test unless obj has every name as a string.
func checkStrings(t testing.TB, text, what string, obj map[string]json.RawMessage, names ...string) {
	t.Helper()
	for _, name := range names {
		if raw, ok := obj[name]; !ok || !valueFits(raw, kindString) {
			t.Errorf("manifest %s without the string %q: %s", what, name, text)
		}
	}
}

// checkCounts checks the counts of an end line: the number of lines of each type, whole and not negative.
func checkCounts(t testing.TB, text string, fields map[string]json.RawMessage) {
	t.Helper()
	var counts map[string]json.RawMessage
	DecodeJSON(t, string(fields["counts"]), &counts)
	for _, name := range []string{"event", "text", "score_field", "score"} {
		var n float64
		raw, ok := counts[name]
		if !ok || !valueFits(raw, kindInt) || json.Unmarshal(raw, &n) != nil || n < 0 {
			t.Errorf("end line: counts.%s is not a whole number from 0: %s", name, text)
		}
	}
}

// ExportLines downloads the export of a project as cred and decodes its lines (see ParseExportLines).
func ExportLines(t testing.TB, s *Server, cred Credential, projectID string) []ExportLine {
	t.Helper()
	r := Get(t, s, cred, "/api/v1/projects/"+projectID+"/export").RequireStatus(t, http.StatusOK)
	return ParseExportLines(t, string(r.Body))
}

// ParseExportLines decodes the NDJSON body of an export. Every line must have the shape of its type (manifest, event,
// text, score_field, score, end): the fields of the export format, with their types and their nullability.
func ParseExportLines(t testing.TB, body string) []ExportLine {
	t.Helper()
	var lines []ExportLine
	for text := range strings.SplitSeq(body, "\n") {
		if text == "" {
			continue
		}
		var fields map[string]json.RawMessage
		DecodeJSON(t, text, &fields)
		var l ExportLine
		DecodeJSON(t, text, &l)
		checkLine(t, text, fields, l.Type)
		lines = append(lines, l)
	}
	return lines
}
