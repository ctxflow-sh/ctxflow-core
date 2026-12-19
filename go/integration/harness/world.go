package harness

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MintedSecret is a secret minted through the API, with the id of its row.
type MintedSecret struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

// serviceKeyRoles are the roles a service key can hold (never above its creator's).
var serviceKeyRoles = []Role{RoleViewer, RoleMember, RoleAdmin}

// WorldOrg is one organization of the world with every credential a test may need.
type WorldOrg struct {
	Tenant Tenant
	// Cookies are the session Cookie header values, one user per role.
	Cookies map[Role]string
	// UserIDs are the user ids per role.
	UserIDs map[Role]string
	// ServiceKeys are created by the owner, one per role they can hold.
	ServiceKeys map[Role]MintedSecret
	// PersonalToken is the personal token of the owner.
	PersonalToken MintedSecret
	// IngestKey is the ctx_... key of the environment: only for POST /v1/traces.
	IngestKey string
}

// World is two organizations with no data in common.
type World struct {
	A, B WorldOrg
}

// NamedCredential is a credential that can call the management API, with a name for subtests and messages.
type NamedCredential struct {
	Name       string
	Credential Credential
}

// APICredentials lists every management credential of org: four cookies, three service keys, the personal token.
func APICredentials(org WorldOrg) []NamedCredential {
	var out []NamedCredential
	for _, r := range OrgRoles {
		out = append(out, NamedCredential{"cookie:" + string(r), Credential{Cookie: org.Cookies[r]}})
	}
	for _, r := range serviceKeyRoles {
		out = append(out, NamedCredential{"service-key:" + string(r), Credential{Bearer: org.ServiceKeys[r].Secret}})
	}
	return append(out, NamedCredential{"personal-token:owner", Credential{Bearer: org.PersonalToken.Secret}})
}

// AllCredentials is APICredentials plus the ingest key, for tables of which credential may do what.
func AllCredentials(org WorldOrg) []NamedCredential {
	return append(APICredentials(org), NamedCredential{"ingest-key", Credential{Bearer: org.IngestKey}})
}

// mint creates a secret through the API as the owner (only the API can mint service keys and personal tokens).
func mint(t testing.TB, s *Server, cookie, path string, body any) MintedSecret {
	t.Helper()
	r := API(t, s, Credential{Cookie: cookie}, http.MethodPost, path, body)
	if r.Status != http.StatusOK {
		t.Fatalf("POST %s -> %d: %s", path, r.Status, r.Body)
	}
	m := Decode[MintedSecret](t, r)
	if m.ID == "" || m.Secret == "" {
		t.Fatalf("POST %s: no id or secret in %s", path, r.Body)
	}
	return m
}

func seedOrg(t testing.TB, s *Server, label string) WorldOrg {
	t.Helper()
	tenant := SeedTenant(t, label)
	org := WorldOrg{
		Tenant:      tenant,
		Cookies:     map[Role]string{},
		UserIDs:     map[Role]string{},
		ServiceKeys: map[Role]MintedSecret{},
		IngestKey:   tenant.Secret,
	}
	for _, role := range OrgRoles {
		m := SeedMember(t, tenant, MemberOpts{Role: role, Email: fmt.Sprintf("%s-%s@example.test", role, uuid.NewString())})
		org.Cookies[role], org.UserIDs[role] = m.Cookie, m.UserID
	}
	owner := org.Cookies[RoleOwner]
	for _, role := range serviceKeyRoles {
		org.ServiceKeys[role] = mint(t, s, owner, "/api/v1/organization/service-keys",
			map[string]any{"name": "world-" + string(role), "role": role})
	}
	org.PersonalToken = mint(t, s, owner, "/api/v1/account/personal-tokens",
		map[string]any{"name": "world", "expiresInDays": 30})
	return org
}

// SeedWorld seeds organizations A and B. Identities, the project, the environment and the ingest key are inserted by
// SQL; service keys and personal tokens are minted through the API of s as the owner.
func SeedWorld(t testing.TB, s *Server) *World {
	t.Helper()
	return &World{A: seedOrg(t, s, "world-a"), B: seedOrg(t, s, "world-b")}
}

// tenantColumns hold the owner organization of a row, in the tables that have them.
var tenantColumns = []string{"tenant_id", "organization_id", "reference_id"}

// volatileColumns are left out of the digest because a plain read changes them:
//   - apikey: the request counters of a Bearer key and updated_at;
//   - api_key.last_used_at;
//   - session: updated_at and expires_at (a read can renew the session), ip_address and user_agent. A removed or
//     moved session still changes the digest (row set, active_organization_id).
var volatileColumns = map[string][]string{
	"apikey":  {"request_count", "rate_window_start", "rate_prev_count", "last_request", "remaining", "updated_at"},
	"api_key": {"last_used_at"},
	"session": {"updated_at", "expires_at", "ip_address", "user_agent"},
}

// PersonalTokens is the table key of the personal tokens of the organization (apikey rows of its users).
const PersonalTokens = "apikey.personal"

