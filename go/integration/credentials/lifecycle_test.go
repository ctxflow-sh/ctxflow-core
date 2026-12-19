//go:build integration

package credentials

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// assertRevoked checks the effect of a revoke on a credential row: only enabled and updated_at changed, and the
// revokedAt of the answer is the updated_at of the row.
func assertRevoked(t *testing.T, id string, before harness.Doc, revokedAt *string) harness.Doc {
	t.Helper()
	row := apikeyRow(t, id)
	harness.Equal(t, "enabled", row["enabled"], false)
	if revokedAt == nil {
		t.Fatal("revokedAt is null")
	}
	harness.AssertSameInstant(t, "revokedAt", *revokedAt, row.Time(t, "updated_at"))
	harness.Equal(t, "the revoked row", row.With("enabled", true).With("updated_at", before["updated_at"]), before)
	return row
}

// serviceLifecycle is the state of one walk through the life of a service key.
type serviceLifecycle struct {
	t      *testing.T
	f      *credSuite
	owner  harness.Credential
	before pair
	after  pair
	key    createdServiceKey
	// lastUse is the row after the second use.
	lastUse harness.Doc
}

func (f *credSuite) serviceKeyLifecycle(t *testing.T) {
	l := &serviceLifecycle{t: t, f: f, owner: f.owner()}
	awaitWindowRoom(t)
	l.before = f.snaps(t)
	l.create()
	l.use()
	l.rateLimit()
	l.revoke()
	l.useRevoked()
}

func (l *serviceLifecycle) create() {
	t, a := l.t, l.f.w.A
	l.key = harness.OK[createdServiceKey](t, l.f.call(t, l.owner, http.MethodPost, serviceKeysPath, map[string]any{
		"name": "  ci  ", "role": "member", "projectId": a.Tenant.ProjectID, "expiresInDays": 30,
	}))
	key := l.key
	if !strings.HasPrefix(key.Secret, "ctxs_") {
		t.Errorf("secret %q does not start with ctxs_", key.Secret)
	}
	owner := a.UserIDs[harness.RoleOwner]
	harness.Equal(t, "key", [6]any{key.Name, key.Start, key.Role, *key.ProjectID, *key.CreatedBy, key.LastUsedAt == nil && key.RevokedAt == nil},
		[6]any{"ci", key.Secret[:9], "member", a.Tenant.ProjectID, owner, true})
	row := apikeyRow(t, key.ID)
	harness.Equal(t, "row", map[string]any{
		"config_id": row["config_id"], "reference_id": row["reference_id"], "name": row["name"], "prefix": row["prefix"],
		"start": row["start"], "enabled": row["enabled"], "request_count": row["request_count"], "last_request": row["last_request"],
		"rate_window_start": row["rate_window_start"], "rate_prev_count": row["rate_prev_count"],
	}, map[string]any{
		"config_id": "service", "reference_id": a.Tenant.TenantID, "name": "ci", "prefix": "ctxs_", "start": key.Secret[:9],
		"enabled": true, "request_count": float64(0), "last_request": nil, "rate_window_start": nil, "rate_prev_count": float64(0),
	})
	if stored := row.Str(t, "key"); stored == key.Secret || strings.Contains(stored, key.Secret) {
		t.Error("the secret is stored in the row")
	}
	harness.Equal(t, "metadata", metadataOf(t, row), map[string]any{"role": "member", "projectId": a.Tenant.ProjectID, "createdBy": owner})
	harness.AssertSameInstant(t, "createdAt", key.CreatedAt, row.Time(t, "created_at"))
	harness.AssertSameInstant(t, "expiresAt", *key.ExpiresAt, row.Time(t, "expires_at"))
	assertDaysFromNow(t, row, "expires_at", 30)
	l.after = l.f.snaps(t)
	harness.Equal(t, "changed tables", harness.ChangedTables(l.before[0], l.after[0]), []string{"apikey"})
	harness.Equal(t, "organization B", l.after[1], l.before[1])
	harness.Equal(t, "first listed key", l.f.serviceKeys(t)[0], key.serviceKey)
}

