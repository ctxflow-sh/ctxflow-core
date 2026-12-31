//go:build integration

package ingest

import (
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	lifeRoot  = "aaaaaaaaaaaaaaa1"
	lifeChild = "aaaaaaaaaaaaaaa2"
	lifeOther = "bbbbbbbbbbbbbbb1"
)

// lifeExport is an export with the resource service.name, the scope scope-a 1.2.3 and the spans.
func lifeExport(service string, spans ...harness.OTLPSpan) map[string]any {
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{str("service.name", service)},
		Scope:    map[string]any{"name": "scope-a", "version": "1.2.3"},
		Spans:    spans,
	})
}

// firstExport is the first request: a resource, a scope, two spans of one trace (a root with content, a child).
func firstExport() map[string]any {
	root := harness.WireSpan(harness.WireSpanOptions{
		SpanID: lifeRoot, Name: "root", Kind: 2, Status: map[string]any{"code": 2, "message": "boom"},
		Attributes: []harness.KeyValue{
			str("ctxflow.end_user.id", "user-1"),
			str("input.value", "secret prompt"),
			str("app.plain", "kept"),
			harness.Attribute("app.count", 42),
			harness.Attribute("app.ok", true),
		},
		Events: []any{map[string]any{
			"timeUnixNano": harness.SpanNanos(500), "name": "exception",
			"attributes": []harness.KeyValue{str("exception.type", "ValueError"), str("exception.message", "bad value")},
		}},
		Links: []any{map[string]any{
			"traceId": ingOtherTrace, "spanId": lifeOther, "attributes": []harness.KeyValue{str("app.link", "x")},
		}},
	})
	child := harness.WireSpan(harness.WireSpanOptions{
		SpanID: lifeChild, ParentSpanID: lifeRoot, Name: "child", Kind: 1,
		Start: harness.SpanNanos(100), End: harness.SpanNanos(600), Status: map[string]any{"code": 1},
	})
	return lifeExport("svc-a", root, child)
}

func (f *ingestSuite) lifecycle(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "lifecycle")
	beforeB := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)

	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, firstExport()), harness.WireJSON)
	rows1 := harness.Events(t, tenant)
	requireKinds(t, rows1, "resource", "scope", "span", "span")
	assertLifeLedger(t, tenant, rows1)
	assertLifeCounters(t, tenant, rows1)
	assertLifeProjection(t, tenant, rows1[2])
	assertLifeText(t, tenant)
	f.assertLifeReadBack(t, cookie, tenant)

	// Request 2: same resource and scope, one span of a new trace. Only the span is new.
	other := harness.WireSpan(harness.WireSpanOptions{TraceID: ingOtherTrace, SpanID: lifeOther, Name: "other"})
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, lifeExport("svc-a", other)), harness.WireJSON)
	rows2 := harness.Events(t, tenant)
	requireKinds(t, rows2, "resource", "scope", "span", "span", "span")
	harness.AssertChain(t, rows2, tenant)
	harness.Equal(t, "the rows of request 1", rows2[:4], rows1)
	assertSameString(t, "prev_hash of seq 5", rows2[4].PrevHash, rows1[3].Hash)
	harness.AssertJSONMatches(t, "payload of seq 5", payloadOf(t, rows2[4]),
		`{"resource_hash":"`+rows1[0].ContentHash+`","scope_hash":"`+rows1[1].ContentHash+`"}`)
	harness.Equal(t, "spans counted", harness.UsageSpans(t, tenant), 3)
	// no end-user key on this span: the lookup keeps its single pair
	harness.Equal(t, "end_user_trace rows", countRows(t, "end_user_trace", tenant), 1)

	// Request 3: another resource content. A new resource row, the scope is reused.
	third := harness.WireSpan(harness.WireSpanOptions{TraceID: ingOtherTrace, SpanID: "bbbbbbbbbbbbbbb2", Name: "third"})
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, lifeExport("svc-b", third)), harness.WireJSON)
	rows3 := harness.Events(t, tenant)
	requireKinds(t, rows3[5:], "resource", "span")
	harness.AssertChain(t, rows3, tenant)
	harness.Equal(t, "the rows of request 2", rows3[:5], rows2)
	harness.Equal(t, "chain verify", f.verify(t, cookie, tenant), map[string]any{"ok": true, "checked": float64(7)})
	harness.Equal(t, "chain head", harness.HeadOf(t, tenant), harness.ChainHead{Seq: 7, Hash: rows3[6].Hash})
	harness.Equal(t, "spans counted", harness.UsageSpans(t, tenant), 4)
	harness.Equal(t, "spans listed", len(f.spans(t, cookie, tenant)), 4)

	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, beforeB)
}

