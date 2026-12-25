//go:build integration

package notifications

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	kindRebuild = "rebuild.pending"
	kindEmail   = "email.unverified"
)

// lockSpans holds a lock on span that stops writes and lets reads through, until the test ends or unlock runs: a
// rebuild that starts cannot finish.
func lockSpans(t *testing.T) (unlock func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, harness.AdminURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	unlock = func() { _ = conn.Close(ctx) }
	t.Cleanup(unlock)
	if _, err := conn.Exec(ctx, `begin; lock table span in exclusive mode`); err != nil {
		t.Fatalf("lock: %v", err)
	}
	return unlock
}

func TestRebuildPendingNotification(t *testing.T) {
	email := "admin-" + uuid.NewString() + "@example.test"
	s := harness.StartServer(t, harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", email))
	f := &suite{s: s, w: harness.SeedWorld(t, s)}
	tenant := harness.SeedTenant(t, "rebuild-notices")
	m := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleViewer, Email: email})
	admin := person{tenant: tenant, id: m.UserID, cred: harness.Credential{Cookie: m.Cookie}}
	owner := member(t, tenant, harness.RoleOwner)
	harness.IngestSpans(t, s, tenant, harness.WireSpan(harness.WireSpanOptions{TraceID: harness.TraceOf(1), SpanID: harness.SpanOf(1)}))
	pending := func() int {
		return harness.OK[struct {
			Pending int `json:"pending"`
		}](t, harness.Get(t, s, admin.cred, "/api/v1/rebuild")).Pending
	}
	harness.Equal(t, "pending before", pending(), 0)
	f.assertEmpty(t, admin)

	unlock := lockSpans(t)
	// By SQL: only an upgrade leaves a chain projected by another version.
	harness.Exec(t, `update span_rebuild_cursor set projection_tag = 'it-older' where environment_id = $1`, tenant.EnvironmentID)
	harness.Equal(t, "pending", pending(), 1)

	n := f.condition(t, admin, "inbox")
	assertCondition(t, n, kindRebuild, "warning", "instance", false)
	harness.Equal(t, "summary", f.summary(t, admin), summary{Unread: 1})
	f.assertEmpty(t, owner)
	f.assertUnseen(t, owner, n.Ref)
	f.patchTimeless(t, admin, owner, map[string]any{"archived": true}, with(n, false, true))
	harness.Equal(t, "archived box", f.condition(t, admin, "archived"), with(n, false, true))
	f.patchTimeless(t, admin, owner, map[string]any{"archived": false}, n)
	harness.Equal(t, "inbox", f.condition(t, admin, "inbox"), n)

	unlock()
	s.SpanRebuild(t, tenant.EnvironmentID)
	harness.Equal(t, "pending after the rebuild", pending(), 0)
	f.assertEmpty(t, admin)
	f.assertUnseen(t, admin, n.Ref)
}

// unverified turns a seeded user into one whose email is not verified, and returns the email. By SQL: the seeded users
// sign in without the sign-up that leaves an email unverified.
func unverified(t *testing.T, userID string) string {
	t.Helper()
	return harness.One[string](t, `update "user" set email_verified = false where id = $1 returning email`, userID)
}

// emailSuite is what the cases of the unverified email share.
type emailSuite struct{ *suite }

func TestEmailUnverifiedNotification(t *testing.T) {
	f := &emailSuite{newSuite(t)}
	t.Run("only that user sees it, and it is gone once the resent link verifies the email", f.resend)
	t.Run("a user with no active organization sees it", f.noOrganization)
	t.Run("deleted, it comes back for a new address that is not verified either", f.newAddress)
}

func (f *emailSuite) newAddress(t *testing.T) {
	p := member(t, f.w.A.Tenant, harness.RoleMember)
	other := worldMember(f.w.A, harness.RoleOwner)
	unverified(t, p.id)
	n := f.condition(t, p, "inbox")
	f.remove(t, p, other, n.Ref)
	f.assertEmpty(t, p)
	f.assertUnseen(t, p, n.Ref)

	// By SQL: the API has no operation that changes the email of a user.
	harness.Exec(t, `update "user" set email = $2 where id = $1`, p.id, "changed-"+uuid.NewString()+"@example.test")

	got := f.condition(t, p, "inbox")
	assertCondition(t, got, kindEmail, "warning", "user", false)
	if got.Ref == n.Ref {
		t.Error("the notification of the new address has the ref of the old one")
	}
	harness.Equal(t, "summary", f.summary(t, p), summary{Unread: 1})
	f.assertUnseen(t, p, n.Ref)
}

func (f *emailSuite) resend(t *testing.T) {
	p := member(t, f.w.A.Tenant, harness.RoleMember)
	other := worldMember(f.w.A, harness.RoleOwner)
	f.assertEmpty(t, p)
	email := unverified(t, p.id)

	n := f.condition(t, p, "inbox")
	assertCondition(t, n, kindEmail, "warning", "user", false)
	harness.Equal(t, "summary", f.summary(t, p), summary{Unread: 1})
	f.assertEmpty(t, other)
	f.assertUnseen(t, other, n.Ref)
	f.patchTimeless(t, p, other, map[string]any{"read": true}, with(n, true, false))
	harness.Equal(t, "read back", f.condition(t, p, "inbox"), with(n, true, false))

	// What the Resend button does.
	harness.API(t, f.s, p.cred, http.MethodPost, "/api/v1/auth/send-verification-email", nil).RequireStatus(t, http.StatusOK)
	link := f.s.LoggedLink(t, email, "Confirm your email for ctxflow")
	if status := harness.GetNoFollow(t, link, nil).Status; status < 300 || status >= 400 {
		t.Fatalf("verify link -> %d, want a redirect", status)
	}
	f.assertEmpty(t, p)
	f.assertUnseen(t, p, n.Ref)
}

func (f *emailSuite) noOrganization(t *testing.T) {
	u := harness.SeedUser(t)
	p := person{id: u.UserID, cred: harness.Credential{Cookie: u.Cookie}}
	unverified(t, p.id)
	assertCondition(t, f.condition(t, p, "inbox"), kindEmail, "warning", "user", false)
}
