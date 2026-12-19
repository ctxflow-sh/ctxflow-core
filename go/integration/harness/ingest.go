package harness

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// IngestOK posts an OTLP body to /v1/traces with the ingest key secret and requires 200.
func IngestOK(t testing.TB, s *Server, secret string, body any) {
	t.Helper()
	if r := PostTraces(t, s, secret, body); r.Status != 200 {
		t.Fatalf("POST /v1/traces -> %d: %s", r.Status, r.Body)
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

// Window is a time window that covers the data of every test: the from and to query parameters the read API requires.
const Window = "from=1970-01-01T00:00:00Z&to=2100-01-01T00:00:00Z"

// IngestOptions changes how a fixture is posted.
type IngestOptions struct {
	// Transform changes each request body (decoded JSON) in place before it is posted.
	Transform func(body any)
}

// fixtureRequests reads the requests of a gzip fixture of tests/fixtures/agent-traces.
func fixtureRequests(t testing.TB, file string) []any {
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
	for _, body := range fixtureRequests(t, name+".otlp.json.gz") {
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

// ReadRepoFile reads a file of the checkout relative to the repository root (a fixture, for example).
func ReadRepoFile(t testing.TB, rel string) []byte {
	t.Helper()
	return readFile(t, rel)
}
