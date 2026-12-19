//go:build integration

package envkeys

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// writeRoles is the expected result of each credential on the key endpoints (apiKey:create, apiKey:revoke): the
// roles of an organization may write, a viewer and a viewer service key may not, an ingest key is no caller.
var writeRoles = []struct {
	name   string
	status int
}{
	{"cookie:owner", 200},
	{"cookie:admin", 200},
	{"cookie:member", 200},
	{"cookie:viewer", 403},
	{"service-key:viewer", 403},
	{"service-key:member", 200},
	{"service-key:admin", 200},
	{"personal-token:owner", 200},
	{"ingest-key", 401},
}

// creatorOf is the created_by of a key made by the credential: the user of a cookie or a token, none for a service key.
func (k *ingestKeys) creatorOf(name string) string {
	switch {
	case strings.HasPrefix(name, "service-key:"):
		return ""
	case name == "personal-token:owner":
		return k.w.A.UserIDs[harness.RoleOwner]
	}
	return k.w.A.UserIDs[harness.Role(strings.TrimPrefix(name, "cookie:"))]
}

func (k *ingestKeys) roles(t *testing.T) {
	for _, c := range writeRoles {
		t.Run(c.name+": list, create, rotate and revoke answer as the role table says", func(t *testing.T) {
			k.roleCase(t, c.name, c.status)
		})
	}
}

// roleCase calls list, create, rotate and revoke as the credential and checks the answers against the role table.
func (k *ingestKeys) roleCase(t *testing.T, name string, status int) {
	a, b := k.w.A, k.w.B
	caller := harness.CredentialNamed(t, a, name)
	target := k.create(t, k.owner(), a, "target-"+name)
	toRevoke := k.create(t, k.owner(), a, "revoke-"+name)
	snapA, snapB := harness.SnapshotTenant(t, a.Tenant.TenantID), harness.SnapshotTenant(t, b.Tenant.TenantID)
	countBefore := keyCount(t, a.Tenant.EnvironmentID)

	// list (apiKey:read): every role of the organization; an ingest key is no caller
	list := harness.API(t, k.s, caller, http.MethodGet, k.path(a), nil)
	if status == http.StatusUnauthorized {
		harness.AssertCode(t, list, 401, "UNAUTHORIZED")
	} else if list.Status != http.StatusOK {
		t.Errorf("list -> %d", list.Status)
	}
	create := harness.API(t, k.s, caller, http.MethodPost, k.path(a), map[string]any{"name": "by-" + name})
	rotate := k.rotate(t, caller, a, target.ID, "rot-"+name)
	revoke := k.revoke(t, caller, a, toRevoke.ID)

	if status == http.StatusOK {
		k.assertWritten(t, name, countBefore, create, rotate, revoke, target.ID, toRevoke.ID)
	} else {
		code := map[int]string{403: "FORBIDDEN", 401: "UNAUTHORIZED"}[status]
		for _, res := range []harness.Resp{create, rotate, revoke} {
			harness.AssertCode(t, res, status, code)
		}
		harness.AssertUnchanged(t, a.Tenant.TenantID, snapA)
		harness.Equal(t, "key count", keyCount(t, a.Tenant.EnvironmentID), countBefore)
	}
	harness.AssertUnchanged(t, b.Tenant.TenantID, snapB)
}

// assertWritten checks the three writes of an allowed credential: the answers, the rows and the list.
func (k *ingestKeys) assertWritten(t *testing.T, name string, countBefore int, create, rotate, revoke harness.Resp, targetID, revokedID string) {
	t.Helper()
	created := harness.OK[createdKey](t, create)
	creator := keyRow(t, created.ID)
	if want := k.creatorOf(name); want == "" {
		if !creator.IsNull("created_by") {
			t.Errorf("created_by = %v, want NULL", creator["created_by"])
		}
	} else {
		harness.Equal(t, "created_by", creator.Str(t, "created_by"), want)
	}
	rotated := harness.OK[createdKey](t, rotate)
	harness.Equal(t, "replaced_by_id", keyRow(t, targetID).Str(t, "replaced_by_id"), rotated.ID)
	harness.OK[keyBody](t, revoke)
	if keyRow(t, revokedID).IsNull("revoked_at") {
		t.Error("the key was not revoked")
	}
	harness.Equal(t, "key count", keyCount(t, k.w.A.Tenant.EnvironmentID), countBefore+2)
	ids := map[string]bool{}
	for _, k := range k.list(t, k.owner(), k.w.A) {
		ids[k.ID] = true
	}
	if !ids[created.ID] || !ids[rotated.ID] {
		t.Errorf("the list lacks the new keys: %v", ids)
	}
}

