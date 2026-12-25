//go:build integration

package httpserver

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

// ingestLimit is CTXFLOW_INGEST_MAX_BODY_BYTES of the limited server.
const ingestLimit = 2000

// httpSuite is what the cases of TestHTTP share: the default server, a second one with a small ingest body limit and
// a notices file, and the world.
type httpSuite struct {
	s, limited *harness.Server
	w          *harness.World
	notices    string
}

// TestHTTP checks what the HTTP layer does before any domain code: unknown routes, body limits, body validation, CSRF
// and the public documents.
func TestHTTP(t *testing.T) {
	f := &httpSuite{notices: fmt.Sprintf("third-party notices of the integration test %s\n", uuid.NewString())}
	noticesFile := filepath.Join(t.TempDir(), "notices.txt")
	if err := os.WriteFile(noticesFile, []byte(f.notices), 0o600); err != nil {
		t.Fatal(err)
	}
	f.s = harness.StartServer(t)
	f.limited = harness.StartServer(t, harness.WithEnv("CTXFLOW_INGEST_MAX_BODY_BYTES", fmt.Sprint(ingestLimit)), harness.WithEnv("CTXFLOW_NOTICES_FILE", noticesFile))
	f.w = harness.SeedWorld(t, f.s)

	t.Run("unknown routes and wrong methods under /api/v1 answer the error envelope", f.unknownRoutes)
	t.Run("body size", func(t *testing.T) {
		t.Run("an ingest body over CTXFLOW_INGEST_MAX_BODY_BYTES -> 413, OTLP status body code 3, no event written", f.ingestTooLarge)
		t.Run("an ingest gzip body that inflates over the limit -> 413 (limit applies after decompression)", f.ingestGzipTooLarge)
		t.Run("an ingest body within the limit is still accepted on the same server", f.ingestWithinLimit)
	})
	t.Run("bodies of the wrong shape answer 400 VALIDATION (contract: errors.VALIDATION)", f.wrongShapeBodies)
	t.Run("CSRF on cookie mutations (go/internal/auth, `csrf`)", f.csrf)
	t.Run("GET /api/v1/openapi.json (README: public spec)", func(t *testing.T) {
		t.Run("serves JSON, without credentials, that lists every public operation of the harness.API spec and no other", f.openAPIDocument)
		t.Run("C1: every path and query parameter has a description", f.parametersDescribed)
		t.Run("C2: every top-level property of every JSON request body has a description", f.bodyPropertiesDescribed)
		t.Run("C3: components.securitySchemes.bearer is the HTTP bearer scheme, described", f.bearerScheme)
		t.Run("C4: security is [] where x-guard is none, else the bearer scheme", f.securityByGuard)
		t.Run("C4: getHealth and getIngestHealth are open, listProjects is not", f.pinnedSecurity)
	})
	t.Run("GET /third-party-notices.txt (README: CTXFLOW_NOTICES_FILE)", func(t *testing.T) {
		t.Run("serves the file named by CTXFLOW_NOTICES_FILE as text, without credentials", f.thirdPartyNotices)
	})
}

func (f *httpSuite) tenantA() string { return f.w.A.Tenant.TenantID }
func (f *httpSuite) owner() harness.Credential {
	return harness.Credential{Cookie: f.w.A.Cookies[harness.RoleOwner]}
}

func (f *httpSuite) adminKey() harness.Credential {
	return harness.Credential{Bearer: f.w.A.ServiceKeys[harness.RoleAdmin].Secret}
}

func (f *httpSuite) adminKeyHeader() string {
	return "Bearer " + f.w.A.ServiceKeys[harness.RoleAdmin].Secret
}

// assertUndefined404 checks a 404 in the error envelope that no operation defines.
func assertUndefined404(t *testing.T, res harness.Resp) {
	t.Helper()
	if harness.AssertEnvelope(t, res, http.StatusNotFound).Defined {
		t.Error("the 404 is defined by an operation, want defined: false")
	}
}

