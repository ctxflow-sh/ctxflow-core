//go:build integration

package credentials

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (cs *credSuite) scope(t *testing.T) {
	t.Run("refuses a key limited to one project on the procedures that act on the organization", func(t *testing.T) {
		tenant, cookie := tenantWithOwner(t, "bearer-org-scope")
		projectKey := cs.createServiceKey(t, cookie, map[string]any{"name": "p", "role": "admin", "projectId": tenant.ProjectID})
		orgKey := cs.createServiceKey(t, cookie, map[string]any{"name": "o", "role": "admin"})

		harness.AssertCode(t, cs.withKey(t, projectKey.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-project-key"}), 403, "FORBIDDEN")
		harness.AssertCode(t, cs.get(t, projectKey.Secret, "/api/v1/usage"), 403, "FORBIDDEN")
		harness.Equal(t, "usage with an organization key", cs.get(t, orgKey.Secret, "/api/v1/usage").Status, 200)
		harness.Equal(t, "create with an organization key",
			cs.withKey(t, orgKey.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-org-key"}).Status, 200)
	})
	t.Run("gives a service key created without an expiry one of at most 90 days", func(t *testing.T) {
		_, cookie := tenantWithOwner(t, "bearer-default-expiry")
		key := cs.createServiceKey(t, cookie, map[string]any{"name": "d", "role": "viewer"})
		keys := harness.OK[[]serviceKey](t, harness.API(t, cs.s, harness.Credential{Cookie: cookie}, http.MethodGet, serviceKeysPath, nil))
		listed := harness.Find(t, keys, "the new key", func(k serviceKey) bool { return k.ID == key.ID })
		days := time.Until(harness.ParseTime(t, harness.Deref(t, listed.ExpiresAt, "expiresAt"))).Hours() / 24
		if days <= 89 || days > 90 {
			t.Errorf("expires in %.2f days, want within (89, 90]", days)
		}
	})
}

func (cs *credSuite) authentication(t *testing.T) {
	t.Run("lets a service key and a personal token read a public procedure", cs.keysReadProjects)
	t.Run("refuses a role that lacks the permission of a public write with FORBIDDEN", cs.roleCannotWrite)
	t.Run("answers UNAUTHORIZED with a challenge that points to the resource metadata to no credential, a malformed one, "+
		"an ingest key and an unknown, revoked or expired key", cs.deadKeys)
	t.Run("answers RATE_LIMITED with Retry-After to a key at its limit, and leaves the cookie alone", cs.rateLimited)
	t.Run("slides the window: a key that was full before is allowed again, and the count rolls", cs.slidingWindow)
	t.Run("rejects a personal token with FORBIDDEN once its user left the organization", cs.tokenUserLeft)
	t.Run("reads the role of a personal token from the membership, not from the token", cs.tokenLiveRole)
	t.Run("limits a project key to its project: the list, the project and its environments", cs.projectKey)
	t.Run("answers FORBIDDEN to a valid key on the internal procedures, those that take only a session included", cs.internalProcedures)
	t.Run("refuses the end-user erasure writes to a service key and lets a personal token do them", cs.erasureWrites)
}

func (cs *credSuite) keysReadProjects(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-read")
	service := cs.createServiceKey(t, cookie, map[string]any{"name": "ci", "role": "viewer"})
	personal := cs.createPersonalToken(t, cookie)
	for _, secret := range []string{service.Secret, personal.Secret} {
		harness.Equal(t, "projects", harness.ListedProjectIDs(t, cs.get(t, secret, "/api/v1/projects")), []string{tenant.ProjectID})
	}
}

func (cs *credSuite) roleCannotWrite(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-role")
	viewer := cs.createServiceKey(t, cookie, map[string]any{"name": "v", "role": "viewer"})
	admin := cs.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	harness.AssertCode(t, cs.withKey(t, viewer.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-viewer"}), 403, "FORBIDDEN")
	harness.Equal(t, "create as admin", cs.withKey(t, admin.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "from-admin"}).Status, 200)
}

func (cs *credSuite) deadKeys(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-dead")
	revoked := cs.createServiceKey(t, cookie, map[string]any{"name": "r", "role": "viewer"})
	revokedToken := cs.createPersonalToken(t, cookie)
	expired := cs.createServiceKey(t, cookie, map[string]any{"name": "e", "role": "viewer"})
	harness.Equal(t, "revoke", harness.API(t, cs.s, harness.Credential{Cookie: cookie}, http.MethodPost, serviceKeysPath+"/"+revoked.ID+"/revoke", map[string]any{}).Status, 200)
	harness.Equal(t, "revoke token", harness.API(t, cs.s, harness.Credential{Cookie: cookie}, http.MethodPost, personalPath+"/"+revokedToken.ID+"/revoke", map[string]any{}).Status, 200)
	harness.Exec(t, `update apikey set expires_at = now() - interval '1 minute' where id = $1`, expired.ID)
	// A public operation, the project export, an internal one and one of each kind that takes only a session. The expired
	// key is removed by its first use, so it comes first on a public one.
	paths := []string{
		harness.ProjectsPath, harness.ProjectsPath + "/" + tenant.ProjectID + "/export", serviceKeysPath,
		personalPath, "/api/v1/entitlements", "/api/v1/rebuild",
	}
	for _, authorization := range []string{
		"Bearer " + expired.Secret, "", "Basic dXNlcjpwYXNz", "Bearer not-a-credential", "Bearer " + tenant.Secret,
		"Bearer ctxs_" + strings.Repeat("x", 64), "Bearer " + revoked.Secret, "Bearer " + revokedToken.Secret,
	} {
		headers := map[string]string{}
		if authorization != "" {
			headers["Authorization"] = authorization
		}
		for _, path := range paths {
			r := harness.Raw(t, cs.s, http.MethodGet, path, headers, nil)
			harness.AssertCode(t, r, 401, "UNAUTHORIZED")
			harness.AssertBearerChallenge(t, r, cs.s.APIResourceMetadata())
		}
	}
}

func (cs *credSuite) rateLimited(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-rate")
	awaitWindowRoom(t)
	service := cs.createServiceKey(t, cookie, map[string]any{"name": "ci", "role": "viewer"})
	// The limit is fixed: put the counter of the key at it, in the current window.
	setRate(t, service.ID, rateLimit, 0, 0)

	limited := cs.get(t, service.Secret, "/api/v1/projects")
	harness.AssertCode(t, limited, 429, "RATE_LIMITED")
	if limited.Header.Get("WWW-Authenticate") != "" {
		t.Error("a rate-limited key got WWW-Authenticate")
	}
	harness.AssertRetryAfter(t, limited, 1, 60)
	// The export route resolves the key the same way.
	harness.Equal(t, "export", cs.get(t, service.Secret, "/api/v1/projects/"+tenant.ProjectID+"/export").Status, 429)
	// A refused request is not counted, and a session is not limited at all.
	harness.Equal(t, "request_count", int(apikeyRow(t, service.ID).Num(t, "request_count")), rateLimit)
	for range 4 {
		harness.Equal(t, "cookie", harness.API(t, cs.s, harness.Credential{Cookie: cookie}, http.MethodGet, "/api/v1/projects", nil).Status, 200)
	}
}

func (cs *credSuite) slidingWindow(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-slide")
	awaitWindowRoom(t)
	service := cs.createServiceKey(t, cookie, map[string]any{"name": "ci", "role": "viewer"})
	counts := func() [2]int {
		row := apikeyRow(t, service.ID)
		return [2]int{int(row.Num(t, "request_count")), int(row.Num(t, "rate_prev_count"))}
	}
	// Full two windows ago and idle since: nothing of it weighs now.
	setRate(t, service.ID, rateLimit, rateLimit, 2)
	harness.Equal(t, "status", cs.get(t, service.Secret, "/api/v1/projects").Status, 200)
	harness.Equal(t, "counters", counts(), [2]int{1, 0})

	// Half full in the previous window: it weighs less than the limit, so it is allowed and rolls.
	setRate(t, service.ID, rateLimit/2, 0, 1)
	harness.Equal(t, "status", cs.get(t, service.Secret, "/api/v1/projects").Status, 200)
	harness.Equal(t, "counters", counts(), [2]int{1, rateLimit / 2})
}

func (cs *credSuite) tokenUserLeft(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-left")
	token := cs.createPersonalToken(t, cookie)
	harness.Equal(t, "before", cs.get(t, token.Secret, "/api/v1/projects").Status, 200)

	keepAnOwner(t, tenant)
	harness.Exec(t, `delete from member where organization_id = $1 and user_id = (select reference_id from apikey where id = $2)`, tenant.TenantID, token.ID)
	harness.AssertCode(t, cs.get(t, token.Secret, "/api/v1/projects"), 403, "FORBIDDEN")
}

func (cs *credSuite) tokenLiveRole(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-live-role")
	token := cs.createPersonalToken(t, cookie)
	create := func() harness.Resp {
		return cs.withKey(t, token.Secret, http.MethodPost, "/api/v1/projects", map[string]any{"name": "p-" + uuid.NewString()})
	}
	harness.Equal(t, "as owner", create().Status, 200)

	keepAnOwner(t, tenant)
	harness.Exec(t, `update member set role = 'viewer' where organization_id = $1 and user_id = (select reference_id from apikey where id = $2)`, tenant.TenantID, token.ID)
	harness.Equal(t, "as viewer", create().Status, 403)
}

func (cs *credSuite) projectKey(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-project")
	otherProject, otherEnvironment := seedSecondProject(t, tenant)
	key := cs.createServiceKey(t, cookie, map[string]any{"name": "p", "role": "admin", "projectId": tenant.ProjectID})

	harness.Equal(t, "projects", harness.ListedProjectIDs(t, cs.get(t, key.Secret, "/api/v1/projects")), []string{tenant.ProjectID})
	harness.Equal(t, "own environment", cs.get(t, key.Secret, tenant.API()+"/status").Status, 200)
	for _, path := range []string{
		"/api/v1/environments/" + otherEnvironment + "/status",
		"/api/v1/projects/" + otherProject,
		"/api/v1/projects/" + otherProject + "/environments",
	} {
		harness.AssertCode(t, cs.get(t, key.Secret, path), 404, "NOT_FOUND")
	}
}

func (cs *credSuite) internalProcedures(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-internal")
	service := cs.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	personal := cs.createPersonalToken(t, cookie)
	for _, secret := range []string{service.Secret, personal.Secret} {
		// permission() procedure: the key is valid but this is not an endpoint for keys.
		harness.AssertCode(t, cs.get(t, secret, serviceKeysPath), 403, "FORBIDDEN")
		// Operations that take only a session (of a user, of a user in an organization, of an instance admin).
		for _, path := range []string{personalPath, "/api/v1/entitlements", "/api/v1/rebuild"} {
			harness.AssertKeyNotAccepted(t, cs.get(t, secret, path))
		}
	}
}

func (cs *credSuite) erasureWrites(t *testing.T) {
	tenant, cookie := tenantWithOwner(t, "bearer-erasure")
	service := cs.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	personal := cs.createPersonalToken(t, cookie)
	base := "/api/v1/projects/" + tenant.ProjectID + "/end-users"
	body := map[string]any{"userId": "end-user-1"}
	// The erasure needs data of the user to hide: one root span that names them.
	span := harness.RecentSpan("agent", harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("user.id", "end-user-1"))
	harness.Equal(t, "ingest", harness.PostTraces(t, cs.s, tenant.Secret, span).Status, 200)

	for _, path := range []string{base + "/erase", base + "/erase/cancel"} {
		harness.AssertCode(t, cs.withKey(t, service.Secret, http.MethodPost, path, body), 403, "FORBIDDEN")
	}
	harness.Equal(t, "erase with a personal token", cs.withKey(t, personal.Secret, http.MethodPost, base+"/erase", body).Status, 200)
	harness.Equal(t, "cancel with a personal token", cs.withKey(t, personal.Secret, http.MethodPost, base+"/erase/cancel", body).Status, 200)
}

func (cs *credSuite) csrf(t *testing.T) {
	_, cookie := tenantWithOwner(t, "bearer-csrf")
	key := cs.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
	post := func(name string, headers map[string]string) harness.Resp {
		headers["Content-Type"] = "application/json"
		return harness.Raw(t, cs.s, http.MethodPost, "/api/v1/projects", headers, []byte(`{"name":"`+name+`"}`))
	}
	harness.Equal(t, "key only", post("by-key", map[string]string{"Authorization": "Bearer " + key.Secret}).Status, 200)
	harness.Equal(t, "cookie only", post("by-cookie", map[string]string{"Cookie": cookie}).Status, 403)
	harness.Equal(t, "both", post("by-both", map[string]string{"Cookie": cookie, "Authorization": "Bearer " + key.Secret}).Status, 403)
}

func (cs *credSuite) ingestKeysApart(t *testing.T) {
	t.Run("rejects a service key and a personal token on /v1/traces and /v1/whoami", func(t *testing.T) {
		_, cookie := tenantWithOwner(t, "bearer-ingest")
		service := cs.createServiceKey(t, cookie, map[string]any{"name": "a", "role": "admin"})
		personal := cs.createPersonalToken(t, cookie)
		for _, secret := range []string{service.Secret, personal.Secret} {
			harness.Equal(t, "traces", harness.PostTraces(t, cs.s, secret, map[string]any{"resourceSpans": []any{}}).Status, 401)
			harness.Equal(t, "whoami", cs.get(t, secret, "/v1/whoami").Status, 401)
		}
	})
	t.Run("rejects an ingest key on /api/v1", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "bearer-ingest-key")
		harness.AssertCode(t, cs.get(t, tenant.Secret, "/api/v1/projects"), 401, "UNAUTHORIZED")
	})
}
