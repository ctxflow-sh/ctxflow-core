//go:build integration

package audit

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// orgSuite is an organization of its own, licensed by an instance cert, with its owner.
type orgSuite struct {
	call
	l       *licensing
	org     harness.Tenant
	ownerID string
	owner   actor
}

func newOrgSuite(t *testing.T, l *licensing, label string) *orgSuite {
	t.Helper()
	org := harness.SeedTenant(t, label)
	m := harness.SeedMember(t, org, harness.MemberOpts{Role: harness.RoleOwner})
	cred := harness.Credential{Cookie: m.Cookie}
	return &orgSuite{
		s: l.s, tenant: org.TenantID, cred: cred, reader: cred,
		l: l, org: org, ownerID: m.UserID, owner: userActor(t, m.UserID),
	}
}

func (f *orgSuite) member(t *testing.T, role harness.Role) (harness.Member, string) {
	t.Helper()
	m := harness.SeedMember(t, f.org, harness.MemberOpts{Role: role})
	return m, harness.One[string](t, `select id from member where organization_id = $1 and user_id = $2`, f.org.TenantID, m.UserID)
}

// roles maps user ids to roles, as the member list reads.
func (f *orgSuite) roles(t *testing.T) map[string]string {
	t.Helper()
	list := harness.OK[struct {
		Members []struct{ UserID, Role string } `json:"members"`
	}](t, harness.Get(t, f.s, f.cred, authOrg+"/list-members"))
	out := map[string]string{}
	for _, m := range list.Members {
		out[m.UserID] = m.Role
	}
	return out
}

// An instance cert with audit_record (the Cloud case; audit_log for the read back) records the actions of every organization.
func TestOrganizationActions(t *testing.T) {
	l := newLicensing(t)
	l.instanceCert(t, featureRecord, featureLog)
	t.Run("AC-1: organization.updated and organization.ownership_transferred", func(t *testing.T) {
		updateAndTransfer(t, newOrgSuite(t, l, "audit-org"))
	})
	t.Run("AC-1: organization.deleted, restored and purge_requested", func(t *testing.T) {
		deleteRestorePurge(t, newOrgSuite(t, l, "audit-org-life"))
	})
	t.Run("AC-1: member.role_updated, member.removed and member.left", func(t *testing.T) {
		members(t, newOrgSuite(t, l, "audit-members"))
	})
	t.Run("AC-1: invitation.created, cancelled and accepted", func(t *testing.T) {
		invitations(t, newOrgSuite(t, l, "audit-invitations"))
	})
}

func updateAndTransfer(t *testing.T, f *orgSuite) {
	id := f.org.TenantID
	name := func() string {
		return listed(t, f.call, authOrg+"/list", id, func(n named) string { return n.ID }).Name
	}
	before := name()
	_, e := f.record(t, http.MethodPost, authOrg+"/update", map[string]any{"data": map[string]any{"name": "renamed org"}})
	check(t, id, e, want{
		action: "organization.updated", actor: f.owner, targets: []string{id},
		labels: []string{before, "renamed org"}, diffs: []diff{{before, "renamed org"}},
	})
	harness.Equal(t, "name read back", name(), "renamed org")

	const first, logo = "https://example.test/audit-logo-qWeRtY.png", "https://example.test/audit-logo-aSdFgH.png"
	setLogo := func(url string) event {
		_, e := f.record(t, http.MethodPost, authOrg+"/update", map[string]any{"data": map[string]any{"logo": url}})
		if strings.Contains(e.Changes, url) {
			t.Errorf("the logo is recorded: %s", e.Changes)
		}
		return e
	}
	// there is no logo to come from yet: only the replacement must record both sides
	setLogo(first)
	check(t, id, setLogo(logo), want{
		action: "organization.updated", actor: f.owner, targets: []string{id}, labels: []string{"renamed org"},
		secrets: []string{"logo"},
	})
	read := listed(t, f.call, authOrg+"/list", id, func(o struct{ ID, Logo string }) string { return o.ID })
	harness.Equal(t, "logo read back", read.Logo, logo)

	next, memberID := f.member(t, harness.RoleAdmin)
	_, e = f.record(t, http.MethodPost, orgAPI+"/transfer-ownership", map[string]any{"memberId": memberID})
	check(t, id, e, want{
		action: "organization.ownership_transferred", actor: f.owner, targets: []string{id, memberID, next.UserID},
		labels: []string{next.Email, "renamed org"},
	})
	harness.Equal(t, "new owner read back", f.roles(t)[next.UserID], "owner")
}

