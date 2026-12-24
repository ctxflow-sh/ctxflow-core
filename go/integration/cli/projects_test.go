//go:build integration

package cli

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestProjectRoundTrip creates a project with a token from the command line, checks its row and reads it back.
func TestProjectRoundTrip(t *testing.T) {
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	token := w.A.PersonalToken.Secret
	env := client(s, token)
	other := harness.SnapshotTenant(t, w.B.Tenant.TenantID)

	// create with --json: the answer of the API on stdout, ending in a newline, and nothing else
	created := run(t, env, "projects", "create", "--name", "From the terminal", "--json")
	project := decodeOutput[harness.Project](t, created)
	harness.Equal(t, "created name", project.Name, "From the terminal")
	harness.Equal(t, "created organization", project.TenantID, w.A.Tenant.TenantID)

	// the row in the database
	row := harness.ProjectRowOf(t, project.ID)
	harness.Equal(t, "row", []any{row.TenantID, row.Name, row.Slug, row.Kind, row.StoreText, row.TextRetentionDays, row.DeletedAt == nil},
		[]any{w.A.Tenant.TenantID, project.Name, project.Slug, project.Kind, project.StoreText, project.TextRetentionDays, true})

	// read back with --json: the body the API answers to the same token, unchanged in content
	one := run(t, env, "projects", "get", "--project-id", project.ID, "--json")
	assertSameAsAPI(t, s, token, harness.ProjectsPath+"/"+project.ID, one)
	harness.Equal(t, "project read back", decodeOutput[harness.Project](t, one), project)

	list := run(t, env, "projects", "list", "--json")
	assertSameAsAPI(t, s, token, harness.ProjectsPath, list)
	listed := harness.Find(t, decodeOutput[[]harness.Project](t, list), "the created project",
		func(p harness.Project) bool { return p.ID == project.ID })
	harness.Equal(t, "project in the list", listed, project)

	harness.AssertUnchanged(t, w.B.Tenant.TenantID, other)
}

// decodeOutput decodes a standard output that must be one JSON document ending in a newline.
func decodeOutput[T any](t *testing.T, stdout string) T {
	t.Helper()
	if !strings.HasSuffix(stdout, "\n") {
		t.Errorf("stdout does not end in a newline: %q", stdout)
	}
	return harness.Decode[T](t, harness.Resp{Body: []byte(stdout)})
}

// assertSameAsAPI checks that stdout holds the same JSON as GET path with the token.
func assertSameAsAPI(t *testing.T, s *harness.Server, token, path, stdout string) {
	t.Helper()
	body := harness.API(t, s, harness.Bearer(token), http.MethodGet, path, nil).RequireStatus(t, http.StatusOK).Body
	harness.AssertJSONEqual(t, "stdout for GET "+path, harness.JSONValue(t, []byte(stdout)), string(body))
}
