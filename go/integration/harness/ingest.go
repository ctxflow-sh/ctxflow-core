package harness

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// IngestOK posts an OTLP body to /v1/traces with the ingest key secret and requires 200.
func IngestOK(t testing.TB, s *Server, secret string, body any) {
	t.Helper()
	if r := PostTraces(t, s, secret, body); r.Status != 200 {
		t.Fatalf("POST /v1/traces -> %d: %s", r.Status, r.Body)
	}
}

// IngestAll is IngestOK for each of the requests, in order.
func IngestAll(t testing.TB, s *Server, secret string, bodies ...map[string]any) {
	t.Helper()
	for _, body := range bodies {
		IngestOK(t, s, secret, body)
	}
}

// PostTraces POSTs an OTLP/JSON body to /v1/traces with the ingest key secret (none when empty).
func PostTraces(t testing.TB, s *Server, secret string, body any) Resp {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode OTLP body: %v", err)
	}
	h := map[string]string{"Content-Type": "application/json"}
	if secret != "" {
		h["Authorization"] = "Bearer " + secret
	}
	return Raw(t, s, http.MethodPost, "/v1/traces", h, data)
}

// PostTracesConcurrently POSTs the bodies to /v1/traces at the same time with the ingest key secret and returns the
// answers in the order of the bodies. A transport error fails the test after every request has ended.
func PostTracesConcurrently(t testing.TB, s *Server, secret string, bodies []any) []Resp {
	t.Helper()
	answers := make([]Resp, len(bodies))
	errs := make([]error, len(bodies))
	var wg sync.WaitGroup
	for i, body := range bodies {
		wg.Go(func() {
			data, err := json.Marshal(body)
			if err != nil {
				errs[i] = err
				return
			}
			h := http.Header{"Content-Type": {"application/json"}, "Authorization": {"Bearer " + secret}}
			answers[i], errs[i] = send(http.DefaultClient, http.MethodPost, s.BaseURL+"/v1/traces", h, data)
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("POST /v1/traces (request %d): %v", i, err)
		}
	}
	return answers
}

// Gzip compresses data.
func Gzip(t testing.TB, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatalf("gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip: %v", err)
	}
	return buf.Bytes()
}

// WindowFrom (the epoch) and WindowTo (60 days from today) are the bounds of a window that covers the data of every
// test, and Window is the from and to query parameters of it, which the read API requires.
var (
	WindowFrom = time.Unix(0, 0).UTC().Format(time.RFC3339)
	WindowTo   = DateAgo(-60).Format(time.RFC3339)
	Window     = "from=" + WindowFrom + "&to=" + WindowTo
)

// IngestOptions changes how a fixture is posted.
type IngestOptions struct {
	// Transform changes each request body (decoded JSON) in place before it is posted.
	Transform func(body any)
}

// FixtureRequests reads the requests (decoded JSON) of a gzip fixture file of tests/fixtures/agent-traces.
func FixtureRequests(t testing.TB, file string) []any {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(readFile(t, "tests/fixtures/agent-traces/"+file)))
	if err != nil {
		t.Fatalf("fixture %s: %v", file, err)
	}
	var requests []any
	if err := json.NewDecoder(zr).Decode(&requests); err != nil {
		t.Fatalf("fixture %s: %v", file, err)
	}
	return requests
}

// IngestFixture seeds an environment and posts every request of the agent-traces fixture name.
func IngestFixture(t testing.TB, s *Server, name string, opts IngestOptions) Tenant {
	t.Helper()
	tenant := SeedTenant(t, strings.ReplaceAll(name, "_", "-"))
	IngestFixtureInto(t, s, tenant, name, opts)
	return tenant
}

// IngestFixtureInto posts the fixture name with the key of an existing tenant (or environment).
func IngestFixtureInto(t testing.TB, s *Server, tenant Tenant, name string, opts IngestOptions) {
	t.Helper()
	for _, body := range FixtureRequests(t, name+".otlp.json.gz") {
		if opts.Transform != nil {
			opts.Transform(body)
		}
		if r := PostTraces(t, s, tenant.Secret, body); r.Status != http.StatusOK {
			t.Fatalf("POST /v1/traces -> %d: %s", r.Status, r.Body)
		}
	}
}

// PostOneSpan posts a request with one span to /v1/traces with the ingest key secret and returns the HTTP status.
func PostOneSpan(t testing.TB, s *Server, secret string) int {
	t.Helper()
	body := RequestBody("it", NewSpan(SpanOptions{Name: "one-span", Trace: 1, Span: 1}))
	return PostTraces(t, s, secret, body).Status
}

// PostEmptyExport posts an export with no span to /v1/traces with the ingest key secret and returns the HTTP status: 200
// for a key that works, 401 for one that does not, and no data written.
func PostEmptyExport(t testing.TB, s *Server, secret string) int {
	t.Helper()
	return PostTraces(t, s, secret, ExportOf()).Status
}

// ReadRepoFile reads a file of the checkout relative to the repository root (a fixture, for example).
func ReadRepoFile(t testing.TB, rel string) []byte {
	t.Helper()
	return readFile(t, rel)
}

// IngestKeyState is what the row of an ingest key records about its use and its rejections. The times are text with
// microseconds, so that two reads of an unchanged row are equal and a later time can be told from an earlier one.
type IngestKeyState struct {
	LastUsedAt          *string `db:"last_used_at"`
	LastRejectedAt      *string `db:"last_rejected_at"`
	LastRejectionReason *string `db:"last_rejection_reason"`
}

// keyTimeText is the SQL text of a timestamp column with microseconds.
const keyTimeText = `to_char(%s at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`

// IngestKeyOf reads the state of the ingest key of tenant.
func IngestKeyOf(t testing.TB, tenant Tenant) IngestKeyState {
	t.Helper()
	return One[IngestKeyState](t, fmt.Sprintf(`select `+keyTimeText+` as last_used_at, `+keyTimeText+` as last_rejected_at,
		last_rejection_reason from api_key where id = $1`, "last_used_at", "last_rejected_at"), tenant.KeyID)
}

// IngestKeyUsed is the time the ingest key was last used, and fails the test when it never was.
func IngestKeyUsed(t testing.TB, tenant Tenant) string {
	t.Helper()
	return Deref(t, IngestKeyOf(t, tenant).LastUsedAt, "api_key.last_used_at")
}

// UsageSpans is the span counter of the month of the environment of tenant (the one row it must have).
func UsageSpans(t testing.TB, tenant Tenant) int {
	t.Helper()
	return One[int](t, `select spans::int from usage_counter where environment_id = $1`, tenant.EnvironmentID)
}
