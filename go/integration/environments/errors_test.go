//go:build integration

package environments

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// statusByCredential is what each credential of the organization may do: create an environment (any member, any key
// of the role member or above), and rename one and change its settings (admins only).
var statusByCredential = []struct {
	name           string
	create, rename int
}{
	{"cookie:owner", 200, 200},
	{"cookie:admin", 200, 200},
	{"cookie:member", 200, 403},
	{"cookie:viewer", 403, 403},
	{"service-key:admin", 200, 200},
	{"service-key:member", 200, 403},
	{"service-key:viewer", 403, 403},
	{"personal-token:owner", 200, 200},
}

func (f *suite) roles(t *testing.T) {
	t.Run("every credential of the organization lists the environments and reads the settings", f.everyCredentialReads)
	for _, c := range statusByCredential {
		t.Run(fmt.Sprintf("create: %s -> %d", c.name, c.create), func(t *testing.T) { f.createAs(t, c.name, c.create) })
	}
	for _, c := range statusByCredential {
		t.Run(fmt.Sprintf("rename and settings update: %s -> %d", c.name, c.rename), func(t *testing.T) { f.renameAs(t, c.name, c.rename) })
	}
	for _, c := range []struct{ name, method, suffix string }{
		{"delete", http.MethodDelete, ""},
		{"delete-impact", http.MethodGet, "/delete-impact"},
		{"pending-impact", http.MethodGet, "/pending-impact"},
		{"restore", http.MethodPost, "/restore"},
		{"purge", http.MethodPost, "/purge"},
	} {
		t.Run(c.name+": member, viewer and every key get 403 and nothing changes", func(t *testing.T) { f.internalDenied(t, c.name, c.method, c.suffix) })
	}
	t.Run("deleted-environments: member, viewer and every key get 403", f.deletedEnvironmentsDenied)
}

func (f *suite) everyCredentialReads(t *testing.T) {
	tenant := f.w.A.Tenant
	for _, c := range harness.APICredentials(f.w.A) {
		for _, route := range []string{base(tenant.ProjectID), base(tenant.ProjectID) + "/" + tenant.EnvironmentID + "/settings"} {
			if r := harness.API(t, f.s, c.Credential, http.MethodGet, route, nil); r.Status != http.StatusOK {
				t.Errorf("%s GET %s -> %d, want 200: %s", c.Name, route, r.Status, r.Body)
			}
		}
	}
}

func (f *suite) createAs(t *testing.T, name string, status int) {
	tenant := f.w.A.Tenant
	before := harness.SnapshotTenant(t, tenant.TenantID)
	r := f.create(t, harness.CredentialNamed(t, f.w.A, name), tenant.ProjectID, "By "+name)
	if status != http.StatusOK {
		harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
		harness.AssertUnchanged(t, tenant.TenantID, before)
		return
	}
	e := environment(t, r)
	row := harness.EnvRowOf(t, e.ID)
	harness.Equal(t, "environment row", [2]string{row.Name, row.ProjectID}, [2]string{"By " + name, tenant.ProjectID})
}

func (f *suite) renameAs(t *testing.T, name string, status int) {
	cred := harness.CredentialNamed(t, f.w.A, name)
	_, envs := f.newProject(t, "Roles "+name)
	target := envs[0]
	route := base(target.ProjectID) + "/" + target.ID
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	rename := harness.API(t, f.s, cred, http.MethodPatch, route, map[string]any{"name": "Renamed"})
	settings := harness.API(t, f.s, cred, http.MethodPatch, route+"/settings", map[string]any{"ledgerRetentionDays": 7})
	if status != http.StatusOK {
		harness.AssertCode(t, rename, http.StatusForbidden, "FORBIDDEN")
		harness.AssertCode(t, settings, http.StatusForbidden, "FORBIDDEN")
		harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
		return
	}
	rename.RequireStatus(t, http.StatusOK)
	settings.RequireStatus(t, http.StatusOK)
	row := harness.EnvRowOf(t, target.ID)
	harness.Equal(t, "environment row", [3]any{row.Name, row.Slug, row.LedgerRetentionDays}, [3]any{"Renamed", "dev", new(7)})
}

// internalDenied checks a route of audience `internal`: sessions of owner or admin only, every key gets 403.
func (f *suite) internalDenied(t *testing.T, name, method, suffix string) {
	p, envs := f.newProject(t, "Internal "+name)
	live, pending := envs[0], envs[1]
	harness.API(t, f.s, f.owner(), http.MethodDelete, base(p.ID)+"/"+pending.ID, nil).RequireStatus(t, http.StatusOK)
	target := pending
	if name == "delete" || name == "delete-impact" {
		target = live
	}
	harness.WaitPurgeIdle(t, f.s)
	tenant := f.w.A.Tenant.TenantID
	before := harness.SnapshotTenant(t, tenant)
	var body any
	if method == http.MethodPost {
		body = map[string]any{}
	}
	for _, c := range harness.CredentialsWithout(f.w.A, "cookie:owner", "cookie:admin") {
		harness.AssertCode(t, harness.API(t, f.s, c.Credential, method, base(p.ID)+"/"+target.ID+suffix, body), http.StatusForbidden, "FORBIDDEN")
	}
	harness.AssertUnchanged(t, tenant, before)
}

