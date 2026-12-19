//go:build integration

package organizations

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

// clientBlock is the 10.<n> block of the client addresses of the invitation calls.
const clientBlock = 8

// invSuite is what the cases of the invitation tests share: a server that trusts the client address header (the
// invite route is rate limited per address) and the world.
type invSuite struct {
	s *harness.Server
	w *harness.World
}

func startInvSuite(t *testing.T) *invSuite {
	t.Helper()
	s := harness.StartServer(t, harness.WithEnv("CTXFLOW_TRUSTED_IP_HEADER", "x-test-client-ip"))
	return &invSuite{s: s, w: harness.SeedWorld(t, s)}
}

// call sends a request from a new client address each time.
func (f *invSuite) call(t *testing.T, cred harness.Credential, method, path string, body any) harness.Resp {
	t.Helper()
	return harness.APIWithHeaders(t, f.s, cred, harness.FromNewClient(clientBlock), method, path, body)
}

func (f *invSuite) invite(t *testing.T, cred harness.Credential, email string, role harness.Role) harness.Resp {
	t.Helper()
	return f.call(t, cred, http.MethodPost, authOrg+"/invite-member", map[string]any{"email": email, "role": role})
}

// TestInvitationLifecycle checks the invitation from invite to accept or cancel.
func TestInvitationLifecycle(t *testing.T) {
	f := startInvSuite(t)
	t.Run("invites, previews, resends, accepts and refuses a second accept", f.inviteToAccept)
	t.Run("an admin cancels a pending invitation: the link stops working", f.cancel)
}

// grants are the OAuth rows of a client seeded for the accept case.
type grants struct {
	clientID string
	// keep are the ids of the rows that must be left after the accept.
	keep []string
}

// seedGrants leaves an old OAuth grant behind, a state the API does not create in this flow: SQL seeds a consent, a
// refresh token and an access token for the user in each organization of orgs, and the same three for the other user
// in the first one. After an accept for orgs[0] only the rows of the user for that organization must go.
func seedGrants(t *testing.T, userID, otherUserID string, orgs []string) grants {
	t.Helper()
	g := grants{clientID: "grant-client-" + uuid.NewString()}
	harness.Exec(t, `insert into oauth_client (id, client_id, redirect_uris) values ($1, $1, $2)`, g.clientID, []string{"http://localhost/cb"})
	type owner struct{ user, org, who string }
	var owners []owner
	for _, org := range orgs {
		owners = append(owners, owner{userID, org, "u"})
	}
	owners = append(owners, owner{otherUserID, orgs[0], "o"})
	for _, o := range owners {
		tag := fmt.Sprintf("%s-%s-%s", o.who, o.org, g.clientID)
		harness.Exec(t, `insert into oauth_consent (id, client_id, user_id, reference_id, scopes, created_at, updated_at)
			values ($1, $2, $3, $4, $5, now(), now())`, "consent-"+tag, g.clientID, o.user, o.org, []string{"openid"})
		harness.Exec(t, `insert into oauth_refresh_token (id, token, client_id, user_id, reference_id, expires_at, created_at, scopes)
			values ($1, $1, $2, $3, $4, now() + interval '1 day', now(), $5)`, "refresh-"+tag, g.clientID, o.user, o.org, []string{"openid"})
		harness.Exec(t, `insert into oauth_access_token (id, token, client_id, user_id, reference_id, expires_at, created_at, scopes)
			values ($1, $1, $2, $3, $4, now() + interval '1 day', now(), $5)`, "access-"+tag, g.clientID, o.user, o.org, []string{"openid"})
		if o.user == userID && o.org == orgs[0] {
			continue
		}
		for _, kind := range []string{"consent", "refresh", "access"} {
			g.keep = append(g.keep, kind+"-"+tag)
		}
	}
	slices.Sort(g.keep)
	return g
}

