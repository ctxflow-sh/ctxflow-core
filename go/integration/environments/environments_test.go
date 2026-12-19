//go:build integration

// Package environments tests the life of an environment through the API (create, rename, settings, delete, restore,
// "Delete now", the purge sweep) and the error tables (roles, another organization, invalid input), written from the
// API spec (go/openapi.json).
package environments

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// suite is what the cases share: the default server and one with retention.max_days 30, each with its own world.
type suite struct {
	s, limited *harness.Server
	w, lw      *harness.World
}

// TestEnvironments runs every case of the environment routes against the real server.
func TestEnvironments(t *testing.T) {
	f := &suite{s: harness.StartServer(t), limited: harness.StartServer(t, harness.WithEnv("CTXFLOW_LIMITS_RETENTION_MAX_DAYS", "30"))}
	f.w, f.lw = harness.SeedWorld(t, f.s), harness.SeedWorld(t, f.limited)

	t.Run("environment lifecycle", func(t *testing.T) {
		t.Run("create -> rename -> settings -> delete -> restore -> delete -> Delete now -> purge sweep", f.lifecycle)
		t.Run("the project of a pending environment is deleted: restore and purge answer 409 and write nothing", f.parentDeleted)
		t.Run("a grace period that is over refuses the restore with 409 and writes nothing", f.graceOver)
		t.Run("settings with a plan limit: above the limit and null are refused (409), the limit itself is saved", f.planLimit)
	})
	t.Run("environments: roles", f.roles)
	t.Run("environments: another organization", f.otherOrganization)
	t.Run("environments: invalid input", f.invalidInput)
}

// base is the environment collection of a project.
func base(projectID string) string { return harness.ProjectsPath + "/" + projectID + "/environments" }

func (f *suite) owner() harness.Credential { return f.w.A.As(harness.RoleOwner) }

func (f *suite) call(t *testing.T, cred harness.Credential, method, route string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, cred, method, route, body)
}

// newProject creates a project of organization A through the API and returns it with its three environments.
func (f *suite) newProject(t *testing.T, name string) (harness.Project, []harness.EnvRow) {
	t.Helper()
	p := harness.CreateProject(t, f.s, f.owner(), name)
	return p, harness.EnvRowsOf(t, p.ID)
}

// create POSTs an environment as cred and returns the response.
func (f *suite) create(t *testing.T, cred harness.Credential, projectID, name string) harness.Resp {
	t.Helper()
	return f.call(t, cred, http.MethodPost, base(projectID), map[string]any{"name": name})
}

// environment reads the body of a successful create or rename and checks it against the contract.
func environment(t *testing.T, r harness.Resp) harness.Environment {
	t.Helper()
	r.RequireStatus(t, http.StatusOK).ValidateContract(t)
	return harness.Decode[harness.Environment](t, r)
}

// list reads the environments of a project as cred.
func (f *suite) list(t *testing.T, cred harness.Credential, projectID string) []harness.Environment {
	t.Helper()
	r := f.call(t, cred, http.MethodGet, base(projectID), nil).RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[[]harness.Environment](t, r)
}

// listedIDs is the ids of the environments the list answers.
func (f *suite) listedIDs(t *testing.T, projectID string) []string {
	t.Helper()
	var ids []string
	for _, e := range f.list(t, f.owner(), projectID) {
		ids = append(ids, e.ID)
	}
	return ids
}

// pending reads the deleted environments of a project.
func (f *suite) pending(t *testing.T, projectID string) []harness.PendingDeletion {
	t.Helper()
	return harness.ListPending(t, f.s, f.owner(), projectID)
}

// ingest posts one span with the key and returns the HTTP status.
func (f *suite) ingest(t *testing.T, secret string) int {
	t.Helper()
	return harness.PostTraces(t, f.s, secret, harness.SimpleTraceBody("environments-it", 1)).Status
}