func (f *suite) deletedEnvironmentsDenied(t *testing.T) {
	route := harness.ProjectsPath + "/" + f.w.A.Tenant.ProjectID + "/deleted-environments"
	for _, c := range harness.CredentialsWithout(f.w.A, "cookie:owner", "cookie:admin") {
		harness.AssertCode(t, harness.API(t, f.s, c.Credential, http.MethodGet, route, nil), http.StatusForbidden, "FORBIDDEN")
	}
}

func (f *suite) otherOrganization(t *testing.T) {
	for _, c := range []struct {
		name, method, suffix string
		body                 any
	}{
		{"list", http.MethodGet, "", nil},
		{"create", http.MethodPost, "", map[string]any{"name": "Hijack"}},
		{"rename", http.MethodPatch, "/{e}", map[string]any{"name": "Hijack"}},
		{"delete", http.MethodDelete, "/{e}", nil},
		{"delete-impact", http.MethodGet, "/{e}/delete-impact", nil},
		{"pending-impact", http.MethodGet, "/{e}/pending-impact", nil},
		{"restore", http.MethodPost, "/{e}/restore", map[string]any{}},
		{"purge", http.MethodPost, "/{e}/purge", map[string]any{}},
		{"settings.get", http.MethodGet, "/{e}/settings", nil},
		{"settings.update", http.MethodPatch, "/{e}/settings", map[string]any{"ledgerRetentionDays": 5}},
	} {
		t.Run(c.name+" on B's project and environment answers 404 and changes nothing", func(t *testing.T) {
			a, b := f.w.A.Tenant.TenantID, f.w.B.Tenant.TenantID
			aBefore, bBefore := harness.SnapshotTenant(t, a), harness.SnapshotTenant(t, b)
			route := base(f.w.B.Tenant.ProjectID) + strings.ReplaceAll(c.suffix, "{e}", f.w.B.Tenant.EnvironmentID)
			harness.AssertCode(t, harness.API(t, f.s, f.owner(), c.method, route, c.body), http.StatusNotFound, "NOT_FOUND")
			harness.AssertUnchanged(t, a, aBefore)
			harness.AssertUnchanged(t, b, bBefore)
		})
	}
	t.Run("B's environment id under A's project answers 404 too", f.foreignEnvironmentID)
}

func (f *suite) foreignEnvironmentID(t *testing.T) {
	a, b := f.w.A.Tenant, f.w.B.Tenant
	bBefore, aBefore := harness.SnapshotTenant(t, b.TenantID), harness.SnapshotTenant(t, a.TenantID)
	for _, c := range []struct {
		method, suffix string
		body           any
	}{
		{http.MethodPatch, "", map[string]any{"name": "Hijack"}},
		{http.MethodDelete, "", nil},
		{http.MethodGet, "/settings", nil},
		{http.MethodPatch, "/settings", map[string]any{"ledgerRetentionDays": 5}},
	} {
		route := base(a.ProjectID) + "/" + b.EnvironmentID + c.suffix
		harness.AssertCode(t, harness.API(t, f.s, f.owner(), c.method, route, c.body), http.StatusNotFound, "NOT_FOUND")
	}
	harness.AssertUnchanged(t, b.TenantID, bBefore)
	harness.AssertUnchanged(t, a.TenantID, aBefore)
}

func (f *suite) invalidInput(t *testing.T) {
	long := strings.Repeat("x", 41)
	for _, c := range []struct {
		name, method, suffix string
		body                 any
	}{
		{"create: empty name", http.MethodPost, "", map[string]any{"name": ""}},
		{"create: 41 characters", http.MethodPost, "", map[string]any{"name": long}},
		{"create: no letters or digits", http.MethodPost, "", map[string]any{"name": "!!!"}},
		{"create: wrong type", http.MethodPost, "", map[string]any{"name": 1}},
		{"create: missing name", http.MethodPost, "", map[string]any{}},
		{"rename: empty name", http.MethodPatch, "/{e}", map[string]any{"name": "  "}},
		{"rename: 41 characters", http.MethodPatch, "/{e}", map[string]any{"name": long}},
		{"settings: missing field", http.MethodPatch, "/{e}/settings", map[string]any{}},
		{"settings: 0", http.MethodPatch, "/{e}/settings", map[string]any{"ledgerRetentionDays": 0}},
		{"settings: 3651", http.MethodPatch, "/{e}/settings", map[string]any{"ledgerRetentionDays": 3651}},
		{"settings: 1.5", http.MethodPatch, "/{e}/settings", map[string]any{"ledgerRetentionDays": 1.5}},
		{"settings: string", http.MethodPatch, "/{e}/settings", map[string]any{"ledgerRetentionDays": "7"}},
	} {
		t.Run(c.name+" answers 400 VALIDATION and changes nothing", func(t *testing.T) {
			tenant := f.w.A.Tenant
			before := harness.SnapshotTenant(t, tenant.TenantID)
			route := base(tenant.ProjectID) + strings.ReplaceAll(c.suffix, "{e}", tenant.EnvironmentID)
			harness.AssertCode(t, harness.API(t, f.s, f.owner(), c.method, route, c.body), http.StatusBadRequest, "VALIDATION")
			harness.AssertUnchanged(t, tenant.TenantID, before)
		})
	}
	t.Run("unauthenticated callers get 401", func(t *testing.T) {
		harness.AssertCode(t, harness.Raw(t, f.s, http.MethodGet, base(f.w.A.Tenant.ProjectID), nil, nil), http.StatusUnauthorized, "UNAUTHORIZED")
	})
}