func (k *ingestKeys) noCredentials(t *testing.T) {
	a, b := k.w.A, k.w.B
	snapA, snapB := harness.SnapshotTenant(t, a.Tenant.TenantID), harness.SnapshotTenant(t, b.Tenant.TenantID)
	harness.AssertCode(t, harness.Raw(t, k.s, http.MethodGet, k.path(a), nil, nil), 401, "UNAUTHORIZED")
	harness.AssertUnchanged(t, a.Tenant.TenantID, snapA)
	harness.AssertUnchanged(t, b.Tenant.TenantID, snapB)
}

func (k *ingestKeys) otherOrganization(t *testing.T) {
	for _, name := range []string{"cookie:owner", "service-key:admin", "personal-token:owner"} {
		t.Run(name+" of A gets 404 NOT_FOUND on the keys, project and environment of B, and nothing changes", func(t *testing.T) {
			k.crossOrganization(t, name)
		})
	}
}

func (k *ingestKeys) crossOrganization(t *testing.T, name string) {
	a, b := k.w.A, k.w.B
	caller := harness.CredentialNamed(t, a, name)
	bKeys, bKey := k.path(b), b.Tenant.KeyID
	// A's project with B's environment, and A's environment with B's key
	crossEnv := "/api/v1/projects/" + a.Tenant.ProjectID + "/environments/" + b.Tenant.EnvironmentID + "/api-keys"
	calls := []struct {
		name, method, path string
		body               any
	}{
		{"list B", http.MethodGet, bKeys, nil},
		{"create B", http.MethodPost, bKeys, map[string]any{"name": "x"}},
		{"rotate B", http.MethodPost, bKeys + "/" + bKey + "/rotate", map[string]any{"name": "x"}},
		{"revoke B", http.MethodPost, bKeys + "/" + bKey + "/revoke", map[string]any{}},
		{"list cross env", http.MethodGet, crossEnv, nil},
		{"create cross env", http.MethodPost, crossEnv, map[string]any{"name": "x"}},
		{"rotate B key in A env", http.MethodPost, k.path(a) + "/" + bKey + "/rotate", map[string]any{"name": "x"}},
		{"revoke B key in A env", http.MethodPost, k.path(a) + "/" + bKey + "/revoke", map[string]any{}},
	}
	snapA, snapB := harness.SnapshotTenant(t, a.Tenant.TenantID), harness.SnapshotTenant(t, b.Tenant.TenantID)
	bKeyBefore := keyRow(t, bKey)
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			harness.AssertCode(t, harness.API(t, k.s, caller, c.method, c.path, c.body), http.StatusNotFound, "NOT_FOUND")
		})
	}
	harness.AssertUnchanged(t, a.Tenant.TenantID, snapA)
	harness.AssertUnchanged(t, b.Tenant.TenantID, snapB)
	harness.Equal(t, "B's key", keyRow(t, bKey), bKeyBefore)
}

