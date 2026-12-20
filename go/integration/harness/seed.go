package harness

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Role is an organization role.
type Role string

// The roles of an organization, written by hand (the oracle is the spec, not the server code).
const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleViewer Role = "viewer"
)

// OrgRoles lists the roles from the most to the least privileged.
var OrgRoles = []Role{RoleOwner, RoleAdmin, RoleMember, RoleViewer}

// RandomToken returns n random bytes as base64url text without padding.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("integration: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// apiKey is a key in the documented format ctx_<8 hex>_<43 base64url>; the store keeps the SHA-256 hex.
type apiKey struct {
	Secret string
	Prefix string
	Hash   string
}

// newAPIKey makes an ingest key.
func newAPIKey() apiKey {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		panic("integration: " + err.Error())
	}
	prefix := "ctx_" + hex.EncodeToString(b)
	secret := prefix + "_" + RandomToken(32)
	sum := sha256.Sum256([]byte(secret))
	return apiKey{Secret: secret, Prefix: prefix, Hash: hex.EncodeToString(sum[:])}
}

// Tenant is one organization with a project, an environment and an active ingest key.
type Tenant struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
	KeyID         string
	// Secret is the ingest key (ctx_...), only good for POST /v1/traces.
	Secret string
}

// API is the path of the environment of the tenant in the API: /api/v1/environments/<id>.
func (tn Tenant) API() string { return "/api/v1/environments/" + tn.EnvironmentID }

// SeedTenant inserts a tenant as the superuser (bypasses RLS). The ids are unique per call.
func SeedTenant(t testing.TB, label string) Tenant {
	t.Helper()
	return SeedTenantOn(t, adminPool, label)
}

// SeedTenantOn is SeedTenant on another database (see EmptyInstance.Pool).
func SeedTenantOn(t testing.TB, db *pgxpool.Pool, label string) Tenant {
	t.Helper()
	id := label + "-" + uuid.NewString()
	key := newAPIKey()
	tenant := Tenant{
		TenantID: "org-" + id,
		// A UUID, as the app creates them: the project page rejects any other id.
		ProjectID:     uuid.NewString(),
		EnvironmentID: "env-" + id,
		KeyID:         "key-" + id,
		Secret:        key.Secret,
	}
	ExecOn(t, db, `insert into organization (id, name, slug, created_at) values ($1, $2, $1, now())`, tenant.TenantID, label)
	ExecOn(t, db, `insert into project (id, tenant_id, name, slug) values ($1, $2, $3, $3)`, tenant.ProjectID, tenant.TenantID, label)
	ExecOn(t, db, `insert into environment (id, tenant_id, project_id, name, slug) values ($1, $2, $3, 'prod', 'prod')`,
		tenant.EnvironmentID, tenant.TenantID, tenant.ProjectID)
	insertAPIKey(t, db, tenant, key, false)
	return tenant
}

// insertAPIKey inserts the ingest key row of tenant (its KeyID, project and environment) for key. A revoked key was
// revoked three days ago by hand, as an owner who revoked it before a delete would have.
func insertAPIKey(t testing.TB, db *pgxpool.Pool, tenant Tenant, key apiKey, revoked bool) {
	t.Helper()
	ExecOn(t, db, `insert into api_key (id, tenant_id, project_id, environment_id, name, prefix, hash, revoked_at)
		values ($1, $2, $3, $4, 'it', $5, $6, case when $7 then now() - interval '3 days' end)`,
		tenant.KeyID, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID, key.Prefix, key.Hash, revoked)
}

// SeedEnvironment adds a second environment, with its own active ingest key, to the project of tenant.
func SeedEnvironment(t testing.TB, tenant Tenant, label string) Tenant {
	t.Helper()
	id := label + "-" + uuid.NewString()
	key := newAPIKey()
	env := tenant
	env.EnvironmentID, env.KeyID, env.Secret = "env-"+id, "key-"+id, key.Secret
	Exec(t, `insert into environment (id, tenant_id, project_id, name, slug) values ($1, $2, $3, $4, $4)`,
		env.EnvironmentID, tenant.TenantID, tenant.ProjectID, label)
	insertAPIKey(t, adminPool, env, key, false)
	return env
}

