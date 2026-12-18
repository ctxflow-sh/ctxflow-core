package projection

import (
	"encoding/json"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The rows of one span event: the `span` row and the rows of its child tables. Pure and per span. The reference is
// server/trace/span-parts.ts and `projectEvents` of server/trace/trace.repo.ts.

// chain is the identity of a ledger chain.
type chain struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
}

// spanRow is a row of `span` as the insert reads it: the JSON keys are the column names.
type spanRow struct {
	TenantID      string   `json:"tenant_id"`
	ProjectID     string   `json:"project_id"`
	EnvironmentID string   `json:"environment_id"`
	TraceID       string   `json:"trace_id"`
	SpanID        string   `json:"span_id"`
	TraceRef      string   `json:"trace_ref"`
	SpanRef       string   `json:"span_ref"`
	ParentSpanID  *string  `json:"parent_span_id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	ServiceName   *string  `json:"service_name"`
	ScopeName     *string  `json:"scope_name"`
	ScopeVersion  *string  `json:"scope_version"`
	StartedAt     *string  `json:"started_at"`
	EndedAt       *string  `json:"ended_at"`
	ReceivedAt    string   `json:"received_at"`
	DurationMS    *float64 `json:"duration_ms"`
	Status        string   `json:"status"`
	Seq           int64    `json:"seq"`
	// ConversationRef is the hashed ref of the conversation key, the id in conversation URLs.
	ConversationRef *string `json:"conversation_ref"`
	columns
}

// linkRow is a row of `span_link`, before the span id is known.
type linkRow struct {
	SpanID        int64           `json:"span_id"`
	Position      int             `json:"position"`
	LinkedTraceID string          `json:"linked_trace_id"`
	LinkedSpanID  string          `json:"linked_span_id"`
	TraceState    *string         `json:"trace_state"`
	Attributes    json.RawMessage `json:"attributes"`
}

// eventRow is a row of `span_event`, before the span id is known.
type eventRow struct {
	SpanID           int64           `json:"span_id"`
	Position         int             `json:"position"`
	Name             string          `json:"name"`
	Time             *string         `json:"time"`
	ExceptionType    *string         `json:"exception_type"`
	ExceptionMessage *string         `json:"exception_message"`
	Attributes       json.RawMessage `json:"attributes"`
}

// projected is a span ready to write: its row and the rows of its child tables.
type projected struct {
	row           spanRow
	documents     []documentRow
	artifactRefs  []artifactRefRow
	artifactPairs []artifactPairRow
	chunks        []chunkRow
	links         []linkRow
	events        []eventRow
}

// spanKindNames are the OTLP span kinds as `span.kind` stores them.
var spanKindNames = []string{"unspecified", "internal", "server", "client", "producer", "consumer"}

// spanStatusNames are the OTLP status codes as `span.status` stores them.
var spanStatusNames = []string{"unset", "ok", "error"}

func nameAt(names []string, i int, fallback string) string {
	if i >= 0 && i < len(names) {
		return names[i]
	}
	return fallback
}

// attributesJSON is an attribute list as a JSON object (the first value of a key wins); nil when it is empty.
func attributesJSON(list []keyValue) json.RawMessage {
	attributes := newAttributes(list)
	if len(attributes.keys) == 0 {
		return nil
	}
	object := make(map[string]any, len(attributes.keys))
	for _, key := range attributes.keys {
		object[key], _ = attributes.json(key)
	}
	b, err := json.Marshal(object)
	if err != nil {
		return nil
	}
	return b
}

// linkRows are the links of the span, as the ledger keeps them.
func linkRows(span spanPayload) []linkRow {
	rows := make([]linkRow, 0, len(span.Links))
	for position, l := range span.Links {
		rows = append(rows, linkRow{
			Position: position, LinkedTraceID: l.TraceID, LinkedSpanID: l.SpanID, TraceState: nilIfEmpty(l.TraceState),
			Attributes: attributesJSON(l.Attributes),
		})
	}
	return rows
}

// eventRows are the events of the span, as the ledger keeps them (content attributes are not there).
func eventRows(span spanPayload) []eventRow {
	rows := make([]eventRow, 0, len(span.Events))
	for position, e := range span.Events {
		attributes := newAttributes(e.Attributes)
		row := eventRow{Position: position, Name: e.Name, Attributes: attributesJSON(e.Attributes)}
		if t, ok := timestampOf(e.TimeUnixNano); ok {
			row.Time = &t
		}
		row.ExceptionType = attributes.textPtr("exception.type")
		row.ExceptionMessage = attributes.textPtr("exception.message")
		rows = append(rows, row)
	}
	return rows
}

// project normalizes one span event: the compatibility step (`toCanonical`: public attributes to `ctxflow.*`), then
// the one unpacker of `ctxflow.*` into the columns and the child rows, then the row. receivedAt is the time the ledger
// got the event.
func project(c chain, seq int64, receivedAt time.Time, event eventPayload, resource resourcePayload, scope scopePayload) projected {
	s := event.Span
	resourceAttributes := newAttributes(resource.Attributes)
	service, hasService := resourceAttributes.str("service.name")
	canon := toCanonical(newAttributes(s.Attributes), resourceAttributes, scope.Name, s.Name)
	var serviceStructure *string
	if name, ok := resourceAttributes.text("service.name"); ok {
		serviceStructure = &name
	}
	u := unpack(canon, structure{
		traceID: s.TraceID, spanID: s.SpanID, kind: s.Kind, statusCode: s.Status.Code, serviceName: serviceStructure,
	})
	row := spanRow{
		TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, TraceID: s.TraceID, SpanID: s.SpanID,
		TraceRef: wire.StableRef(c.EnvironmentID, s.TraceID), SpanRef: wire.StableRef(c.EnvironmentID, s.TraceID, s.SpanID),
		ParentSpanID: nilIfEmpty(s.ParentSpanID), Name: s.Name, Kind: nameAt(spanKindNames, s.Kind, "unspecified"),
		ScopeName: nilIfEmpty(scope.Name), ScopeVersion: nilIfEmpty(scope.Version),
		ReceivedAt: receivedAt.UTC().Format(time.RFC3339Nano), Status: nameAt(spanStatusNames, s.Status.Code, "unset"),
		Seq: seq, columns: u.columns,
	}
	if hasService {
		row.ServiceName = &service
	}
	if t, ok := timestampOf(s.StartTimeUnixNano); ok {
		row.StartedAt = &t
	}
	if t, ok := timestampOf(s.EndTimeUnixNano); ok {
		row.EndedAt = &t
	}
	if d, ok := duration(s.StartTimeUnixNano, s.EndTimeUnixNano); ok {
		row.DurationMS = &d
	}
	if u.columns.ConversationKey != nil {
		row.ConversationRef = ptrx.To(wire.StableRef(c.EnvironmentID, *u.columns.ConversationKey))
	}
	return projected{
		row: row, documents: u.documents, artifactRefs: u.artifactRefs, artifactPairs: u.artifactPairs, chunks: u.chunks,
		links: linkRows(s), events: eventRows(s),
	}
}
