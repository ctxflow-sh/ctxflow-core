//go:build integration

package organizations

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

// membersSuite is what the cases of TestMembers share: a server and the world.
type membersSuite struct {
	s *harness.Server
	w *harness.World
}

// TestMembers checks inviting, role changes, removal, leaving and switching the active organization.
func TestMembers(t *testing.T) {
	s := harness.StartServer(t)
	f := &membersSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("L1 invite, accept, remove", func(t *testing.T) {
		t.Run("removes the member's access and keeps the environment's key ingesting", f.removeKeepsKeys)
	})
	t.Run("L4 roles and the last owner", func(t *testing.T) {
		t.Run("never removes, demotes or lets the last owner leave: 409 CONFLICT, nothing changes", f.lastOwner)
		t.Run("an admin gets 403 on an owner and on granting owner; an owner can grant owner", f.adminLimits)
		t.Run("transfers ownership: target becomes owner, caller becomes admin", f.transfer)
	})
	t.Run("members part: member and viewer", func(t *testing.T) {
		for _, role := range []harness.Role{harness.RoleMember, harness.RoleViewer} {
			t.Run(fmt.Sprintf("%s gets 403 on role change and removal", role), func(t *testing.T) { f.lowRolesRefused(t, role) })
		}
	})
	t.Run("closed sign-up (default)", func(t *testing.T) {
		t.Run("refuses a new uninvited email and lets an invited one create an account", f.closedSignUp)
	})
	t.Run("member lifecycle", func(t *testing.T) {
		t.Run("changes a role, removes a member, and lets another member leave, with side effects", f.lifecycle)
		t.Run("an admin removes a member and keeps their own role", f.adminRemoves)
	})
	t.Run("member errors", f.errors)
	t.Run("set-active", f.setActive)
}

func (f *membersSuite) post(t *testing.T, cred harness.Credential, path string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, cred, http.MethodPost, path, body)
}

func roleOf(t *testing.T, memberID string) string {
	t.Helper()
	rows := harness.Rows[string](t, `select role from member where id = $1`, memberID)
	if len(rows) == 0 {
		return ""
	}
	return rows[0]
}

func (f *membersSuite) removeKeepsKeys(t *testing.T) {
	tenant, owner := freshOrg(t, "l1")
	invitee := harness.SeedUser(t)
	invited := f.post(t, cookie(owner.Cookie), authOrg+"/invite-member", map[string]any{"email": invitee.Email, "role": "member"})
	if invited.Status != http.StatusOK {
		t.Fatalf("invite -> %d: %s", invited.Status, invited.Body)
	}
	accepted := f.post(t, cookie(invitee.Cookie), authOrg+"/accept-invitation", map[string]any{"invitationId": harness.IDOf(t, invited)})
	if accepted.Status != http.StatusOK {
		t.Fatalf("accept -> %d: %s", accepted.Status, accepted.Body)
	}

	listed := harness.Get(t, f.s, cookie(owner.Cookie), authOrg+"/list-members")
	var added struct{ ID, Role string }
	for _, m := range harness.Decode[struct {
		Members []struct{ ID, UserID, Role string } `json:"members"`
	}](t, listed).Members {
		if m.UserID == invitee.UserID {
			added.ID, added.Role = m.ID, m.Role
		}
	}
	if added.Role != "member" {
		t.Fatalf("list-members %s: the invitee is %q, want member", listed.Body, added.Role)
	}

	// The invitee works in the organization (the session became active on accept).
	if res := harness.Get(t, f.s, cookie(invitee.Cookie), projectsPath); res.Status != http.StatusOK {
		t.Errorf("GET /projects as the new member -> %d, want 200", res.Status)
	}
	// A key the member creates belongs to the environment, not to the member.
	created := f.post(t, cookie(invitee.Cookie), fmt.Sprintf("/api/v1/projects/%s/environments/%s/api-keys", tenant.ProjectID, tenant.EnvironmentID), map[string]any{"name": "by-member"})
	if created.Status != http.StatusOK {
		t.Fatalf("create key -> %d: %s", created.Status, created.Body)
	}
	memberKey := harness.Decode[struct{ Secret string }](t, created).Secret
	f.assertIngests(t, "the key of the member", memberKey, http.StatusOK)

	removed := f.post(t, cookie(owner.Cookie), authOrg+"/remove-member", map[string]any{"memberIdOrEmail": added.ID})
	if removed.Status != http.StatusOK {
		t.Fatalf("remove -> %d: %s", removed.Status, removed.Body)
	}
	if res := harness.Get(t, f.s, cookie(invitee.Cookie), projectsPath); res.Status != http.StatusForbidden {
		t.Errorf("GET /projects after the removal -> %d, want 403", res.Status)
	}
	f.assertIngests(t, "the key of the environment", tenant.Secret, http.StatusOK)
	f.assertIngests(t, "the key the member created", memberKey, http.StatusOK)
}