func (f *httpSuite) unknownRoutes(t *testing.T) {
	for _, c := range []struct {
		name string
		cred harness.Credential
	}{{"Bearer service key", f.adminKey()}, {"session cookie", f.owner()}} {
		t.Run("GET /api/v1/<unknown> with a "+c.name+" -> 404, defined: false", func(t *testing.T) {
			before := harness.SnapshotTenant(t, f.tenantA())
			res := harness.Get(t, f.s, c.cred, "/api/v1/no-such-route-"+uuid.NewString())
			if !res.IsJSON() {
				t.Errorf("content-type %q is not JSON", res.Header.Get("Content-Type"))
			}
			assertUndefined404(t, res)
			harness.AssertUnchanged(t, f.tenantA(), before)
		})
	}

	for _, c := range []struct {
		method, path string
		cred         harness.Credential
		kind         string
	}{
		{http.MethodPost, "/api/v1/projects/x/no-such-action", f.owner(), "cookie"},
		{http.MethodDelete, "/api/v1/health", f.adminKey(), "bearer"},
		{http.MethodPut, "/api/v1/health", f.adminKey(), "bearer"},
		{http.MethodPatch, "/api/v1/health", f.adminKey(), "bearer"},
		{http.MethodPost, "/api/v1/health", f.adminKey(), "bearer"},
	} {
		t.Run(fmt.Sprintf("%s %s (%s) matches no procedure -> 404, defined: false", c.method, c.path, c.kind), func(t *testing.T) {
			before := harness.SnapshotTenant(t, f.tenantA())
			assertUndefined404(t, harness.API(t, f.s, c.cred, c.method, c.path, map[string]any{}))
			harness.AssertUnchanged(t, f.tenantA(), before)
		})
	}
}

// assertOTLPRefusal checks a 413 with the OTLP status body, code 3 (invalid argument).
func assertOTLPRefusal(t *testing.T, res harness.Resp) {
	t.Helper()
	if res.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", res.Status)
	}
	if got := res.Map(t)["code"]; got != float64(3) {
		t.Errorf("OTLP status body code = %v, want 3: %s", got, res.Body)
	}
}

func (f *httpSuite) ingestTooLarge(t *testing.T) {
	before := harness.SnapshotTenant(t, f.tenantA())
	res := harness.PostTraces(t, f.limited, f.w.A.IngestKey, map[string]any{"resourceSpans": []any{}, "pad": strings.Repeat("x", ingestLimit*2)})
	assertOTLPRefusal(t, res)
	if !strings.Contains(res.Header.Get("Content-Type"), "application/json") {
		t.Errorf("content-type %q", res.Header.Get("Content-Type"))
	}
	harness.AssertUnchanged(t, f.tenantA(), before)
}

func (f *httpSuite) ingestGzipTooLarge(t *testing.T) {
	before := harness.SnapshotTenant(t, f.tenantA())
	plain, err := json.Marshal(map[string]any{"resourceSpans": []any{}, "pad": strings.Repeat("x", ingestLimit*20)})
	if err != nil {
		t.Fatal(err)
	}
	body := harness.Gzip(t, plain)
	if len(body) >= ingestLimit {
		t.Fatalf("the gzip body is %d bytes, want under the limit %d", len(body), ingestLimit)
	}
	res := harness.Raw(t, f.limited, http.MethodPost, "/v1/traces", map[string]string{
		"Content-Type": "application/json", "Content-Encoding": "gzip", "Authorization": "Bearer " + f.w.A.IngestKey,
	}, body)
	assertOTLPRefusal(t, res)
	harness.AssertUnchanged(t, f.tenantA(), before)
}

func (f *httpSuite) ingestWithinLimit(t *testing.T) {
	res := harness.PostTraces(t, f.limited, f.w.A.IngestKey, map[string]any{"resourceSpans": []any{}})
	if res.Status != http.StatusOK {
		t.Fatalf("status %d, want 200", res.Status)
	}
	got := res.Map(t)
	if partial, ok := got["partialSuccess"].(map[string]any); len(got) != 1 || !ok || len(partial) != 0 {
		t.Errorf("body %s, want {\"partialSuccess\":{}}", res.Body)
	}
}

// validationIssues is the data of a VALIDATION error.
type validationIssues struct {
	Issues []struct {
		Path    []any  `json:"path"`
		Message string `json:"message"`
	} `json:"issues"`
}

// names reports whether an issue has field as the first element of its path.
func (v validationIssues) names(field string) bool {
	for _, issue := range v.Issues {
		if len(issue.Path) > 0 && issue.Path[0] == field {
			return true
		}
	}
	return false
}

