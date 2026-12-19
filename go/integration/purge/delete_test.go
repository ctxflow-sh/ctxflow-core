//go:build integration

package purge

import (
	"maps"
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	authPath = "/api/v1/auth"
	// account and project routes of the delete
	accountImpact = "/api/v1/account/delete-impact"
)

// oneSpan is the request every delete case posts to know whether a key works: one span, no attribute.
var oneSpan = harness.ExportRequest(harness.ExportOptions{
	Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{SpanID: "00f067aa0ba902b7", Name: "delete-it"})},
})

// ingest posts the span of the delete cases with the ingest key secret and returns the status.
func (f *suite) ingest(t *testing.T, secret string) int {
	t.Helper()
	return harness.PostTraces(t, f.s, secret, oneSpan).Status
}

// seedMember seeds a member of the tenant with the role.
func seedMember(t *testing.T, tenant harness.Tenant, role harness.Role) harness.Member {
	t.Helper()
	return harness.SeedMember(t, tenant, harness.MemberOpts{Role: role})
}

// deleteAccount is the whole flow: request the mail, read the token from the verification row (the mail goes to the log)
// and open the link as the user. It returns the answer of the link.
func (f *suite) deleteAccount(t *testing.T, m harness.Member) harness.Resp {
	t.Helper()
	cred := harness.Credential{Cookie: m.Cookie}
	link := harness.RequestAccountDeleteLink(t, f.s, cred, m.UserID)
	return harness.Get(t, f.s, cred, "/api/auth/delete-user/callback?token="+link.DeleteAccountToken())
}

// organizationExists counts the organization row (1 or 0).
func organizationExists(t *testing.T, tenantID string) int {
	t.Helper()
	return harness.Count(t, `select count(*)::int from organization where id = $1`, tenantID)
}

// deletionMarkers counts the rows that mark the organization for deletion.
func deletionMarkers(t *testing.T, tenantID string) int {
	t.Helper()
	return harness.Count(t, `select count(*)::int from organization_deletion where tenant_id = $1`, tenantID)
}

// accountImpactBody is the answer of the impact of an account delete.
type accountImpactBody struct {
	Impact struct {
		AlsoDeletesOrganizations []string
		Projects, Environments   *int
		Spans, ActiveAPIKeys     int
		LastIngestAt             *string
	}
	BlockedBy []blocking
}

// blocking is an organization that blocks the delete of an account: the account is its last owner and it has members.
type blocking struct {
	ID           string `json:"id"`
	Organization string
	Members      int
	Others       map[string]int
}

// TestDelete checks the delete of an account, an organization, a project and an environment, and who may do it.
func TestDelete(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("an owner makes a co-owner; one owner deletes their account; the org and the environment stay", f.coOwnerLeaves)
	t.Run("deletes the organization of a sole member with the account", f.soleMemberAccount)
	t.Run("answers 409 on the request and on the link until ownership moves", f.soleOwnerBlocked)
	t.Run("members lose access at once, keys stop, and after the grace period nothing is left", f.deleteOrganization)
	for _, role := range []harness.Role{harness.RoleMember, harness.RoleViewer} {
		t.Run(string(role)+" gets 403 on rename, delete and the impact of a project and an environment", func(t *testing.T) { f.refusedToRename(t, role) })
	}
	t.Run("owner and admin rename (the slug stays) and delete a project and an environment", f.renameAndDelete)
}

func (f *suite) coOwnerLeaves(t *testing.T) {
	tenant := harness.SeedTenant(t, "l2")
	first, second := seedMember(t, tenant, harness.RoleOwner), seedMember(t, tenant, harness.RoleMember)
	// The owner grants owner to the member.
	f.call(t, first.Cookie, http.MethodPost, authPath+"/organization/update-member-role",
		map[string]any{"memberId": harness.MemberID(t, tenant.TenantID, second.UserID), "role": "owner"}).RequireStatus(t, http.StatusOK)

	f.deleteAccount(t, first).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "the user", harness.UserExists(t, first.UserID), false)
	// The organization, its environment and its key are untouched, and ingestion works.
	harness.Equal(t, "the organization", organizationExists(t, tenant.TenantID), 1)
	harness.Equal(t, "deletion markers", deletionMarkers(t, tenant.TenantID), 0)
	harness.Equal(t, "ingest", f.ingest(t, tenant.Secret), http.StatusOK)
	harness.Equal(t, "projects as the co-owner", f.call(t, second.Cookie, http.MethodGet, harness.ProjectsPath, nil).Status, http.StatusOK)
	// The session of the deleted user is gone.
	harness.Equal(t, "projects as the deleted user", f.call(t, first.Cookie, http.MethodGet, harness.ProjectsPath, nil).Status, http.StatusUnauthorized)
}

