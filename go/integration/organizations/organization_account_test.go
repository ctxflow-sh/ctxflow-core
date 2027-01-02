//go:build integration

package organizations

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const accountDeleteImpact = "/api/v1/account/delete-impact"

// TestTransferOwnership checks the hand-over of the owner role.
func TestTransferOwnership(t *testing.T) {
	f := startOrgSuite(t)
	t.Run("refuses the edge cases without a trace, then hands the owner role over", f.transfer)
}

func (f *orgSuite) transfer(t *testing.T) {
	w := harness.SeedWorld(t, f.s)
	tid := w.A.Tenant.TenantID
	owner := cookieOf(w.A, harness.RoleOwner)
	memberOf := func(org harness.WorldOrg, role harness.Role) string {
		return harness.MemberID(t, org.Tenant.TenantID, org.UserIDs[role])
	}
	transfer := func(cred harness.Credential, memberID string) harness.Resp {
		return harness.API(t, f.s, cred, http.MethodPost, orgAPI+"/transfer-ownership", map[string]any{"memberId": memberID})
	}
	bBefore := harness.SnapshotTenant(t, w.B.Tenant.TenantID)
	before := harness.SnapshotTenant(t, tid)
	ownerMember, viewerMember := memberOf(w.A, harness.RoleOwner), memberOf(w.A, harness.RoleViewer)

	assertEnvelopeCode(t, transfer(owner, ownerMember), http.StatusNotFound, "NOT_FOUND")
	assertEnvelopeCode(t, transfer(owner, "member-missing"), http.StatusNotFound, "NOT_FOUND")
	assertEnvelopeCode(t, transfer(owner, memberOf(w.B, harness.RoleMember)), http.StatusNotFound, "NOT_FOUND")
	for _, role := range []harness.Role{harness.RoleAdmin, harness.RoleMember, harness.RoleViewer} {
		assertEnvelopeCode(t, transfer(cookieOf(w.A, role), viewerMember), http.StatusForbidden, "FORBIDDEN")
	}
	// already an owner (a co-owner set by SQL, the API has no other way in this block)
	harness.Exec(t, `update member set role = 'owner' where id = $1`, viewerMember)
	withCoOwner := harness.SnapshotTenant(t, tid)
	assertEnvelopeCode(t, transfer(owner, viewerMember), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, tid, withCoOwner)
	harness.Exec(t, `update member set role = 'viewer' where id = $1`, viewerMember)
	harness.AssertUnchanged(t, tid, before)

	// success: member -> owner, owner -> admin, nobody else changes
	done := transfer(owner, memberOf(w.A, harness.RoleMember))
	if done.Status != http.StatusOK || strings.TrimSpace(string(done.Body)) != `{"ok":true}` {
		t.Fatalf("transfer -> %d %s, want 200 {\"ok\":true}", done.Status, done.Body)
	}
	assertSame(t, "roles", memberRoles(t, tid, true), map[string]string{
		w.A.UserIDs[harness.RoleOwner]: "admin", w.A.UserIDs[harness.RoleAdmin]: "admin",
		w.A.UserIDs[harness.RoleMember]: "owner", w.A.UserIDs[harness.RoleViewer]: "viewer",
	})
	assertSame(t, "tables changed", harness.ChangedTables(before, harness.SnapshotTenant(t, tid)), []string{"member"})
	harness.AssertUnchanged(t, w.B.Tenant.TenantID, bBefore)

	// read back: the roles at once, and the former owner cannot delete the organization
	roleOf := func(cred harness.Credential) string {
		return harness.Decode[struct{ Role string }](t, f.ok(t, cred, http.MethodGet, authOrg+"/get-active-member-role", nil)).Role
	}
	assertSame(t, "role of the former owner", roleOf(owner), "admin")
	assertSame(t, "role of the new owner", roleOf(cookieOf(w.A, harness.RoleMember)), "owner")
	assertEnvelopeCode(t, harness.API(t, f.s, owner, http.MethodDelete, orgAPI, nil), http.StatusForbidden, "FORBIDDEN")
	if got := f.ingest(t, w.A.IngestKey); got != http.StatusOK {
		t.Errorf("ingest -> %d, want 200", got)
	}
	// the new owner is an owner (impact answers 200)
	f.ok(t, cookieOf(w.A, harness.RoleMember), http.MethodGet, orgAPI+"/delete-impact", nil)
}