// TenantSnapshot is the digest of the rows of one tenant, per table (only tables with at least one row).
type TenantSnapshot map[string]string

// snapshotGroup is one table (or part of one) of a snapshot and the condition that picks the tenant's rows.
type snapshotGroup struct {
	name, table, where string
}

// snapshotGroups lists what a snapshot covers; the condition's $1 is the tenant id.
func snapshotGroups(t testing.TB) []snapshotGroup {
	t.Helper()
	type col struct {
		Table  string `db:"table_name"`
		Column string `db:"column_name"`
	}
	found := Rows[col](t, `select c.table_name, c.column_name
		from information_schema.columns c
		join information_schema.tables t on t.table_schema = c.table_schema and t.table_name = c.table_name
		where c.table_schema = 'public' and t.table_type = 'BASE TABLE' and c.column_name = any($1)
		order by c.table_name, c.column_name`, tenantColumns)
	keys := map[string]string{"organization": "id"}
	for _, f := range found {
		keys[f.Table] = f.Column
	}
	members := `(select user_id from member where organization_id = $1)`
	var groups []snapshotGroup
	for table, column := range keys {
		where := "r." + pgx.Identifier{column}.Sanitize() + " = $1"
		if table == "apikey" {
			// the tenant-keyed apikey rows are the service keys: the personal tokens have their own entry
			where += " and r.config_id <> 'personal'"
		}
		groups = append(groups, snapshotGroup{table, table, where})
	}
	return append(groups,
		snapshotGroup{"user", "user", "r.id in " + members},
		snapshotGroup{"session", "session", "r.user_id in " + members},
		snapshotGroup{"account", "account", "r.user_id in " + members},
		snapshotGroup{PersonalTokens, "apikey", "r.config_id = 'personal' and r.metadata::jsonb ->> 'organizationId' = $1"},
	)
}

// SnapshotTenant returns a stable digest of every row of the tenant, per table, read as the superuser. Rows are
// ordered by their JSON form and hashed, so two snapshots are equal exactly when no row changed. Two groups:
//   - rows keyed by the tenant: every table with a tenant_id, organization_id or reference_id column, plus
//     organization (keyed by id);
//   - rows owned through the organization's users: user (the members), session and account (user_id of a member),
//     and the personal tokens (PersonalTokens: apikey rows with config_id = 'personal' whose metadata.organizationId
//     is the tenant).
//
// A user who is a member of both A and B appears in both snapshots. See volatileColumns for what is left out.
func SnapshotTenant(t testing.TB, tenantID string) TenantSnapshot {
	t.Helper()
	groups := snapshotGroups(t)
	sort.Slice(groups, func(i, j int) bool { return groups[i].name < groups[j].name })
	snap := TenantSnapshot{}
	for _, g := range groups {
		excluded := volatileColumns[g.table]
		if excluded == nil {
			excluded = []string{}
		}
		docs := Rows[string](t, fmt.Sprintf(
			`select (to_jsonb(r) - $2::text[])::text as doc from %s r where %s order by 1`,
			pgx.Identifier{g.table}.Sanitize(), g.where), tenantID, excluded)
		if len(docs) == 0 {
			continue
		}
		sum := sha256.Sum256([]byte(strings.Join(docs, "\n")))
		snap[g.name] = hex.EncodeToString(sum[:])
	}
	return snap
}

// ChangedTables lists the tables whose digest differs between two snapshots, sorted.
func ChangedTables(before, after TenantSnapshot) []string {
	seen := map[string]bool{}
	var out []string
	for _, snap := range []TenantSnapshot{before, after} {
		for table := range snap {
			if !seen[table] && before[table] != after[table] {
				out = append(out, table)
			}
			seen[table] = true
		}
	}
	slices.Sort(out)
	return out
}

// AssertUnchanged fails the test when the tenant's rows differ from before, naming the tables that changed.
func AssertUnchanged(t testing.TB, tenantID string, before TenantSnapshot) {
	t.Helper()
	if changed := ChangedTables(before, SnapshotTenant(t, tenantID)); len(changed) > 0 {
		t.Fatalf("tenant %s changed in: %v", tenantID, changed)
	}
}

// WorldSnapshot is the state of both organizations of a World, to check that a refused request changed nothing in
// either.
type WorldSnapshot [2]TenantSnapshot

// SnapshotWorld snapshots organizations A and B of w.
func SnapshotWorld(t testing.TB, w *World) WorldSnapshot {
	t.Helper()
	return WorldSnapshot{SnapshotTenant(t, w.A.Tenant.TenantID), SnapshotTenant(t, w.B.Tenant.TenantID)}
}

// AssertUnchanged fails the test when a row of either organization of w differs from before.
func (s WorldSnapshot) AssertUnchanged(t testing.TB, w *World) {
	t.Helper()
	AssertUnchanged(t, w.A.Tenant.TenantID, s[0])
	AssertUnchanged(t, w.B.Tenant.TenantID, s[1])
}
