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
	harness.AssertISO(t, "revokedAt", harness.Deref(t, revokedAt, "revokedAt"), row.Time(t, "updated_at"))
	harness.Equal(t, "the revoked row", row.With("enabled", true).With("updated_at", before["updated_at"]), before)
	return row
}

// serviceWalk is what the steps of the walk through the life of a service key hand to each other.
type serviceWalk struct {
	before, after harness.WorldSnapshot
	key           createdServiceKey
	// lastUse is the row after the second use.
	lastUse harness.Doc
}

func (cs *credSuite) serviceKeyLifecycle(t *testing.T) {
	w := &serviceWalk{}
	awaitWindowRoom(t)
	w.before = harness.SnapshotWorld(t, cs.w)
	cs.walkCreate(t, w)
	cs.walkUse(t, w)
	cs.walkRateLimit(t, w)
	cs.walkRevoke(t, w)
	cs.walkUseRevoked(t, w)
}

// serviceKeyListed is the service key with the id in the list of A; the test fails when the list does not show it.
func (cs *credSuite) serviceKeyListed(t *testing.T, id string) serviceKey {
	t.Helper()
	return harness.Find(t, cs.serviceKeys(t), "service key "+id, func(k serviceKey) bool { return k.ID == id })
}

func (cs *credSuite) walkCreate(t *testing.T, w *serviceWalk) {
	a := cs.w.A
	w.key = harness.OK[createdServiceKey](t, harness.API(t, cs.s, cs.owner(), http.MethodPost, serviceKeysPath, map[string]any{
		"name": "  ci  ", "role": "member", "projectId": a.Tenant.ProjectID, "expiresInDays": 30,
	}))
	key := w.key
	if !strings.HasPrefix(key.Secret, "ctxs_") {
		t.Errorf("secret %q does not start with ctxs_", key.Secret)
	}
	owner := a.UserIDs[harness.RoleOwner]
	harness.Equal(t, "key", [6]any{
		key.Name, key.Start, key.Role, harness.Deref(t, key.ProjectID, "projectId"),
		harness.Deref(t, key.CreatedBy, "createdBy"), key.LastUsedAt == nil && key.RevokedAt == nil,
	},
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
	harness.AssertISO(t, "createdAt", key.CreatedAt, row.Time(t, "created_at"))
	harness.AssertISO(t, "expiresAt", harness.Deref(t, key.ExpiresAt, "expiresAt"), row.Time(t, "expires_at"))
	assertDaysFromNow(t, row, 30)
	w.after = harness.SnapshotWorld(t, cs.w)
	harness.Equal(t, "changed tables", harness.ChangedTables(w.before[0], w.after[0]), []string{"apikey"})
	harness.Equal(t, "organization B", w.after[1], w.before[1])
	harness.Equal(t, "first listed key", harness.First(t, cs.serviceKeys(t), "service key list"), key.serviceKey)
}

func (cs *credSuite) walkUse(t *testing.T, w *serviceWalk) {
	key := w.key
	use := func() harness.Resp { return cs.get(t, key.Secret, "/api/v1/projects") }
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
	w.lastUse = apikeyRow(t, key.ID)
	harness.Equal(t, "request_count", w.lastUse.Num(t, "request_count"), float64(2))
	harness.Equal(t, "window", w.lastUse["rate_window_start"], used1["rate_window_start"])
	listed := cs.serviceKeyListed(t, key.ID)
	harness.AssertISO(t, "lastUsedAt", harness.Deref(t, listed.LastUsedAt, "lastUsedAt"), w.lastUse.Time(t, "last_request"))
	harness.AssertUnchanged(t, cs.w.A.Tenant.TenantID, w.after[0])
}

// walkRateLimit puts the counter at the fixed limit by SQL (600 real requests are not worth it here).
func (cs *credSuite) walkRateLimit(t *testing.T, w *serviceWalk) {
	awaitWindowRoom(t)
	setRate(t, w.key.ID, rateLimit, 0, 0)
	limited := cs.get(t, w.key.Secret, "/api/v1/projects")
	harness.AssertCode(t, limited, 429, "RATE_LIMITED")
	harness.AssertRetryAfter(t, limited, 1, 60)
	row := apikeyRow(t, w.key.ID)
	harness.Equal(t, "request_count", row.Num(t, "request_count"), float64(rateLimit))
	// the verify step ran before the limit: last_request moved
	if !row.Time(t, "last_request").After(w.lastUse.Time(t, "last_request")) {
		t.Error("last_request did not move")
	}
	harness.Exec(t, `update apikey set request_count = 0, rate_prev_count = 0 where id = $1`, w.key.ID)
}

func (cs *credSuite) walkRevoke(t *testing.T, w *serviceWalk) {
	a, key := cs.w.A, w.key
	beforeRevoke := harness.SnapshotTenant(t, a.Tenant.TenantID)
	rowBefore := apikeyRow(t, key.ID)
	revoked := harness.OK[serviceKey](t, harness.API(t, cs.s, harness.Credential{Cookie: a.Cookies[harness.RoleAdmin]}, http.MethodPost, serviceKeysPath+"/"+key.ID+"/revoke", map[string]any{}))
	revokedRow := assertRevoked(t, key.ID, rowBefore, revoked.RevokedAt)
	harness.Equal(t, "revoked key", [4]any{revoked.ID, revoked.Name, revoked.Role, harness.Deref(t, revoked.ProjectID, "projectId")},
		[4]any{key.ID, "ci", "member", a.Tenant.ProjectID})
	harness.Equal(t, "changed tables", harness.ChangedTables(beforeRevoke, harness.SnapshotTenant(t, a.Tenant.TenantID)), []string{"apikey"})
	harness.Equal(t, "listed revokedAt", cs.serviceKeyListed(t, key.ID).RevokedAt, revoked.RevokedAt)
	// the first revocation time is kept on a repeat (200 with the same revokedAt)
	repeat := harness.OK[serviceKey](t, harness.API(t, cs.s, cs.owner(), http.MethodPost, serviceKeysPath+"/"+key.ID+"/revoke", map[string]any{}))
	harness.Equal(t, "repeat revokedAt", repeat.RevokedAt, revoked.RevokedAt)
	harness.Equal(t, "updated_at", apikeyRow(t, key.ID)["updated_at"], revokedRow["updated_at"])
}

// walkUseRevoked checks that the revoked key gets 401 and writes nothing.
func (cs *credSuite) walkUseRevoked(t *testing.T, w *serviceWalk) {
	before := apikeyRow(t, w.key.ID)
	dead := cs.get(t, w.key.Secret, "/api/v1/projects")
	harness.AssertCode(t, dead, 401, "UNAUTHORIZED")
	harness.AssertBearerChallenge(t, dead, cs.s.APIResourceMetadata())
	harness.Equal(t, "row", apikeyRow(t, w.key.ID), before)
	harness.Equal(t, "organization B", harness.SnapshotWorld(t, cs.w)[1], w.before[1])
}

func (cs *credSuite) expiredServiceKey(t *testing.T) {
	key := cs.createServiceKey(t, cs.w.A.Cookies[harness.RoleOwner], map[string]any{"name": "short", "role": "viewer", "expiresInDays": 1})
	harness.Equal(t, "before expiry", cs.get(t, key.Secret, "/api/v1/projects").Status, 200)
	// time passes: the expiry is moved into the past
	harness.Exec(t, `update apikey set expires_at = now() - interval '1 minute' where id = $1`, key.ID)
	res := cs.get(t, key.Secret, "/api/v1/projects")
	harness.AssertCode(t, res, 401, "UNAUTHORIZED")
	harness.AssertBearerChallenge(t, res, cs.s.APIResourceMetadata())
	if _, found := harness.FindRow(t, "apikey", key.ID); found {
		t.Error("the expired key is still stored")
	}
	for _, k := range cs.serviceKeys(t) {
		if k.ID == key.ID {
			t.Error("the expired key is still listed")
		}
	}
}

// tokenWalk is what the steps of the walk through the life of a personal token hand to each other.
type tokenWalk struct {
	before, after harness.WorldSnapshot
	token         createdPersonalToken
}

func (cs *credSuite) personalTokenLifecycle(t *testing.T) {
	w := &tokenWalk{before: harness.SnapshotWorld(t, cs.w)}
	cs.tokenCreate(t, w)
	cs.tokenUse(t, w)
	cs.tokenRefused(t, w)
	cs.tokenRevoke(t, w)
	cs.tokenUseRevoked(t, w)
}

// tokenListed is the personal token with the id in the list of the owner of A; the test fails when it is not there.
func (cs *credSuite) tokenListed(t *testing.T, id string) personalToken {
	t.Helper()
	return harness.Find(t, cs.personalTokens(t, cs.w.A.Cookies[harness.RoleOwner]), "personal token "+id,
		func(p personalToken) bool { return p.ID == id })
}

func (cs *credSuite) tokenCreate(t *testing.T, w *tokenWalk) {
	a := cs.w.A
	resp := harness.API(t, cs.s, cs.owner(), http.MethodPost, personalPath, map[string]any{"name": " scripts ", "expiresInDays": 7})
	w.token = harness.OK[createdPersonalToken](t, resp)
	token := w.token
	if !strings.HasPrefix(token.Secret, "ctxp_") {
		t.Errorf("secret %q does not start with ctxp_", token.Secret)
	}
	harness.Equal(t, "token", [5]any{token.Name, token.Start, token.OrganizationID, token.LastUsedAt == nil, token.RevokedAt == nil},
		[5]any{"scripts", new(token.Secret[:9]), a.Tenant.TenantID, true, true})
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
	harness.AssertISO(t, "expiresAt", harness.Deref(t, token.ExpiresAt, "expiresAt"), row.Time(t, "expires_at"))
	assertDaysFromNow(t, row, 7)
	w.after = harness.SnapshotWorld(t, cs.w)
	harness.Equal(t, "changed tables", harness.ChangedTables(w.before[0], w.after[0]), []string{harness.PersonalTokens})
	harness.Equal(t, "organization B", w.after[1], w.before[1])
	harness.Equal(t, "first listed token", harness.First(t, cs.personalTokens(t, a.Cookies[harness.RoleOwner]), "token list"), token.personalToken)
}

func (cs *credSuite) tokenUse(t *testing.T, w *tokenWalk) {
	harness.Equal(t, "use", cs.get(t, w.token.Secret, "/api/v1/projects").Status, 200)
	used := apikeyRow(t, w.token.ID)
	harness.Equal(t, "request_count", used.Num(t, "request_count"), float64(1))
	if used.IsNull("last_request") {
		t.Error("last_request not set")
	}
	listed := cs.tokenListed(t, w.token.ID)
	harness.AssertISO(t, "lastUsedAt", harness.Deref(t, listed.LastUsedAt, "lastUsedAt"), used.Time(t, "last_request"))
}

// tokenRefused checks who cannot revoke the token: a Bearer call (session only, 403), another user, another organization, a
// service-key id and an unknown id.
func (cs *credSuite) tokenRefused(t *testing.T, w *tokenWalk) {
	a, b := cs.w.A, cs.w.B
	before := harness.SnapshotWorld(t, cs.w)
	for _, c := range []struct {
		name   string
		cred   harness.Credential
		id     string
		status int
		code   string
	}{
		{"its own bearer", harness.Credential{Bearer: w.token.Secret}, w.token.ID, 403, "FORBIDDEN"},
		{"another user", harness.Credential{Cookie: a.Cookies[harness.RoleAdmin]}, w.token.ID, 404, "NOT_FOUND"},
		{"another organization", harness.Credential{Cookie: b.Cookies[harness.RoleOwner]}, w.token.ID, 404, "NOT_FOUND"},
		{"a service-key id", cs.owner(), a.ServiceKeys[harness.RoleAdmin].ID, 404, "NOT_FOUND"},
		{"an unknown id", cs.owner(), "no-such-token", 404, "NOT_FOUND"},
	} {
		t.Run("revoke by "+c.name, func(t *testing.T) {
			harness.AssertCode(t, harness.API(t, cs.s, c.cred, http.MethodPost, personalPath+"/"+c.id+"/revoke", map[string]any{}), c.status, c.code)
		})
	}
	before.AssertUnchanged(t, cs.w)
	harness.Equal(t, "enabled", apikeyRow(t, w.token.ID)["enabled"], true)
}

func (cs *credSuite) tokenRevoke(t *testing.T, w *tokenWalk) {
	a := cs.w.A
	rowBefore := apikeyRow(t, w.token.ID)
	revoked := harness.OK[personalToken](t, harness.API(t, cs.s, cs.owner(), http.MethodPost, personalPath+"/"+w.token.ID+"/revoke", map[string]any{}))
	assertRevoked(t, w.token.ID, rowBefore, revoked.RevokedAt)
	harness.Equal(t, "changed tables", harness.ChangedTables(w.after[0], harness.SnapshotTenant(t, a.Tenant.TenantID)), []string{harness.PersonalTokens})
	harness.Equal(t, "listed revokedAt", cs.tokenListed(t, w.token.ID).RevokedAt, revoked.RevokedAt)
	harness.Equal(t, "organization B", harness.SnapshotWorld(t, cs.w)[1], w.before[1])
}

// tokenUseRevoked checks that the revoked token is dead and writes nothing.
func (cs *credSuite) tokenUseRevoked(t *testing.T, w *tokenWalk) {
	before := apikeyRow(t, w.token.ID)
	for _, path := range []string{harness.ProjectsPath, personalPath} {
		dead := cs.get(t, w.token.Secret, path)
		harness.AssertCode(t, dead, 401, "UNAUTHORIZED")
		harness.AssertBearerChallenge(t, dead, cs.s.APIResourceMetadata())
	}
	harness.Equal(t, "row", apikeyRow(t, w.token.ID), before)
}

func (cs *credSuite) expiredPersonalToken(t *testing.T) {
	token := harness.OK[createdPersonalToken](t, harness.API(t, cs.s, cs.owner(), http.MethodPost, personalPath, map[string]any{"name": "short", "expiresInDays": 1}))
	harness.Exec(t, `update apikey set expires_at = now() - interval '1 minute' where id = $1`, token.ID)
	harness.AssertCode(t, cs.get(t, token.Secret, "/api/v1/projects"), 401, "UNAUTHORIZED")
	if _, found := harness.FindRow(t, "apikey", token.ID); found {
		t.Error("the expired token is still stored")
	}
	for _, k := range cs.personalTokens(t, cs.w.A.Cookies[harness.RoleOwner]) {
		if k.ID == token.ID {
			t.Error("the expired token is still listed")
		}
	}
}

func (cs *credSuite) personalTokenListing(t *testing.T) {
	a, b := cs.w.A, cs.w.B
	ids := func(cookie string) map[string]bool {
		out := map[string]bool{}
		for _, k := range cs.personalTokens(t, cookie) {
			out[k.ID] = true
		}
		return out
	}
	owner := ids(a.Cookies[harness.RoleOwner])
	harness.Equal(t, "owner of A sees theirs, not B's", [2]bool{owner[a.PersonalToken.ID], owner[b.PersonalToken.ID]}, [2]bool{true, false})
	harness.Equal(t, "admin of A", ids(a.Cookies[harness.RoleAdmin])[a.PersonalToken.ID], false)
	harness.Equal(t, "owner of B", ids(b.Cookies[harness.RoleOwner])[b.PersonalToken.ID], true)
}