func (k *ingestKeys) limitedServiceKey(t *testing.T) {
	a := k.w.A
	owner := k.owner()
	project := harness.OK[struct{ ID string }](t, harness.API(t, k.s, owner, http.MethodPost, "/api/v1/projects", map[string]any{"name": "second-" + time.Now().Format("150405.000")}))
	envID := harness.One[string](t, `select id from environment where project_id = $1 order by created_at limit 1`, project.ID)
	minted := harness.OK[struct{ Secret string }](t, harness.API(t, k.s, owner, http.MethodPost, "/api/v1/organization/service-keys",
		map[string]any{"name": "limited", "role": "admin", "projectId": a.Tenant.ProjectID}))
	limited := harness.Credential{Bearer: minted.Secret}
	other := "/api/v1/projects/" + project.ID + "/environments/" + envID + "/api-keys"

	snapA := harness.SnapshotTenant(t, a.Tenant.TenantID)
	harness.AssertCode(t, harness.API(t, k.s, limited, http.MethodGet, other, nil), http.StatusNotFound, "NOT_FOUND")
	harness.AssertCode(t, harness.API(t, k.s, limited, http.MethodPost, other, map[string]any{"name": "x"}), http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, a.Tenant.TenantID, snapA)
	harness.Equal(t, "keys of the other project", keyCount(t, envID), 0)
	k.create(t, limited, a, "ok")
}

func (k *ingestKeys) deletedEnvironment(t *testing.T) {
	tenant := harness.SeedTenant(t, "keys-deleted-env")
	cookie := harness.SeedSession(t, tenant)
	// State the key API cannot build in one step: the environment is marked deleted directly.
	harness.Exec(t, `update environment set deleted_at = now() where id = $1`, tenant.EnvironmentID)
	before := harness.SnapshotTenant(t, tenant.TenantID)
	path := "/api/v1/projects/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID + "/api-keys"
	harness.AssertCode(t, harness.API(t, k.s, harness.Credential{Cookie: cookie}, http.MethodPost, path, map[string]any{"name": "x"}), http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

func (k *ingestKeys) invalidInput(t *testing.T) {
	for _, c := range []struct {
		name string
		body any
	}{
		{"name missing", map[string]any{}},
		{"name empty", map[string]any{"name": ""}},
		{"name blank after trim", map[string]any{"name": "    "}},
		{"name above 80 characters", map[string]any{"name": strings.Repeat("n", 81)}},
		{"name of the wrong type", map[string]any{"name": 5}},
	} {
		t.Run("create and rotate answer 400 VALIDATION with issues on name: "+c.name, func(t *testing.T) {
			a, b := k.w.A, k.w.B
			target := k.create(t, k.owner(), a, "to-rotate")
			snapA, snapB := harness.SnapshotTenant(t, a.Tenant.TenantID), harness.SnapshotTenant(t, b.Tenant.TenantID)
			for _, path := range []string{k.path(a), k.path(a) + "/" + target.ID + "/rotate"} {
				harness.AssertInvalid(t, harness.API(t, k.s, k.owner(), http.MethodPost, path, c.body), "name")
			}
			harness.AssertUnchanged(t, a.Tenant.TenantID, snapA)
			harness.AssertUnchanged(t, b.Tenant.TenantID, snapB)
		})
	}
}

func (k *ingestKeys) unauthenticatedKeys(t *testing.T) {
	for _, c := range []struct{ name, secret string }{
		{"no key", ""},
		{"malformed secret", "ctx_zzzz"},
		{"unknown well-formed secret", "ctx_deadbeef_" + strings.Repeat("A", 43)},
		{"a service key", k.w.A.ServiceKeys[harness.RoleAdmin].Secret},
	} {
		t.Run(c.name+" gets 401 on /v1/traces and /v1/whoami and writes nothing", func(t *testing.T) {
			a, b := k.w.A, k.w.B
			snapA, snapB := harness.SnapshotTenant(t, a.Tenant.TenantID), harness.SnapshotTenant(t, b.Tenant.TenantID)
			assertUnauthenticated(t, harness.PostTraces(t, k.s, c.secret, emptyBatch))
			assertUnauthenticated(t, k.whoami(t, c.secret))
			// The rejection write of an unknown or malformed key is not made at all, so there is no late write to
			// wait for; the pause only gives a wrongly written row time to appear before the check.
			time.Sleep(300 * time.Millisecond)
			harness.AssertUnchanged(t, a.Tenant.TenantID, snapA)
			harness.AssertUnchanged(t, b.Tenant.TenantID, snapB)
		})
	}
}