func (f *membersSuite) assertIngests(t *testing.T, what, secret string, want int) {
	t.Helper()
	if got := harness.PostOneSpan(t, f.s, secret); got != want {
		t.Errorf("ingest with %s -> %d, want %d", what, got, want)
	}
}

// assertDomainRefused checks the status of an error body of a session route and that its message names the rule.
func assertDomainRefused(t *testing.T, res harness.Resp, status int, message string) {
	t.Helper()
	if got := harness.AssertAuthError(t, res, status); !strings.Contains(got.Message, message) {
		t.Errorf("message %q does not contain %q", got.Message, message)
	}
}

func (f *membersSuite) lastOwner(t *testing.T) {
	tenant, owner := freshOrg(t, "l4-last")
	harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember})
	ownerMember := harness.ActiveMemberID(t, f.s, owner.Cookie)
	before := harness.SnapshotTenant(t, tenant.TenantID)

	for _, c := range []struct {
		name string
		body map[string]any
	}{
		{"update-member-role", map[string]any{"memberId": ownerMember, "role": "admin"}},
		{"remove-member", map[string]any{"memberIdOrEmail": ownerMember}},
		{"leave", map[string]any{"organizationId": tenant.TenantID}},
	} {
		assertDomainRefused(t, f.post(t, cookie(owner.Cookie), authOrg+"/"+c.name, c.body), http.StatusConflict, "needs at least one owner")
	}
	if got := roleOf(t, ownerMember); got != "owner" {
		t.Errorf("the owner is now %q, want owner", got)
	}
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

func (f *membersSuite) adminLimits(t *testing.T) {
	tenant, owner := freshOrg(t, "l4-admin")
	adminM := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleAdmin})
	plain := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember})
	ownerMember := harness.ActiveMemberID(t, f.s, owner.Cookie)
	adminMember := harness.ActiveMemberID(t, f.s, adminM.Cookie)
	plainMember := harness.ActiveMemberID(t, f.s, plain.Cookie)
	change := func(m harness.Member, id string, role harness.Role) harness.Resp {
		return f.post(t, cookie(m.Cookie), authOrg+"/update-member-role", map[string]any{"memberId": id, "role": role})
	}

	for _, c := range []namedResp{
		{"demote the owner", change(adminM, ownerMember, harness.RoleMember)},
		{"grant owner", change(adminM, plainMember, harness.RoleOwner)},
		{"make oneself owner", change(adminM, adminMember, harness.RoleOwner)},
		{"remove the owner", f.post(t, cookie(adminM.Cookie), authOrg+"/remove-member", map[string]any{"memberIdOrEmail": ownerMember})},
	} {
		if c.res.Status != http.StatusForbidden {
			t.Errorf("admin tries to %s -> %d, want 403", c.name, c.res.Status)
		}
	}
	assertSame(t, "roles", memberRoles(t, tenant.TenantID, false), map[string]string{ownerMember: "owner", adminMember: "admin", plainMember: "member"})

	// The owner makes a co-owner; with two owners one can then be demoted.
	for _, role := range []harness.Role{harness.RoleOwner, harness.RoleViewer} {
		if res := change(owner, plainMember, role); res.Status != http.StatusOK {
			t.Errorf("owner sets %s -> %d, want 200: %s", role, res.Status, res.Body)
		}
	}
}