func (f *httpSuite) wrongShapeBodies(t *testing.T) {
	for _, c := range []struct {
		name    string
		headers map[string]string
	}{
		{"cookie", map[string]string{"Cookie": f.w.A.Cookies[harness.RoleOwner], "Origin": f.s.BaseURL}},
		{"Bearer", map[string]string{"Authorization": f.adminKeyHeader()}},
	} {
		t.Run("well-formed JSON of the wrong shape with "+c.name+" -> 400 VALIDATION naming the field", func(t *testing.T) {
			before := harness.SnapshotTenant(t, f.tenantA())
			headers := maps.Clone(c.headers)
			headers["Content-Type"] = "application/json"
			res := harness.Raw(t, f.s, http.MethodPost, "/api/v1/projects", headers, []byte(`{"name":5}`))
			envelope := harness.AssertEnvelope(t, res, http.StatusBadRequest)
			if envelope.Code != "VALIDATION" {
				t.Errorf("code %s, want VALIDATION", envelope.Code)
			}
			raw, err := json.Marshal(envelope.Data)
			if err != nil {
				t.Fatal(err)
			}
			var data validationIssues
			if err := json.Unmarshal(raw, &data); err != nil || !data.names("name") {
				t.Errorf("no issue names the field `name` (%v): %s", err, raw)
			}
			harness.AssertUnchanged(t, f.tenantA(), before)
		})
	}
}

// csrfMutation is a cookie mutation the CSRF check must guard.
type csrfMutation struct {
	name, method, path string
	body               func() string
}

func (f *httpSuite) csrf(t *testing.T) {
	projectID := f.w.A.Tenant.ProjectID
	mutations := []csrfMutation{
		{"POST create", http.MethodPost, "/api/v1/projects", func() string { return fmt.Sprintf(`{"name":"csrf-%s"}`, uuid.NewString()) }},
		{"PATCH rename", http.MethodPatch, "/api/v1/projects/" + projectID, func() string { return `{"name":"csrf-renamed"}` }},
		{"DELETE", http.MethodDelete, "/api/v1/projects/" + projectID, func() string { return `{}` }},
	}
	cookie := f.w.A.Cookies[harness.RoleOwner]
	refusals := []struct {
		name    string
		headers map[string]string
	}{
		{"no Origin", map[string]string{"Cookie": cookie}},
		{"foreign Origin", map[string]string{"Cookie": cookie, "Origin": "https://evil.example"}},
		{"Origin of the same host on another port", map[string]string{
			"Cookie": cookie, "Origin": regexp.MustCompile(`:\d+$`).ReplaceAllString(f.s.BaseURL, ":1"),
		}},
		{"Origin null", map[string]string{"Cookie": cookie, "Origin": "null"}},
		{"foreign Referer and no Origin", map[string]string{"Cookie": cookie, "Referer": "https://evil.example/page"}},
		{"Bearer key together with a session cookie, no Origin", map[string]string{"Cookie": cookie, "Authorization": f.adminKeyHeader()}},
	}
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			for _, r := range refusals {
				t.Run(r.name+" -> 403, nothing changed", func(t *testing.T) {
					before := harness.SnapshotTenant(t, f.tenantA())
					headers := maps.Clone(r.headers)
					headers["Content-Type"] = "application/json"
					harness.AssertEnvelope(t, harness.Raw(t, f.s, m.method, m.path, headers, []byte(m.body())), http.StatusForbidden)
					harness.AssertUnchanged(t, f.tenantA(), before)
				})
			}
		})
	}

	t.Run("a cookie mutation with a body that is not application/json -> 415, nothing changed", func(t *testing.T) {
		before := harness.SnapshotTenant(t, f.tenantA())
		res := harness.Raw(t, f.s, http.MethodPost, "/api/v1/projects", map[string]string{
			"Cookie": cookie, "Origin": f.s.BaseURL, "Content-Type": "text/plain",
		}, []byte(fmt.Sprintf(`{"name":"csrf-%s"}`, uuid.NewString())))
		harness.AssertEnvelope(t, res, http.StatusUnsupportedMediaType)
		harness.AssertUnchanged(t, f.tenantA(), before)
	})
	t.Run("a cookie mutation with the Origin of CTXFLOW_BASE_URL succeeds: response, row and read back", func(t *testing.T) {
		f.createsProject(t, f.owner(), "csrf-ok-"+uuid.NewString())
	})
	t.Run("a Bearer mutation needs no Origin (api() sends none): response, row and read back", func(t *testing.T) {
		f.createsProject(t, f.adminKey(), "bearer-ok-"+uuid.NewString())
	})
	t.Run("a Bearer mutation with a foreign Origin and no cookie is not refused for it (the Origin check is skipped)", f.bearerForeignOrigin)
}