// SeedIngestKey adds an ingest key to the environment of tenant and returns its secret; a revoked one was revoked three
// days ago (see insertAPIKey).
func SeedIngestKey(t testing.TB, tenant Tenant, revoked bool) string {
	t.Helper()
	key := newAPIKey()
	tenant.KeyID = "key-" + uuid.NewString()
	insertAPIKey(t, adminPool, tenant, key, revoked)
	return key.Secret
}

// SignSession returns the Cookie header value of a session whose token is token, signed as the server does
// (HMAC-SHA256, base64). Use it for a session row inserted by hand (SeedMember does it for the sessions it seeds).
func SignSession(token string) string {
	mac := hmac.New(sha256.New, []byte(authSecret))
	mac.Write([]byte(token))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return "ctxflow.session_token=" + url.QueryEscape(token+"."+sig)
}

// Member is a signed-in user of a tenant.
type Member struct {
	// Cookie is the Cookie header value of the session.
	Cookie string
	UserID string
	Email  string
}

// MemberOpts chooses the role and the email of SeedMember; the zero value is an owner with a random email.
type MemberOpts struct {
	Role  Role
	Email string
}

// SeedMember inserts a verified user, their membership of tenant and a live session (as the superuser). A given
// Email is reused when its user exists, so one user can be a member of several tenants.
func SeedMember(t testing.TB, tenant Tenant, opts MemberOpts) Member {
	t.Helper()
	return SeedMemberOn(t, adminPool, tenant, opts)
}

// SeedMemberOn is SeedMember on another database (see EmptyInstance.Pool).
func SeedMemberOn(t testing.TB, db *pgxpool.Pool, tenant Tenant, opts MemberOpts) Member {
	t.Helper()
	role, email := opts.Role, opts.Email
	if role == "" {
		role = RoleOwner
	}
	id := uuid.NewString()
	if email == "" {
		email = "it-" + id + "@example.test"
	}
	token := RandomToken(24)
	userID := OneOn[string](t, db, `insert into "user" (id, name, email, email_verified) values ($1, 'it', $2, true)
		on conflict (email) do update set email_verified = true returning id`, "usr-"+id, email)
	ExecOn(t, db, `insert into member (id, organization_id, user_id, role, created_at) values ($1, $2, $3, $4, now())`,
		"mem-"+id, tenant.TenantID, userID, string(role))
	ExecOn(t, db, `insert into session (id, expires_at, token, updated_at, user_id, active_organization_id)
		values ($1, now() + interval '1 day', $2, now(), $3, $4)`, "ses-"+id, token, userID, tenant.TenantID)
	return Member{Cookie: SignSession(token), UserID: userID, Email: email}
}

// SeedSession seeds an owner of tenant and returns their session Cookie header value.
func SeedSession(t testing.TB, tenant Tenant) string {
	t.Helper()
	return SeedMember(t, tenant, MemberOpts{}).Cookie
}

// SeedUser inserts a signed-in user who belongs to no organization yet (an invitee).
func SeedUser(t testing.TB) Member {
	t.Helper()
	id := uuid.NewString()
	token := RandomToken(24)
	m := Member{UserID: "usr-" + id, Email: "it-" + id + "@example.test", Cookie: SignSession(token)}
	Exec(t, `insert into "user" (id, name, email, email_verified) values ($1, 'it', $2, true)`, m.UserID, m.Email)
	Exec(t, `insert into session (id, expires_at, token, updated_at, user_id) values ($1, now() + interval '1 day', $2, now(), $3)`,
		"ses-"+id, token, m.UserID)
	return m
}

// SeedOwnedTenant seeds a tenant and returns it with the session Cookie header value of its owner: how a test that needs
// a tenant of its own starts.
func SeedOwnedTenant(t testing.TB, label string) (Tenant, string) {
	t.Helper()
	tenant := SeedTenant(t, label)
	return tenant, SeedSession(t, tenant)
}