// TestAccountDelete checks the account delete by mail link and its effect on the organizations of the user.
func TestAccountDelete(t *testing.T) {
	f := startOrgSuite(t)
	t.Run("request -> link marks the sole-member organization and removes the user", f.requestAndOpen)
	t.Run("a link opened by another user answers 404 and leaves the token (a wrong value leaves it)", f.foreignLink)
	t.Run("a link with an unknown token answers 404 and changes nothing", f.unknownLink)
}

func (f *orgSuite) requestAndOpen(t *testing.T) {
	solo, shared := harness.SeedTenant(t, "acct-solo"), harness.SeedTenant(t, "acct-shared")
	email := "acct-" + solo.TenantID + "@example.test"
	user := harness.SeedMember(t, solo, harness.MemberOpts{Role: harness.RoleOwner, Email: email})
	// also a plain member of an organization that has its own owner
	harness.SeedMember(t, shared, harness.MemberOpts{Role: harness.RoleMember, Email: email})
	harness.SeedMember(t, shared, harness.MemberOpts{Role: harness.RoleOwner})
	c := cookie(user.Cookie)
	token := harness.IDOf(t, f.ok(t, c, http.MethodPost, "/api/v1/account/personal-tokens", map[string]any{"name": "acct", "expiresInDays": 30}))
	soloBefore, sharedBefore := harness.SnapshotTenant(t, solo.TenantID), harness.SnapshotTenant(t, shared.TenantID)

	impact := f.ok(t, c, http.MethodGet, accountDeleteImpact, nil)
	impact.ValidateContract(t)
	body := harness.Decode[struct {
		BlockedBy []any `json:"blockedBy"`
		Impact    struct {
			AlsoDeletesOrganizations []string `json:"alsoDeletesOrganizations"`
			Projects                 int      `json:"projects"`
			Environments             int      `json:"environments"`
			ActiveAPIKeys            int      `json:"activeApiKeys"`
		} `json:"impact"`
	}](t, impact)
	if len(body.BlockedBy) != 0 || body.Impact.Projects != 1 || body.Impact.Environments != 1 || body.Impact.ActiveAPIKeys != 1 {
		t.Errorf("delete-impact %s, want nothing blocking and 1 project, 1 environment, 1 key", impact.Body)
	}
	assertSame(t, "also deletes", body.Impact.AlsoDeletesOrganizations, []string{"acct-solo"})

	// request: a verification row, no other change
	row := harness.RequestAccountDeleteLink(t, f.s, c, user.UserID)
	link, expiresAt := row.DeleteAccountToken(), row.ExpiresAt
	if ttl := time.Until(expiresAt); ttl <= 23*time.Hour || ttl > 24*time.Hour {
		t.Errorf("the token expires in %v, want between 23 and 24 h", ttl)
	}
	assertSame(t, "users", len(harness.Rows[string](t, `select id from "user" where id = $1`, user.UserID)), 1)
	assertSame(t, "marker", len(markerOf(t, solo.TenantID)), 0)
	harness.AssertUnchanged(t, solo.TenantID, soloBefore)
	harness.AssertUnchanged(t, shared.TenantID, sharedBefore)

	// the user opens it
	done := f.ok(t, c, http.MethodGet, "/api/auth/delete-user/callback?token="+link, nil)
	if body := harness.Decode[map[string]any](t, done); body["success"] != true {
		t.Errorf("callback body %s, want success", done.Body)
	}
	f.assertAccountRemoved(t, user, link)
	f.assertSoloMarked(t, solo, user.UserID)
	f.assertSharedKept(t, shared, token)
	// read back: the session is gone
	assertEnvelopeCode(t, harness.API(t, f.s, c, http.MethodGet, accountDeleteImpact, nil), http.StatusUnauthorized, "UNAUTHORIZED")
}

func (f *orgSuite) assertAccountRemoved(t *testing.T, user harness.Member, link string) {
	t.Helper()
	assertSame(t, "link rows", harness.AccountLinkRows(t, link), 0)
	assertNoRows(t, user.UserID, []namedQuery{
		{"user", `select count(*)::int from "user" where id = $1`},
		{"session", `select count(*)::int from session where user_id = $1`},
		{"member", `select count(*)::int from member where user_id = $1`},
	})
}

