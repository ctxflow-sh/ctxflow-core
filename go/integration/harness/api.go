package harness

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Credential authenticates an API call: a session cookie (a Cookie header value) or a Bearer secret. The zero value
// is a Bearer call with an empty secret; use Anonymous for a browser call with no session.
type Credential struct {
	Cookie string
	Bearer string
	// Anonymous is a call with no credential at all, from a browser of the same origin (it carries Origin only).
	Anonymous bool
}

// Anonymous is the credential of a call with no session and no key.
var Anonymous = Credential{Anonymous: true}

// Resp is the answer to a request of the harness.
type Resp struct {
	Status int
	Header http.Header
	// Body is the raw body.
	Body []byte

	method string
	target string
}

// Decode unmarshals the JSON body into v and fails the test when it is not JSON of that shape.
func (r Resp) Decode(t testing.TB, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("%s %s -> %d: body is not the expected JSON: %v\n%s", r.method, r.target, r.Status, err, r.Body)
	}
}

// Map decodes the JSON body as an object.
func (r Resp) Map(t testing.TB) map[string]any {
	t.Helper()
	var m map[string]any
	r.Decode(t, &m)
	return m
}

// Decode is Resp.Decode returning a T.
func Decode[T any](t testing.TB, r Resp) T {
	t.Helper()
	var v T
	r.Decode(t, &v)
	return v
}

// IsJSON reports whether the Content-Type of the answer is JSON.
func (r Resp) IsJSON() bool { return strings.Contains(r.Header.Get("Content-Type"), "json") }

// do sends a request and reads the whole answer.
func do(t testing.TB, method, target string, header http.Header, body []byte) Resp {
	t.Helper()
	return doWith(t, http.DefaultClient, method, target, header, body)
}

// doWith is do with the given client.
func doWith(t testing.TB, client *http.Client, method, target string, header http.Header, body []byte) Resp {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer drain(resp.Body)
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: read body: %v", method, target, err)
	}
	return Resp{Status: resp.StatusCode, Header: resp.Header, Body: data, method: method, target: target}
}

// API sends one request to the API with a cookie or a Bearer credential. A cookie request carries the Origin the CSRF
// middleware expects; a Bearer request carries neither cookie nor Origin. A non-nil body is sent as JSON.
func API(t testing.TB, s *Server, cred Credential, method, path string, body any) Resp {
	t.Helper()
	return APIWithHeaders(t, s, cred, nil, method, path, body)
}

// APIWithHeaders is API with extra request headers (for example the client address header of a server that trusts it).
func APIWithHeaders(t testing.TB, s *Server, cred Credential, extra map[string]string, method, path string, body any) Resp {
	t.Helper()
	h := http.Header{}
	switch {
	case cred.Cookie != "":
		h.Set("Cookie", cred.Cookie)
		h.Set("Origin", s.BaseURL)
	case cred.Anonymous:
		h.Set("Origin", s.BaseURL)
	default:
		h.Set("Authorization", "Bearer "+cred.Bearer)
	}
	for k, v := range extra {
		h.Set(k, v)
	}
	var data []byte
	if body != nil {
		var err error
		if data, err = json.Marshal(body); err != nil {
			t.Fatalf("%s %s: encode body: %v", method, path, err)
		}
		h.Set("Content-Type", "application/json")
	}
	return do(t, method, s.BaseURL+path, h, data)
}

// Get is API with the GET method.
func Get(t testing.TB, s *Server, cred Credential, path string) Resp {
	t.Helper()
	return API(t, s, cred, http.MethodGet, path, nil)
}

// GetJSON GETs a route as cred, requires 200 and decodes the JSON body into a T.
func GetJSON[T any](t testing.TB, s *Server, cred Credential, path string) T {
	t.Helper()
	r := Get(t, s, cred, path)
	if r.Status != http.StatusOK {
		t.Fatalf("GET %s -> %d: %s", path, r.Status, r.Body)
	}
	return Decode[T](t, r)
}

