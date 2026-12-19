//go:build integration

package organizations

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

// previewSuite is what the cases of TestInvitationPreview share: a server and an organization with its inviter.
type previewSuite struct {
	s       *harness.Server
	tenant  harness.Tenant
	inviter harness.Member
}

// invite inserts a pending invitation of the organization sent by the inviter.
func (f *previewSuite) invite(t *testing.T, email string, o harness.InvitationOpts) string {
	t.Helper()
	o.Email, o.InviterID = email, f.inviter.UserID
	return harness.SeedInvitation(t, f.tenant.TenantID, o)
}

// TestInvitationPreview checks what the holder of an invitation id learns without signing in.
func TestInvitationPreview(t *testing.T) {
	tenant := harness.SeedTenant(t, "invitation-preview")
	f := &previewSuite{
		s:       harness.StartServer(t),
		tenant:  tenant,
		inviter: harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner, Email: "inviter-" + uuid.NewString() + "@example.test"}),
	}
	t.Run("tells the holder of a pending id what the invitation says, and whether the account exists", f.tellsTheHolder)
	t.Run("returns nothing for an unknown, expired, cancelled or answered invitation", f.returnsNothing)
	t.Run("is read only, answers a null role as member, and 404s a deleted organization and a malformed id", f.readOnly)
}

func (f *previewSuite) tellsTheHolder(t *testing.T) {
	stranger := "stranger-" + uuid.NewString() + "@example.test"
	res := preview(t, f.s, f.invite(t, stranger, harness.InvitationOpts{}))
	if res.Status != http.StatusOK {
		t.Fatalf("preview -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	want := map[string]any{"organizationName": "invitation-preview", "inviterEmail": f.inviter.Email, "role": "member", "email": stranger, "accountExists": false}
	assertSame(t, "preview body", harness.Decode[map[string]any](t, res), want)

	// An account with that email (the invitation is in another case): the person signs in.
	known := "known-" + uuid.NewString() + "@example.test"
	harness.Exec(t, `insert into "user" (id, name, email, email_verified) values ($1, 'Known', $2, true)`, "usr-"+uuid.NewString(), known)
	second := preview(t, f.s, f.invite(t, strings.ToUpper(known), harness.InvitationOpts{}))
	if body := harness.Decode[map[string]any](t, second); body["accountExists"] != true {
		t.Errorf("preview %s, want accountExists", second.Body)
	}
}

func (f *previewSuite) returnsNothing(t *testing.T) {
	email := "gone-" + uuid.NewString() + "@example.test"
	ids := []string{
		"no-such-invitation-id",
		"x",
		f.invite(t, email, harness.InvitationOpts{Expires: "-1 hour"}),
		f.invite(t, email, harness.InvitationOpts{Status: "canceled"}),
		f.invite(t, email, harness.InvitationOpts{Status: "accepted"}),
	}
	for _, id := range ids {
		res := preview(t, f.s, id)
		if res.Status != http.StatusNotFound {
			t.Errorf("preview of %s -> %d, want 404", id, res.Status)
		}
		if strings.Contains(string(res.Body), email) {
			t.Errorf("the 404 of %s names the email: %s", id, res.Body)
		}
	}
}

func (f *previewSuite) readOnly(t *testing.T) {
	email := "ro-" + uuid.NewString() + "@example.test"
	id := f.invite(t, email, harness.InvitationOpts{})
	harness.Exec(t, `update invitation set role = null where id = $1`, id)
	rows := func() []string {
		return harness.Rows[string](t, `select to_jsonb(i)::text from invitation i where organization_id = $1 order by id`, f.tenant.TenantID)
	}
	before := rows()
	ok := preview(t, f.s, id)
	if body := harness.Decode[map[string]any](t, ok); ok.Status != http.StatusOK || body["role"] != "member" || body["email"] != email {
		t.Errorf("preview %d %s, want 200 with role member", ok.Status, ok.Body)
	}
	assertSame(t, "invitation rows after a preview", rows(), before)

	// The id shape is ^[A-Za-z0-9_-]{16,64}$: a short id and a long one are the same 404.
	for _, bad := range []string{strings.Repeat("a", 15), strings.Repeat("a", 65), strings.Repeat("a", 16) + ".x"} {
		if res := preview(t, f.s, bad); res.Status != http.StatusNotFound {
			t.Errorf("preview of %q -> %d, want 404", bad, res.Status)
		}
	}

	// SQL: the marker is what the owner's delete writes (that flow is another block); the row is removed again to
	// show the preview is served once the marker is gone.
	harness.Exec(t, `insert into organization_deletion (tenant_id) values ($1)`, f.tenant.TenantID)
	deleted := preview(t, f.s, id)
	harness.Exec(t, `delete from organization_deletion where tenant_id = $1`, f.tenant.TenantID)
	if deleted.Status != http.StatusNotFound {
		t.Errorf("preview in a deleted organization -> %d, want 404", deleted.Status)
	}
	if res := preview(t, f.s, id); res.Status != http.StatusOK {
		t.Errorf("preview after the marker is gone -> %d, want 200", res.Status)
	}
}
