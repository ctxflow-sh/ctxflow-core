//go:build integration

// Package mcp tests the MCP server at /api/v1/mcp (Streamable HTTP, stateless) called with a service key: the tool
// list derived from the API spec, a tool call with the permissions of the key, tool errors, the methods and the
// credential it requires. Written from the API spec (go/openapi.json). The OAuth access token on this endpoint is in
// the oauth package.
package mcp

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type mcpSuite struct {
	s *harness.Server
}

func TestMCPServer(t *testing.T) {
	m := &mcpSuite{s: harness.StartServer(t)}
	t.Run("lists exactly the exposed operations, read-only for GET", m.listsTools)
	t.Run("calls a tool with the permissions of the key", m.callsWithKeyPermissions)
	t.Run("answers a denied call as a tool error with the code", m.deniedCall)
	t.Run("serves only POST", m.onlyPost)
	t.Run("requires a key", m.requiresKey)
}

// exposedTools are the operations that x-mcp-expose turns into tools, from the spec, sorted.
func exposedTools(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, op := range harness.SpecOperations(t) {
		if op.MCPExpose {
			names = append(names, op.OperationID)
		}
	}
	slices.Sort(names)
	return names
}

// tenantWithKey is a tenant and an admin service key created through the API by its owner, limited to the project of
// the tenant when projectScoped.
func (m *mcpSuite) tenantWithKey(t *testing.T, label string, projectScoped bool) (harness.Tenant, string) {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	body := map[string]any{"name": "mcp", "role": "admin"}
	if projectScoped {
		body["projectId"] = tenant.ProjectID
	}
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	key := harness.OK[harness.MintedSecret](t, harness.API(t, m.s, owner, http.MethodPost, "/api/v1/organization/service-keys", body))
	return tenant, key.Secret
}

type tool struct {
	Name        string
	InputSchema struct {
		Properties map[string]any
		Required   []string
	}
	Annotations struct{ ReadOnlyHint *bool }
}

// sortedKeys lists the keys of m in order.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func toolNamed(t *testing.T, tools []tool, name string) tool {
	t.Helper()
	return harness.Find(t, tools, "tool "+name, func(c tool) bool { return c.Name == name })
}

func (m *mcpSuite) listsTools(t *testing.T) {
	_, secret := m.tenantWithKey(t, "mcp-list", false)
	harness.MCPResult[map[string]any](t, harness.MCP(t, m.s, secret, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "it", "version": "0"},
	}))
	tools := harness.MCPResult[struct{ Tools []tool }](t, harness.MCP(t, m.s, secret, "tools/list", map[string]any{})).Tools

	exposed := exposedTools(t)
	if len(exposed) == 0 {
		t.Fatal("the spec exposes no operation")
	}
	var names []string
	for _, c := range tools {
		names = append(names, c.Name)
		if c.Annotations.ReadOnlyHint == nil {
			t.Errorf("tool %s has no readOnlyHint", c.Name)
		}
	}
	slices.Sort(names)
	harness.Equal(t, "tool names", names, exposed)
	harness.Equal(t, "listProjects readOnlyHint", toolNamed(t, tools, "listProjects").Annotations.ReadOnlyHint, harness.Ptr(true))

	trace := toolNamed(t, tools, "getTrace").InputSchema
	harness.Equal(t, "getTrace properties", sortedKeys(trace.Properties), []string{"environmentId", "span", "traceRef"})
	harness.Equal(t, "getTrace required", slices.Sorted(slices.Values(trace.Required)), []string{"environmentId", "traceRef"})
	provenance := toolNamed(t, tools, "getProvenance").InputSchema
	for _, property := range []string{"environmentId", "start", "turn", "run", "ref"} {
		if _, ok := provenance.Properties[property]; !ok {
			t.Errorf("getProvenance has no property %s: %v", property, sortedKeys(provenance.Properties))
		}
	}
	harness.Equal(t, "getProvenance required", slices.Sorted(slices.Values(provenance.Required)), []string{"environmentId", "start"})
	harness.Equal(t, "searchEndUser readOnlyHint", toolNamed(t, tools, "searchEndUser").Annotations.ReadOnlyHint, harness.Ptr(false))
}

func (m *mcpSuite) callsWithKeyPermissions(t *testing.T) {
	tenant, secret := m.tenantWithKey(t, "mcp-call", false)
	projects := harness.ToolJSON[[]struct{ ID string }](t, harness.CallTool(t, m.s, secret, "listProjects", map[string]any{}))
	ids := make([]string, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	harness.Equal(t, "project ids", ids, []string{tenant.ProjectID})
}

func (m *mcpSuite) deniedCall(t *testing.T) {
	tenant, secret := m.tenantWithKey(t, "mcp-denied", true)
	otherProject, otherEnvironment := uuid.NewString(), "env-q-"+uuid.NewString()
	harness.Exec(t, `insert into project (id, tenant_id, name, slug) values ($1, $2, 'q', $3)`, otherProject, tenant.TenantID, "q-"+otherProject)
	harness.Exec(t, `insert into environment (id, tenant_id, project_id, name, slug) values ($1, $2, $3, 'prod', 'prod')`,
		otherEnvironment, tenant.TenantID, otherProject)

	out := harness.CallTool(t, m.s, secret, "getEnvironmentHealth", map[string]any{
		"environmentId": otherEnvironment, "from": "1970-01-01T00:00:00Z", "to": "2100-01-01T00:00:00Z",
	})
	if !out.IsError {
		t.Errorf("a call on an environment of another project is not a tool error: %+v", out)
	}
	harness.Equal(t, "code of the foreign environment", out.ErrorCode(t), "NOT_FOUND")

	invalid := harness.CallTool(t, m.s, secret, "getEnvironmentHealth", map[string]any{})
	if !invalid.IsError {
		t.Errorf("a call with no arguments is not a tool error: %+v", invalid)
	}
	harness.Equal(t, "code of the invalid call", invalid.ErrorCode(t), "VALIDATION")
}

func (m *mcpSuite) onlyPost(t *testing.T) {
	_, secret := m.tenantWithKey(t, "mcp-method", false)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		r := harness.Raw(t, m.s, method, harness.MCPPath, map[string]string{"Authorization": "Bearer " + secret}, nil)
		harness.Equal(t, method, r.Status, http.StatusMethodNotAllowed)
	}
}

func (m *mcpSuite) requiresKey(t *testing.T) {
	none := harness.MCP(t, m.s, "", "tools/list", map[string]any{})
	harness.Equal(t, "no key", none.Status, http.StatusUnauthorized)
	harness.Equal(t, "WWW-Authenticate", none.Header.Get("WWW-Authenticate"),
		`Bearer resource_metadata="`+m.s.BaseURL+`/.well-known/oauth-protected-resource/api/v1/mcp"`)
	harness.Equal(t, "unknown key", harness.MCP(t, m.s, "ctxs_unknown", "tools/list", map[string]any{}).Status, http.StatusUnauthorized)
}