// remaining returns the ids of the consent, refresh and access rows of the seeded client.
func (g grants) remaining(t *testing.T) []string {
	t.Helper()
	ids := harness.Rows[string](t, `select id from oauth_consent where client_id = $1
		union all select id from oauth_refresh_token where client_id = $1
		union all select id from oauth_access_token where client_id = $1`, g.clientID)
	slices.Sort(ids)
	return ids
}

// invitedState is what the invite stage of the lifecycle leaves for the next ones.
type invitedState struct {
	tenant        harness.Tenant
	owner         harness.Member
	invitee       harness.Member
	other         harness.Member
	id            string
	row           invitationRow
	membersBefore []string
}

func (f *invSuite) inviteToAccept(t *testing.T) {
	tenant, owner := freshOrg(t, "inv-life")
	st := &invitedState{tenant: tenant, owner: owner, invitee: harness.SeedUser(t), other: harness.SeedUser(t)}
	st.membersBefore = memberRows(t, tenant.TenantID)
	g := seedGrants(t, st.invitee.UserID, st.other.UserID, []string{tenant.TenantID, f.w.B.Tenant.TenantID})
	bBefore := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)

	f.sendInvite(t, st)
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, bBefore)
	f.readBack(t, st)
	f.resend(t, st)
	f.acceptByWrongUser(t, st)
	f.acceptByRecipient(t, st, g)
	f.acceptAgain(t, st)
}

// sendInvite invites with the email in upper case (stored lower-cased) and checks the response and the row.
func (f *invSuite) sendInvite(t *testing.T, st *invitedState) {
	t.Helper()
	res := f.invite(t, cookie(st.owner.Cookie), strings.ToUpper(st.invitee.Email), harness.RoleViewer)
	if res.Status != http.StatusOK {
		t.Fatalf("invite -> %d: %s", res.Status, res.Body)
	}
	st.id = idOf(t, res)
	body := harness.Decode[map[string]any](t, res)
	want := map[string]any{"organizationId": st.tenant.TenantID, "email": st.invitee.Email, "role": "viewer", "status": "pending", "inviterId": st.owner.UserID}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("invitation %s = %v, want %v", k, body[k], v)
		}
	}
	st.row = invitationOf(t, st.id)
	if got := (invitationRow{st.id, st.tenant.TenantID, st.invitee.Email, "viewer", "pending", st.owner.UserID, st.row.ExpiresAt}); st.row != got {
		t.Errorf("invitation row %+v, want %+v", st.row, got)
	}
	// BA default: 48 hours.
	if hours := hoursLeft(t, st.id); hours <= 47 || hours >= 49 {
		t.Errorf("the invitation expires in %.1f h, want 48", hours)
	}
	// No member is created by an invitation.
	assertSame(t, "members after an invitation", memberRows(t, st.tenant.TenantID), st.membersBefore)
}

// hoursLeft is how long an invitation still has to live.
func hoursLeft(t *testing.T, id string) float64 {
	t.Helper()
	return harness.One[float64](t, `select extract(epoch from expires_at - now()) / 3600 from invitation where id = $1`, id)
}

// readBack reads a pending invitation from the list, the get route and the public preview.
func (f *invSuite) readBack(t *testing.T, st *invitedState) {
	t.Helper()
	listed := f.call(t, cookie(st.owner.Cookie), http.MethodGet, authOrg+"/list-invitations?organizationId="+st.tenant.TenantID, nil)
	if listed.Status != http.StatusOK || !strings.Contains(string(listed.Body), st.id) {
		t.Errorf("list-invitations -> %d %s, want the invitation", listed.Status, listed.Body)
	}
	got := f.call(t, cookie(st.invitee.Cookie), http.MethodGet, authOrg+"/get-invitation?id="+st.id, nil)
	if body := harness.Decode[map[string]any](t, got); got.Status != http.StatusOK || body["id"] != st.id || body["status"] != "pending" {
		t.Errorf("get-invitation -> %d %s", got.Status, got.Body)
	}
	pre := preview(t, f.s, st.id)
	if body := harness.Decode[map[string]any](t, pre); pre.Status != http.StatusOK || body["role"] != "viewer" || body["email"] != st.invitee.Email || body["accountExists"] != true {
		t.Errorf("preview -> %d %s", pre.Status, pre.Body)
	}
}

