//go:build integration

// Package ingest tests the ingest of OTLP traces: accepted ingest and its side effects (the ledger, the span
// projection, the stored text, the counters, the left-out attributes), the wire formats and the rejections, and the
// redaction of URLs. Written from the API spec (go/openapi.json).
package ingest

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The trace ids of the accepted-ingest tests: the default trace of the harness and a second one.
const (
	ingTrace      = harness.DefaultTrace
	ingOtherTrace = "5b8efff798038103d269b633813fc60c"
)

// ingestSuite holds the server and the world of the accepted-ingest tests.
type ingestSuite struct {
	s *harness.Server
	w *harness.World
}

func TestIngest(t *testing.T) {
	s := harness.StartServer(t)
	f := &ingestSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("POST /v1/traces: accepted JSON, store text on", func(t *testing.T) {
		t.Run("walks the life of a chain: three requests, ledger rows, projection, counters, read back", f.lifecycle)
	})
	t.Run("POST /v1/traces: store text off", func(t *testing.T) {
		t.Run("accepts the span, stores no text, drops the gated keys, keeps the derived attributes; with text on the same span stores both", f.textOff)
		t.Run("answers 400 to a NUL in content when text is on, accepts it when text is off", f.nulInContent)
	})
	t.Run("POST /v1/traces: duplicate span", func(t *testing.T) {
		t.Run("appends the span again, keeps both copies, reads the latest, counts both", f.duplicateSpan)
	})
	t.Run("POST /v1/traces: attributes left out", func(t *testing.T) {
		t.Run("drops unknown ctxflow.* keys, over-limit attributes, resource end-user ids; counts them; the request is still 200", f.leftOut)
		t.Run("does not count the left-out attributes of a refused request", f.leftOutRefused)
	})
	t.Run("POST /v1/traces: empty export", func(t *testing.T) {
		t.Run("accepts no resourceSpans, writes nothing to the chain, touches the key", f.emptyNoResourceSpans)
		t.Run("accepts an empty scopeSpans, writes nothing to the chain, touches the key", f.emptyScopeSpans)
		t.Run("counts the left-out resource attributes of a request with no span", f.emptyCountsLeftOut)
	})
	t.Run("POST /v1/traces: gzip body", func(t *testing.T) {
		t.Run("stores a gzip JSON request as the plain one and answers the same", f.gzipBody)
	})
	t.Run("POST /v1/traces: size limits", func(t *testing.T) {
		t.Run("leaves out an attribute with a very long nested key, fast, and stores none of it", f.longNestedKey)
		t.Run("answers 413 to bodies that decode to millions of objects, with and without gzip, and writes nothing", f.amplification)
	})
}

// ingSpan makes the OTLP span of the ids and the name, with the attributes, on the default trace.
func ingSpan(spanID, name string, attrs ...harness.KeyValue) harness.OTLPSpan {
	return harness.WireSpan(harness.WireSpanOptions{SpanID: spanID, Name: name, Attributes: attrs})
}

// ingRequest is an export with one span of the id and the attributes, and no resource.
func ingRequest(spanID string, attrs ...harness.KeyValue) map[string]any {
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{ingSpan(spanID, "work", attrs...)}})
}

// str is a string attribute.
func str(key, value string) harness.KeyValue { return harness.Attribute(key, value) }

// assertAccepted checks the answer to an accepted JSON export: 200, JSON, {"partialSuccess":{}}.
func assertAccepted(t *testing.T, r harness.Resp) {
	t.Helper()
	r.RequireStatus(t, http.StatusOK)
	if !r.IsJSON() {
		t.Errorf("Content-Type %q, want JSON", r.Header.Get("Content-Type"))
	}
	harness.Equal(t, "body", harness.Decode[any](t, r), harness.JSONValue(t, []byte(`{"partialSuccess":{}}`)))
}

// rpcStatus is the error body of OTLP: google.rpc.Status as JSON.
type rpcStatus struct {
	Code    int
	Message string
}

// ingStatus decodes the OTLP error body of r.
func ingStatus(t *testing.T, r harness.Resp) rpcStatus {
	t.Helper()
	return harness.Decode[rpcStatus](t, r)
}

// kindsOf lists the kinds of ledger rows.
func kindsOf(rows []harness.EventRow) []string {
	kinds := make([]string, len(rows))
	for i, r := range rows {
		kinds[i] = r.Kind
	}
	return kinds
}

// requireKinds fails the test, so that the rows can be indexed, unless the ledger rows have exactly these kinds.
func requireKinds(t *testing.T, rows []harness.EventRow, want ...string) {
	t.Helper()
	if got := kindsOf(rows); !equalStrings(got, want) {
		t.Fatalf("ledger kinds %v, want %v", got, want)
	}
}

func equalStrings(a, b []string) bool { return strings.Join(a, "\x00") == strings.Join(b, "\x00") }

// payloadOf decodes the payload of a ledger row.
func payloadOf(t *testing.T, row harness.EventRow) map[string]any {
	t.Helper()
	p, ok := harness.JSONValue(t, row.Payload).(map[string]any)
	if !ok {
		t.Fatalf("seq %d: the payload is not an object", row.Seq)
	}
	return p
}

// spanOf is the span object of the payload of a ledger row.
func spanOf(t *testing.T, row harness.EventRow) map[string]any {
	t.Helper()
	span, ok := payloadOf(t, row)["span"].(map[string]any)
	if !ok {
		t.Fatalf("seq %d is not a span", row.Seq)
	}
	return span
}

// payloadsText is the JSON text of every payload of the rows, to look for what must not be there.
func payloadsText(rows []harness.EventRow) string {
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = string(r.Payload)
	}
	return strings.Join(parts, "")
}