func (f *suite) soleMemberAccount(t *testing.T) {
	tenant := harness.SeedTenant(t, "l2-alone")
	only := seedMember(t, tenant, harness.RoleOwner)
	impact := harness.OKExact[accountImpactBody](t, f.call(t, only.Cookie, http.MethodGet, accountImpact, nil))
	harness.Equal(t, "blockedBy", impact.BlockedBy, []blocking{})
	harness.Equal(t, "also deletes", impact.Impact.AlsoDeletesOrganizations, []string{"l2-alone"})
	harness.Equal(t, "active keys", impact.Impact.ActiveAPIKeys, 1)

	f.deleteAccount(t, only).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "the user", harness.UserExists(t, only.UserID), false)
	// The organization is marked (purged after the grace period) and its key stops at once.
	harness.Equal(t, "deletion markers", deletionMarkers(t, tenant.TenantID), 1)
	harness.Equal(t, "ingest", f.ingest(t, tenant.Secret), http.StatusUnauthorized)
}

func (f *suite) soleOwnerBlocked(t *testing.T) {
	tenant := harness.SeedTenant(t, "l3")
	owner := seedMember(t, tenant, harness.RoleOwner)
	seedMember(t, tenant, harness.RoleViewer)
	seedMember(t, tenant, harness.RoleViewer)

	impact := harness.OKExact[accountImpactBody](t, f.call(t, owner.Cookie, http.MethodGet, accountImpact, nil))
	harness.Equal(t, "blockedBy", impact.BlockedBy, []blocking{{ID: tenant.TenantID, Organization: "l3", Members: 3, Others: map[string]int{"viewer": 2}}})

	before := harness.SnapshotTenant(t, tenant.TenantID)
	f.call(t, owner.Cookie, http.MethodPost, authPath+"/delete-user", map[string]any{}).RequireStatus(t, http.StatusConflict)
	// A refused request stores no token and changes nothing (no trace).
	harness.Equal(t, "link rows", len(harness.DeleteAccountRows(t, owner.UserID)), 0)
	harness.AssertUnchanged(t, tenant.TenantID, before)
	// Even with a valid link the delete stops (the check also runs before the user is removed).
	harness.Exec(t, `insert into verification (id, identifier, value, expires_at)
		values ($1, 'delete-account-l3token', $2, now() + interval '1 hour')`, "ver-"+tenant.TenantID, owner.UserID)
	link := f.call(t, owner.Cookie, http.MethodGet, "/api/auth/delete-user/callback?token=l3token", nil)
	harness.Equal(t, "the link", link.Status, http.StatusConflict)
	harness.Equal(t, "the user", harness.UserExists(t, owner.UserID), true)
	harness.AssertUnchanged(t, tenant.TenantID, before)
	harness.Equal(t, "deletion markers", deletionMarkers(t, tenant.TenantID), 0)

	// Hand the owner role to a viewer: the account can go and the organization stays.
	target := harness.First(t, harness.Rows[string](t, `select id from member where organization_id = $1 and role = 'viewer' limit 1`, tenant.TenantID), "a viewer")
	f.call(t, owner.Cookie, http.MethodPost, orgPath+"/transfer-ownership", map[string]any{"memberId": target}).RequireStatus(t, http.StatusOK)
	// The former owner is an admin now and can leave.
	f.deleteAccount(t, owner).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "the user", harness.UserExists(t, owner.UserID), false)
	harness.Equal(t, "the organization", organizationExists(t, tenant.TenantID), 1)
	harness.Equal(t, "ingest", f.ingest(t, tenant.Secret), http.StatusOK)
}