// resend checks that a second invite is refused unless it asks to resend, and that the resend renews the same row.
func (f *invSuite) resend(t *testing.T, st *invitedState) {
	t.Helper()
	again := f.invite(t, cookie(st.owner.Cookie), st.invitee.Email, harness.RoleViewer)
	assertRefused(t, again, http.StatusBadRequest, "USER_IS_ALREADY_INVITED_TO_THIS_ORGANIZATION")
	assertSame(t, "invitation after a refused re-invite", invitationOf(t, st.id), st.row)

	// SQL: the expiry is shortened by hand so that the renewal to 48 h is visible.
	harness.Exec(t, `update invitation set expires_at = now() + interval '1 hour' where id = $1`, st.id)
	resent := f.call(t, cookie(st.owner.Cookie), http.MethodPost, authOrg+"/invite-member",
		map[string]any{"email": st.invitee.Email, "role": "viewer", "resend": true})
	if resent.Status != http.StatusOK || idOf(t, resent) != st.id {
		t.Fatalf("resend -> %d %s, want 200 for the same invitation", resent.Status, resent.Body)
	}
	renewed := invitationOf(t, st.id)
	want := st.row
	want.ExpiresAt = renewed.ExpiresAt
	if renewed != want {
		t.Errorf("invitation after the resend %+v, want %+v", renewed, want)
	}
	if hours := hoursLeft(t, st.id); hours <= 47 {
		t.Errorf("the resent invitation expires in %.1f h, want 48", hours)
	}
	if got := harness.Rows[string](t, `select id from invitation where organization_id = $1`, st.tenant.TenantID); len(got) != 1 {
		t.Errorf("%d invitations, want 1", len(got))
	}
	st.row = renewed
}

// acceptByWrongUser checks that another user cannot accept: 403 not the recipient, no trace.
func (f *invSuite) acceptByWrongUser(t *testing.T, st *invitedState) {
	t.Helper()
	res := f.call(t, cookie(st.other.Cookie), http.MethodPost, authOrg+"/accept-invitation", map[string]any{"invitationId": st.id})
	assertRefused(t, res, http.StatusForbidden, "YOU_ARE_NOT_THE_RECIPIENT_OF_THE_INVITATION")
	assertSame(t, "invitation after a wrong accept", invitationOf(t, st.id), st.row)
	assertSame(t, "members after a wrong accept", memberRows(t, st.tenant.TenantID), st.membersBefore)
}

// sessionOrgs lists the active organization of every session of a user.
func sessionOrgs(t *testing.T, userID string) []*string {
	t.Helper()
	return harness.Rows[*string](t, `select active_organization_id from session where user_id = $1 order by id`, userID)
}

func (f *invSuite) acceptByRecipient(t *testing.T, st *invitedState, g grants) {
	t.Helper()
	otherSessions := sessionOrgs(t, st.other.UserID)
	res := f.call(t, cookie(st.invitee.Cookie), http.MethodPost, authOrg+"/accept-invitation", map[string]any{"invitationId": st.id})
	if res.Status != http.StatusOK {
		t.Fatalf("accept -> %d: %s", res.Status, res.Body)
	}
	body := harness.Decode[struct {
		Invitation struct{ ID, Status string }
		Member     struct{ UserID, OrganizationID, Role string }
	}](t, res)
	if body.Invitation.ID != st.id || body.Invitation.Status != "accepted" ||
		body.Member.UserID != st.invitee.UserID || body.Member.OrganizationID != st.tenant.TenantID || body.Member.Role != "viewer" {
		t.Errorf("accept body %s", res.Body)
	}
	if got := invitationOf(t, st.id).Status; got != "accepted" {
		t.Errorf("invitation status %s, want accepted", got)
	}
	wantMembers := append(slices.Clone(st.membersBefore), st.invitee.UserID+":viewer")
	slices.Sort(wantMembers)
	assertSame(t, "members after the accept", memberRows(t, st.tenant.TenantID), wantMembers)
	assertSame(t, "the session of the invitee", sessionOrgs(t, st.invitee.UserID), []*string{&st.tenant.TenantID})
	assertSame(t, "the sessions of the other user", sessionOrgs(t, st.other.UserID), otherSessions)
	// The invitee's OAuth grants for the inviting organization are revoked; the rest stay.
	assertSame(t, "OAuth grants after the accept", g.remaining(t), g.keep)
	f.readBackAccepted(t, st)
}

