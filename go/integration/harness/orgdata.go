package harness

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MemberID returns the id of the member row of a user in an organization.
func MemberID(t testing.TB, tenantID, userID string) string {
	t.Helper()
	return One[string](t, `select id from member where organization_id = $1 and user_id = $2`, tenantID, userID)
}

// UserIDOf returns the id of the user with email.
func UserIDOf(t testing.TB, email string) string {
	t.Helper()
	return One[string](t, `select id from "user" where email = $1`, email)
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

// PostOneSpan posts a request with one span to /v1/traces with the ingest key secret and returns the HTTP status.
func PostOneSpan(t testing.TB, s *Server, secret string) int {
	t.Helper()
	body := RequestBody("it", NewSpan(SpanOptions{Name: "one-span", Trace: 1, Span: 1}))
	return PostTraces(t, s, secret, body).Status
}

// SignSession returns the Cookie header value of a session whose token is token, signed as the server does. Use it
// for a session row inserted by hand (SeedMember does it for the sessions it seeds).
func SignSession(token string) string { return sessionCookie(token) }
