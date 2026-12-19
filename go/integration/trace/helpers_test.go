//go:build integration

// Package trace tests the trace explorer of the API: the spans and traces of an environment, filtered, sorted and paged by
// keyset, the trace detail, and the span rows that the explorer reads and that a rebuild projects again from the
// ledger. Written from the API spec (go/openapi.json).
package trace

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// traceHex and spanHex are the trace and span ids of the labels t and s.
func traceHex(n int) string { return fmt.Sprintf("%032x", n) }
func spanHex(n int) string  { return fmt.Sprintf("%016x", n) }

// refPattern is the text of a trace ref or a span ref.
var refPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

// spanMod changes a span made by makeSpan.
type spanMod func(harness.OTLPSpan)

// makeSpan is a span of the trace and span labels t and s: a server span named unknown-<s>, one second long, ok.
func makeSpan(t, s int, mods ...spanMod) harness.OTLPSpan {
	span := harness.WireSpan(harness.WireSpanOptions{
		TraceID: traceHex(t), SpanID: spanHex(s), Name: "unknown-" + strconv.Itoa(s), Kind: 2, Status: map[string]any{"code": 1},
		Start: "1700000000000000000", End: "1700000001000000000",
	})
	for _, mod := range mods {
		mod(span)
	}
	return span
}

// named, withStatus, endingAt, startingAt, childOf and marked change one field of a span.
func named(name string) spanMod { return func(s harness.OTLPSpan) { s["name"] = name } }

func withStatus(code int) spanMod {
	return func(s harness.OTLPSpan) { s["status"] = map[string]any{"code": code} }
}

func endingAt(nanos string) spanMod { return func(s harness.OTLPSpan) { s["endTimeUnixNano"] = nanos } }

func startingAt(nanos string) spanMod {
	return func(s harness.OTLPSpan) { s["startTimeUnixNano"] = nanos }
}

func childOf(span int) spanMod { return func(s harness.OTLPSpan) { s["parentSpanId"] = spanHex(span) } }

func marked(key, value string) spanMod {
	return func(s harness.OTLPSpan) { s["attributes"] = []harness.KeyValue{harness.Attribute(key, value)} }
}

// defaultService is the service.name of the spans that upload sends.
const defaultService = "checkout"

// suite is a server and the helpers of the tests that read the explorer through it.
type suite struct {
	s *harness.Server
}

// upload sends the spans, a hundred to a request, from the service defaultService.
func (u suite) upload(t *testing.T, tenant harness.Tenant, spans ...harness.OTLPSpan) {
	t.Helper()
	u.uploadFrom(t, tenant, defaultService, spans...)
}

// uploadFrom sends the spans, a hundred to a request, from the service ("" sends no service.name).
func (u suite) uploadFrom(t *testing.T, tenant harness.Tenant, service string, spans ...harness.OTLPSpan) {
	t.Helper()
	var resource []harness.KeyValue
	if service != "" {
		resource = []harness.KeyValue{harness.Attribute("service.name", service)}
	}
	for start := 0; start < len(spans); start += 100 {
		batch := spans[start:min(start+100, len(spans))]
		harness.IngestOK(t, u.s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{
			Resource: resource, Scope: map[string]any{"name": "integration-scope", "version": "1.2"}, Spans: batch,
		}))
	}
}

// item is a span or a trace of the explorer, as these tests read it.
type item struct {
	TraceRef       string   `json:"traceRef"`
	SpanRef        string   `json:"spanRef"`
	TraceID        string   `json:"traceId"`
	SpanID         string   `json:"spanId"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	ServiceName    *string  `json:"serviceName"`
	ScopeName      *string  `json:"scopeName"`
	ScopeVersion   *string  `json:"scopeVersion"`
	DurationMs     *float64 `json:"durationMs"`
	Status         string   `json:"status"`
	ReceivedAt     string   `json:"receivedAt"`
	LastReceivedAt string   `json:"lastReceivedAt"`
	SpanCount      int      `json:"spanCount"`
	ErrorCount     int      `json:"errorCount"`
	RootCount      int      `json:"rootCount"`
	SpanNames      []string `json:"spanNames"`
	ServiceNames   []string `json:"serviceNames"`
}

// itemPage is a page of the explorer.
type itemPage struct {
	Items      []item  `json:"items"`
	NextCursor *string `json:"nextCursor"`
	Indexing   struct {
		State string `json:"state"`
	} `json:"indexing"`
	Window struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"window"`
}

// page reads the route as the credential, requires 200 and decodes the page.
func (u suite) page(t *testing.T, cred harness.Credential, path string) itemPage {
	t.Helper()
	return harness.Decode[itemPage](t, harness.Get(t, u.s, cred, path).RequireStatus(t, http.StatusOK))
}

// base is the route of the environment of the tenant.
func base(tenant harness.Tenant) string { return "/api/v1/environments/" + tenant.EnvironmentID }

// owned is a tenant and the credential of its owner.
type owned struct {
	tenant harness.Tenant
	cred   harness.Credential
}

// setup seeds a tenant and a session of its owner.
func setup(t *testing.T, label string) owned {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	return owned{tenant, harness.Credential{Cookie: cookie}}
}

// escape is url.QueryEscape.
func escape(text string) string { return url.QueryEscape(text) }

// requireCursor returns the next cursor of the page; the test fails when it has none.
func requireCursor(t *testing.T, p itemPage) string {
	t.Helper()
	if p.NextCursor == nil || *p.NextCursor == "" {
		t.Fatalf("the page has no next cursor: %+v", p)
	}
	return *p.NextCursor
}

// isoMs is the time as an API takes it in a query: UTC, milliseconds.
func isoMs(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }
