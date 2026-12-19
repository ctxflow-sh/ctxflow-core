//go:build integration

package auth

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const authBase = "/api/v1/auth"

// deleteLinkSuite is what the cases of TestAccountDeleteByLink share.
type deleteLinkSuite struct {
	s *harness.Server
}

// TestAccountDeleteByLink checks the link of the account delete mail.
func TestAccountDeleteByLink(t *testing.T) {
	f := &deleteLinkSuite{s: harness.StartServer(t)}
	t.Run("a link refused because the user is the last owner of an organization with members stays valid until the block is gone", f.blockedLink)
	t.Run("a link issued to user A and used by user B is refused and stays usable by A", f.foreignLink)
}

// requestLink requests the account delete mail and returns the token of its link (read from the verification row).
func (f *deleteLinkSuite) requestLink(t *testing.T, m harness.Member) string {
	t.Helper()
	res := harness.API(t, f.s, harness.Credential{Cookie: m.Cookie}, http.MethodPost, authBase+"/delete-user", map[string]any{})
	if res.Status != http.StatusOK {
		t.Fatalf("delete-user -> %d: %s", res.Status, res.Body)
	}
	identifier := harness.One[string](t, `select identifier from verification
		where identifier like 'delete-account-%' and value = $1 order by created_at desc limit 1`, m.UserID)
	return strings.TrimPrefix(identifier, "delete-account-")
}

func (f *deleteLinkSuite) openLink(t *testing.T, m harness.Member, token string) harness.Resp {
	t.Helper()
	return harness.Get(t, f.s, harness.Credential{Cookie: m.Cookie}, "/api/auth/delete-user/callback?token="+token)
}

func (f *deleteLinkSuite) setRole(t *testing.T, owner harness.Member, memberID string, role harness.Role) {
	t.Helper()
	res := harness.API(t, f.s, harness.Credential{Cookie: owner.Cookie}, http.MethodPost, authBase+"/organization/update-member-role",
		map[string]any{"memberId": memberID, "role": role})
	if res.Status != http.StatusOK {
		t.Fatalf("update-member-role %s -> %d: %s", role, res.Status, res.Body)
	}
}

func userExists(t *testing.T, userID string) bool {
	t.Helper()
	return len(harness.Rows[int](t, `select 1 from "user" where id = $1`, userID)) > 0
}

func linkRows(t *testing.T, token string) int {
	t.Helper()
	return len(harness.Rows[int](t, `select 1 from verification where identifier = $1`, "delete-account-"+token))
}

func (f *deleteLinkSuite) assertSessionGone(t *testing.T, m harness.Member) {
	t.Helper()
	if res := harness.Get(t, f.s, harness.Credential{Cookie: m.Cookie}, "/api/v1/projects"); res.Status != http.StatusUnauthorized {
		t.Errorf("GET /projects with the session of a deleted user -> %d, want 401", res.Status)
	}
}

func (f *deleteLinkSuite) blockedLink(t *testing.T) {
	tenant := harness.SeedTenant(t, "adl-blocked")
	owner := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner})
	other := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember})
	otherMember := harness.MemberID(t, tenant.TenantID, other.UserID)

	// With a co-owner the request is accepted and a link is issued.
	f.setRole(t, owner, otherMember, harness.RoleOwner)
	token := f.requestLink(t, owner)
	if got := linkRows(t, token); got != 1 {
		t.Fatalf("%d link rows, want 1", got)
	}

	// The co-owner steps down: the user is now the last owner of an organization with other members.
	f.setRole(t, owner, otherMember, harness.RoleMember)
	if res := f.openLink(t, owner, token); res.Status != http.StatusConflict {
		t.Fatalf("blocked link -> %d, want 409: %s", res.Status, res.Body)
	}
	// Nothing is deleted and the link is not burnt.
	if !userExists(t, owner.UserID) || linkRows(t, token) != 1 {
		t.Error("the user or the link is gone after a refused link")
	}
	if got := harness.Rows[int](t, `select 1 from organization_deletion where tenant_id = $1`, tenant.TenantID); len(got) != 0 {
		t.Error("the organization was marked for deletion")
	}
	// A second try is refused the same way (not "invalid token").
	if res := f.openLink(t, owner, token); res.Status != http.StatusConflict {
		t.Errorf("second try -> %d, want 409", res.Status)
	}

	// The block goes away: the same link now deletes the account.
	f.setRole(t, owner, otherMember, harness.RoleOwner)
	if res := f.openLink(t, owner, token); res.Status != http.StatusOK {
		t.Fatalf("link -> %d, want 200: %s", res.Status, res.Body)
	}
	if userExists(t, owner.UserID) || linkRows(t, token) != 0 {
		t.Error("the user or the link is still there after the delete")
	}
	// The session of the deleted user is gone, and the organization stays.
	f.assertSessionGone(t, owner)
	if got := harness.Rows[int](t, `select 1 from organization where id = $1`, tenant.TenantID); len(got) != 1 {
		t.Errorf("%d organization rows, want 1", len(got))
	}
}

func (f *deleteLinkSuite) foreignLink(t *testing.T) {
	a := harness.SeedMember(t, harness.SeedTenant(t, "adl-a"), harness.MemberOpts{Role: harness.RoleOwner})
	b := harness.SeedMember(t, harness.SeedTenant(t, "adl-b"), harness.MemberOpts{Role: harness.RoleOwner})
	token := f.requestLink(t, a)

	stolen := f.openLink(t, b, token)
	if stolen.Status < 400 || stolen.Status >= 500 {
		t.Errorf("link of A opened by B -> %d, want a 4xx", stolen.Status)
	}
	// Neither user is deleted and the link is not burnt.
	if !userExists(t, a.UserID) || !userExists(t, b.UserID) || linkRows(t, token) != 1 {
		t.Error("a user or the link is gone after the link of A was opened by B")
	}

	if res := f.openLink(t, a, token); res.Status != http.StatusOK {
		t.Fatalf("link opened by A -> %d, want 200: %s", res.Status, res.Body)
	}
	if userExists(t, a.UserID) || !userExists(t, b.UserID) {
		t.Error("A must be deleted and B kept")
	}
	f.assertSessionGone(t, a)
}