// assertSameString fails unless the optional text is the one expected.
func assertSameString(t *testing.T, what string, got *string, want string) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s: %v, want %s", what, got, want)
	}
}

// assertLifeLedger checks the four ledger rows of the first request: the chain, the resource and scope payloads, the
// span rows and what the payload keeps and drops.
func assertLifeLedger(t *testing.T, tenant harness.Tenant, rows []harness.EventRow) {
	t.Helper()
	harness.AssertChain(t, rows, tenant)
	for _, r := range rows {
		if !r.ReceivedAt.Equal(rows[0].ReceivedAt) {
			t.Errorf("seq %d received_at %s, want one time for the request", r.Seq, r.ReceivedAt)
		}
	}
	resource, scope := rows[0], rows[1]
	harness.Equal[any](t, "resource payload", payloadOf(t, resource), harness.JSONValue(t, []byte(
		`{"attributes":[{"key":"service.name","value":{"stringValue":"svc-a"}}],"droppedAttributesCount":0,"schemaUrl":""}`)))
	harness.Equal[any](t, "scope payload", payloadOf(t, scope), harness.JSONValue(t, []byte(
		`{"name":"scope-a","version":"1.2.3","attributes":[],"droppedAttributesCount":0,"schemaUrl":""}`)))
	for _, r := range []harness.EventRow{resource, scope} {
		if r.EventTime != nil || r.TraceID != nil || r.SpanID != nil {
			t.Errorf("seq %d (%s): event_time, trace_id and span_id must be null: %v %v %v", r.Seq, r.Kind, r.EventTime, r.TraceID, r.SpanID)
		}
	}
	assertLifeSpanRow(t, rows[2], lifeRoot, harness.SpanStartMs, resource, scope)
	assertLifeSpanRow(t, rows[3], lifeChild, harness.SpanStartMs+100, resource, scope)
	assertLifeSpanPayload(t, rows)
}

// assertLifeSpanRow checks the indexed columns and the references of a span row.
func assertLifeSpanRow(t *testing.T, row harness.EventRow, spanID string, eventMs int64, resource, scope harness.EventRow) {
	t.Helper()
	harness.AssertJSONMatches(t, "refs of seq "+spanID, payloadOf(t, row),
		`{"resource_hash":"`+resource.ContentHash+`","scope_hash":"`+scope.ContentHash+`"}`)
	assertSameString(t, "trace_id", row.TraceID, ingTrace)
	assertSameString(t, "span_id", row.SpanID, spanID)
	if row.EventTime == nil || row.EventTime.UnixMilli() != eventMs {
		t.Errorf("event_time of %s: %v, want %d ms", spanID, row.EventTime, eventMs)
	}
}

// assertLifeSpanPayload checks that the span payloads keep everything as sent but the content.
func assertLifeSpanPayload(t *testing.T, rows []harness.EventRow) {
	t.Helper()
	harness.AssertJSONMatches(t, "root span", spanOf(t, rows[2]), `{
		"traceId":"`+ingTrace+`","spanId":"aaaaaaaaaaaaaaa1","parentSpanId":"","name":"root","kind":2,
		"startTimeUnixNano":"`+harness.SpanNanos(0)+`","endTimeUnixNano":"`+harness.SpanNanos(1000)+`","droppedAttributesCount":0,
		"status":{"code":2,"message":""},
		"attributes":[
			{"key":"ctxflow.end_user.id","value":{"stringValue":"user-1"}},
			{"key":"app.plain","value":{"stringValue":"kept"}},
			{"key":"app.count","value":{"intValue":"42"}},
			{"key":"app.ok","value":{"boolValue":true}}],
		"events":[{"timeUnixNano":"`+harness.SpanNanos(500)+`","name":"exception",
			"attributes":[{"key":"exception.type","value":{"stringValue":"ValueError"}}],"droppedAttributesCount":0}],
		"links":[{"traceId":"`+ingOtherTrace+`","spanId":"bbbbbbbbbbbbbbb1",
			"attributes":[{"key":"app.link","value":{"stringValue":"x"}}],"droppedAttributesCount":0}]}`)
	harness.AssertJSONMatches(t, "child span", spanOf(t, rows[3]),
		`{"parentSpanId":"aaaaaaaaaaaaaaa1","kind":1,"status":{"code":1,"message":""}}`)
	assertAbsent(t, "the ledger", payloadsText(rows), "secret prompt", "bad value", "boom")
}