// assertSoloMarked checks that the sole-member organization is marked, with everything under it.
func (f *orgSuite) assertSoloMarked(t *testing.T, solo harness.Tenant, userID string) {
	t.Helper()
	markers := markerOf(t, solo.TenantID)
	if len(markers) != 1 || markers[0].RequestedBy == nil || *markers[0].RequestedBy != userID {
		t.Fatalf("marker %+v, want one requested by the user", markers)
	}
	at := markers[0].RequestedAt
	if !allAt(deletionTimes(projectsOf(t, solo.TenantID)), at) || !allAt(deletionTimes(envsOf(t, solo.TenantID)), at) || !allAt(deletionTimes(keysOf(t, solo.TenantID)), at) {
		t.Errorf("the projects, environments and keys of the organization are not all marked at %v", at)
	}
	audit := orgAudit(t, solo.TenantID, "requested")
	if len(audit) != 1 || audit[0].ProjectID != nil || audit[0].RequestedBy == nil || *audit[0].RequestedBy != userID {
		t.Errorf("requested audit %+v, want one organization row by the user", audit)
	}
	if got := f.ingest(t, solo.Secret); got != http.StatusUnauthorized {
		t.Errorf("ingest in the marked organization -> %d, want 401", got)
	}
}

// assertSharedKept checks what the account delete does not remove: the personal token row, and the other organization
// with its data and its owner.
func (f *orgSuite) assertSharedKept(t *testing.T, shared harness.Tenant, tokenID string) {
	t.Helper()
	assertSame(t, "personal token rows", len(harness.Rows[string](t, `select id from apikey where id = $1`, tokenID)), 1)
	assertSame(t, "marker of the other organization", len(markerOf(t, shared.TenantID)), 0)
	assertSame(t, "other organization rows", len(harness.Rows[string](t, `select id from organization where id = $1`, shared.TenantID)), 1)
	projects := projectsOf(t, shared.TenantID)
	if len(projects) == 0 {
		t.Error("the other organization has no project")
	}
	for _, p := range projects {
		if p.DeletedAt != nil {
			t.Errorf("project %s of the other organization is deleted", p.ID)
		}
	}
	if got := f.ingest(t, shared.Secret); got != http.StatusOK {
		t.Errorf("ingest in the other organization -> %d, want 200", got)
	}
	assertSame(t, "members of the other organization", len(harness.Rows[string](t, `select id from member where organization_id = $1`, shared.TenantID)), 1)
}

func (f *orgSuite) foreignLink(t *testing.T) {
	tenant := harness.SeedTenant(t, "acct-foreign")
	user := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner, Email: "acct-foreign-" + tenant.TenantID + "@example.test"})
	stranger := harness.SeedMember(t, harness.SeedTenant(t, "acct-stranger"), harness.MemberOpts{})
	before := harness.SnapshotTenant(t, tenant.TenantID)
	link := harness.RequestAccountDeleteLink(t, f.s, cookie(user.Cookie), user.UserID).DeleteAccountToken()

	foreign := harness.API(t, f.s, cookie(stranger.Cookie), http.MethodGet, "/api/auth/delete-user/callback?token="+link, nil)
	if foreign.Status != http.StatusNotFound {
		t.Errorf("link opened by another user -> %d, want 404: %s", foreign.Status, foreign.Body)
	}
	assertSame(t, "link rows", harness.AccountLinkRows(t, link), 1)
	assertSame(t, "users", len(harness.Rows[string](t, `select id from "user" where id = $1`, user.UserID)), 1)
	assertSame(t, "marker", len(markerOf(t, tenant.TenantID)), 0)
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

func (f *orgSuite) unknownLink(t *testing.T) {
	tenant := harness.SeedTenant(t, "acct-bad-token")
	member := harness.SeedMember(t, tenant, harness.MemberOpts{})
	before := harness.SnapshotTenant(t, tenant.TenantID)
	res := harness.API(t, f.s, cookie(member.Cookie), http.MethodGet, "/api/auth/delete-user/callback?token=nope", nil)
	if res.Status != http.StatusNotFound {
		t.Errorf("unknown token -> %d, want 404: %s", res.Status, res.Body)
	}
	harness.AssertUnchanged(t, tenant.TenantID, before)
}
