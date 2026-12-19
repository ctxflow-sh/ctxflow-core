//go:build integration

package credentials

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type idOnly struct{ ID string }

func projectIDs(t *testing.T, r harness.Resp) []string {
	t.Helper()
	var ids []string
	for _, p := range harness.OK[[]idOnly](t, r) {
		ids = append(ids, p.ID)
	}
	return ids
}

func (f *credSuite) scope(t *testing.T) {
	t.Run("refuses a key limited to one project on the procedures that act on the organization", func(t *testing.T) {
		tenant, cookie := tenantWithOwner(t, "bearer-org-scope")
		projectKey := f.createServiceKey(t, cookie, map[string]any{"name": "p", "role": "admin", "projectId": tenant.ProjectID})
		orgKey := f.createServiceKey(t, cookie, map[string]any{"name": "o", "role": "admin"})

		harness.AssertCode(t, f.withKey(t, projectKey.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-project-key"}), 403, "FORBIDDEN")
		harness.AssertCode(t, f.get(t, projectKey.Secret, "/api/v1/usage"), 403, "FORBIDDEN")
		harness.Equal(t, "usage with an organization key", f.get(t, orgKey.Secret, "/api/v1/usage").Status, 200)
		harness.Equal(t, "create with an organization key",
			f.withKey(t, orgKey.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-org-key"}).Status, 200)
	})
	t.Run("gives a service key created without an expiry one of at most 90 days", func(t *testing.T) {
		_, cookie := tenantWithOwner(t, "bearer-default-expiry")
		key := f.createServiceKey(t, cookie, map[string]any{"name": "d", "role": "viewer"})
		keys := harness.OK[[]serviceKey](t, f.call(t, harness.Credential{Cookie: cookie}, http.MethodGet, serviceKeysPath, nil))
		for _, k := range keys {
			if k.ID != key.ID {
				continue
			}
			if k.ExpiresAt == nil {
				t.Fatal("expiresAt is null")
			}
			days := time.Until(harness.ParseTime(t, *k.ExpiresAt)).Hours() / 24
			if days <= 89 || days > 90 {
				t.Errorf("expires in %.2f days, want within (89, 90]", days)
			}
		}
	})
}

func (f *credSuite) authentication(t *testing.T) {
	t.Run("lets a service key and a personal token read a public procedure", f.keysReadProjects)
	t.Run("refuses a role that lacks the permission of a public write with FORBIDDEN", f.roleCannotWrite)
	t.Run("answers UNAUTHORIZED with WWW-Authenticate to an unknown, revoked or expired key", f.deadKeys)
	t.Run("answers RATE_LIMITED with Retry-After to a key at its limit, and leaves the cookie alone", f.rateLimited)
	t.Run("slides the window: a key that was full before is allowed again, and the count rolls", f.slidingWindow)
	t.Run("rejects a personal token with FORBIDDEN once its user left the organization", f.tokenUserLeft)
	t.Run("reads the role of a personal token from the membership, not from the token", f.tokenLiveRole)
	t.Run("limits a project key to its project: the list, the project and its environments", f.projectKey)
	t.Run("keeps keys off the internal procedures", f.internalProcedures)
	t.Run("refuses the end-user erasure writes to a service key and lets a personal token do them", f.erasureWrites)
}

func (f *credSuite) keysReadProjects(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-read")
	service := f.createServiceKey(t, cookie, map[string]any{"name": "ci", "role": "viewer"})
	personal := f.createPersonalToken(t, cookie)
	for _, secret := range []string{service.Secret, personal.Secret} {
		harness.Equal(t, "projects", projectIDs(t, f.get(t, secret, "/api/v1/projects")), []string{tenant.ProjectID})
	}
}

func (f *credSuite) roleCannotWrite(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-role")
	viewer := f.createServiceKey(t, cookie, map[string]any{"name": "v", "role": "viewer"})
	admin := f.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	harness.AssertCode(t, f.withKey(t, viewer.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-viewer"}), 403, "FORBIDDEN")
	harness.Equal(t, "create as admin", f.withKey(t, admin.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-admin"}).Status, 200)
}

func (f *credSuite) deadKeys(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-dead")
	revoked := f.createServiceKey(t, cookie, map[string]any{"name": "r", "role": "viewer"})
	expired := f.createServiceKey(t, cookie, map[string]any{"name": "e", "role": "viewer"})
	harness.Equal(t, "revoke", f.call(t, harness.Credential{Cookie: cookie}, http.MethodPost, serviceKeysPath+"/"+revoked.ID+"/revoke", map[string]any{}).Status, 200)
	harness.Exec(t, `update apikey set expires_at = now() - interval '1 minute' where id = $1`, expired.ID)
	for _, secret := range []string{"ctxs_" + strings.Repeat("x", 64), revoked.Secret, expired.Secret} {
		r := f.get(t, secret, "/api/v1/projects")
		harness.AssertCode(t, r, 401, "UNAUTHORIZED")
		harness.Equal(t, "WWW-Authenticate", r.Header.Get("WWW-Authenticate"), "Bearer")
	}
}

func (f *credSuite) rateLimited(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-rate")
	awaitWindowRoom(t)
	service := f.createServiceKey(t, cookie, map[string]any{"name": "ci", "role": "viewer"})
	// The limit is fixed: put the counter of the key at it, in the current window.
	setRate(t, service.ID, rateLimit, 0, 0)

	limited := f.get(t, service.Secret, "/api/v1/projects")
	harness.AssertCode(t, limited, 429, "RATE_LIMITED")
	if limited.Header.Get("WWW-Authenticate") != "" {
		t.Error("a rate-limited key got WWW-Authenticate")
	}
	retryAfter, err := strconv.Atoi(limited.Header.Get("Retry-After"))
	if err != nil || retryAfter < 1 || retryAfter > 60 {
		t.Errorf("Retry-After %q, want 1..60", limited.Header.Get("Retry-After"))
	}
	// The export route resolves the key the same way.
	harness.Equal(t, "export", f.get(t, service.Secret, "/api/v1/projects/"+tenant.ProjectID+"/export").Status, 429)
	// A refused request is not counted, and a session is not limited at all.
	harness.Equal(t, "request_count", int(apikeyRow(t, service.ID).Num(t, "request_count")), rateLimit)
	for range 4 {
		harness.Equal(t, "cookie", f.call(t, harness.Credential{Cookie: cookie}, http.MethodGet, "/api/v1/projects", nil).Status, 200)
	}
}

func (f *credSuite) slidingWindow(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-slide")
	awaitWindowRoom(t)
	service := f.createServiceKey(t, cookie, map[string]any{"name": "ci", "role": "viewer"})
	counts := func() [2]int {
		row := apikeyRow(t, service.ID)
		return [2]int{int(row.Num(t, "request_count")), int(row.Num(t, "rate_prev_count"))}
	}
	// Full two windows ago and idle since: nothing of it weighs now.
	setRate(t, service.ID, rateLimit, rateLimit, 2)
	harness.Equal(t, "status", f.get(t, service.Secret, "/api/v1/projects").Status, 200)
	harness.Equal(t, "counters", counts(), [2]int{1, 0})

	// Half full in the previous window: it weighs less than the limit, so it is allowed and rolls.
	setRate(t, service.ID, rateLimit/2, 0, 1)
	harness.Equal(t, "status", f.get(t, service.Secret, "/api/v1/projects").Status, 200)
	harness.Equal(t, "counters", counts(), [2]int{1, rateLimit / 2})
}

func (f *credSuite) tokenUserLeft(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-left")
	token := f.createPersonalToken(t, cookie)
	harness.Equal(t, "before", f.get(t, token.Secret, "/api/v1/projects").Status, 200)

	keepAnOwner(t, tenant)
	harness.Exec(t, `delete from member where organization_id = $1 and user_id = (select reference_id from apikey where id = $2)`, tenant.TenantID, token.ID)
	harness.AssertCode(t, f.get(t, token.Secret, "/api/v1/projects"), 403, "FORBIDDEN")
}

func (f *credSuite) tokenLiveRole(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-live-role")
	token := f.createPersonalToken(t, cookie)
	create := func() harness.Resp {
		return f.withKey(t, token.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "p-" + uuid.NewString()})
	}
	harness.Equal(t, "as owner", create().Status, 200)

	keepAnOwner(t, tenant)
	harness.Exec(t, `update member set role = 'viewer' where organization_id = $1 and user_id = (select reference_id from apikey where id = $2)`, tenant.TenantID, token.ID)
	harness.Equal(t, "as viewer", create().Status, 403)
}

func (f *credSuite) projectKey(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-project")
	otherProject, otherEnvironment := seedSecondProject(t, tenant)
	key := f.createServiceKey(t, cookie, map[string]any{"name": "p", "role": "admin", "projectId": tenant.ProjectID})

	harness.Equal(t, "projects", projectIDs(t, f.get(t, key.Secret, "/api/v1/projects")), []string{tenant.ProjectID})
	harness.Equal(t, "own environment", f.get(t, key.Secret, "/api/v1/environments/"+tenant.EnvironmentID+"/status").Status, 200)
	for _, path := range []string{
		"/api/v1/environments/" + otherEnvironment + "/status",
		"/api/v1/projects/" + otherProject,
		"/api/v1/projects/" + otherProject + "/environments",
	} {
		harness.AssertCode(t, f.get(t, key.Secret, path), 404, "NOT_FOUND")
	}
}

func (f *credSuite) internalProcedures(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-internal")
	service := f.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	personal := f.createPersonalToken(t, cookie)
	for _, secret := range []string{service.Secret, personal.Secret} {
		// permission() procedure: the key is valid but this is not an endpoint for keys.
		harness.AssertCode(t, f.get(t, secret, serviceKeysPath), 403, "FORBIDDEN")
		// session() procedure: a key is no session.
		harness.AssertCode(t, f.get(t, secret, personalPath), 401, "UNAUTHORIZED")
		// No middleware of its own: it reads the session only, so a key is no caller.
		harness.AssertCode(t, f.get(t, secret, "/api/v1/entitlements"), 401, "UNAUTHORIZED")
	}
}

func (f *credSuite) erasureWrites(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-erasure")
	service := f.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	personal := f.createPersonalToken(t, cookie)
	base := "/api/v1/projects/" + tenant.ProjectID + "/end-users"
	body := map[string]any{"userId": "end-user-1"}
	// The erasure needs data of the user to hide: one root span that names them.
	span := harness.RecentSpan("agent", harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("user.id", "end-user-1"))
	harness.Equal(t, "ingest", harness.PostTraces(t, f.s, tenant.Secret, span).Status, 200)

	for _, path := range []string{base + "/erase", base + "/erase/cancel"} {
		harness.AssertCode(t, f.withKey(t, service.Secret, http.MethodPost, path, body), 403, "FORBIDDEN")
	}
	harness.Equal(t, "erase with a personal token", f.withKey(t, personal.Secret, http.MethodPost, base+"/erase", body).Status, 200)
	harness.Equal(t, "cancel with a personal token", f.withKey(t, personal.Secret, http.MethodPost, base+"/erase/cancel", body).Status, 200)
}

func (f *credSuite) csrf(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-csrf")
	key := f.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	post := func(name string, headers map[string]string) harness.Resp {
		headers["Content-Type"] = "application/json"
		return harness.Raw(t, f.s, http.MethodPost, "/api/v1/projects", headers, []byte(`{"name":"`+name+`"}`))
	}
	harness.Equal(t, "key only", post("by-key", map[string]string{"Authorization": "Bearer " + key.Secret}).Status, 200)
	harness.Equal(t, "cookie only", post("by-cookie", map[string]string{"Cookie": cookie}).Status, 403)
	harness.Equal(t, "both", post("by-both", map[string]string{"Cookie": cookie, "Authorization": "Bearer " + key.Secret}).Status, 403)
}

func (f *credSuite) ingestKeysApart(t *testing.T) {
	t.Run("rejects a service key and a personal token on /v1/traces and /v1/whoami", func(t *testing.T) {
		_, cookie := tenantWithOwner(t, "bearer-ingest")
		service := f.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
		personal := f.createPersonalToken(t, cookie)
		for _, secret := range []string{service.Secret, personal.Secret} {
			harness.Equal(t, "traces", harness.PostTraces(t, f.s, secret, map[string]any{"resourceSpans": []any{}}).Status, 401)
			harness.Equal(t, "whoami", f.get(t, secret, "/v1/whoami").Status, 401)
		}
	})
	t.Run("rejects an ingest key on /api/v1", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "bearer-ingest-key")
		harness.AssertCode(t, f.get(t, tenant.Secret, "/api/v1/projects"), 401, "UNAUTHORIZED")
	})
}
