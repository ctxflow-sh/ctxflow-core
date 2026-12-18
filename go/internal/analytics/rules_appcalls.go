package analytics

import (
	"encoding/base64"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"
)

// The app calls: the HTTP, database and MCP calls of traces that run no turn and no step, grouped by service, protocol,
// host and route template.

const (
	// maxAppCallGroups is the most groups one response lists, most calls first.
	maxAppCallGroups = 200
)

// AppCallGroup is one group of app traffic. Transport is always null: the HTTP calls folded under a model or MCP call
// are the transport of that call in the rows, not a group.
type AppCallGroup struct {
	ServiceName     *string  `json:"serviceName" nullable:"true"`
	Protocol        string   `json:"protocol" enum:"http,db,mcp"`
	Host            *string  `json:"host" nullable:"true"`
	TargetTemplate  *string  `json:"targetTemplate" nullable:"true"`
	Transport       *string  `json:"transport" nullable:"true" enum:"model,mcp"`
	TemplateDerived bool     `json:"templateDerived"`
	Calls           int      `json:"calls"`
	Reads           *int     `json:"reads" nullable:"true"`
	Writes          *int     `json:"writes" nullable:"true"`
	Unknown         *int     `json:"unknown" nullable:"true"`
	Errors          int      `json:"errors"`
	MedianMs        *float64 `json:"medianMs" nullable:"true"`
	P95Ms           *float64 `json:"p95Ms" nullable:"true"`
	LastAt          string   `json:"lastAt" format:"date-time"`
}

// AppCallsPage is the groups of a window: a page of at most maxAppCallGroups from `offset`.
type AppCallsPage struct {
	Window     AppliedWindow  `json:"window"`
	Items      []AppCallGroup `json:"items"`
	GroupCount int            `json:"groupCount"`
	NextOffset *int           `json:"nextOffset" nullable:"true"`
}

// AppCallRow is one call of a group, with the service that made it and its trace.
type AppCallRow struct {
	OperationView
	ServiceName *string `json:"serviceName" nullable:"true"`
	TraceID     string  `json:"traceId"`
}

// AppCallRowsPage is a page of the calls of one group.
type AppCallRowsPage struct {
	Window     AppliedWindow `json:"window"`
	Items      []AppCallRow  `json:"items"`
	NextCursor *string       `json:"nextCursor" nullable:"true"`
}

// appCallGroupRow is a group as the SQL reads it.
type appCallGroupRow struct {
	ServiceName     *string  `json:"service_name"`
	Protocol        string   `json:"protocol"`
	Host            *string  `json:"host"`
	TargetTemplate  *string  `json:"target_template"`
	TemplateDerived bool     `json:"template_derived"`
	Calls           int      `json:"calls"`
	Reads           int      `json:"reads"`
	Writes          int      `json:"writes"`
	Unknown         int      `json:"unknown"`
	Errors          int      `json:"errors"`
	MedianMs        *float64 `json:"median_ms"`
	P95Ms           *float64 `json:"p95_ms"`
	LastAt          *string  `json:"last_at"`
	GroupCount      int      `json:"group_count"`
}

// roundedMs is a duration rounded like Math.round: halves go up.
func roundedMs(v *float64) *float64 {
	if v == nil {
		return nil
	}
	r := math.Floor(*v + 0.5)
	return &r
}

func appCallGroupOf(r appCallGroupRow) AppCallGroup {
	last := "1970-01-01T00:00:00.000Z"
	if r.LastAt != nil {
		last = *r.LastAt
	}
	return AppCallGroup{
		ServiceName: r.ServiceName, Protocol: r.Protocol, Host: r.Host, TargetTemplate: r.TargetTemplate,
		TemplateDerived: r.TemplateDerived, Calls: r.Calls, Reads: &r.Reads, Writes: &r.Writes, Unknown: &r.Unknown,
		Errors: r.Errors, MedianMs: roundedMs(r.MedianMs), P95Ms: roundedMs(r.P95Ms), LastAt: last,
	}
}

// appCallsPageOf is the page of groups of the rows read at `offset`.
func appCallsPageOf(window AppliedWindow, rows []appCallGroupRow, offset int) AppCallsPage {
	page := AppCallsPage{Window: window, Items: make([]AppCallGroup, len(rows))}
	for i, r := range rows {
		page.Items[i] = appCallGroupOf(r)
	}
	if len(rows) > 0 {
		page.GroupCount = rows[0].GroupCount
	}
	if offset+len(rows) < page.GroupCount {
		next := offset + len(rows)
		page.NextOffset = &next
	}
	return page
}

// appCallsCursor is the position after a page of calls: the arrival as Postgres prints it, and the span row id.
type appCallsCursor struct {
	Time string
	ID   int64
}

func encodeAppCallsCursor(timeText string, id int64) string { return encodeCursor(timeText, id) }

// decodeAppCallsCursor is the position of a cursor; false when it is not one this read made.
func decodeAppCallsCursor(cursor string) (appCallsCursor, time.Time, bool) {
	parts := decodeCursor(cursor)
	if len(parts) == 0 {
		return decodeLegacyAppCallsCursor(cursor)
	}
	if len(parts) < 2 {
		return appCallsCursor{}, time.Time{}, false
	}
	text, ok := parts[0].(string)
	if !ok || !validCursorTime(text) {
		return appCallsCursor{}, time.Time{}, false
	}
	id, ok := safeInt(parts[1])
	if !ok || id <= 0 {
		return appCallsCursor{}, time.Time{}, false
	}
	at, ok := parseCursorTime(text)
	return appCallsCursor{Time: text, ID: id}, at, ok
}

// decodeLegacyAppCallsCursor reads the old cursor, `ISO time|id` (millisecond time) in base64url, so a page that
// was open at a deploy goes on.
func decodeLegacyAppCallsCursor(cursor string) (appCallsCursor, time.Time, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(cursor, "="))
	if err != nil {
		return appCallsCursor{}, time.Time{}, false
	}
	timeText, idText, found := strings.Cut(string(raw), "|")
	if !found || strings.Contains(idText, "|") {
		return appCallsCursor{}, time.Time{}, false
	}
	id, err := strconv.ParseInt(idText, 10, 64)
	at, atErr := time.Parse(time.RFC3339Nano, timeText)
	if err != nil || id <= 0 || id > jsnum.MaxSafeInteger || atErr != nil {
		return appCallsCursor{}, time.Time{}, false
	}
	at = at.UTC()
	return appCallsCursor{Time: at.Format("2006-01-02 15:04:05.000") + "+00", ID: id}, at, true
}

// parseCursorTime is the instant of a time as Postgres prints a timestamptz.
func parseCursorTime(text string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02 15:04:05.999999Z07:00", "2006-01-02 15:04:05.999999Z07"} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}