// Raw sends a request with exactly the given headers and body (API always sends a valid Origin for a cookie).
// A nil body sends none.
func Raw(t testing.TB, s *Server, method, path string, headers map[string]string, body []byte) Resp {
	t.Helper()
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	return do(t, method, s.BaseURL+path, h, body)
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

// SweepTask names a background job a test can run on demand.
type SweepTask string

// The jobs of the test-build route /api/_test/tasks/<name>.
const (
	TaskTextSweep   SweepTask = "text:sweep"
	TaskPurgeSweep  SweepTask = "purge:sweep"
	TaskLedgerSweep SweepTask = "ledger:sweep"
	TaskAuthSweep   SweepTask = "auth:sweep"
)

// testPost POSTs a test-build route with the Origin it expects.
func testPost(t testing.TB, s *Server, path string) Resp {
	t.Helper()
	return Raw(t, s, http.MethodPost, path, map[string]string{"Origin": s.BaseURL}, nil)
}

// RunTaskUntil runs the job name now until done holds: a sweep works in bounded steps, so one run may leave work
// for the next. It fails after maxRuns runs (10 when 0), so a sweep that never gets there fails the test.
func RunTaskUntil(t testing.TB, s *Server, name SweepTask, done func() bool, maxRuns int) {
	t.Helper()
	if maxRuns == 0 {
		maxRuns = 10
	}
	for run := 1; run <= maxRuns; run++ {
		if r := testPost(t, s, "/api/_test/tasks/"+url.PathEscape(string(name))); r.Status/100 != 2 {
			t.Fatalf("task %s -> %d", name, r.Status)
		}
		if done() {
			return
		}
	}
	t.Fatalf("%s did not finish in %d runs", name, maxRuns)
}

// WaitPurgeIdle waits until the background purge:sweep kicked by a delete has finished (nothing running, nothing
// queued), through the test-build route POST /api/_test/purge/idle.
func WaitPurgeIdle(t testing.TB, s *Server) {
	t.Helper()
	if r := testPost(t, s, "/api/_test/purge/idle"); r.Status/100 != 2 {
		t.Fatalf("purge idle -> %d", r.Status)
	}
}

// Window is a time window that covers the data of every test: the from and to query parameters the read API requires.
const Window = "from=1970-01-01T00:00:00Z&to=2100-01-01T00:00:00Z"

// RecentWindow is like Window but ends 60 days from now: the per-day series of Health covers the last 90 days of the
// window, so data received now and fixture runs dated early 2027 both fall in it.
func RecentWindow() string {
	return "from=1970-01-01T00:00:00Z&to=" + time.Now().AddDate(0, 0, 60).UTC().Format("2006-01-02") + "T00:00:00Z"
}

// agentTracesEnd is the end of the latest span of the agent-traces fixtures (2026-11-18T18:27Z): the anchor of
// ShiftFixtureToNow.
var agentTracesEnd = time.Date(2026, 11, 18, 18, 27, 0, 0, time.UTC)

// ShiftFixtureToNow is a transform for IngestOptions that moves every *UnixNano time of an agent-traces fixture
// request so that the fixture ends now. Specs that open a page on its default window (the last 30 days) need it.
func ShiftFixtureToNow(body any) {
	shiftTimes(body, time.Since(agentTracesEnd).Nanoseconds())
}

// shiftTimes adds offset nanoseconds to every *UnixNano string of a decoded JSON tree.
func shiftTimes(node any, offset int64) {
	switch n := node.(type) {
	case []any:
		for _, v := range n {
			shiftTimes(v, offset)
		}
	case map[string]any:
		for k, v := range n {
			s, isText := v.(string)
			ns, err := strconv.ParseInt(s, 10, 64)
			if isText && strings.HasSuffix(k, "UnixNano") && err == nil {
				n[k] = strconv.FormatInt(ns+offset, 10)
				continue
			}
			shiftTimes(v, offset)
		}
	}
}

// IngestOptions changes how a fixture is posted.
type IngestOptions struct {
	// Transform changes each request body (decoded JSON) in place before it is posted.
	Transform func(body any)
}

// fixtureRequests reads the requests of a gzip fixture of tests/fixtures/agent-traces.
func fixtureRequests(t testing.TB, file string) []any {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(ReadFile(t, "tests/fixtures/agent-traces/"+file)))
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

// JSONHas reports whether the JSON object text has the string value at key.
func JSONHas(t testing.TB, text, key, want string) bool {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("not a JSON object: %q: %v", text, err)
	}
	return m[key] == want
}