// assertAbsent fails for each text that the haystack contains.
func assertAbsent(t *testing.T, what, haystack string, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(haystack, text) {
			t.Errorf("%s contains %q", what, text)
		}
	}
}

// ownedTenantWithText is a tenant of its own, with the owner session, whose store-text setting is storeText.
func (f *ingestSuite) tenantWithText(t *testing.T, label string, storeText bool) (harness.Tenant, string) {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	if !storeText {
		f.setStoreText(t, cookie, tenant, false)
	}
	return tenant, cookie
}

// setStoreText sets the store-text setting of the project of the tenant and checks the answer.
func (f *ingestSuite) setStoreText(t *testing.T, cookie string, tenant harness.Tenant, storeText bool) {
	t.Helper()
	r := harness.API(t, f.s, harness.Credential{Cookie: cookie}, http.MethodPatch,
		"/api/v1/projects/"+tenant.ProjectID+"/settings", map[string]any{"storeText": storeText})
	r.RequireStatus(t, http.StatusOK).ValidateContract(t)
	harness.Equal(t, "settings", harness.Decode[map[string]any](t, r), map[string]any{"storeText": storeText, "textRetentionDays": float64(30)})
}

// spanSummary is a span as the span list and the trace show it (TraceSpanSummary).
type spanSummary struct {
	TraceRef, SpanRef, TraceID, SpanID, Name, Kind, Status string
	ParentSpanID, ServiceName, ScopeName, ScopeVersion     *string
	StartedAt                                              *time.Time
	DurationMs                                             *float64
}

type spanPage struct{ Items []spanSummary }

// spans lists the spans of the environment through the API.
func (f *ingestSuite) spans(t *testing.T, cookie string, tenant harness.Tenant) []spanSummary {
	t.Helper()
	r := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, "/api/v1/environments/"+tenant.EnvironmentID+"/spans?limit=100")
	return harness.OK[spanPage](t, r).Items
}

// traceSummary is the summary of a trace (TraceSummary): the fields the tests read.
type traceSummary struct {
	TraceID, Name                    string
	SpanCount, ErrorCount, RootCount int
	ServiceNames                     []string
}

// traceDetail is the part of the trace detail (TraceDetail) the tests read.
type traceDetail struct {
	Summary traceSummary
	Spans   []struct{ Name string }
}

// trace reads one trace of the environment through the API.
func (f *ingestSuite) trace(t *testing.T, cookie string, tenant harness.Tenant, traceID string) traceDetail {
	t.Helper()
	path := fmt.Sprintf("/api/v1/environments/%s/traces/%s", tenant.EnvironmentID, harness.StableRef(tenant.EnvironmentID, traceID))
	return harness.OK[traceDetail](t, harness.Get(t, f.s, harness.Credential{Cookie: cookie}, path))
}

// ignoredSummary is the left-out attributes of an environment (AnalyticsIgnoredAttributesSummary).
type ignoredSummary struct {
	Total    int
	ByReason map[string]int
	TopKeys  []ignoredKey
	LastSeen *string
}

type ignoredKey struct {
	Key, Reason string
	Count       int
}

// ignored reads the summary of the left-out attributes from the capabilities of the environment.
func (f *ingestSuite) ignored(t *testing.T, cookie string, tenant harness.Tenant) ignoredSummary {
	t.Helper()
	r := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, "/api/v1/environments/"+tenant.EnvironmentID+"/capabilities")
	return harness.OK[struct{ IgnoredAttributes ignoredSummary }](t, r).IgnoredAttributes
}

// awaitIgnoredTotal waits for the background tally of the left-out attributes until ok accepts its total, and returns
// the summary.
func (f *ingestSuite) awaitIgnoredTotal(t *testing.T, cookie string, tenant harness.Tenant, ok func(total int) bool) ignoredSummary {
	t.Helper()
	return harness.Eventually(t, 15*time.Second, func() (ignoredSummary, bool) {
		s := f.ignored(t, cookie, tenant)
		return s, ok(s.Total)
	})
}

// verify reads the chain verification of the environment.
func (f *ingestSuite) verify(t *testing.T, cookie string, tenant harness.Tenant) map[string]any {
	t.Helper()
	r := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, "/api/v1/environments/"+tenant.EnvironmentID+"/chain/verify")
	return harness.OK[map[string]any](t, r)
}

// chainHead is the head of the chain of an environment.
type chainHead struct {
	Seq  int    `db:"seq"`
	Hash string `db:"hash"`
}

func headOf(t *testing.T, tenant harness.Tenant) chainHead {
	t.Helper()
	return harness.One[chainHead](t, `select seq::int as seq, hash from evidence_chain_head where environment_id = $1`, tenant.EnvironmentID)
}

// usageSpans is the span counter of the current month of the environment.
func usageSpans(t *testing.T, tenant harness.Tenant) int {
	t.Helper()
	return harness.One[int](t, `select spans::int from usage_counter where environment_id = $1`, tenant.EnvironmentID)
}

// countRows counts the rows of a table of the test (never user input) of the environment.
func countRows(t *testing.T, table string, tenant harness.Tenant) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from `+table+` where environment_id = $1`, tenant.EnvironmentID)
}

// keyLastUsed is the last_used_at of the ingest key of the tenant.
func keyLastUsed(t *testing.T, tenant harness.Tenant) *time.Time {
	t.Helper()
	return harness.One[*time.Time](t, `select last_used_at from api_key where id = $1`, tenant.KeyID)
}

var projectionTag = regexp.MustCompile(`^span-projection@\d+\+semconv@`)
