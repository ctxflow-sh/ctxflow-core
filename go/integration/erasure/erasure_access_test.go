//go:build integration

package erasure

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// route is a route of the erasure of a project: its name, its method and its path after the end-users group.
type route struct {
	name, method, path string
}

// userRoutes are the routes of the erasure; erasures is the only GET one and sends no body.
var userRoutes = []route{
	{"search", http.MethodPost, "search"},
	{"erase", http.MethodPost, "erase"},
	{"cancel", http.MethodPost, "erase/cancel"},
	{"erasures", http.MethodGet, "erasures"},
}

// call sends a route for a user that does not exist.
func (r route) call(t *testing.T, f *eraseSuite, cred harness.Credential, projectID, user string) harness.Resp {
	t.Helper()
	var body any
	if r.method == http.MethodPost {
		body = map[string]any{"userId": user}
	}
	return harness.API(t, f.s, cred, r.method, endUsersPath(projectID)+"/"+r.path, body)
}

// statuses is what a credential gets on each route for a user that does not exist.
type statuses map[string]int

// roleRow is a credential of organization A and the status it gets on each route.
type roleRow struct {
	name     string
	expected statuses
}

var (
	// allowed is what an allowed caller gets for an unknown user: search and list are 200, erase and cancel find nothing (404).
	allowed = statuses{"search": 200, "erase": 404, "cancel": 404, "erasures": 200}
	// denied is what a caller without the permission gets.
	denied = statuses{"search": 403, "erase": 403, "cancel": 403, "erasures": 403}
	// roleRows lists every credential of the world, with the status of its role.
	roleRows = []roleRow{
		{"cookie:owner", allowed},
		{"cookie:admin", allowed},
		{"cookie:member", denied},
		{"cookie:viewer", denied},
		{"service-key:viewer", denied},
		{"service-key:member", denied},
		// A service key passes the permission, then erase and cancel need a signed-in user (403).
		{"service-key:admin", statuses{"search": 200, "erase": 403, "cancel": 403, "erasures": 200}},
		// A personal token acts as the user that owns it (here the owner), with that user's role.
		{"personal-token:owner", allowed},
		{"ingest-key", statuses{"search": 401, "erase": 401, "cancel": 401, "erasures": 401}},
	}
	// errorCodes are the error codes of the statuses the routes answer with.
	errorCodes = map[int]string{401: "UNAUTHORIZED", 403: "FORBIDDEN", 404: "NOT_FOUND"}
)

func (f *eraseSuite) access(t *testing.T) {
	a := f.w.A
	ghost := f.user("no-such-user")
	f.roleTable(t, ghost)
	f.otherOrganization(t, ghost)
	f.invalidInput(t)
	t.Run("search accepts a userId of exactly 1024 characters (E1 bounds 1..1024)", func(t *testing.T) {
		res := f.act(t, harness.Credential{Cookie: a.Cookies[harness.RoleOwner]}, a.Tenant.ProjectID, "search", strings.Repeat("y", 1024))
		harness.Equal(t, "rows", len(harness.OK[erasureSearch](t, res).Rows), 0)
	})
	t.Run("every management credential list of the world is covered by the role table", func(t *testing.T) {
		covered := harness.Pluck(roleRows, func(r roleRow) string { return r.name })
		for _, c := range harness.AllCredentials(a) {
			harness.AssertHas(t, "role table", covered, c.Name)
		}
	})
}

// roleTable checks that every credential of organization A gets the status of its role on every route, for a user that
// does not exist, and that neither organization changes.
func (f *eraseSuite) roleTable(t *testing.T, ghost string) {
	a := f.w.A
	for _, row := range roleRows {
		for _, r := range userRoutes {
			t.Run(row.name+" on "+r.name+" answers the status of its role and changes nothing", func(t *testing.T) {
				before := harness.SnapshotWorld(t, f.w)
				res := r.call(t, f, harness.CredentialNamed(t, a, row.name), a.Tenant.ProjectID, ghost)
				status := row.expected[r.name]
				harness.Equal(t, "status", res.Status, status)
				f.assertRoleAnswer(t, r, res, status)
				before.AssertUnchanged(t, f.w)
			})
		}
	}
}

// assertRoleAnswer checks the status a route answers and its body: a lookup of nobody and a list for 200, the error
// of the status otherwise.
func (f *eraseSuite) assertRoleAnswer(t *testing.T, r route, res harness.Resp, status int) {
	t.Helper()
	switch {
	case status != http.StatusOK:
		harness.AssertDefined(t, res, status, errorCodes[status])
	case r.name == "search":
		found := harness.OK[erasureSearch](t, res)
		if len(found.Rows) != 0 || found.Pending != nil {
			t.Errorf("lookup %+v, want no rows and no pending request", found)
		}
	default:
		harness.OK[erasureList](t, res)
	}
}

// otherOrganization checks that the credentials that may erase get 404 NOT_FOUND on a project of another organization
// (403 for a service key on erase and cancel), and that neither organization changes.
func (f *eraseSuite) otherOrganization(t *testing.T, ghost string) {
	for _, name := range []string{"cookie:owner", "cookie:admin", "personal-token:owner", "service-key:admin"} {
		for _, r := range userRoutes {
			t.Run(name+" on "+r.name+" of another organization's project answers 404 (403 for a service key on erase and cancel) and changes neither organization", func(t *testing.T) {
				before := harness.SnapshotWorld(t, f.w)
				res := r.call(t, f, harness.CredentialNamed(t, f.w.A, name), f.w.B.Tenant.ProjectID, ghost)
				// A service key is refused by the signed-in-user rule before the project is looked up.
				if name == "service-key:admin" && (r.name == "erase" || r.name == "cancel") {
					harness.AssertDefined(t, res, http.StatusForbidden, "FORBIDDEN")
				} else {
					harness.AssertDefined(t, res, http.StatusNotFound, "NOT_FOUND")
				}
				before.AssertUnchanged(t, f.w)
			})
		}
	}
}

func (f *eraseSuite) invalidInput(t *testing.T) {
	owner := f.w.A.As(harness.RoleOwner)
	for _, in := range []struct {
		name string
		body map[string]any
	}{
		{"missing userId", map[string]any{}},
		{"empty userId", map[string]any{"userId": ""}},
		{"userId of the wrong type", map[string]any{"userId": 42}},
		{"userId of 1025 characters", map[string]any{"userId": strings.Repeat("x", 1025)}},
	} {
		for _, r := range userRoutes[:3] {
			t.Run(r.name+" with "+in.name+" answers 400 VALIDATION and changes nothing", func(t *testing.T) {
				before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
				res := harness.API(t, f.s, owner, http.MethodPost, endUsersPath(f.w.A.Tenant.ProjectID)+"/"+r.path, in.body)
				harness.AssertDefined(t, res, http.StatusBadRequest, "VALIDATION")
				harness.AssertInvalid(t, res, "userId")
				harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
			})
		}
	}
}
