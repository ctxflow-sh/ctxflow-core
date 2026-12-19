//go:build integration

package projects

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// route is one call of a role or isolation table; the path is built from a project id.
type route struct {
	name   string
	method string
	path   func(projectID string) string
	body   any
}

func projectRoute(name, method, suffix string, body any) route {
	return route{name, method, func(p string) string { return path(p, suffix) }, body}
}

func (f *suite) roles(t *testing.T) {
	t.Run("every credential of the organization reads; the ingest key is refused (401)", f.everyCredentialReads)
	for _, c := range []route{
		{"create", http.MethodPost, func(string) string { return harness.ProjectsPath }, map[string]any{"name": "Denied Create"}},
		projectRoute("rename", http.MethodPatch, "", map[string]any{"name": "Denied"}),
		projectRoute("settings", http.MethodPatch, "/settings", map[string]any{"storeText": false}),
	} {
		t.Run(c.name+": member and viewer (cookie or key) get 403 and nothing changes", func(t *testing.T) { f.writeDenied(t, c) })
	}
	t.Run("an admin service key and a personal token may create, rename and change the settings", f.adminCredentialsWrite)
	for _, c := range []route{
		projectRoute("delete", http.MethodDelete, "", nil),
		projectRoute("delete-impact", http.MethodGet, "/delete-impact", nil),
		projectRoute("pending-impact", http.MethodGet, "/pending-impact", nil),
		projectRoute("deleted-environments", http.MethodGet, "/deleted-environments", nil),
		projectRoute("restore", http.MethodPost, "/restore", map[string]any{}),
		projectRoute("purge", http.MethodPost, "/purge", map[string]any{}),
	} {
		t.Run(c.name+": member, viewer and every key get 403 and nothing changes", func(t *testing.T) { f.internalDenied(t, c) })
	}
}

func (f *suite) everyCredentialReads(t *testing.T) {
	org := f.w.A
	for _, c := range []route{
		{"list", http.MethodGet, func(string) string { return harness.ProjectsPath }, nil},
		projectRoute("get", http.MethodGet, "", nil),
		projectRoute("environments", http.MethodGet, "/environments", nil),
	} {
		route := c.path(org.Tenant.ProjectID)
		for _, cred := range harness.APICredentials(org) {
			if r := harness.API(t, f.s, cred.Credential, c.method, route, nil); r.Status != http.StatusOK {
				t.Errorf("%s %s: status %d, want 200: %s", c.name, cred.Name, r.Status, r.Body)
			}
		}
		harness.AssertCode(t, harness.API(t, f.s, harness.Bearer(org.IngestKey), c.method, route, nil), http.StatusUnauthorized, "UNAUTHORIZED")
	}
}

// denied is the credentials a write refuses: member and viewer, by cookie or key.
var denied = []string{"cookie:member", "cookie:viewer", "service-key:member", "service-key:viewer"}

func (f *suite) writeDenied(t *testing.T, c route) {
	org := f.w.A
	before := harness.SnapshotTenant(t, org.Tenant.TenantID)
	for _, name := range denied {
		harness.AssertCode(t, harness.API(t, f.s, harness.CredentialNamed(t, org, name), c.method, c.path(org.Tenant.ProjectID), c.body), http.StatusForbidden, "FORBIDDEN")
	}
	harness.AssertUnchanged(t, org.Tenant.TenantID, before)
}

func (f *suite) adminCredentialsWrite(t *testing.T) {
	for _, name := range []string{"service-key:admin", "personal-token:owner"} {
		cred := harness.CredentialNamed(t, f.w.A, name)
		p := harness.CreateProject(t, f.s, cred, "By "+name)
		harness.API(t, f.s, cred, http.MethodPatch, path(p.ID, ""), map[string]any{"name": "Renamed " + name}).RequireStatus(t, http.StatusOK)
		harness.API(t, f.s, cred, http.MethodPatch, path(p.ID, "/settings"), map[string]any{"textRetentionDays": 5}).RequireStatus(t, http.StatusOK)
		row := harness.ProjectRowOf(t, p.ID)
		harness.Equal(t, "project row of "+name, [2]any{row.Name, row.TextRetentionDays}, [2]any{"Renamed " + name, 5})
	}
}

// internalDenied checks a route of audience `internal`: a session of owner or admin only, every key gets 403.
func (f *suite) internalDenied(t *testing.T, c route) {
	org := f.w.A
	// a project pending deletion, so the lifecycle routes have a target
	p := harness.CreateProject(t, f.s, f.owner(), "Pending "+c.name)
	harness.API(t, f.s, f.owner(), http.MethodDelete, path(p.ID, ""), nil).RequireStatus(t, http.StatusOK)
	before := harness.SnapshotTenant(t, org.Tenant.TenantID)
	envsBefore := harness.EnvRowsOf(t, p.ID)
	target := p.ID
	if c.name == "delete" || c.name == "delete-impact" {
		target = org.Tenant.ProjectID
	}
	for _, cred := range harness.CredentialsWithout(org, "cookie:owner", "cookie:admin") {
		harness.AssertCode(t, harness.API(t, f.s, cred.Credential, c.method, c.path(target), c.body), http.StatusForbidden, "FORBIDDEN")
	}
	harness.AssertUnchanged(t, org.Tenant.TenantID, before)
	harness.Equal(t, "environments of the pending project", harness.EnvRowsOf(t, p.ID), envsBefore)
}