func (f *invSuite) readBackAccepted(t *testing.T, st *invitedState) {
	t.Helper()
	session := f.call(t, cookie(st.invitee.Cookie), http.MethodGet, "/api/v1/auth/session", nil)
	if body := harness.Decode[sessionBody](t, session); body.Session.ActiveOrganizationID == nil || *body.Session.ActiveOrganizationID != st.tenant.TenantID {
		t.Errorf("session %s, want active in %s", session.Body, st.tenant.TenantID)
	}
	orgs := f.call(t, cookie(st.invitee.Cookie), http.MethodGet, authOrg+"/list", nil)
	if !strings.Contains(string(orgs.Body), st.tenant.TenantID) {
		t.Errorf("list %s does not show the organization", orgs.Body)
	}
	members := f.call(t, cookie(st.owner.Cookie), http.MethodGet, authOrg+"/list-members", nil)
	if !strings.Contains(string(members.Body), st.invitee.UserID) {
		t.Errorf("list-members %s does not show the invitee", members.Body)
	}
	if res := preview(t, f.s, st.id); res.Status != http.StatusNotFound {
		t.Errorf("preview of an accepted invitation -> %d, want 404", res.Status)
	}
}

// sessionBody is the part of GET /api/v1/auth/session the cases read.
type sessionBody struct {
	Session struct {
		ActiveOrganizationID *string `json:"activeOrganizationId"`
	} `json:"session"`
}

func (f *invSuite) acceptAgain(t *testing.T, st *invitedState) {
	t.Helper()
	before := memberRows(t, st.tenant.TenantID)
	res := f.call(t, cookie(st.invitee.Cookie), http.MethodPost, authOrg+"/accept-invitation", map[string]any{"invitationId": st.id})
	assertRefused(t, res, http.StatusBadRequest, "INVITATION_NOT_FOUND")
	assertSame(t, "members after a second accept", memberRows(t, st.tenant.TenantID), before)
}

func (f *invSuite) cancel(t *testing.T) {
	tenant, owner := freshOrg(t, "inv-cancel")
	adminMember := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleAdmin})
	invitee := harness.SeedUser(t)
	sibling := f.invite(t, cookie(owner.Cookie), "sibling-"+uuid.NewString()+"@example.test", harness.RoleMember)
	id := idOf(t, f.invite(t, cookie(owner.Cookie), invitee.Email, harness.RoleMember))
	siblingBefore := invitationOf(t, idOf(t, sibling))
	membersBefore := memberRows(t, tenant.TenantID)
	sessionsBefore := sessionOrgs(t, invitee.UserID)

	res := f.call(t, cookie(adminMember.Cookie), http.MethodPost, authOrg+"/cancel-invitation", map[string]any{"invitationId": id})
	if body := harness.Decode[map[string]any](t, res); res.Status != http.StatusOK || body["id"] != id || body["status"] != "canceled" {
		t.Fatalf("cancel -> %d %s", res.Status, res.Body)
	}
	if got := invitationOf(t, id).Status; got != "canceled" {
		t.Errorf("invitation status %s, want canceled", got)
	}
	// Must not change: other invitations, members, sessions.
	assertSame(t, "the other invitation", invitationOf(t, siblingBefore.ID), siblingBefore)
	assertSame(t, "members", memberRows(t, tenant.TenantID), membersBefore)
	assertSame(t, "the sessions of the invitee", sessionOrgs(t, invitee.UserID), sessionsBefore)

	// Read back: preview 404, accept 400.
	if res := preview(t, f.s, id); res.Status != http.StatusNotFound {
		t.Errorf("preview of a canceled invitation -> %d, want 404", res.Status)
	}
	accept := f.call(t, cookie(invitee.Cookie), http.MethodPost, authOrg+"/accept-invitation", map[string]any{"invitationId": id})
	assertRefused(t, accept, http.StatusBadRequest, "INVITATION_NOT_FOUND")
	assertSame(t, "members after an accept of a canceled invitation", memberRows(t, tenant.TenantID), membersBefore)
}