// stableRows is the rows of a tenant that no background job changes (background jobs add derived ones): the rows of
// every table that carries tenant_id (the audit outlives what it describes), plus the account ones.
func stableRows(t *testing.T, tenantID string) map[string]int {
	t.Helper()
	all := tenantRows(t, tenantID)
	out := map[string]int{}
	for _, table := range []string{"organization", "member", "project", "environment", "api_key", "evidence_event", "evidence_chain_head"} {
		out[table] = all[table]
	}
	return out
}

// tenantRows counts the rows of every table that carries tenant_id, and the organization, member and invitation rows.
func tenantRows(t *testing.T, tenantID string) map[string]int {
	t.Helper()
	counts := harness.RowsWhere(t, "tenant_id", tenantID, "purge_audit")
	counts["member"] = harness.Count(t, `select count(*)::int from member where organization_id = $1`, tenantID)
	counts["invitation"] = harness.Count(t, `select count(*)::int from invitation where organization_id = $1`, tenantID)
	counts["organization"] = organizationExists(t, tenantID)
	return counts
}

// orgImpactBody is the answer of the impact of an organization delete.
type orgImpactBody struct {
	MembersLosingAccess map[string]int
	Projects            *int
	Environments        *int
	Spans               int
	ActiveAPIKeys       int
	LastIngestAt        *string
	PendingInvitations  *int
}

// orgUsers are the users of the organization delete case.
type orgUsers struct {
	owner, admin, member, viewer, ownerB harness.Member
	ownerBTenant                         string
}

