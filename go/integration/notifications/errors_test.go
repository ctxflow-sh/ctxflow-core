//go:build integration

package notifications

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// errorSuite holds both organizations of the world at the warning, so each has a notification of its own.
type errorSuite struct {
	*suite
	owner person
	// ref is the notification of organization A.
	ref string
}

// call is one request of the notification API.
type call struct {
	name, method, path string
	body               any
}

// everyOperation is the five operations of the API, the item ones on ref.
func everyOperation(ref string) []call {
	return []call{
		{"listNotifications", http.MethodGet, route, nil},
		{"getNotificationSummary", http.MethodGet, route + "/summary", nil},
		{"updateNotification", http.MethodPatch, itemRoute(ref), map[string]any{"read": true}},
		{"deleteNotification", http.MethodDelete, itemRoute(ref), nil},
		{"readAllNotifications", http.MethodPost, route + "/read-all", nil},
	}
}

func TestNotificationErrors(t *testing.T) {
	s := newSuite(t)
	f := &errorSuite{suite: s, owner: worldMember(s.w.A, harness.RoleOwner)}
	f.fill(t, f.owner, warnAt)
	f.fill(t, worldMember(s.w.B, harness.RoleOwner), warnAt)
	f.ref = f.only(t, f.owner, "inbox").Ref
	t.Run("every role sees the quota and keeps its own read state", f.everyRole)
	t.Run("a service key of each role and a personal token -> 403", f.keys)
	t.Run("no session -> 401", f.noSession)
	t.Run("an ingest key without a cookie -> 401", f.ingestKey)
	t.Run("an OAuth access token -> 401", f.oauthToken)
	t.Run("a session whose user left the active organization -> 403", f.formerMember)
	t.Run("the ref of another organization -> 404", f.otherOrganization)
	t.Run("invalid input -> 400", f.invalidInput)
}

func (f *errorSuite) everyRole(t *testing.T) {
	for _, role := range harness.OrgRoles {
		t.Run(string(role), func(t *testing.T) {
			p := worldMember(f.w.A, role)
			n := f.only(t, p, "inbox")
			assertQuota(t, n, p.tenant, kindWarn, "info", false)
			harness.Equal(t, "unread before this role marks it", n.Read, false)
			harness.Equal(t, "summary", f.summary(t, p), summary{Unread: 1})
			harness.Equal(t, "answer", f.patch(t, p, n.Ref, map[string]any{"read": true}), with(n, true, false))
		})
	}
}

// refused makes the call as cred, checks the envelope and that nothing changed in either organization nor in what the
// database holds about user.
func (f *errorSuite) refused(t *testing.T, cred harness.Credential, user person, c call, status int, code string) {
	t.Helper()
	before, state := harness.SnapshotWorld(t, f.w), stateOf(t, user)
	harness.AssertCode(t, harness.API(t, f.s, cred, c.method, c.path, c.body), status, code)
	before.AssertUnchanged(t, f.w)
	harness.Equal(t, "rows of the user", stateOf(t, user), state)
}

// refusedEverywhere is refused for every operation of the API.
func (f *errorSuite) refusedEverywhere(t *testing.T, cred harness.Credential, user person, status int, code string) {
	t.Helper()
	for _, c := range everyOperation(f.ref) {
		t.Run(c.name, func(t *testing.T) { f.refused(t, cred, user, c, status, code) })
	}
}

func (f *errorSuite) keys(t *testing.T) {
	for _, role := range []harness.Role{harness.RoleViewer, harness.RoleMember, harness.RoleAdmin} {
		t.Run("service-key:"+string(role), func(t *testing.T) {
			f.keyRefused(t, "/api/v1/organization/service-keys", map[string]any{"name": "refused", "role": role})
		})
	}
	t.Run("personal-token:owner", func(t *testing.T) {
		f.keyRefused(t, "/api/v1/account/personal-tokens", map[string]any{"name": "refused", "expiresInDays": 30})
	})
}

// keyRefused calls every operation, each with a key of its own minted at path, so that its counter starts at zero.
func (f *errorSuite) keyRefused(t *testing.T, path string, body map[string]any) {
	t.Helper()
	for _, c := range everyOperation(f.ref) {
		t.Run(c.name, func(t *testing.T) {
			minted := harness.API(t, f.s, f.owner.cred, http.MethodPost, path, body).RequireStatus(t, http.StatusOK)
			f.refusedKey(t, harness.Decode[harness.MintedSecret](t, minted), c)
		})
	}
}

