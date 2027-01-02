//go:build integration

package audit

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// licensedOrg is an organization with its owner and a project of its own, on the server of l.
type licensedOrg struct {
	call
	org harness.Tenant
}

func newLicensedOrg(t *testing.T, s *harness.Server, label string) licensedOrg {
	t.Helper()
	org := harness.SeedTenant(t, label)
	cred := harness.Credential{Cookie: harness.SeedSession(t, org)}
	return licensedOrg{call{s: s, tenant: org.TenantID, cred: cred}, org}
}

// act runs actions of three areas, which must succeed and read back whether they are recorded or not.
func (o licensedOrg) act(t *testing.T) {
	t.Helper()
	path := harness.ProjectsPath + "/" + o.org.ProjectID
	harness.API(t, o.s, o.cred, http.MethodPatch, path, map[string]any{"name": "renamed"}).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "renamed read back", namedIn(t, o.call, harness.ProjectsPath, o.org.ProjectID), "renamed")
	keys := path + "/environments/" + o.org.EnvironmentID + "/api-keys"
	id := harness.IDOf(t, harness.API(t, o.s, o.cred, http.MethodPost, keys, map[string]any{"name": "k"}).RequireStatus(t, http.StatusOK))
	keyIn(t, o.call, keys, id)
	harness.API(t, o.s, o.cred, http.MethodPost, orgAPI+"/service-keys", map[string]any{"name": "ci", "role": "viewer"}).
		RequireStatus(t, http.StatusOK)
}

func actions(t *testing.T, tenantID string) []string {
	t.Helper()
	return harness.Pluck(events(t, tenantID), func(e event) string { return e.Action })
}

var actedActions = []string{"project.renamed", "api_key.created", "service_key.created"}

// AC-2: with neither audit_record nor audit_log an action succeeds and writes no row; either feature alone records.
func TestLicense(t *testing.T) {
	l := newLicensing(t)
	t.Run("AC-2: a self-hosted instance with no license writes nothing", func(t *testing.T) {
		o := newLicensedOrg(t, l.s, "audit-unlicensed")
		o.act(t)
		harness.Equal(t, "rows", actions(t, o.tenant), []string{})
	})
	t.Run("AC-2: an org cert with only audit_record, only audit_log or neither", func(t *testing.T) {
		record := newLicensedOrg(t, l.s, "audit-record")
		log := newLicensedOrg(t, l.s, "audit-log")
		other := newLicensedOrg(t, l.s, "audit-other")
		l.orgCert(t, record.tenant, map[string]any{}, featureRecord)
		l.orgCert(t, log.tenant, map[string]any{}, featureLog)
		l.orgCert(t, other.tenant, map[string]any{}, "spans_metered")
		for _, o := range []licensedOrg{record, log, other} {
			o.act(t)
		}
		harness.Equal(t, "audit_record", actions(t, record.tenant), actedActions)
		harness.Equal(t, "audit_log", actions(t, log.tenant), actedActions)
		harness.Equal(t, "another feature", actions(t, other.tenant), []string{})
	})
}

// AC-3: a refused or rolled back mutation writes no row and changes nothing.
func TestRefusedMutationsWriteNothing(t *testing.T) {
	f := newProjectSuite(t)
	a, b := f.w.A, f.w.B
	project := harness.ProjectsPath + "/" + a.Tenant.ProjectID
	harness.API(t, f.s, f.cred, http.MethodPost, project+"/score-configs", map[string]any{"name": "taken", "valueType": "like"}).
		RequireStatus(t, http.StatusOK)
	for _, c := range []struct {
		name         string
		cred         harness.Credential
		method, path string
		body         any
		status       int
	}{
		{"viewer renames a project", a.As(harness.RoleViewer), http.MethodPatch, project, map[string]any{"name": "x"}, http.StatusForbidden},
		{
			"viewer creates an api key", a.As(harness.RoleViewer), http.MethodPost,
			project + "/environments/" + a.Tenant.EnvironmentID + "/api-keys",
			map[string]any{"name": "x"},
			http.StatusForbidden,
		},
		{
			"viewer creates a service key", a.As(harness.RoleViewer), http.MethodPost, orgAPI + "/service-keys",
			map[string]any{"name": "x", "role": "viewer"},
			http.StatusForbidden,
		},
		{
			"another organization renames the project", b.As(harness.RoleOwner), http.MethodPatch, project,
			map[string]any{"name": "x"},
			http.StatusNotFound,
		},
		{
			"a duplicate score field name rolls back", f.cred, http.MethodPost, project + "/score-configs",
			map[string]any{"name": "taken", "valueType": "like"},
			http.StatusConflict,
		},
	} {
		t.Run("AC-3: "+c.name, func(t *testing.T) {
			before := harness.SnapshotWorld(t, f.w)
			rows := [2]int{len(events(t, a.Tenant.TenantID)), len(events(t, b.Tenant.TenantID))}
			harness.API(t, f.s, c.cred, c.method, c.path, c.body).RequireStatus(t, c.status)
			harness.Equal(t, "audit rows", [2]int{len(events(t, a.Tenant.TenantID)), len(events(t, b.Tenant.TenantID))}, rows)
			before.AssertUnchanged(t, f.w)
		})
	}
}