func (f *suite) deleteOrganization(t *testing.T) {
	a, b := harness.SeedTenant(t, "l5-a"), harness.SeedTenant(t, "l5-b")
	u := orgUsers{
		owner: seedMember(t, a, harness.RoleOwner), admin: seedMember(t, a, harness.RoleAdmin), member: seedMember(t, a, harness.RoleMember),
		viewer: seedMember(t, a, harness.RoleViewer), ownerB: seedMember(t, b, harness.RoleOwner), ownerBTenant: b.TenantID,
	}
	harness.Equal(t, "ingest of A", f.ingest(t, a.Secret), http.StatusOK)
	harness.Equal(t, "ingest of B", f.ingest(t, b.Secret), http.StatusOK)
	bBefore := stableRows(t, b.TenantID)
	bAfter := maps.Clone(bBefore)
	// Its own ingest after the delete adds one span event (the resource and scope are deduplicated).
	bAfter["evidence_event"]++

	invitation := harness.OK[struct{ ID string }](t, f.call(t, u.owner.Cookie, http.MethodPost, authPath+"/organization/invite-member",
		map[string]any{"email": "invitee-l5@example.test", "role": "member"}))
	f.assertImpact(t, u.owner.Cookie)
	// An admin cannot delete the organization; nothing changes.
	harness.Equal(t, "delete as an admin", f.call(t, u.admin.Cookie, http.MethodDelete, orgPath, nil).Status, http.StatusForbidden)
	harness.Equal(t, "ingest after the refused delete", f.ingest(t, a.Secret), http.StatusOK)

	deleted := harness.OK[struct {
		ActiveOrganizationID harness.Optional[string] `json:"activeOrganizationId"`
	}](t, f.call(t, u.owner.Cookie, http.MethodDelete, orgPath, nil))
	if !deleted.ActiveOrganizationID.IsNull() {
		t.Errorf("activeOrganizationId %+v, want null", deleted.ActiveOrganizationID)
	}
	f.assertClosed(t, a, u, invitation.ID)

	// The other organization is untouched.
	harness.Equal(t, "ingest of B", f.ingest(t, b.Secret), http.StatusOK)
	harness.Equal(t, "projects of B", f.call(t, u.ownerB.Cookie, http.MethodGet, harness.ProjectsPath, nil).Status, http.StatusOK)
	harness.Equal(t, "rows of B", stableRows(t, b.TenantID), bAfter)

	// Past the grace period (the test sets the time; the 7 days are in the database), the sweep purges the organization:
	// nothing of it is left in any table.
	harness.Exec(t, `update organization_deletion set requested_at = now() - interval '8 days' where tenant_id = $1`, a.TenantID)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where tenant_id = $1`, a.TenantID)
	harness.Exec(t, `update project set deleted_at = now() - interval '8 days' where tenant_id = $1`, a.TenantID)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return organizationExists(t, a.TenantID) == 0 }, 0)
	if after := tenantRows(t, a.TenantID); !allZero(after) {
		t.Errorf("rows of A after the purge: %v", after)
	}
	harness.Equal(t, "rows of B", stableRows(t, b.TenantID), bAfter)
}

// assertImpact checks that the impact of the organization delete shows real counts.
func (f *suite) assertImpact(t *testing.T, cookie string) {
	t.Helper()
	impact := harness.OK[orgImpactBody](t, f.call(t, cookie, http.MethodGet, orgPath+"/delete-impact", nil))
	harness.Equal(t, "members losing access", impact.MembersLosingAccess, map[string]int{"owner": 1, "admin": 1, "member": 1, "viewer": 1})
	harness.Equal(t, "projects and environments", [2]*int{impact.Projects, impact.Environments}, [2]*int{new(1), new(1)})
	if impact.Spans <= 0 || impact.ActiveAPIKeys != 1 || impact.LastIngestAt == nil {
		t.Errorf("impact %+v: want spans, one active key and a last ingest", impact)
	}
}

// assertClosed checks what the delete of an organization closes at once: every member loses access, the key stops, the
// invitation is cancelled, and the organization routes are closed for it.
func (f *suite) assertClosed(t *testing.T, a harness.Tenant, u orgUsers, invitationID string) {
	t.Helper()
	// Their only organization is gone, so their session has no active organization (409).
	for _, m := range []harness.Member{u.owner, u.admin, u.member, u.viewer} {
		harness.Equal(t, "projects of "+m.Email, f.call(t, m.Cookie, http.MethodGet, harness.ProjectsPath, nil).Status, http.StatusConflict)
	}
	// A member whose session still points at the deleted organization gets 403, not data.
	harness.Exec(t, `update session set active_organization_id = $1 where user_id = $2`, a.TenantID, u.viewer.UserID)
	harness.Equal(t, "projects of a member of the deleted organization", f.call(t, u.viewer.Cookie, http.MethodGet, harness.ProjectsPath, nil).Status, http.StatusForbidden)
	// An admin whose session still points at it cannot create a project in it either.
	harness.Exec(t, `update session set active_organization_id = $1 where user_id = $2`, a.TenantID, u.admin.UserID)
	harness.Equal(t, "project in the deleted organization",
		f.call(t, u.admin.Cookie, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "late"}).Status, http.StatusForbidden)
	harness.Equal(t, "ingest", f.ingest(t, a.Secret), http.StatusUnauthorized)
	harness.Equal(t, "invitation", harness.One[string](t, `select status from invitation where id = $1`, invitationID), "canceled")
	// The organization endpoints are closed for it, and its list hides it.
	harness.Equal(t, "list-members", f.call(t, u.member.Cookie, http.MethodGet, authPath+"/organization/list-members?organizationId="+a.TenantID, nil).Status, http.StatusForbidden)
	// By slug too: the server resolves organizationSlug as well as the id.
	harness.Equal(t, "get-full-organization", f.call(t, u.member.Cookie, http.MethodGet, authPath+"/organization/get-full-organization?organizationSlug="+a.TenantID, nil).Status, http.StatusForbidden)
	harness.Equal(t, "set-active by slug", f.call(t, u.member.Cookie, http.MethodPost, authPath+"/organization/set-active", map[string]any{"organizationSlug": a.TenantID}).Status, http.StatusForbidden)
	listed := harness.OK[[]struct{ ID string }](t, f.call(t, u.member.Cookie, http.MethodGet, authPath+"/organization/list", nil))
	harness.AssertLacks(t, "organizations", harness.Pluck(listed, func(o struct{ ID string }) string { return o.ID }), a.TenantID)
	// The organization delete of the account routes is off.
	harness.Equal(t, "organization/delete", f.call(t, u.ownerB.Cookie, http.MethodPost, authPath+"/organization/delete", map[string]any{"organizationId": u.ownerBTenant}).Status, http.StatusNotFound)
	// Deleting it again is refused (403) for whoever still reaches it: the organization is marked.
	harness.Exec(t, `update session set active_organization_id = $1 where user_id = $2`, a.TenantID, u.owner.UserID)
	harness.Equal(t, "second delete", f.call(t, u.owner.Cookie, http.MethodDelete, orgPath, nil).Status, http.StatusForbidden)
}

func (f *suite) refusedToRename(t *testing.T, role harness.Role) {
	label := "d4-del-" + string(role)
	tenant := harness.SeedTenant(t, label)
	actor := seedMember(t, tenant, role)
	project := harness.ProjectsPath + "/" + tenant.ProjectID
	env := project + "/environments/" + tenant.EnvironmentID
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPatch, project, map[string]any{"name": "x"}},
		{http.MethodDelete, project, nil},
		{http.MethodPatch, env, map[string]any{"name": "x"}},
		{http.MethodDelete, env, nil},
		{http.MethodGet, project + "/delete-impact", nil},
		{http.MethodGet, env + "/delete-impact", nil},
		{http.MethodGet, orgPath + "/delete-impact", nil},
	} {
		harness.Equal(t, c.method+" "+c.path, f.call(t, actor.Cookie, c.method, c.path, c.body).Status, http.StatusForbidden)
	}
	harness.Equal(t, "ingest", f.ingest(t, tenant.Secret), http.StatusOK)
	row := harness.ProjectRowOf(t, tenant.ProjectID)
	if row.Name != label || row.DeletedAt != nil {
		t.Errorf("project %+v: want the name %q and not deleted", row, label)
	}
}

func (f *suite) renameAndDelete(t *testing.T) {
	tenant := harness.SeedTenant(t, "d4-ok")
	owner, admin := seedMember(t, tenant, harness.RoleOwner), seedMember(t, tenant, harness.RoleAdmin)
	project := harness.ProjectsPath + "/" + tenant.ProjectID
	env := project + "/environments/" + tenant.EnvironmentID

	f.call(t, owner.Cookie, http.MethodPatch, project, map[string]any{"name": "Renamed project"}).RequireStatus(t, http.StatusOK)
	f.call(t, admin.Cookie, http.MethodPatch, env, map[string]any{"name": "Renamed env"}).RequireStatus(t, http.StatusOK)
	p, e := harness.ProjectRowOf(t, tenant.ProjectID), harness.EnvRowOf(t, tenant.EnvironmentID)
	harness.Equal(t, "project", [2]string{p.Name, p.Slug}, [2]string{"Renamed project", "d4-ok"})
	harness.Equal(t, "environment", [2]string{e.Name, e.Slug}, [2]string{"Renamed env", "prod"})
	harness.Equal(t, "rename to blanks", f.call(t, owner.Cookie, http.MethodPatch, project, map[string]any{"name": "  "}).Status, http.StatusBadRequest)

	// Admin deletes the project: it is gone at once, its key stops.
	impact := harness.OK[harness.DeleteImpact](t, f.call(t, admin.Cookie, http.MethodGet, project+"/delete-impact", nil))
	harness.Equal(t, "environments", impact.Environments, new(1))
	f.call(t, admin.Cookie, http.MethodDelete, project, nil).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "the project", f.call(t, owner.Cookie, http.MethodGet, project, nil).Status, http.StatusNotFound)
	harness.Equal(t, "ingest", f.ingest(t, tenant.Secret), http.StatusUnauthorized)
	harness.Equal(t, "second delete", f.call(t, owner.Cookie, http.MethodDelete, project, nil).Status, http.StatusNotFound)
	harness.Equal(t, "impact of the environment", f.call(t, owner.Cookie, http.MethodGet, env+"/delete-impact", nil).Status, http.StatusNotFound)
}