// assertLifeCounters checks the chain head, the usage counter, the end-user lookup, the rebuild cursor, the key use
// and the left-out attributes after the first request.
func assertLifeCounters(t *testing.T, tenant harness.Tenant, rows []harness.EventRow) {
	t.Helper()
	harness.Equal(t, "chain head", harness.HeadOf(t, tenant), harness.ChainHead{Seq: 4, Hash: rows[3].Hash})
	type usage struct {
		Month string `db:"month"`
		Spans int    `db:"spans"`
	}
	harness.Equal(t, "usage_counter", harness.Rows[usage](t,
		`select month::text as month, spans::int as spans from usage_counter where environment_id = $1`, tenant.EnvironmentID),
		[]usage{{Month: time.Now().UTC().Format("2006-01") + "-01", Spans: 2}})
	type endUser struct {
		UserRef  string `db:"user_ref"`
		TraceID  string `db:"trace_id"`
		FirstSeq int    `db:"first_seq"`
	}
	harness.Equal(t, "end_user_trace", harness.Rows[endUser](t,
		`select user_ref, trace_id, first_seq::int as first_seq from end_user_trace where environment_id = $1`, tenant.EnvironmentID),
		[]endUser{{UserRef: "user-1", TraceID: ingTrace, FirstSeq: 3}})
	type cursor struct {
		LastSeq int     `db:"last_seq"`
		Tag     *string `db:"projection_tag"`
	}
	c := harness.One[cursor](t, `select last_seq::int as last_seq, projection_tag from span_rebuild_cursor where environment_id = $1`, tenant.EnvironmentID)
	if c.LastSeq != 4 || c.Tag == nil || !projectionTag.MatchString(*c.Tag) {
		t.Errorf("span_rebuild_cursor %+v, want last_seq 4 and a projection tag", c)
	}
	if harness.IngestKeyOf(t, tenant).LastUsedAt == nil {
		t.Error("api_key.last_used_at is null after an accepted request")
	}
	harness.Equal(t, "environment.ignored_attributes", harness.One[string](t,
		`select ignored_attributes::text from environment where id = $1`, tenant.EnvironmentID), "{}")
}

// projRow is a span of the projection with the columns the lifecycle checks.
type projRow struct {
	Seq          int        `db:"seq"`
	SpanID       string     `db:"span_id"`
	TraceID      string     `db:"trace_id"`
	TraceRef     string     `db:"trace_ref"`
	SpanRef      string     `db:"span_ref"`
	ParentSpanID *string    `db:"parent_span_id"`
	Name         string     `db:"name"`
	Kind         string     `db:"kind"`
	ServiceName  *string    `db:"service_name"`
	ScopeName    *string    `db:"scope_name"`
	ScopeVersion *string    `db:"scope_version"`
	Status       string     `db:"status"`
	DurationMs   *float64   `db:"duration_ms"`
	EndUserRef   *string    `db:"end_user_ref"`
	ReceivedAt   time.Time  `db:"received_at"`
	StartedAt    *time.Time `db:"started_at"`
}

// assertLifeProjection checks the two projected spans of the first request; root is the ledger row of the root span.
func assertLifeProjection(t *testing.T, tenant harness.Tenant, root harness.EventRow) {
	t.Helper()
	rows := harness.Rows[projRow](t, `select seq::int as seq, span_id, trace_id, trace_ref, span_ref, parent_span_id, name, kind,
		service_name, scope_name, scope_version, status, duration_ms, end_user_ref, received_at, started_at
		from span where environment_id = $1 order by seq`, tenant.EnvironmentID)
	if len(rows) != 2 {
		t.Fatalf("span rows: %d, want 2", len(rows))
	}
	got, child := rows[0], rows[1]
	if !got.ReceivedAt.Equal(root.ReceivedAt) {
		t.Errorf("span.received_at %s, want the ledger %s", got.ReceivedAt, root.ReceivedAt)
	}
	if started := harness.Deref(t, got.StartedAt, "span.started_at"); started.UnixMilli() != harness.SpanStartMs {
		t.Errorf("span.started_at %s", started)
	}
	got.ReceivedAt, got.StartedAt = time.Time{}, nil
	harness.Equal(t, "root span row", got, projRow{
		Seq: 3, SpanID: lifeRoot, TraceID: ingTrace, TraceRef: harness.StableRef(tenant.EnvironmentID, ingTrace),
		SpanRef: harness.StableRef(tenant.EnvironmentID, ingTrace, lifeRoot), Name: "root", Kind: "server",
		ServiceName: new("svc-a"), ScopeName: new("scope-a"), ScopeVersion: new("1.2.3"),
		Status: "error", DurationMs: new(1000.0), EndUserRef: new("user-1"),
	})
	harness.Equal(t, "child span row", []any{child.Seq, child.ParentSpanID, child.Kind, child.Status, child.DurationMs, child.EndUserRef},
		[]any{4, new(lifeRoot), "internal", "ok", new(500.0), (*string)(nil)})
	assertLifeChildTables(t, tenant)
}