func (l *serviceLifecycle) use() {
	t, key := l.t, l.key
	use := func() harness.Resp { return l.f.get(t, key.Secret, "/api/v1/projects") }
	harness.Equal(t, "first use", use().Status, 200)
	used1 := apikeyRow(t, key.ID)
	harness.Equal(t, "counters", [2]float64{used1.Num(t, "request_count"), used1.Num(t, "rate_prev_count")}, [2]float64{1, 0})
	if used1.IsNull("last_request") {
		t.Error("last_request not set")
	}
	if ms := used1.Time(t, "rate_window_start").UnixMilli(); ms%60_000 != 0 {
		t.Errorf("window not aligned to 60 s: %d", ms)
	}
	harness.Equal(t, "second use", use().Status, 200)
	l.lastUse = apikeyRow(t, key.ID)
	harness.Equal(t, "request_count", l.lastUse.Num(t, "request_count"), float64(2))
	harness.Equal(t, "window", l.lastUse["rate_window_start"], used1["rate_window_start"])
	for _, k := range l.f.serviceKeys(t) {
		if k.ID == key.ID {
			harness.AssertSameInstant(t, "lastUsedAt", *k.LastUsedAt, l.lastUse.Time(t, "last_request"))
		}
	}
	harness.AssertUnchanged(t, l.f.w.A.Tenant.TenantID, l.after[0])
}

// rateLimit puts the counter at the fixed limit by SQL (600 real requests are not worth it here).
func (l *serviceLifecycle) rateLimit() {
	t, key := l.t, l.key
	awaitWindowRoom(t)
	setRate(t, key.ID, rateLimit, 0, 0)
	limited := l.f.get(t, key.Secret, "/api/v1/projects")
	harness.AssertCode(t, limited, 429, "RATE_LIMITED")
	if limited.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	row := apikeyRow(t, key.ID)
	harness.Equal(t, "request_count", row.Num(t, "request_count"), float64(rateLimit))
	// the verify step ran before the limit: last_request moved
	if !row.Time(t, "last_request").After(l.lastUse.Time(t, "last_request")) {
		t.Error("last_request did not move")
	}
	harness.Exec(t, `update apikey set request_count = 0, rate_prev_count = 0 where id = $1`, key.ID)
}

func (l *serviceLifecycle) revoke() {
	t, a, key := l.t, l.f.w.A, l.key
	beforeRevoke := harness.SnapshotTenant(t, a.Tenant.TenantID)
	rowBefore := apikeyRow(t, key.ID)
	revoked := harness.OK[serviceKey](t, l.f.call(t, harness.Credential{Cookie: a.Cookies[harness.RoleAdmin]}, http.MethodPost, serviceKeysPath+"/"+key.ID+"/revoke", map[string]any{}))
	revokedRow := assertRevoked(t, key.ID, rowBefore, revoked.RevokedAt)
	harness.Equal(t, "revoked key", [4]any{revoked.ID, revoked.Name, revoked.Role, *revoked.ProjectID}, [4]any{key.ID, "ci", "member", a.Tenant.ProjectID})
	harness.Equal(t, "changed tables", harness.ChangedTables(beforeRevoke, harness.SnapshotTenant(t, a.Tenant.TenantID)), []string{"apikey"})
	for _, k := range l.f.serviceKeys(t) {
		if k.ID == key.ID {
			harness.Equal(t, "listed revokedAt", k.RevokedAt, revoked.RevokedAt)
		}
	}
	// the first revocation time is kept on a repeat (200 with the same revokedAt)
	repeat := harness.OK[serviceKey](t, l.f.call(t, l.owner, http.MethodPost, serviceKeysPath+"/"+key.ID+"/revoke", map[string]any{}))
	harness.Equal(t, "repeat revokedAt", repeat.RevokedAt, revoked.RevokedAt)
	harness.Equal(t, "updated_at", apikeyRow(t, key.ID)["updated_at"], revokedRow["updated_at"])
}

// useRevoked checks that the revoked key gets 401 and writes nothing.
func (l *serviceLifecycle) useRevoked() {
	t := l.t
	before := apikeyRow(t, l.key.ID)
	dead := l.f.get(t, l.key.Secret, "/api/v1/projects")
	harness.AssertCode(t, dead, 401, "UNAUTHORIZED")
	harness.Equal(t, "WWW-Authenticate", dead.Header.Get("WWW-Authenticate"), "Bearer")
	harness.Equal(t, "row", apikeyRow(t, l.key.ID), before)
	harness.Equal(t, "organization B", l.f.snaps(t)[1], l.before[1])
}

func (f *credSuite) expiredServiceKey(t *testing.T) {
	key := f.createServiceKey(t, f.w.A.Cookies[harness.RoleOwner], map[string]any{"name": "short", "role": "viewer", "expiresInDays": 1})
	harness.Equal(t, "before expiry", f.get(t, key.Secret, "/api/v1/projects").Status, 200)
	// time passes: the expiry is moved into the past
	harness.Exec(t, `update apikey set expires_at = now() - interval '1 minute' where id = $1`, key.ID)
	res := f.get(t, key.Secret, "/api/v1/projects")
	harness.AssertCode(t, res, 401, "UNAUTHORIZED")
	harness.Equal(t, "WWW-Authenticate", res.Header.Get("WWW-Authenticate"), "Bearer")
	if _, found := harness.FindRow(t, "apikey", key.ID); found {
		t.Error("the expired key is still stored")
	}
	for _, k := range f.serviceKeys(t) {
		if k.ID == key.ID {
			t.Error("the expired key is still listed")
		}
	}
}

// personalLifecycle is the state of one walk through the life of a personal token.
type personalLifecycle struct {
	t      *testing.T
	f      *credSuite
	owner  harness.Credential
	before pair
	after  pair
	token  createdPersonalToken
}

func (f *credSuite) personalTokenLifecycle(t *testing.T) {
	l := &personalLifecycle{t: t, f: f, owner: f.owner(), before: f.snaps(t)}
	l.create()
	l.use()
	l.refused()
	l.revoke()
	l.useRevoked()
}

func (l *personalLifecycle) create() {
	t, a := l.t, l.f.w.A
	resp := l.f.call(t, l.owner, http.MethodPost, personalPath, map[string]any{"name": " scripts ", "expiresInDays": 7})
	l.token = harness.OK[createdPersonalToken](t, resp)
	token := l.token
	if !strings.HasPrefix(token.Secret, "ctxp_") {
		t.Errorf("secret %q does not start with ctxp_", token.Secret)
	}
	harness.Equal(t, "token", [5]any{token.Name, token.Start, token.OrganizationID, token.LastUsedAt == nil, token.RevokedAt == nil},
		[5]any{"scripts", ptr(token.Secret[:9]), a.Tenant.TenantID, true, true})
	if _, hasRole := resp.Map(t)["role"]; hasRole {
		t.Error("a personal token has a role")
	}
	row := apikeyRow(t, token.ID)
	harness.Equal(t, "row", map[string]any{
		"config_id": row["config_id"], "reference_id": row["reference_id"], "name": row["name"], "prefix": row["prefix"],
		"start": row["start"], "enabled": row["enabled"], "request_count": row["request_count"], "last_request": row["last_request"],
	}, map[string]any{
		"config_id": "personal", "reference_id": a.UserIDs[harness.RoleOwner], "name": "scripts", "prefix": "ctxp_",
		"start": token.Secret[:9], "enabled": true, "request_count": float64(0), "last_request": nil,
	})
	if strings.Contains(row.Str(t, "key"), token.Secret) {
		t.Error("the secret is stored in the row")
	}
	harness.Equal(t, "metadata", metadataOf(t, row), map[string]any{"organizationId": a.Tenant.TenantID})
	harness.AssertSameInstant(t, "expiresAt", *token.ExpiresAt, row.Time(t, "expires_at"))
	assertDaysFromNow(t, row, "expires_at", 7)
	l.after = l.f.snaps(t)
	harness.Equal(t, "changed tables", harness.ChangedTables(l.before[0], l.after[0]), []string{harness.PersonalTokens})
	harness.Equal(t, "organization B", l.after[1], l.before[1])
	harness.Equal(t, "first listed token", l.f.personalTokens(t, a.Cookies[harness.RoleOwner])[0], token.personalToken)
}

func ptr[T any](v T) *T { return &v }

func (l *personalLifecycle) use() {
	t := l.t
	harness.Equal(t, "use", l.f.get(t, l.token.Secret, "/api/v1/projects").Status, 200)
	used := apikeyRow(t, l.token.ID)
	harness.Equal(t, "request_count", used.Num(t, "request_count"), float64(1))
	if used.IsNull("last_request") {
		t.Error("last_request not set")
	}
	for _, k := range l.f.personalTokens(t, l.f.w.A.Cookies[harness.RoleOwner]) {
		if k.ID == l.token.ID {
			harness.AssertSameInstant(t, "lastUsedAt", *k.LastUsedAt, used.Time(t, "last_request"))
		}
	}
}

// refused checks who cannot revoke the token: a Bearer call (session only), another user, another organization, a
// service-key id and an unknown id.
func (l *personalLifecycle) refused() {
	t, a, b := l.t, l.f.w.A, l.f.w.B
	before := l.f.snaps(t)
	for _, c := range []struct {
		label  string
		cred   harness.Credential
		id     string
		status int
		code   string
	}{
		{"its own bearer", harness.Credential{Bearer: l.token.Secret}, l.token.ID, 401, "UNAUTHORIZED"},
		{"another user", harness.Credential{Cookie: a.Cookies[harness.RoleAdmin]}, l.token.ID, 404, "NOT_FOUND"},
		{"another organization", harness.Credential{Cookie: b.Cookies[harness.RoleOwner]}, l.token.ID, 404, "NOT_FOUND"},
		{"a service-key id", l.owner, a.ServiceKeys[harness.RoleAdmin].ID, 404, "NOT_FOUND"},
		{"an unknown id", l.owner, "no-such-token", 404, "NOT_FOUND"},
	} {
		t.Log("revoke by", c.label)
		harness.AssertCode(t, l.f.call(t, c.cred, http.MethodPost, personalPath+"/"+c.id+"/revoke", map[string]any{}), c.status, c.code)
	}
	l.f.assertSnaps(t, before)
	harness.Equal(t, "enabled", apikeyRow(t, l.token.ID)["enabled"], true)
}

func (l *personalLifecycle) revoke() {
	t, a := l.t, l.f.w.A
	rowBefore := apikeyRow(t, l.token.ID)
	revoked := harness.OK[personalToken](t, l.f.call(t, l.owner, http.MethodPost, personalPath+"/"+l.token.ID+"/revoke", map[string]any{}))
	assertRevoked(t, l.token.ID, rowBefore, revoked.RevokedAt)
	harness.Equal(t, "changed tables", harness.ChangedTables(l.after[0], harness.SnapshotTenant(t, a.Tenant.TenantID)), []string{harness.PersonalTokens})
	for _, k := range l.f.personalTokens(t, a.Cookies[harness.RoleOwner]) {
		if k.ID == l.token.ID {
			harness.Equal(t, "listed revokedAt", k.RevokedAt, revoked.RevokedAt)
		}
	}
	harness.Equal(t, "organization B", l.f.snaps(t)[1], l.before[1])
}

// useRevoked checks that the revoked token is dead and writes nothing.
func (l *personalLifecycle) useRevoked() {
	t := l.t
	before := apikeyRow(t, l.token.ID)
	harness.AssertCode(t, l.f.get(t, l.token.Secret, "/api/v1/projects"), 401, "UNAUTHORIZED")
	harness.Equal(t, "row", apikeyRow(t, l.token.ID), before)
}

func (f *credSuite) expiredPersonalToken(t *testing.T) {
	cookie := f.w.A.Cookies[harness.RoleOwner]
	token := harness.OK[createdPersonalToken](t, f.call(t, f.owner(), http.MethodPost, personalPath, map[string]any{"name": "short", "expiresInDays": 1}))
	harness.Exec(t, `update apikey set expires_at = now() - interval '1 minute' where id = $1`, token.ID)
	harness.AssertCode(t, f.get(t, token.Secret, "/api/v1/projects"), 401, "UNAUTHORIZED")
	if _, found := harness.FindRow(t, "apikey", token.ID); found {
		t.Error("the expired token is still stored")
	}
	for _, k := range f.personalTokens(t, cookie) {
		if k.ID == token.ID {
			t.Error("the expired token is still listed")
		}
	}
}

func (f *credSuite) personalTokenListing(t *testing.T) {
	a, b := f.w.A, f.w.B
	ids := func(cookie string) map[string]bool {
		out := map[string]bool{}
		for _, k := range f.personalTokens(t, cookie) {
			out[k.ID] = true
		}
		return out
	}
	owner := ids(a.Cookies[harness.RoleOwner])
	harness.Equal(t, "owner of A sees theirs, not B's", [2]bool{owner[a.PersonalToken.ID], owner[b.PersonalToken.ID]}, [2]bool{true, false})
	harness.Equal(t, "admin of A", ids(a.Cookies[harness.RoleAdmin])[a.PersonalToken.ID], false)
	harness.Equal(t, "owner of B", ids(b.Cookies[harness.RoleOwner])[b.PersonalToken.ID], true)
}