// TestInviteMemberErrors checks the refusals of invite-member.
func TestInviteMemberErrors(t *testing.T) {
	f := startInvSuite(t)
	a := f.w.A

	roleCases := []struct {
		actor, role harness.Role
		code        string
	}{
		{harness.RoleMember, harness.RoleMember, "YOU_ARE_NOT_ALLOWED_TO_INVITE_USERS_TO_THIS_ORGANIZATION"},
		{harness.RoleViewer, harness.RoleMember, "YOU_ARE_NOT_ALLOWED_TO_INVITE_USERS_TO_THIS_ORGANIZATION"},
		{harness.RoleAdmin, harness.RoleOwner, "YOU_ARE_NOT_ALLOWED_TO_INVITE_USER_WITH_THIS_ROLE"},
	}
	for _, c := range roleCases {
		t.Run(fmt.Sprintf("%s inviting as %s gets 403 %s and nothing changes", c.actor, c.role, c.code), func(t *testing.T) {
			before := snapshotsOf(t, f.w)
			res := f.invite(t, cookieOf(a, c.actor), "x-"+uuid.NewString()+"@example.test", c.role)
			assertRefused(t, res, http.StatusForbidden, c.code)
			assertBothUnchanged(t, f.w, before)
		})
	}

	t.Run("an invalid email gets 400 INVALID_EMAIL and nothing changes", func(t *testing.T) {
		before := snapshotsOf(t, f.w)
		assertRefused(t, f.invite(t, cookieOf(a, harness.RoleOwner), "not-an-email", harness.RoleMember), http.StatusBadRequest, "INVALID_EMAIL")
		assertBothUnchanged(t, f.w, before)
	})

	t.Run("an unknown role gets 400 with the code of the status and a message that starts with ROLE_NOT_FOUND: <role>, and nothing changes", func(t *testing.T) {
		before := snapshotsOf(t, f.w)
		res := f.invite(t, cookieOf(a, harness.RoleOwner), "someone@example.test", "superuser")
		if got := harness.AssertAuthError(t, res, http.StatusBadRequest); got.Code != "BAD_REQUEST" || !strings.HasPrefix(got.Message, "ROLE_NOT_FOUND: superuser") {
			t.Errorf("error %+v, want BAD_REQUEST with a message starting ROLE_NOT_FOUND: superuser", got)
		}
		assertBothUnchanged(t, f.w, before)
	})

	t.Run("an existing member gets 400 USER_IS_ALREADY_A_MEMBER and nothing changes", func(t *testing.T) {
		email := harness.One[string](t, `select email from "user" where id = $1`, a.UserIDs[harness.RoleMember])
		before := snapshotsOf(t, f.w)
		res := f.invite(t, cookieOf(a, harness.RoleOwner), email, harness.RoleMember)
		assertRefused(t, res, http.StatusBadRequest, "USER_IS_ALREADY_A_MEMBER_OF_THIS_ORGANIZATION")
		assertBothUnchanged(t, f.w, before)
	})

	t.Run("no session gets 401; the owner of A inviting into B gets 400 MEMBER_NOT_FOUND and B is unchanged", func(t *testing.T) {
		before := snapshotsOf(t, f.w)
		assertRefused(t, f.invite(t, harness.Anonymous, "anon@example.test", harness.RoleMember), http.StatusUnauthorized, "UNAUTHORIZED")
		assertBothUnchanged(t, f.w, before)
		cross := f.call(t, cookieOf(a, harness.RoleOwner), http.MethodPost, authOrg+"/invite-member",
			map[string]any{"email": "cross@example.test", "role": "member", "organizationId": f.w.B.Tenant.TenantID})
		assertRefused(t, cross, http.StatusBadRequest, "MEMBER_NOT_FOUND")
		assertBothUnchanged(t, f.w, before)
	})
}

