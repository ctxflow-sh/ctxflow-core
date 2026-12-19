//go:build integration

package harness

import (
	"net/http"
	"slices"
	"testing"
)

// worldSuite is the server and the world the cases of TestWorld share.
type worldSuite struct {
	s *Server
	w *World
}

// TestWorld checks the world and snapshot helpers every other file relies on.
func TestWorld(t *testing.T) {
	s := StartServer(t)
	f := &worldSuite{s: s, w: SeedWorld(t, s)}

	t.Run("seedWorld", func(t *testing.T) {
		t.Run("seeds two organizations with the identities and credentials of every role", f.seedsEveryRole)
		t.Run("lets every credential of A list A's projects and gets 404 on B's project", f.credentialsStayInTheirOrg)
	})
	t.Run("snapshotTenant", func(t *testing.T) {
		t.Run("covers the rows of the organization and of its users", f.snapshotCoversRows)
		t.Run("is equal across reads and differs, in the project table only, after a rename", f.snapshotAfterRename)
		t.Run("is equal after a refused write: a viewer cookie and a viewer service key get 403", f.snapshotAfterRefusedWrite)
		t.Run("changes only the personal-token rows when a personal token is revoked", f.snapshotAfterRevoke)
	})
}

// projectIDs returns the ids of a JSON list body.
func projectIDs(t *testing.T, r Resp) []string {
	t.Helper()
	items := Decode[[]struct {
		ID string `json:"id"`
	}](t, r)
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	return ids
}

func (f *worldSuite) seedsEveryRole(t *testing.T) {
	for name, org := range map[string]WorldOrg{"A": f.w.A, "B": f.w.B} {
		assertMembersSeeded(t, name, org)
		assertKeysSeeded(t, name, org)
		if r := PostTraces(t, f.s, org.IngestKey, map[string]any{"resourceSpans": []any{}}); r.Status != http.StatusOK {
			t.Errorf("org %s: ingest -> %d", name, r.Status)
		}
	}
	if f.w.A.Tenant.TenantID == f.w.B.Tenant.TenantID {
		t.Error("A and B are the same tenant")
	}
}

// assertMembersSeeded checks that the org has one member per role, and the world knows their ids.
func assertMembersSeeded(t *testing.T, name string, org WorldOrg) {
	t.Helper()
	type memberRow struct {
		UserID string `db:"user_id"`
		Role   string `db:"role"`
	}
	roleOf := map[string]string{}
	for _, m := range Rows[memberRow](t, `select user_id, role from member where organization_id = $1`, org.Tenant.TenantID) {
		roleOf[m.UserID] = m.Role
	}
	if len(roleOf) != 4 {
		t.Fatalf("org %s: %d members, want 4", name, len(roleOf))
	}
	for _, role := range OrgRoles {
		if got := roleOf[org.UserIDs[role]]; got != string(role) {
			t.Errorf("org %s: user of %s has role %q", name, role, got)
		}
	}
}

// assertKeysSeeded checks the service keys, the personal token and the environment of the org.
func assertKeysSeeded(t *testing.T, name string, org WorldOrg) {
	t.Helper()
	for _, role := range serviceKeyRoles {
		meta := One[string](t, `select metadata from apikey where id = $1`, org.ServiceKeys[role].ID)
		var got struct{ Role string }
		DecodeJSON(t, meta, &got)
		if got.Role != string(role) {
			t.Errorf("org %s: service key %s metadata %s lacks role %s", name, role, meta, role)
		}
	}
	if n := len(Rows[string](t, `select id from apikey where id = $1 and config_id = 'personal'`, org.PersonalToken.ID)); n != 1 {
		t.Errorf("org %s: %d personal tokens, want 1", name, n)
	}
	if n := len(Rows[string](t, `select id from environment where id = $1 and project_id = $2`, org.Tenant.EnvironmentID, org.Tenant.ProjectID)); n != 1 {
		t.Errorf("org %s: %d environments, want 1", name, n)
	}
}

func (f *worldSuite) credentialsStayInTheirOrg(t *testing.T) {
	creds := APICredentials(f.w.A)
	if len(creds) != 8 || len(AllCredentials(f.w.A)) != 9 {
		t.Fatalf("%d API credentials and %d credentials, want 8 and 9", len(creds), len(AllCredentials(f.w.A)))
	}
	for _, c := range creds {
		list := API(t, f.s, c.Credential, http.MethodGet, "/api/v1/projects", nil)
		if list.Status != http.StatusOK {
			t.Errorf("%s: list -> %d", c.Name, list.Status)
			continue
		}
		list.ValidateContract(t)
		if ids := projectIDs(t, list); !slices.Equal(ids, []string{f.w.A.Tenant.ProjectID}) {
			t.Errorf("%s: lists %v, want only A's project", c.Name, ids)
		}
		if own := Get(t, f.s, c.Credential, "/api/v1/projects/"+f.w.A.Tenant.ProjectID); own.Status != http.StatusOK {
			t.Errorf("%s: own project -> %d", c.Name, own.Status)
		}
		if other := Get(t, f.s, c.Credential, "/api/v1/projects/"+f.w.B.Tenant.ProjectID); other.Status != http.StatusNotFound {
			t.Errorf("%s: B's project -> %d, want 404", c.Name, other.Status)
		}
	}
}