// createsProject creates a project as cred and checks the response, the row and the read back.
func (f *httpSuite) createsProject(t *testing.T, cred harness.Credential, name string) {
	t.Helper()
	res := harness.API(t, f.s, cred, http.MethodPost, "/api/v1/projects", map[string]any{"name": name})
	if res.Status != http.StatusOK {
		t.Fatalf("create -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	created := harness.Decode[struct{ ID, TenantID, Name string }](t, res)
	if created.TenantID != f.tenantA() || created.Name != name || created.ID == "" {
		t.Fatalf("created %+v, want tenant %s and name %s", created, f.tenantA(), name)
	}
	type row struct {
		Name     string `db:"name"`
		TenantID string `db:"tenant_id"`
	}
	if rows := harness.Rows[row](t, `select name, tenant_id from project where id = $1`, created.ID); len(rows) != 1 || rows[0] != (row{name, f.tenantA()}) {
		t.Errorf("rows %v", rows)
	}
	back := harness.Get(t, f.s, cred, "/api/v1/projects/"+created.ID)
	if back.Status != http.StatusOK {
		t.Fatalf("read back -> %d", back.Status)
	}
	if got := back.Map(t); got["id"] != created.ID || got["name"] != name {
		t.Errorf("read back %v", got)
	}
}

func (f *httpSuite) bearerForeignOrigin(t *testing.T) {
	name := "bearer-foreign-" + uuid.NewString()
	res := harness.Raw(t, f.s, http.MethodPost, "/api/v1/projects", map[string]string{
		"Authorization": f.adminKeyHeader(), "Origin": "https://evil.example", "Content-Type": "application/json",
	}, []byte(fmt.Sprintf(`{"name":%q}`, name)))
	if res.Status != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", res.Status, res.Body)
	}
	if n := len(harness.Rows[int32](t, `select 1 from project where name = $1 and tenant_id = $2`, name, f.tenantA())); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

// documentedOperations reads the operations of an OpenAPI document as "METHOD path" -> operationId, the path under
// /api/v1. Path-item entries that are not operations are skipped.
func documentedOperations(t *testing.T, res harness.Resp) map[string]string {
	t.Helper()
	doc := harness.Decode[struct {
		OpenAPI string                                `json:"openapi"`
		Paths   map[string]map[string]json.RawMessage `json:"paths"`
	}](t, res)
	if doc.OpenAPI == "" {
		t.Error("no openapi version")
	}
	documented := map[string]string{}
	for path, item := range doc.Paths {
		for method, raw := range item {
			var op struct {
				OperationID string `json:"operationId"`
			}
			if json.Unmarshal(raw, &op) == nil && op.OperationID != "" {
				documented[strings.ToUpper(method)+" "+strings.TrimPrefix(path, "/api/v1")] = op.OperationID
			}
		}
	}
	return documented
}

func (f *httpSuite) openAPIDocument(t *testing.T) {
	res := harness.Raw(t, f.s, http.MethodGet, "/api/v1/openapi.json", nil, nil)
	if res.Status != http.StatusOK || !res.IsJSON() {
		t.Fatalf("status %d, content-type %q", res.Status, res.Header.Get("Content-Type"))
	}
	expected := map[string]string{}
	for _, op := range harness.SpecOperations(t) {
		if op.Status == "done" && op.Audience == "public" {
			expected[op.Key] = op.OperationID
		}
	}
	if len(expected) == 0 {
		t.Fatal("the spec has no public operation")
	}
	if documented := documentedOperations(t, res); !maps.Equal(documented, expected) {
		t.Errorf("the served document lists %d operations, the spec has %d public ones; differing keys: %v",
			len(documented), len(expected), differing(documented, expected))
	}
}

func (f *httpSuite) thirdPartyNotices(t *testing.T) {
	res := harness.Raw(t, f.limited, http.MethodGet, "/third-party-notices.txt", nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("status %d", res.Status)
	}
	if !strings.Contains(res.Header.Get("Content-Type"), "text/plain") {
		t.Errorf("content-type %q", res.Header.Get("Content-Type"))
	}
	if string(res.Body) != f.notices {
		t.Errorf("body %q, want %q", res.Body, f.notices)
	}
}

// differing lists the keys whose value is not the same in a and b.
func differing(a, b map[string]string) []string {
	var out []string
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	return out
}