func (f *membersSuite) transfer(t *testing.T) {
	tenant, owner := freshOrg(t, "l4-transfer")
	target := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember})
	ownerMember := harness.ActiveMemberID(t, f.s, owner.Cookie)
	targetMember := harness.ActiveMemberID(t, f.s, target.Cookie)
	transfer := func() harness.Resp {
		return f.post(t, cookie(owner.Cookie), orgAPI+"/transfer-ownership", map[string]any{"memberId": targetMember})
	}

	if res := transfer(); res.Status != http.StatusOK {
		t.Fatalf("transfer -> %d: %s", res.Status, res.Body)
	}
	assertSame(t, "roles", memberRoles(t, tenant.TenantID, false), map[string]string{ownerMember: "admin", targetMember: "owner"})
	if res := transfer(); res.Status != http.StatusForbidden {
		t.Errorf("second transfer by the former owner -> %d, want 403", res.Status)
	}
}

func (f *membersSuite) lowRolesRefused(t *testing.T, role harness.Role) {
	tenant, _ := freshOrg(t, "d4-"+string(role))
	actor := harness.SeedMember(t, tenant, harness.MemberOpts{Role: role})
	other := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleViewer})
	otherMember := harness.ActiveMemberID(t, f.s, other.Cookie)

	for _, c := range []namedResp{
		{"role change", f.post(t, cookie(actor.Cookie), authOrg+"/update-member-role", map[string]any{"memberId": otherMember, "role": "admin"})},
		{"removal", f.post(t, cookie(actor.Cookie), authOrg+"/remove-member", map[string]any{"memberIdOrEmail": otherMember})},
		{"transfer", f.post(t, cookie(actor.Cookie), orgAPI+"/transfer-ownership", map[string]any{"memberId": otherMember})},
	} {
		if c.res.Status != http.StatusForbidden {
			t.Errorf("%s by a %s -> %d, want 403", c.name, role, c.res.Status)
		}
	}
	if got := roleOf(t, otherMember); got != "viewer" {
		t.Errorf("the viewer is now %q: the member row must be unchanged", got)
	}
}

// signUpByMagicLink asks for a magic link for email with the sign-up intent, follows it and returns where the server
// sends the browser.
func (f *membersSuite) signUpByMagicLink(t *testing.T, email string) string {
	t.Helper()
	asked := f.post(t, harness.Anonymous, "/api/v1/auth/sign-in/magic-link", map[string]any{"email": email, "intent": "signup", "name": "Sign Up"})
	if asked.Status != http.StatusOK {
		t.Fatalf("magic-link -> %d: %s", asked.Status, asked.Body)
	}
	return harness.GetNoFollow(t, f.s.LoggedLink(t, email, "Your ctxflow sign-in link"), nil).Header.Get("Location")
}

func (f *membersSuite) closedSignUp(t *testing.T) {
	_, owner := freshOrg(t, "signup")
	id := uuid.NewString()
	invited, stranger := "invited-"+id+"@example.test", "stranger-"+id+"@example.test"
	if res := f.post(t, cookie(owner.Cookie), authOrg+"/invite-member", map[string]any{"email": invited, "role": "member"}); res.Status != http.StatusOK {
		t.Fatalf("invite -> %d: %s", res.Status, res.Body)
	}
	users := func(email string) int {
		return len(harness.Rows[string](t, `select id from "user" where email = $1`, email))
	}

	// On /login (intent signin) a stranger creates nothing and gets the "no account" mail, not a sign-in link.
	signin := f.post(t, harness.Anonymous, "/api/v1/auth/sign-in/magic-link", map[string]any{"email": stranger, "intent": "signin"})
	if signin.Status != http.StatusOK {
		t.Fatalf("magic-link with intent signin -> %d: %s", signin.Status, signin.Body)
	}
	f.s.LoggedLink(t, stranger, "No ctxflow account for this email")
	if got := f.s.LoggedMailCount(stranger, "Your ctxflow sign-in link"); got != 0 {
		t.Errorf("%d sign-in mails to a stranger with intent signin, want none", got)
	}
	if got := users(stranger); got != 0 {
		t.Errorf("%d users for the stranger after a signin request, want 0", got)
	}

	// With intent signup the closed sign-up still refuses the stranger and lets the invited one in.
	if got := f.signUpByMagicLink(t, stranger); !strings.Contains(got, "error=signup_closed") {
		t.Errorf("stranger is sent to %q, want error=signup_closed", got)
	}
	if got := users(stranger); got != 0 {
		t.Errorf("%d users for the stranger, want 0", got)
	}
	if got := f.signUpByMagicLink(t, invited); strings.Contains(got, "error=") {
		t.Errorf("invited is sent to %q, want no error", got)
	}
	if got := users(invited); got != 1 {
		t.Errorf("%d users for the invited, want 1", got)
	}
}

