//go:build integration

package cli

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestMissingRole checks the 403 of one operation, creating a project, which needs the admin role: a key of a member is
// told the role, a web session of a member gets exactly `Forbidden`.
func TestMissingRole(t *testing.T) {
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	key := w.A.ServiceKeys[harness.RoleMember].Secret
	body := map[string]any{"name": "not allowed"}
	before := harness.SnapshotWorld(t, w)

	t.Run("a key is told the missing role, exit 4", func(t *testing.T) {
		want := harness.API(t, s, harness.Bearer(key), http.MethodPost, harness.ProjectsPath, body)
		envelope := harness.AssertEnvelope(t, want, http.StatusForbidden)
		harness.Equal(t, "code", envelope.Code, "FORBIDDEN")
		assertContains(t, envelope.Message, string(harness.RoleAdmin))

		args := []string{"projects", "create", "--name", "not allowed"}
		assertContains(t, assertFails(t, client(s, key), 4, args...), envelope.Message)
		assertServerError(t, client(s, key), 4, want, append(args, "--json")...)
	})
	t.Run("a web session still gets Forbidden", func(t *testing.T) {
		cred := harness.Credential{Cookie: w.A.Cookies[harness.RoleMember]}
		res := harness.API(t, s, cred, http.MethodPost, harness.ProjectsPath, body)
		harness.Equal(t, "message", harness.AssertEnvelope(t, res, http.StatusForbidden).Message, "Forbidden")
	})
	before.AssertUnchanged(t, w)
}