// assertLifeChildTables checks the event and the link of the root span.
func assertLifeChildTables(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	type event struct {
		Position int     `db:"position"`
		Name     string  `db:"name"`
		Type     *string `db:"exception_type"`
		Message  *string `db:"exception_message"`
	}
	harness.Equal(t, "span_event", harness.Rows[event](t,
		`select position, name, exception_type, exception_message from span_event where environment_id = $1`, tenant.EnvironmentID),
		[]event{{Position: 0, Name: "exception", Type: new("ValueError")}})
	type link struct {
		Position int    `db:"position"`
		TraceID  string `db:"linked_trace_id"`
		SpanID   string `db:"linked_span_id"`
	}
	harness.Equal(t, "span_link", harness.Rows[link](t,
		`select position, linked_trace_id, linked_span_id from span_link where environment_id = $1`, tenant.EnvironmentID),
		[]link{{Position: 0, TraceID: ingOtherTrace, SpanID: lifeOther}})
}

// textRow is a row of span_text.
type textRow struct {
	Seq       int        `db:"seq"`
	Location  string     `db:"location"`
	Position  int        `db:"position"`
	Key       string     `db:"key"`
	Value     *string    `db:"value"`
	Bytes     int        `db:"bytes"`
	Truncated bool       `db:"truncated"`
	ExpiredAt *time.Time `db:"expired_at"`
}

// assertLifeText checks the content the projection kept as text.
func assertLifeText(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	got := harness.Rows[textRow](t, `select seq::int as seq, location, position, key, value, bytes, truncated, expired_at
		from span_text where environment_id = $1 order by location, key`, tenant.EnvironmentID)
	harness.Equal(t, "span_text", got, []textRow{
		{Seq: 3, Location: "event", Key: "exception.message", Value: new("bad value"), Bytes: 9},
		{Seq: 3, Location: "span", Key: "input.value", Value: new("secret prompt"), Bytes: 13},
		{Seq: 3, Location: "status", Key: "status.message", Value: new("boom"), Bytes: 4},
	})
}

// assertLifeReadBack checks the spans and the trace as the API shows them.
func (f *ingestSuite) assertLifeReadBack(t *testing.T, cookie string, tenant harness.Tenant) {
	t.Helper()
	spans := f.spans(t, cookie, tenant)
	harness.Equal(t, "spans listed", len(spans), 2)
	root := harness.Find(t, spans, "the root span", func(s spanSummary) bool { return s.SpanID == lifeRoot })
	started := harness.Deref(t, root.StartedAt, "root.startedAt")
	if started.UnixMilli() != harness.SpanStartMs {
		t.Errorf("root.startedAt %s", started)
	}
	root.StartedAt = nil
	harness.Equal(t, "root span", root, spanSummary{
		TraceRef: harness.StableRef(tenant.EnvironmentID, ingTrace), SpanRef: harness.StableRef(tenant.EnvironmentID, ingTrace, lifeRoot),
		TraceID: ingTrace, SpanID: lifeRoot, Name: "root", Kind: "server", Status: "error",
		ServiceName: new("svc-a"), ScopeName: new("scope-a"), ScopeVersion: new("1.2.3"),
		DurationMs: new(1000.0),
	})
	child := harness.Find(t, spans, "the child span", func(s spanSummary) bool { return s.SpanID == lifeChild })
	harness.Equal(t, "child span", []any{child.ParentSpanID, child.Name, child.DurationMs, child.Status},
		[]any{new(lifeRoot), "child", new(500.0), "ok"})

	trace := f.trace(t, cookie, tenant, ingTrace)
	harness.Equal(t, "trace summary", trace.Summary, traceSummary{
		TraceID: ingTrace, Name: "root", SpanCount: 2, ErrorCount: 1, RootCount: 1, ServiceNames: []string{"svc-a"},
	})
}