// activeOrgOf reads the active organization of a session.
func (f *membersSuite) activeOrgOf(t *testing.T, cookieValue string) *string {
	t.Helper()
	return harness.Decode[harness.SessionBody](t, harness.Get(t, f.s, cookie(cookieValue), "/api/v1/auth/session")).Session.ActiveOrganizationID
}

func (f *membersSuite) assertActiveOrg(t *testing.T, what, cookieValue string, want *string) {
	t.Helper()
	assertSame(t, "active organization of "+what, f.activeOrgOf(t, cookieValue), want)
}

// addMember seeds a member of a tenant and returns it with its member id.
func addMember(t *testing.T, tenant harness.Tenant, role harness.Role) (harness.Member, string) {
	t.Helper()
	m := harness.SeedMember(t, tenant, harness.MemberOpts{Role: role, Email: "m-" + uuid.NewString() + "@example.test"})
	return m, harness.MemberID(t, tenant.TenantID, m.UserID)
}

func (f *membersSuite) lifecycle(t *testing.T) {
	tenant := harness.SeedTenant(t, "m-life")
	owner, ownerMember := addMember(t, tenant, harness.RoleOwner)
	target, targetMember := addMember(t, tenant, harness.RoleViewer)
	leaver, leaverMember := addMember(t, tenant, harness.RoleMember)
	bBefore := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)
	targetSession := harness.Rows[string](t, `select id || ':' || coalesce(active_organization_id, '') from session where user_id = $1`, target.UserID)

	// Update role: response, row, other members untouched, read back.
	changed := f.post(t, cookie(owner.Cookie), authOrg+"/update-member-role", map[string]any{"memberId": targetMember, "role": "admin"})
	if body := harness.Decode[map[string]any](t, changed); changed.Status != http.StatusOK || body["id"] != targetMember || body["userId"] != target.UserID || body["role"] != "admin" {
		t.Fatalf("update-member-role -> %d %s", changed.Status, changed.Body)
	}
	assertSame(t, "roles", []string{roleOf(t, targetMember), roleOf(t, leaverMember), roleOf(t, ownerMember)}, []string{"admin", "member", "owner"})
	active := harness.Get(t, f.s, cookie(target.Cookie), authOrg+"/get-active-member-role")
	if body := harness.Decode[map[string]any](t, active); body["role"] != "admin" {
		t.Errorf("get-active-member-role %s, want admin", active.Body)
	}
	// The new admin manages members at once (role is re-read per request).
	if res := harness.Get(t, f.s, cookie(target.Cookie), authOrg+"/list-members"); res.Status != http.StatusOK {
		t.Errorf("list-members as the new admin -> %d, want 200", res.Status)
	}

	f.leave(t, tenant, leaver, leaverMember, targetMember)
	f.removeByEmail(t, owner, target, targetMember, ownerMember, targetSession)
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, bBefore)
}