func (f *suite) otherOrganization(t *testing.T) {
	for _, c := range []route{
		projectRoute("get", http.MethodGet, "", nil),
		projectRoute("rename", http.MethodPatch, "", map[string]any{"name": "Hijack"}),
		projectRoute("settings", http.MethodPatch, "/settings", map[string]any{"storeText": false}),
		projectRoute("delete", http.MethodDelete, "", nil),
		projectRoute("delete-impact", http.MethodGet, "/delete-impact", nil),
		projectRoute("pending-impact", http.MethodGet, "/pending-impact", nil),
		projectRoute("restore", http.MethodPost, "/restore", map[string]any{}),
		projectRoute("purge", http.MethodPost, "/purge", map[string]any{}),
		projectRoute("environments", http.MethodGet, "/environments", nil),
		projectRoute("create-environment", http.MethodPost, "/environments", map[string]any{"name": "Hijack"}),
	} {
		t.Run(c.name+" on a project of B answers 404 for the owner of A and changes nothing in A or B", func(t *testing.T) {
			a, b := f.w.A.Tenant.TenantID, f.w.B.Tenant.TenantID
			aBefore, bBefore := harness.SnapshotTenant(t, a), harness.SnapshotTenant(t, b)
			harness.AssertCode(t, harness.API(t, f.s, f.owner(), c.method, c.path(f.w.B.Tenant.ProjectID), c.body), http.StatusNotFound, "NOT_FOUND")
			harness.AssertUnchanged(t, a, aBefore)
			harness.AssertUnchanged(t, b, bBefore)
		})
	}
	t.Run("deleted-environments of B's project answers 200 [] (the id is not checked) and the list of A omits B's project", func(t *testing.T) {
		r := harness.API(t, f.s, f.owner(), http.MethodGet, path(f.w.B.Tenant.ProjectID, "/deleted-environments"), nil).RequireStatus(t, http.StatusOK)
		harness.Equal(t, "body", string(r.Body), "[]")
		for _, p := range f.listProjects(t, f.owner()) {
			harness.Equal(t, "tenant of the project "+p.ID, p.TenantID, f.w.A.Tenant.TenantID)
		}
	})
}

func (f *suite) invalidInput(t *testing.T) {
	long := strings.Repeat("x", 81)
	for _, c := range []struct {
		name, method, suffix string
		body                 any
	}{
		{"create: empty name", http.MethodPost, "", map[string]any{"name": ""}},
		{"create: blank name", http.MethodPost, "", map[string]any{"name": "   "}},
		{"create: 81 characters", http.MethodPost, "", map[string]any{"name": long}},
		{"create: no letters or digits", http.MethodPost, "", map[string]any{"name": "!!! ???"}},
		{"create: wrong type", http.MethodPost, "", map[string]any{"name": 5}},
		{"create: missing name", http.MethodPost, "", map[string]any{}},
		{"rename: empty name", http.MethodPatch, "/{p}", map[string]any{"name": ""}},
		{"rename: 81 characters", http.MethodPatch, "/{p}", map[string]any{"name": long}},
		{"rename: wrong type", http.MethodPatch, "/{p}", map[string]any{"name": nil}},
		{"settings: nothing to change", http.MethodPatch, "/{p}/settings", map[string]any{}},
		{"settings: retention 0", http.MethodPatch, "/{p}/settings", map[string]any{"textRetentionDays": 0}},
		{"settings: retention 3651", http.MethodPatch, "/{p}/settings", map[string]any{"textRetentionDays": 3651}},
		{"settings: retention 1.5", http.MethodPatch, "/{p}/settings", map[string]any{"textRetentionDays": 1.5}},
		{"settings: retention string", http.MethodPatch, "/{p}/settings", map[string]any{"textRetentionDays": "7"}},
		{"settings: storeText string", http.MethodPatch, "/{p}/settings", map[string]any{"storeText": "yes"}},
	} {
		t.Run(c.name+" answers 400 VALIDATION and changes nothing", func(t *testing.T) {
			tenant := f.w.A.Tenant
			before := harness.SnapshotTenant(t, tenant.TenantID)
			route := harness.ProjectsPath + strings.ReplaceAll(c.suffix, "{p}", tenant.ProjectID)
			harness.AssertCode(t, harness.API(t, f.s, f.owner(), c.method, route, c.body), http.StatusBadRequest, "VALIDATION")
			harness.AssertUnchanged(t, tenant.TenantID, before)
		})
	}
	t.Run("a project id that is not a uuid is an opaque string (an id is a non-empty string): the environment list answers 404 NOT_FOUND", func(t *testing.T) {
		harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodGet, path("not-a-uuid", "/environments"), nil), http.StatusNotFound, "NOT_FOUND")
	})
	t.Run("unauthenticated and no-organization callers", func(t *testing.T) {
		harness.AssertCode(t, harness.Raw(t, f.s, http.MethodGet, harness.ProjectsPath, nil, nil), http.StatusUnauthorized, "UNAUTHORIZED")
		harness.AssertCode(t, harness.API(t, f.s, harness.Bearer("ctx_not-a-key"), http.MethodGet, harness.ProjectsPath, nil), http.StatusUnauthorized, "UNAUTHORIZED")
	})
}