func (f *worldSuite) snapshotCoversRows(t *testing.T) {
	snap := SnapshotTenant(t, f.w.A.Tenant.TenantID)
	for _, table := range []string{"api_key", "apikey", PersonalTokens, "environment", "member", "organization", "project", "session", "user"} {
		if _, ok := snap[table]; !ok {
			t.Errorf("snapshot has no %s", table)
		}
	}
}

func (f *worldSuite) snapshotAfterRename(t *testing.T) {
	a, b := f.w.A, f.w.B
	before, beforeB := SnapshotTenant(t, a.Tenant.TenantID), SnapshotTenant(t, b.Tenant.TenantID)

	// Reads by cookie and by Bearer key leave the snapshot as it was.
	path := "/api/v1/projects/" + a.Tenant.ProjectID
	for _, c := range []Credential{{Cookie: a.Cookies[RoleViewer]}, {Bearer: a.ServiceKeys[RoleViewer].Secret}} {
		if r := Get(t, f.s, c, path); r.Status != http.StatusOK {
			t.Fatalf("read -> %d", r.Status)
		}
	}
	AssertUnchanged(t, a.Tenant.TenantID, before)

	rename := API(t, f.s, Credential{Cookie: a.Cookies[RoleOwner]}, http.MethodPatch, path, map[string]any{"name": "renamed-by-world-test"})
	if rename.Status != http.StatusOK {
		t.Fatalf("rename -> %d: %s", rename.Status, rename.Body)
	}
	rename.ValidateContract(t)
	if got := rename.Map(t); got["id"] != a.Tenant.ProjectID || got["name"] != "renamed-by-world-test" {
		t.Errorf("rename answered %v", got)
	}
	if name := One[string](t, `select name from project where id = $1`, a.Tenant.ProjectID); name != "renamed-by-world-test" {
		t.Errorf("row name %q", name)
	}
	if got := Get(t, f.s, Credential{Cookie: a.Cookies[RoleViewer]}, path).Map(t)["name"]; got != "renamed-by-world-test" {
		t.Errorf("read back name %v", got)
	}

	if changed := ChangedTables(before, SnapshotTenant(t, a.Tenant.TenantID)); !slices.Equal(changed, []string{"project"}) {
		t.Errorf("changed tables %v, want [project]", changed)
	}
	AssertUnchanged(t, b.Tenant.TenantID, beforeB)
}

func (f *worldSuite) snapshotAfterRefusedWrite(t *testing.T) {
	a, b := f.w.A, f.w.B
	path := "/api/v1/projects/" + a.Tenant.ProjectID
	before, beforeB := SnapshotTenant(t, a.Tenant.TenantID), SnapshotTenant(t, b.Tenant.TenantID)
	for _, c := range []Credential{{Cookie: a.Cookies[RoleViewer]}, {Bearer: a.ServiceKeys[RoleViewer].Secret}} {
		if r := API(t, f.s, c, http.MethodPatch, path, map[string]any{"name": "denied"}); r.Status != http.StatusForbidden {
			t.Errorf("viewer write -> %d, want 403", r.Status)
		}
	}
	AssertUnchanged(t, a.Tenant.TenantID, before)
	AssertUnchanged(t, b.Tenant.TenantID, beforeB)
}

func (f *worldSuite) snapshotAfterRevoke(t *testing.T) {
	a, b := f.w.A, f.w.B
	before, beforeB := SnapshotTenant(t, a.Tenant.TenantID), SnapshotTenant(t, b.Tenant.TenantID)
	revoke := API(t, f.s, Credential{Cookie: a.Cookies[RoleOwner]}, http.MethodPost,
		"/api/v1/account/personal-tokens/"+a.PersonalToken.ID+"/revoke", map[string]any{})
	if revoke.Status != http.StatusOK {
		t.Fatalf("revoke -> %d: %s", revoke.Status, revoke.Body)
	}
	if changed := ChangedTables(before, SnapshotTenant(t, a.Tenant.TenantID)); !slices.Equal(changed, []string{PersonalTokens}) {
		t.Errorf("changed tables %v, want [%s]", changed, PersonalTokens)
	}
	AssertUnchanged(t, b.Tenant.TenantID, beforeB)
	if dead := Get(t, f.s, Credential{Bearer: a.PersonalToken.Secret}, "/api/v1/projects"); dead.Status != http.StatusUnauthorized {
		t.Errorf("revoked token -> %d, want 401", dead.Status)
	}
}