// leave checks that a member leaves: the member row and this session's active org go; other members stay.
func (f *membersSuite) leave(t *testing.T, tenant harness.Tenant, leaver harness.Member, leaverMember, targetMember string) {
	t.Helper()
	left := f.post(t, cookie(leaver.Cookie), authOrg+"/leave", map[string]any{"organizationId": tenant.TenantID})
	if left.Status != http.StatusOK {
		t.Fatalf("leave -> %d: %s", left.Status, left.Body)
	}
	if got := roleOf(t, leaverMember); got != "" {
		t.Errorf("the leaver is still a %s", got)
	}
	assertSame(t, "sessions of the leaver", harness.SessionOrganizations(t, leaver.UserID), []string{harness.NoOrganization})
	if got := roleOf(t, targetMember); got != "admin" {
		t.Errorf("the other member is %q, want admin", got)
	}
	if list := harness.Get(t, f.s, cookie(leaver.Cookie), authOrg+"/list"); strings.Contains(string(list.Body), tenant.TenantID) {
		t.Errorf("list of the leaver still shows the organization: %s", list.Body)
	}
	f.assertActiveOrg(t, "the leaver", leaver.Cookie, nil)
}

// removeByEmail checks the removal by email: the row goes; the target's session keeps its stale active org until the
// next tenant request.
func (f *membersSuite) removeByEmail(t *testing.T, owner, target harness.Member, targetMember, ownerMember string, sessionBefore []string) {
	t.Helper()
	removed := f.post(t, cookie(owner.Cookie), authOrg+"/remove-member", map[string]any{"memberIdOrEmail": target.Email})
	body := harness.Decode[struct {
		Member struct{ ID, UserID string } `json:"member"`
	}](t, removed)
	if removed.Status != http.StatusOK || body.Member.ID != targetMember || body.Member.UserID != target.UserID {
		t.Fatalf("remove-member -> %d %s", removed.Status, removed.Body)
	}
	if got := roleOf(t, targetMember); got != "" {
		t.Errorf("the removed member is still a %s", got)
	}
	if got := roleOf(t, ownerMember); got != "owner" {
		t.Errorf("the owner is now %q, want owner", got)
	}
	sessionNow := harness.Rows[string](t, `select id || ':' || coalesce(active_organization_id, '') from session where user_id = $1`, target.UserID)
	assertSame(t, "the session of the removed member", sessionNow, sessionBefore)
	if gone := harness.Get(t, f.s, cookie(target.Cookie), projectsPath); gone.Status != http.StatusForbidden {
		t.Errorf("GET /projects as the removed member -> %d, want 403", gone.Status)
	}
	// The refused tenant request clears the stale active org.
	assertSame(t, "sessions of the removed member", harness.SessionOrganizations(t, target.UserID), []string{harness.NoOrganization})
	if list := harness.Get(t, f.s, cookie(owner.Cookie), authOrg+"/list-members"); strings.Contains(string(list.Body), target.UserID) {
		t.Errorf("list-members still shows the removed member: %s", list.Body)
	}
}

func (f *membersSuite) adminRemoves(t *testing.T) {
	tenant := harness.SeedTenant(t, "m-admin-remove")
	adminM, adminMember := addMember(t, tenant, harness.RoleAdmin)
	_, plainMember := addMember(t, tenant, harness.RoleMember)
	addMember(t, tenant, harness.RoleOwner)
	res := f.post(t, cookie(adminM.Cookie), authOrg+"/remove-member", map[string]any{"memberIdOrEmail": plainMember})
	if res.Status != http.StatusOK {
		t.Fatalf("remove-member -> %d: %s", res.Status, res.Body)
	}
	assertSame(t, "roles", []string{roleOf(t, plainMember), roleOf(t, adminMember)}, []string{"", "admin"})
}

func (f *membersSuite) errors(t *testing.T) {
	f.lowRolesAreForbidden(t)
	f.noSessionIsRefused(t)
	f.otherOrganizationIsRefused(t)
	f.bearerIsRefused(t)
}

func (f *membersSuite) lowRolesAreForbidden(t *testing.T) {
	viewerMember := harness.MemberID(t, f.w.A.Tenant.TenantID, f.w.A.UserIDs[harness.RoleViewer])
	for _, route := range []string{"update-member-role", "remove-member"} {
		for _, actor := range []harness.Role{harness.RoleMember, harness.RoleViewer} {
			t.Run(fmt.Sprintf("%s by %s gets 403 Forbidden and A and B are unchanged", route, actor), func(t *testing.T) {
				before := snapshotsOf(t, f.w)
				body := map[string]any{"memberIdOrEmail": viewerMember}
				if route == "update-member-role" {
					body = map[string]any{"memberId": viewerMember, "role": "admin"}
				}
				assertDomainRefused(t, f.post(t, cookieOf(f.w.A, actor), authOrg+"/"+route, body), http.StatusForbidden, "Forbidden")
				assertBothUnchanged(t, f.w, before)
			})
		}
	}
}