func deleteRestorePurge(t *testing.T, f *orgSuite) {
	// a deleted organization leaves the session with none to read
	f.reader = harness.Credential{}
	id := f.org.TenantID
	body := map[string]any{"organizationId": id}
	name := harness.One[string](t, `select name from organization where id = $1`, id)
	deleted := func() []string {
		items := harness.OK[[]named](t, harness.Get(t, f.s, f.cred, orgAPI+"/deleted"))
		return harness.Pluck(items, func(n named) string { return n.ID })
	}
	_, e := f.record(t, http.MethodDelete, orgAPI, nil)
	check(t, id, e, want{action: "organization.deleted", actor: f.owner, targets: []string{id}, labels: []string{name}})
	harness.AssertHas(t, "deleted organizations", deleted(), id)

	_, e = f.record(t, http.MethodPost, orgAPI+"/restore", body)
	check(t, id, e, want{action: "organization.restored", actor: f.owner, targets: []string{id}, labels: []string{name}})
	harness.AssertLacks(t, "deleted organizations after the restore", deleted(), id)
	// the delete left the session with no active organization
	harness.API(t, f.s, f.cred, http.MethodPost, authOrg+"/set-active", body).RequireStatus(t, http.StatusOK)

	f.record(t, http.MethodDelete, orgAPI, nil)
	harness.WaitPurgeIdle(t, f.s)
	// The purge of an organization deletes its trail (ON DELETE CASCADE): a held member row keeps the sweep waiting
	// until the row of the request has been read.
	release := harness.HoldLock(t, `select 1 from member where organization_id = $1 for update`, id)
	_, e = f.record(t, http.MethodPost, orgAPI+"/purge", body)
	release()
	check(t, id, e, want{action: "organization.purge_requested", actor: f.owner, targets: []string{id}, labels: []string{name}})
	harness.WaitPurgeIdle(t, f.s)
	left := func() int { return harness.One[int](t, `select count(*)::int from organization where id = $1`, id) }
	// the sweep works in bounded steps and the jobs are off: run it until the organization is gone
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return left() == 0 }, 0)
	harness.Equal(t, "audit rows after the purge (cascade)", events(t, id), []event{})
}

func members(t *testing.T, f *orgSuite) {
	id := f.org.TenantID
	target, targetID := f.member(t, harness.RoleMember)
	_, e := f.record(t, http.MethodPost, authOrg+"/update-member-role", map[string]any{"memberId": targetID, "role": "admin"})
	check(t, id, e, want{
		action: "member.role_updated", actor: f.owner, targets: []string{targetID, target.UserID},
		labels: []string{target.Email}, diffs: []diff{{"member", "admin"}},
	})
	harness.Equal(t, "role read back", f.roles(t)[target.UserID], "admin")

	_, e = f.record(t, http.MethodPost, authOrg+"/remove-member", map[string]any{"memberIdOrEmail": targetID})
	check(t, id, e, want{action: "member.removed", actor: f.owner, targets: []string{targetID, target.UserID}, labels: []string{target.Email}})
	harness.Equal(t, "removed member read back", f.roles(t)[target.UserID], "")

	leaver, leaverID := f.member(t, harness.RoleMember)
	left := f.call
	left.cred = harness.Credential{Cookie: leaver.Cookie}
	_, e = left.record(t, http.MethodPost, authOrg+"/leave", map[string]any{"organizationId": id})
	check(t, id, e, want{action: "member.left", actor: userActor(t, leaver.UserID), targets: []string{leaverID, leaver.UserID}, labels: []string{leaver.Email}})
	harness.Equal(t, "member who left read back", f.roles(t)[leaver.UserID], "")
}

func invitations(t *testing.T, f *orgSuite) {
	id := f.org.TenantID
	statuses := func(invitationID string) string {
		return listed(t, f.call, authOrg+"/list-invitations?organizationId="+id, invitationID,
			func(i struct{ ID, Status string }) string { return i.ID }).Status
	}
	invite := func(email string) string {
		r, e := f.record(t, http.MethodPost, authOrg+"/invite-member", map[string]any{"email": email, "role": "member"})
		invitationID := harness.IDOf(t, r)
		check(t, id, e, want{action: "invitation.created", actor: f.owner, targets: []string{invitationID}, labels: []string{email}})
		harness.Equal(t, "status read back", statuses(invitationID), "pending")
		return invitationID
	}
	const cancelEmail = "audit-cancel@example.test"
	cancelled := invite(cancelEmail)
	_, e := f.record(t, http.MethodPost, authOrg+"/cancel-invitation", map[string]any{"invitationId": cancelled})
	check(t, id, e, want{action: "invitation.cancelled", actor: f.owner, targets: []string{cancelled}, labels: []string{cancelEmail}})
	harness.Equal(t, "status read back", statuses(cancelled), "canceled")

	invitee := harness.SeedUser(t)
	accepted := invite(invitee.Email)
	accept := f.call
	accept.cred = harness.Credential{Cookie: invitee.Cookie}
	_, e = accept.record(t, http.MethodPost, authOrg+"/accept-invitation", map[string]any{"invitationId": accepted})
	check(t, id, e, want{action: "invitation.accepted", actor: userActor(t, invitee.UserID), targets: []string{accepted}, labels: []string{invitee.Email}})
	harness.Equal(t, "member read back", f.roles(t)[invitee.UserID], "member")
}