// refusedKey is refused for a key, which by design records the use: one request counted on its row, and nothing else
// changes, in that row or anywhere.
func (f *errorSuite) refusedKey(t *testing.T, key harness.MintedSecret, c call) {
	t.Helper()
	others := func() []string {
		return harness.Rows[string](t, `select to_jsonb(r)::text from apikey r where r.id <> $1 order by r.id`, key.ID)
	}
	before, row, rest := harness.SnapshotWorld(t, f.w), harness.RowDoc(t, "apikey", key.ID), others()
	state := harness.RowsMentioning(t, f.owner.id, "session", "apikey")
	r := harness.API(t, f.s, harness.Bearer(key.Secret), c.method, c.path, c.body)
	harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
	before.AssertUnchanged(t, f.w)
	harness.Equal(t, "rows of the user", harness.RowsMentioning(t, f.owner.id, "session", "apikey"), state)
	harness.Equal(t, "other keys", others(), rest)

	after := harness.RowDoc(t, "apikey", key.ID)
	if after.IsNull("last_request") {
		t.Error("the refused call did not record when the key was used")
	}
	want := row.With("request_count", row.Num(t, "request_count")+1)
	for _, column := range []string{"last_request", "rate_window_start", "updated_at"} {
		want = want.With(column, after[column])
	}
	harness.Equal(t, "key row", after, want)
}

func (f *errorSuite) noSession(t *testing.T) {
	f.refusedEverywhere(t, harness.Anonymous, f.owner, http.StatusUnauthorized, "UNAUTHORIZED")
}

func (f *errorSuite) formerMember(t *testing.T) {
	p := member(t, f.w.A.Tenant, harness.RoleAdmin)
	// By SQL: removing a member through the API also moves their sessions, and the session must keep the organization.
	harness.Exec(t, `delete from member where organization_id = $1 and user_id = $2`, p.tenant.TenantID, p.id)
	for _, c := range everyOperation(f.ref) {
		t.Run(c.name, func(t *testing.T) {
			// By SQL: the refusal clears the active organization of the session, so each call needs it set again.
			harness.Exec(t, `update session set active_organization_id = $1 where user_id = $2`, p.tenant.TenantID, p.id)
			f.refused(t, p.cred, p, c, http.StatusForbidden, "FORBIDDEN")
			active := harness.One[*string](t, `select active_organization_id from session where user_id = $1`, p.id)
			harness.Equal(t, "active organization of the session after the refusal", active, nil)
		})
	}
}

func (f *errorSuite) ingestKey(t *testing.T) {
	f.refusedEverywhere(t, harness.Bearer(f.w.A.IngestKey), f.owner, http.StatusUnauthorized, "UNAUTHORIZED")
}

func (f *errorSuite) oauthToken(t *testing.T) {
	token := harness.OAuthAccessToken(t, f.s, f.owner.cred.Cookie)
	// The token is a working one where OAuth tokens are accepted.
	harness.MCP(t, f.s, token, "tools/list", map[string]any{}).RequireStatus(t, http.StatusOK)
	f.refusedEverywhere(t, harness.Bearer(token), f.owner, http.StatusUnauthorized, "UNAUTHORIZED")
}

func (f *errorSuite) otherOrganization(t *testing.T) {
	stranger := worldMember(f.w.B, harness.RoleOwner)
	own := f.only(t, stranger, "inbox")
	harness.Equal(t, "the list of B holds B only", harness.Deref(t, own.OrganizationID, "organizationId"), stranger.tenant.TenantID)
	if own.Ref == f.ref {
		t.Fatal("both organizations have the same ref")
	}
	before := f.only(t, f.owner, "inbox")
	for _, c := range []call{
		{"read", http.MethodPatch, itemRoute(f.ref), map[string]any{"read": false}},
		{"archive", http.MethodPatch, itemRoute(f.ref), map[string]any{"archived": true}},
		{"delete", http.MethodDelete, itemRoute(f.ref), nil},
	} {
		t.Run(c.name, func(t *testing.T) { f.refused(t, stranger.cred, stranger, c, http.StatusNotFound, "NOT_FOUND") })
	}
	harness.Equal(t, "notification of A", f.only(t, f.owner, "inbox"), before)
	harness.Equal(t, "notification of B", f.only(t, stranger, "inbox"), own)
}

func (f *errorSuite) invalidInput(t *testing.T) {
	long := strings.Repeat("a", 513)
	for _, c := range []call{
		{"limit 0", http.MethodGet, route + "?limit=0", nil},
		{"limit 101", http.MethodGet, route + "?limit=101", nil},
		{"cursor that does not decode", http.MethodGet, route + "?cursor=%21not-a-cursor%21", nil},
		{"cursor over 512 characters", http.MethodGet, route + "?cursor=" + long, nil},
		{"PATCH with a ref over 512 characters", http.MethodPatch, itemRoute(long), map[string]any{"read": true}},
		{"DELETE with a ref over 512 characters", http.MethodDelete, itemRoute(long), nil},
		{"PATCH with an empty body", http.MethodPatch, itemRoute(f.ref), map[string]any{}},
	} {
		t.Run(c.name, func(t *testing.T) { f.refused(t, f.owner.cred, f.owner, c, http.StatusBadRequest, "VALIDATION") })
	}
	t.Run("an unknown ref of 512 characters is not too long: 404", func(t *testing.T) {
		c := call{"unknown ref", http.MethodDelete, itemRoute(long[:512]), nil}
		f.refused(t, f.owner.cred, f.owner, c, http.StatusNotFound, "NOT_FOUND")
	})
}