func (f *membersSuite) noSessionIsRefused(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
	}{
		{"update-member-role", map[string]any{"memberId": "x", "role": "admin"}},
		{"remove-member", map[string]any{"memberIdOrEmail": "x"}},
		{"leave", map[string]any{"organizationId": f.w.A.Tenant.TenantID}},
		{"set-active", map[string]any{"organizationId": f.w.A.Tenant.TenantID}},
	}
	for _, c := range cases {
		t.Run(c.name+" with no session gets 401 UNAUTHORIZED and A and B are unchanged", func(t *testing.T) {
			before := snapshotsOf(t, f.w)
			assertRefused(t, f.post(t, harness.Anonymous, authOrg+"/"+c.name, c.body), http.StatusUnauthorized, "UNAUTHORIZED")
			assertBothUnchanged(t, f.w, before)
		})
	}
}

// otherOrganizationIsRefused checks the routes that name a member or an organization of the other tenant.
func (f *membersSuite) otherOrganizationIsRefused(t *testing.T) {
	a, b := f.w.A, f.w.B
	foreignMember := harness.MemberID(t, b.Tenant.TenantID, b.UserIDs[harness.RoleMember])
	cases := []struct {
		name, route string
		cred        harness.Credential
		body        map[string]any
		status      int
		code        string
		// stays is whether the member of B must keep the role member.
		stays bool
	}{
		{
			"update-member-role on a member of another organization gets 403 YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER and both organizations are unchanged",
			"update-member-role", cookieOf(a, harness.RoleOwner),
			map[string]any{"memberId": foreignMember, "role": "admin"},
			http.StatusForbidden, "YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER", true,
		},
		{
			"remove-member on a member of another organization gets 400 MEMBER_NOT_FOUND and both organizations are unchanged",
			"remove-member", cookieOf(a, harness.RoleOwner),
			map[string]any{"memberIdOrEmail": foreignMember},
			http.StatusBadRequest, "MEMBER_NOT_FOUND", true,
		},
		{
			"leave of an organization the caller is not in gets 400 MEMBER_NOT_FOUND",
			"leave", cookieOf(a, harness.RoleMember),
			map[string]any{"organizationId": b.Tenant.TenantID},
			http.StatusBadRequest, "MEMBER_NOT_FOUND", false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := snapshotsOf(t, f.w)
			assertRefused(t, f.post(t, c.cred, authOrg+"/"+c.route, c.body), c.status, c.code)
			if got := roleOf(t, foreignMember); c.stays && got != "member" {
				t.Errorf("the member of B is now %q, want member", got)
			}
			assertBothUnchanged(t, f.w, before)
		})
	}
}

// bearerIsRefused checks the session-only routes: a Bearer credential has no session (invite-member and
// cancel-invitation are in invitations_test.go, which varies the client address).
func (f *membersSuite) bearerIsRefused(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
	}{
		{"update-member-role", map[string]any{"memberId": "x", "role": "admin"}},
		{"remove-member", map[string]any{"memberIdOrEmail": "x"}},
		{"set-active", map[string]any{"organizationId": "x"}},
	}
	for _, c := range cases {
		t.Run(c.name+" with a Bearer credential gets 401 UNAUTHORIZED and A and B are unchanged", func(t *testing.T) {
			before := snapshotsOf(t, f.w)
			for _, cred := range bearerCredentials(t, f.w.A) {
				res := f.post(t, cred.Credential, authOrg+"/"+c.name, c.body)
				if got := harness.AssertAuthError(t, res, http.StatusUnauthorized); got.Code != "UNAUTHORIZED" {
					t.Errorf("%s %s: code %s, want UNAUTHORIZED", c.name, cred.Name, got.Code)
				}
			}
			assertBothUnchanged(t, f.w, before)
		})
	}
}