// TestInvitationSessionOnlyAndRateLimit checks that the invitation routes need a session and that invite-member is
// rate limited.
func TestInvitationSessionOnlyAndRateLimit(t *testing.T) {
	f := startInvSuite(t)
	for _, route := range []string{"invite-member", "cancel-invitation"} {
		t.Run(route+" with a Bearer credential gets 401 UNAUTHORIZED and A and B are unchanged", func(t *testing.T) { f.bearerRefused(t, route) })
	}
	t.Run("limits invite-member to 10 per 60 s per client address: the 11th gets 429 and writes no row", f.rateLimit)
}

func (f *invSuite) bearerRefused(t *testing.T, route string) {
	before := snapshotsOf(t, f.w)
	for _, c := range bearerCredentials(t, f.w.A) {
		body := map[string]any{"invitationId": "x"}
		if route == "invite-member" {
			body = map[string]any{"email": "bearer-" + uuid.NewString() + "@example.test", "role": "member"}
		}
		res := f.call(t, c.Credential, http.MethodPost, authOrg+"/"+route, body)
		if got := harness.AssertAuthError(t, res, http.StatusUnauthorized); got.Code != "UNAUTHORIZED" {
			t.Errorf("%s %s: code %s, want UNAUTHORIZED", route, c.Name, got.Code)
		}
	}
	assertBothUnchanged(t, f.w, before)
}

func (f *invSuite) rateLimit(t *testing.T) {
	tenant, owner := freshOrg(t, "inv-rate")
	ip := map[string]string{"x-test-client-ip": "10.77.0.1"}
	invite := func() harness.Resp {
		return harness.APIWithHeaders(t, f.s, cookie(owner.Cookie), ip, http.MethodPost, authOrg+"/invite-member",
			map[string]any{"email": "rate-" + uuid.NewString() + "@example.test", "role": "member"})
	}
	for i := 1; i <= 10; i++ {
		if res := invite(); res.Status != http.StatusOK {
			t.Fatalf("invite %d -> %d: %s", i, res.Status, res.Body)
		}
	}
	if res := invite(); res.Status != http.StatusTooManyRequests {
		t.Errorf("the 11th invite -> %d, want 429", res.Status)
	}
	if got := harness.Rows[string](t, `select id from invitation where organization_id = $1`, tenant.TenantID); len(got) != 10 {
		t.Errorf("%d invitations, want 10", len(got))
	}
}

