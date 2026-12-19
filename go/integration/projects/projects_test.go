//go:build integration

// Package projects tests the life of a project through the API (create, read, rename, settings, delete, restore,
// "Delete now", the purge sweep) and the error tables (roles, another organization, invalid input), written from the
// API spec (go/openapi.json).
package projects

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// suite is what the cases share: the default server and a limited one (projects.max 2, retention.max_days 20), each
// with its own world.
type suite struct {
	s, limited *harness.Server
	w, lw      *harness.World
}

// TestProjects runs every case of the project routes against the real server.
func TestProjects(t *testing.T) {
	f := &suite{s: harness.StartServer(t), limited: harness.StartServer(t,
		harness.WithEnv("CTXFLOW_LIMITS_PROJECTS_MAX", "2"), harness.WithEnv("CTXFLOW_LIMITS_RETENTION_MAX_DAYS", "20"))}
	f.w, f.lw = harness.SeedWorld(t, f.s), harness.SeedWorld(t, f.limited)

	t.Run("project lifecycle", func(t *testing.T) {
		t.Run("create -> rename -> settings -> delete -> restore -> delete -> Delete now -> purge sweep", f.lifecycle)
		t.Run("limits: projects.max counts live and pending projects, retention.max_days caps the text retention", f.limits)
	})
	t.Run("projects: roles", f.roles)
	t.Run("projects: another organization", f.otherOrganization)
	t.Run("projects: invalid input", f.invalidInput)
}

// path is the route of a project, with a suffix such as "/settings".
func path(projectID, suffix string) string { return harness.ProjectsPath + "/" + projectID + suffix }

func (f *suite) owner() harness.Credential { return f.w.A.As(harness.RoleOwner) }

// call sends a request of the suite to the default server.
func (f *suite) call(t *testing.T, cred harness.Credential, method, route string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, cred, method, route, body)
}

// countProjects is the number of project rows of the tenant, deleted ones included.
func countProjects(t *testing.T, tenantID string) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from project where tenant_id = $1`, tenantID)
}

// listProjects reads GET /projects as cred and checks the body against the contract.
func (f *suite) listProjects(t *testing.T, cred harness.Credential) []harness.Project {
	t.Helper()
	r := f.call(t, cred, http.MethodGet, harness.ProjectsPath, nil).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[[]harness.Project](t, r)
}

// getProject reads one project as cred and checks the body against the contract.
func (f *suite) getProject(t *testing.T, cred harness.Credential, id string) harness.Project {
	t.Helper()
	r := f.call(t, cred, http.MethodGet, path(id, ""), nil).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[harness.Project](t, r)
}
