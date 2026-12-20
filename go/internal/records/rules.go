package records

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"time"
)

// The pure rules of the record detail: the keyset cursor of the writes, and what the spans around a write say.

const (
	// maxDepth is the most ancestors the walk up from a write follows (a guard nobody reaches).
	maxDepth = 64
	// maxStepsBelow is the most steps listed under one write.
	maxStepsBelow = 20
	// MaxReads is the most reads the page lists; the summary counts all of them.
	MaxReads = 10
)

// ErrInvalidCursor means a cursor is not one this endpoint emitted.
var ErrInvalidCursor = errors.New("records: invalid cursor")

// Position is the keyset position of a page of writes: the write time as Postgres prints it, the span row and the
// position of the record in the write.
type Position struct {
	Time string
	ID   int64
	Pos  int32
}

// cursorTime is a timestamptz as Postgres prints it (2026-11-18 18:24:05.729+00).
var cursorTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(\.\d{1,6})?[+-](0\d|1[0-5])(:[0-5]\d)?$`)

// timeLayouts are the forms of a printed timestamptz offset (whole hours, or with minutes).
var timeLayouts = []string{"2006-01-02 15:04:05.999999-07", "2006-01-02 15:04:05.999999-07:00"}

// ParseTime reads a cursor time; false when it is not an instant in the printed form.
func ParseTime(text string) (time.Time, bool) {
	if !cursorTime.MatchString(text) {
		return time.Time{}, false
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, text); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// EncodeCursor is the opaque cursor after a write: base64url of [time, "id.pos"].
func EncodeCursor(p Position) string {
	raw, err := json.Marshal([]string{p.Time, formatKey(p)})
	if err != nil { // strings always marshal
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func formatKey(p Position) string {
	return strconv.FormatInt(p.ID, 10) + "." + strconv.FormatInt(int64(p.Pos), 10)
}

var keyPattern = regexp.MustCompile(`^(\d+)\.(\d+)$`)

// DecodeCursor reads a cursor; ErrInvalidCursor for anything else (an old offset cursor included).
func DecodeCursor(cursor string) (Position, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return Position{}, ErrInvalidCursor
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil || len(parts) != 2 {
		return Position{}, ErrInvalidCursor
	}
	var at, key string
	if json.Unmarshal(parts[0], &at) != nil || json.Unmarshal(parts[1], &key) != nil {
		return Position{}, ErrInvalidCursor
	}
	m := keyPattern.FindStringSubmatch(key)
	if _, ok := ParseTime(at); !ok || m == nil {
		return Position{}, ErrInvalidCursor
	}
	var p Position
	p.Time = at
	if json.Unmarshal([]byte(m[1]), &p.ID) != nil || json.Unmarshal([]byte(m[2]), &p.Pos) != nil || p.ID <= 0 {
		return Position{}, ErrInvalidCursor
	}
	return p, nil
}

// Around is a span next to a write, with the columns the page reads.
type Around struct {
	TraceID      string
	SpanID       string
	ParentSpanID *string
	Name         string
	Kind         string
	Status       string
	StartedAt    *time.Time
	Seq          int64
	StepName     *string
	StepKind     *string
	StepAttempt  *int32
	ToolName     *string
	ServiceName  *string
	AppProtocol  *string
	AppOperation *string
	AppTarget    *string
	AppStatus    *int32
}

// IsStep reports whether the span is a step of the pipeline: it has a name and no other kind than generic.
func (a Around) IsStep() bool {
	return a.StepName != nil && (a.StepKind == nil || *a.StepKind == "generic")
}

// Failed is the outcome of a span as the page words it.
func (a Around) Failed() bool { return a.Status == "error" }

// AncestorsOf are the ancestors of a span, nearest first.
func AncestorsOf(spans map[string]Around, spanID string) []Around {
	var out []Around
	at := spans[spanID].ParentSpanID
	for at != nil && len(out) < maxDepth {
		parent, ok := spans[*at]
		if !ok {
			break
		}
		out = append(out, parent)
		at = parent.ParentSpanID
	}
	return out
}

// StepsBelow are the steps directly under a span, in start order, at most maxStepsBelow.
func StepsBelow(spans map[string]Around, spanID string) []Around {
	var out []Around
	for _, s := range spans {
		if s.ParentSpanID != nil && *s.ParentSpanID == spanID && s.IsStep() {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ta, tb := startText(a), startText(b); ta != tb {
			return ta < tb
		}
		return a.Seq < b.Seq
	})
	return out[:min(len(out), maxStepsBelow)]
}

func startText(a Around) string {
	if a.StartedAt == nil {
		return ""
	}
	return a.StartedAt.UTC().Format("2006-01-02T15:04:05.000000Z")
}

// StepsAbove are the steps among the ancestors, outermost first.
func StepsAbove(ancestors []Around) []Around {
	var out []Around
	for _, ancestor := range slices.Backward(ancestors) {
		if ancestor.IsStep() {
			out = append(out, ancestor)
		}
	}
	return out
}

// ToolAbove is the name of the nearest tool above the write, nil when there is none.
func ToolAbove(ancestors []Around) *string {
	for _, a := range ancestors {
		if a.ToolName != nil {
			return a.ToolName
		}
	}
	return nil
}

// Origin is the request a write served: the nearest SERVER ancestor with an HTTP method or an MCP tools/call.
type Origin struct {
	Span       Around
	Protocol   string
	Method     string
	Target     *string
	StatusCode *int32
}

// OriginOf is the origin of a write from its ancestors, nil when the trace shows none.
func OriginOf(ancestors []Around) *Origin {
	for _, a := range ancestors {
		if a.Kind != "server" || a.AppProtocol == nil {
			continue
		}
		method := ""
		if a.AppOperation != nil {
			method = *a.AppOperation
		}
		switch {
		case *a.AppProtocol == "http":
			return &Origin{Span: a, Protocol: "http", Method: method, Target: a.AppTarget, StatusCode: a.AppStatus}
		case *a.AppProtocol == "mcp" && method == "tools/call":
			return &Origin{Span: a, Protocol: "mcp", Method: method, Target: a.AppTarget}
		}
	}
	return nil
}
