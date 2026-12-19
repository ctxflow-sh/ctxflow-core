//go:build integration

package organizations

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// authOrg is the organization routes of the browser session.
	authOrg = "/api/v1/auth/organization"
	// orgAPI is the organization routes of the management API.
	orgAPI = "/api/v1/organization"
	// projectsPath is the list of projects: the cheapest tenant read.
	projectsPath = "/api/v1/projects"
)

// cookie is the credential of a session cookie.
func cookie(value string) harness.Credential { return harness.Credential{Cookie: value} }

// cookieOf is the credential of the session of a role of an organization of the world.
func cookieOf(org harness.WorldOrg, role harness.Role) harness.Credential {
	return cookie(org.Cookies[role])
}

// snapshots are the digests of organizations A and B of a world.
type snapshots [2]harness.TenantSnapshot

// snapshotsOf digests A and B.
func snapshotsOf(t *testing.T, w *harness.World) snapshots {
	t.Helper()
	return snapshots{harness.SnapshotTenant(t, w.A.Tenant.TenantID), harness.SnapshotTenant(t, w.B.Tenant.TenantID)}
}

// assertBothUnchanged fails the test when A or B differ from before.
func assertBothUnchanged(t *testing.T, w *harness.World, before snapshots) {
	t.Helper()
	harness.AssertUnchanged(t, w.A.Tenant.TenantID, before[0])
	harness.AssertUnchanged(t, w.B.Tenant.TenantID, before[1])
}

// assertRefused checks the status and the code of an error body of a session route ({code, message}).
func assertRefused(t *testing.T, res harness.Resp, status int, code string) {
	t.Helper()
	assertCode(t, harness.AssertAuthError(t, res, status).Code, code, res)
}

// assertEnvelopeCode checks the status and the code of the error envelope of a management route.
func assertEnvelopeCode(t *testing.T, res harness.Resp, status int, code string) {
	t.Helper()
	assertCode(t, harness.AssertEnvelope(t, res, status).Code, code, res)
}

// assertCode fails the test when an error code is not the expected one.
func assertCode(t *testing.T, got, want string, res harness.Resp) {
	t.Helper()
	if got != want {
		t.Errorf("code %s, want %s: %s", got, want, res.Body)
	}
}

// memberRoles maps the members of an organization to their roles, by member id or by user id.
func memberRoles(t *testing.T, tenantID string, byUser bool) map[string]string {
	t.Helper()
	type row struct {
		Key  string `db:"key"`
		Role string `db:"role"`
	}
	out := map[string]string{}
	for _, r := range harness.Rows[row](t, `select case when $2 then user_id else id end as key, role from member where organization_id = $1`, tenantID, byUser) {
		out[r.Key] = r.Role
	}
	return out
}

// bearerCredentials are the credentials of an organization that are not a session: three service keys, the personal
// token and the ingest key.
func bearerCredentials(t *testing.T, org harness.WorldOrg) []harness.NamedCredential {
	t.Helper()
	var out []harness.NamedCredential
	for _, c := range harness.AllCredentials(org) {
		if !strings.HasPrefix(c.Name, "cookie:") {
			out = append(out, c)
		}
	}
	if len(out) != 5 {
		t.Fatalf("%d bearer credentials, want 5", len(out))
	}
	return out
}

// invitationRow is a row of the invitation table, every column as text so that two reads compare with ==.
type invitationRow struct {
	ID             string `db:"id"`
	OrganizationID string `db:"organization_id"`
	Email          string `db:"email"`
	Role           string `db:"role"`
	Status         string `db:"status"`
	InviterID      string `db:"inviter_id"`
	ExpiresAt      string `db:"expires_at"`
}

// invitationRows reads the invitation with this id: no row for an unknown id.
func invitationRows(t *testing.T, id string) []invitationRow {
	t.Helper()
	return harness.Rows[invitationRow](t, `select id, organization_id, email, coalesce(role, '') as role, status, inviter_id,
		expires_at::text as expires_at from invitation where id = $1`, id)
}

// invitationOf reads an invitation that must exist.
func invitationOf(t *testing.T, id string) invitationRow {
	t.Helper()
	rows := invitationRows(t, id)
	if len(rows) != 1 {
		t.Fatalf("%d invitation rows with id %s, want 1", len(rows), id)
	}
	return rows[0]
}

// memberRows lists "user:role" of the members of an organization, sorted in Go (the database collation may order the
// ids differently from a byte comparison).
func memberRows(t *testing.T, tenantID string) []string {
	t.Helper()
	rows := harness.Rows[string](t, `select user_id || ':' || role from member where organization_id = $1`, tenantID)
	slices.Sort(rows)
	return rows
}

// namedResp is the answer of a call with the name of the case it belongs to, for tables that run several calls.
type namedResp struct {
	name string
	res  harness.Resp
}

// namedQuery is a count query with a name, for assertNoRows.
type namedQuery struct{ name, sql string }

// assertNoRows fails for every query whose count with arg is not 0.
func assertNoRows(t *testing.T, arg string, queries []namedQuery) {
	t.Helper()
	for _, q := range queries {
		if got := harness.One[int](t, q.sql, arg); got != 0 {
			t.Errorf("%s: %d rows left, want 0", q.name, got)
		}
	}
}

// sortedCopy returns a sorted copy of a list of ids.
func sortedCopy(items []string) []string {
	out := slices.Clone(items)
	slices.Sort(out)
	return out
}

// assertSame fails when got and want differ.
func assertSame[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %v, want %v", what, got, want)
	}
}

// preview reads the public preview of an invitation.
func preview(t *testing.T, s *harness.Server, id string) harness.Resp {
	t.Helper()
	return harness.API(t, s, harness.Anonymous, http.MethodGet, "/api/v1/invitation-preview/"+id, nil)
}

// idOf decodes the id of a response body.
func idOf(t *testing.T, res harness.Resp) string {
	t.Helper()
	id := harness.Decode[struct {
		ID string `json:"id"`
	}](t, res).ID
	if id == "" {
		t.Fatalf("body without id: %s", res.Body)
	}
	return id
}

// freshOrg is a new organization with an owner of its own, so that the seat limits of the shared world never matter.
func freshOrg(t *testing.T, label string) (harness.Tenant, harness.Member) {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	return tenant, harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner})
}
