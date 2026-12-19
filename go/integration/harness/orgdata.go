package harness

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ActiveMemberID asks the server, as the session cookie, for the member row id of its user in the active
// organization (GET get-active-member), requiring 200 and a non-empty id.
func ActiveMemberID(t testing.TB, s *Server, cookie string) string {
	t.Helper()
	m := GetJSON[struct{ ID string }](t, s, Credential{Cookie: cookie}, "/api/v1/auth/organization/get-active-member")
	if m.ID == "" {
		t.Fatal("get-active-member returned an empty id")
	}
	return m.ID
}

// MemberID returns the id of the member row of a user in an organization.
func MemberID(t testing.TB, tenantID, userID string) string {
	t.Helper()
	return One[string](t, `select id from member where organization_id = $1 and user_id = $2`, tenantID, userID)
}

// InvitationOpts describes an invitation row for SeedInvitation; the zero value is a pending invitation for a
// member that expires in one day.
type InvitationOpts struct {
	Email string
	// Status is the invitation status; default "pending".
	Status string
	// Expires is a Postgres interval added to now(); default "1 day".
	Expires string
	// InviterID is the user who sent it.
	InviterID string
}

// SeedInvitation inserts an invitation of an organization by SQL and returns its id. The API gives every invitation
// a 48 h expiry and the status pending, so an expired or answered row can only be built here.
func SeedInvitation(t testing.TB, tenantID string, o InvitationOpts) string {
	t.Helper()
	return SeedInvitationOn(t, adminPool, tenantID, o)
}

// SeedInvitationOn is SeedInvitation on another database (see EmptyInstance.Pool).
func SeedInvitationOn(t testing.TB, db *pgxpool.Pool, tenantID string, o InvitationOpts) string {
	t.Helper()
	if o.Status == "" {
		o.Status = "pending"
	}
	if o.Expires == "" {
		o.Expires = "1 day"
	}
	id := strings.ReplaceAll(uuid.NewString(), "-", "")
	ExecOn(t, db, `insert into invitation (id, organization_id, email, role, status, expires_at, inviter_id)
		values ($1, $2, $3, 'member', $4, now() + $5::interval, $6)`,
		id, tenantID, o.Email, o.Status, o.Expires, o.InviterID)
	return id
}