// TestAcceptAndCancelErrors checks the refusals of accept-invitation and cancel-invitation.
func TestAcceptAndCancelErrors(t *testing.T) {
	f := startInvSuite(t)

	// pending inserts an invitation of an organization sent by its owner, by SQL: the API gives every invitation a
	// 48 h expiry and the status pending, so an expired or an already canceled row can only be built here.
	pending := func(t *testing.T, org harness.WorldOrg, email string, o harness.InvitationOpts) string {
		t.Helper()
		o.Email, o.InviterID = email, org.UserIDs[harness.RoleOwner]
		return harness.SeedInvitation(t, org.Tenant.TenantID, o)
	}

	acceptCases := []struct {
		name string
		opts *harness.InvitationOpts
	}{
		{"unknown id", nil},
		{"expired", &harness.InvitationOpts{Expires: "-1 hour"}},
		{"canceled", &harness.InvitationOpts{Status: "canceled"}},
	}
	for _, c := range acceptCases {
		t.Run(fmt.Sprintf("accept: %s gets 400 INVITATION_NOT_FOUND with no trace", c.name), func(t *testing.T) {
			invitee := harness.SeedUser(t)
			id := "no-such-invitation"
			if c.opts != nil {
				id = pending(t, f.w.A, invitee.Email, *c.opts)
			}
			before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
			row := invitationRows(t, id)
			res := f.call(t, cookie(invitee.Cookie), http.MethodPost, authOrg+"/accept-invitation", map[string]any{"invitationId": id})
			assertRefused(t, res, http.StatusBadRequest, "INVITATION_NOT_FOUND")
			assertSame(t, "invitation row", invitationRows(t, id), row)
			harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
		})
	}

	t.Run("accept: no session gets 401; an unverified account gets 403", func(t *testing.T) {
		invitee := harness.SeedUser(t)
		id := pending(t, f.w.A, invitee.Email, harness.InvitationOpts{})
		before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
		body := map[string]any{"invitationId": id}
		assertRefused(t, f.call(t, harness.Anonymous, http.MethodPost, authOrg+"/accept-invitation", body), http.StatusUnauthorized, "UNAUTHORIZED")
		harness.Exec(t, `update "user" set email_verified = false where id = $1`, invitee.UserID)
		unverified := f.call(t, cookie(invitee.Cookie), http.MethodPost, authOrg+"/accept-invitation", body)
		assertRefused(t, unverified, http.StatusForbidden, "EMAIL_VERIFICATION_REQUIRED_BEFORE_ACCEPTING_OR_REJECTING_INVITATION")
		if got := invitationOf(t, id).Status; got != "pending" {
			t.Errorf("invitation status %s, want pending", got)
		}
		harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
	})

	for _, role := range []harness.Role{harness.RoleMember, harness.RoleViewer} {
		t.Run(fmt.Sprintf("cancel: %s gets 403 and the invitation stays pending", role), func(t *testing.T) {
			id := pending(t, f.w.A, "c-"+uuid.NewString()+"@example.test", harness.InvitationOpts{})
			before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
			res := f.call(t, cookieOf(f.w.A, role), http.MethodPost, authOrg+"/cancel-invitation", map[string]any{"invitationId": id})
			assertRefused(t, res, http.StatusForbidden, "YOU_ARE_NOT_ALLOWED_TO_CANCEL_THIS_INVITATION")
			if got := invitationOf(t, id).Status; got != "pending" {
				t.Errorf("invitation status %s, want pending", got)
			}
			harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
		})
	}

	t.Run("cancel: unknown id gets 400, no session 401, another organization's invitation 400 MEMBER_NOT_FOUND", func(t *testing.T) {
		foreign := pending(t, f.w.B, "f-"+uuid.NewString()+"@example.test", harness.InvitationOpts{})
		before := snapshotsOf(t, f.w)
		cancel := func(cred harness.Credential, id string) harness.Resp {
			return f.call(t, cred, http.MethodPost, authOrg+"/cancel-invitation", map[string]any{"invitationId": id})
		}
		owner := cookieOf(f.w.A, harness.RoleOwner)
		assertRefused(t, cancel(owner, "no-such-invitation"), http.StatusBadRequest, "INVITATION_NOT_FOUND")
		assertRefused(t, cancel(harness.Anonymous, foreign), http.StatusUnauthorized, "UNAUTHORIZED")
		assertRefused(t, cancel(owner, foreign), http.StatusBadRequest, "MEMBER_NOT_FOUND")
		if got := invitationOf(t, foreign).Status; got != "pending" {
			t.Errorf("invitation of B status %s, want pending", got)
		}
		assertBothUnchanged(t, f.w, before)
	})
}