func (f *membersSuite) setActive(t *testing.T) {
	t.Run("switches this session only, clears it with null, and serves the tenant reads of the new org", f.switchSession)

	cases := []struct {
		name   string
		body   func(w *harness.World) map[string]any
		status int
		code   string
		// cleared is whether the refusal writes a null active organization.
		cleared bool
	}{
		{"unknown id", func(*harness.World) map[string]any { return map[string]any{"organizationId": "org-does-not-exist"} }, http.StatusForbidden, "USER_IS_NOT_A_MEMBER_OF_THE_ORGANIZATION", true},
		{"organization of another tenant", func(w *harness.World) map[string]any { return map[string]any{"organizationId": w.B.Tenant.TenantID} }, http.StatusForbidden, "USER_IS_NOT_A_MEMBER_OF_THE_ORGANIZATION", true},
		{"unknown slug", func(*harness.World) map[string]any { return map[string]any{"organizationSlug": "slug-does-not-exist"} }, http.StatusBadRequest, "ORGANIZATION_NOT_FOUND", false},
	}
	for _, c := range cases {
		after := "kept"
		if c.cleared {
			after = "cleared"
		}
		t.Run(fmt.Sprintf("%s gets %d %s and the session active org is %s", c.name, c.status, c.code, after), func(t *testing.T) {
			tenant := harness.SeedTenant(t, "sa-refused")
			m := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember})
			bBefore := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)
			assertRefused(t, f.post(t, cookie(m.Cookie), authOrg+"/set-active", c.body(f.w)), c.status, c.code)
			// BA writes a null active org on a non-member refusal (the write it makes).
			want := &tenant.TenantID
			if c.cleared {
				want = nil
			}
			f.assertActiveOrg(t, "the session", m.Cookie, want)
			harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, bBefore)
		})
	}
}

func (f *membersSuite) switchSession(t *testing.T) {
	tA, tB, tC := harness.SeedTenant(t, "sa-a"), harness.SeedTenant(t, "sa-b"), harness.SeedTenant(t, "sa-c")
	email := "sa-" + uuid.NewString() + "@example.test"
	inA := harness.SeedMember(t, tA, harness.MemberOpts{Role: harness.RoleMember, Email: email})
	inB := harness.SeedMember(t, tB, harness.MemberOpts{Role: harness.RoleViewer, Email: email})
	harness.SeedMember(t, tC, harness.MemberOpts{Role: harness.RoleMember, Email: email})

	// Switch the session of A to C: the session of B stays where it was.
	switched := f.post(t, cookie(inA.Cookie), authOrg+"/set-active", map[string]any{"organizationId": tC.TenantID})
	if body := harness.Decode[map[string]any](t, switched); switched.Status != http.StatusOK || body["id"] != tC.TenantID {
		t.Fatalf("set-active -> %d %s", switched.Status, switched.Body)
	}
	f.assertActiveOrg(t, "the session of A", inA.Cookie, &tC.TenantID)
	f.assertActiveOrg(t, "the session of B", inB.Cookie, &tB.TenantID)
	if res := harness.Get(t, f.s, cookie(inA.Cookie), projectsPath); res.Status != http.StatusOK {
		t.Errorf("GET /projects after the switch -> %d, want 200", res.Status)
	}
	assertSame(t, "roles in B", harness.Rows[string](t, `select role from member where organization_id = $1`, tB.TenantID), []string{"viewer"})

	// Clear: this session only.
	if cleared := f.post(t, cookie(inA.Cookie), authOrg+"/set-active", map[string]any{"organizationId": nil}); cleared.Status != http.StatusOK {
		t.Fatalf("set-active null -> %d: %s", cleared.Status, cleared.Body)
	}
	f.assertActiveOrg(t, "the cleared session", inA.Cookie, nil)
	f.assertActiveOrg(t, "the session of B", inB.Cookie, &tB.TenantID)
	assertSame(t, "roles in B", harness.Rows[string](t, `select role from member where organization_id = $1`, tB.TenantID), []string{"viewer"})
}
