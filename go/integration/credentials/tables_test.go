//go:build integration

package credentials

import (
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (cs *credSuite) rateLimitRoutes(t *testing.T) {
	a := cs.w.A
	envKeys := "/api/v1/projects/" + a.Tenant.ProjectID + "/environments/" + a.Tenant.EnvironmentID + "/api-keys"
	for _, c := range []struct {
		name, method, path string
		body               any
	}{
		{"projects list", http.MethodGet, "/api/v1/projects", nil},
		{"usage", http.MethodGet, "/api/v1/usage", nil},
		{"project export", http.MethodGet, "/api/v1/projects/" + a.Tenant.ProjectID + "/export", nil},
		{"ingest keys list", http.MethodGet, envKeys, nil},
		{"ingest key create", http.MethodPost, envKeys, map[string]any{"name": "limited"}},
	} {
		t.Run(c.name+" answers 429 RATE_LIMITED with Retry-After to a key at its limit and changes nothing", func(t *testing.T) {
			key := cs.createServiceKey(t, a.Cookies[harness.RoleOwner], map[string]any{"name": "rl", "role": "admin"})
			before := harness.SnapshotWorld(t, cs.w)
			awaitWindowRoom(t)
			setRate(t, key.ID, rateLimit, 0, 0)
			res := cs.withKey(t, key.Secret, c.method, c.path, c.body)
			harness.AssertCode(t, res, 429, "RATE_LIMITED")
			harness.AssertRetryAfter(t, res, 1, 60)
			harness.Equal(t, "request_count", apikeyRow(t, key.ID).Num(t, "request_count"), float64(rateLimit))
			before.AssertUnchanged(t, cs.w)
		})
	}
}

// roleCase is a credential and the status the role table gives it.
type roleCase struct {
	name   string
	status int
}

// errorCodes maps the refusing statuses of the role tables to their error code.
var errorCodes = map[int]string{403: "FORBIDDEN", 401: "UNAUTHORIZED"}

// serviceKeyRoles is the table of the service-key endpoints (apiKey:create, apiKey:revoke): a session of a role that may
// write; every key is refused by the audience gate; an ingest key is no caller.
var serviceKeyRoles = []roleCase{
	{"cookie:owner", 200},
	{"cookie:admin", 200},
	{"cookie:member", 200},
	{"cookie:viewer", 403},
	{"service-key:admin", 403},
	{"personal-token:owner", 403},
	{"ingest-key", 401},
}

// personalTokenRoles is the table of the personal-token create: any member through a session; a key is refused by the
// audience gate (403), an ingest key is no caller (401).
var personalTokenRoles = []roleCase{
	{"cookie:owner", 200},
	{"cookie:admin", 200},
	{"cookie:member", 200},
	{"cookie:viewer", 200},
	{"service-key:admin", 403},
	{"personal-token:owner", 403},
	{"ingest-key", 401},
}

// roleOf is the role named by a credential name or a role.
func roleOf(name string) harness.Role { return harness.Role(strings.TrimPrefix(name, "cookie:")) }

func (cs *credSuite) roleTables(t *testing.T) {
	for _, c := range serviceKeyRoles {
		t.Run(c.name+" creating a service key gets "+strconv.Itoa(c.status), func(t *testing.T) { cs.createServiceKeyAs(t, c) })
	}
	for _, c := range serviceKeyRoles {
		t.Run(c.name+" revoking a service key gets "+strconv.Itoa(c.status), func(t *testing.T) { cs.revokeServiceKeyAs(t, c) })
	}
	for _, c := range personalTokenRoles {
		t.Run(c.name+" creating a personal token gets "+strconv.Itoa(c.status), func(t *testing.T) { cs.createPersonalTokenAs(t, c) })
	}
}

func (cs *credSuite) createServiceKeyAs(t *testing.T, c roleCase) {
	a := cs.w.A
	before := harness.SnapshotWorld(t, cs.w)
	res := harness.API(t, cs.s, harness.CredentialNamed(t, a, c.name), http.MethodPost, serviceKeysPath, map[string]any{"name": "by-" + c.name, "role": "viewer"})
	if c.status != 200 {
		harness.AssertCode(t, res, c.status, errorCodes[c.status])
		before.AssertUnchanged(t, cs.w)
		return
	}
	key := harness.OK[createdServiceKey](t, res)
	meta := metadataOf(t, apikeyRow(t, key.ID))
	harness.Equal(t, "metadata", [2]any{meta["role"], meta["createdBy"]}, [2]any{"viewer", a.UserIDs[roleOf(c.name)]})
}

func (cs *credSuite) revokeServiceKeyAs(t *testing.T, c roleCase) {
	a := cs.w.A
	key := cs.createServiceKey(t, a.Cookies[harness.RoleOwner], map[string]any{"name": "to-revoke", "role": "viewer"})
	before := harness.SnapshotWorld(t, cs.w)
	res := harness.API(t, cs.s, harness.CredentialNamed(t, a, c.name), http.MethodPost, serviceKeysPath+"/"+key.ID+"/revoke", map[string]any{})
	if c.status != 200 {
		harness.AssertCode(t, res, c.status, errorCodes[c.status])
		harness.Equal(t, "enabled", apikeyRow(t, key.ID)["enabled"], true)
		before.AssertUnchanged(t, cs.w)
		return
	}
	harness.OK[serviceKey](t, res)
	harness.Equal(t, "enabled", apikeyRow(t, key.ID)["enabled"], false)
}

func (cs *credSuite) createPersonalTokenAs(t *testing.T, c roleCase) {
	a := cs.w.A
	before := harness.SnapshotWorld(t, cs.w)
	res := harness.API(t, cs.s, harness.CredentialNamed(t, a, c.name), http.MethodPost, personalPath, map[string]any{"name": "by-" + c.name, "expiresInDays": 5})
	if c.status != 200 {
		harness.AssertCode(t, res, c.status, errorCodes[c.status])
		before.AssertUnchanged(t, cs.w)
		return
	}
	token := harness.OK[createdPersonalToken](t, res)
	harness.Equal(t, "reference_id", apikeyRow(t, token.ID).Str(t, "reference_id"), a.UserIDs[roleOf(c.name)])
	harness.Equal(t, "organizationId", token.OrganizationID, a.Tenant.TenantID)
}

func (cs *credSuite) roleCeiling(t *testing.T) {
	for _, c := range []struct {
		name, creator, asked string
		status               int
	}{
		{"owner asks admin", "owner", "admin", 200},
		{"owner asks member", "owner", "member", 200},
		{"owner asks viewer", "owner", "viewer", 200},
		{"admin asks admin", "admin", "admin", 200},
		{"admin asks viewer", "admin", "viewer", 200},
		{"member asks member", "member", "member", 200},
		{"member asks viewer", "member", "viewer", 200},
		{"member asks admin", "member", "admin", 403},
	} {
		t.Run(c.name+" gets "+strconv.Itoa(c.status), func(t *testing.T) {
			before := harness.SnapshotWorld(t, cs.w)
			res := harness.API(t, cs.s, harness.Credential{Cookie: cs.w.A.Cookies[roleOf(c.creator)]}, http.MethodPost, serviceKeysPath,
				map[string]any{"name": c.creator + "-" + c.asked, "role": c.asked})
			if c.status != 200 {
				harness.AssertCode(t, res, 403, "FORBIDDEN")
				before.AssertUnchanged(t, cs.w)
				return
			}
			key := harness.OK[createdServiceKey](t, res)
			harness.Equal(t, "role", [2]any{key.Role, metadataOf(t, apikeyRow(t, key.ID))["role"]}, [2]any{c.asked, c.asked})
		})
	}
	t.Run("never mints a key with the role owner", func(t *testing.T) {
		before := harness.SnapshotWorld(t, cs.w)
		harness.AssertInvalid(t, harness.API(t, cs.s, cs.owner(), http.MethodPost, serviceKeysPath, map[string]any{"name": "o", "role": "owner"}), "role")
		before.AssertUnchanged(t, cs.w)
	})
}

func (cs *credSuite) expiry(t *testing.T) {
	t.Run("defaults and caps the service key expiry at the instance maximum (90 days)", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"name": "max", "role": "viewer", "expiresInDays": 90},
			{"name": "default", "role": "viewer"},
		} {
			key := harness.OK[createdServiceKey](t, harness.API(t, cs.s, cs.owner(), http.MethodPost, serviceKeysPath, body))
			assertDaysFromNow(t, apikeyRow(t, key.ID), 90)
		}
		before := harness.SnapshotWorld(t, cs.w)
		over := harness.API(t, cs.s, cs.owner(), http.MethodPost, serviceKeysPath, map[string]any{"name": "over", "role": "viewer", "expiresInDays": 91})
		harness.AssertInvalid(t, over, "expiresInDays")
		before.AssertUnchanged(t, cs.w)
	})
	t.Run("accepts a personal token of exactly 365 days", func(t *testing.T) {
		token := harness.OK[createdPersonalToken](t, harness.API(t, cs.s, cs.owner(), http.MethodPost, personalPath, map[string]any{"name": "year", "expiresInDays": 365}))
		assertDaysFromNow(t, apikeyRow(t, token.ID), 365)
	})
}

// invalidInput is a table of bad bodies and the field the 400 VALIDATION names.
type invalidInput struct {
	name  string
	body  map[string]any
	field string
}

func (cs *credSuite) invalidInput(t *testing.T) {
	viewer := func(extra map[string]any) map[string]any {
		body := map[string]any{"name": "x", "role": "viewer"}
		maps.Copy(body, extra)
		return body
	}
	cs.badBodies(t, "service key create", serviceKeysPath, []invalidInput{
		{"name missing", map[string]any{"role": "viewer"}, "name"},
		{"name empty", map[string]any{"name": "", "role": "viewer"}, "name"},
		{"name blank", map[string]any{"name": "   ", "role": "viewer"}, "name"},
		{"name above 80", map[string]any{"name": strings.Repeat("n", 81), "role": "viewer"}, "name"},
		{"role missing", map[string]any{"name": "x"}, "role"},
		{"role unknown", map[string]any{"name": "x", "role": "root"}, "role"},
		{"projectId empty", viewer(map[string]any{"projectId": ""}), "projectId"},
		{"expiresInDays zero", viewer(map[string]any{"expiresInDays": 0}), "expiresInDays"},
		{"expiresInDays negative", viewer(map[string]any{"expiresInDays": -1}), "expiresInDays"},
		{"expiresInDays fractional", viewer(map[string]any{"expiresInDays": 1.5}), "expiresInDays"},
		// A JSON body is strict, a number sent as a string is refused
		{`expiresInDays a string ("7")`, viewer(map[string]any{"expiresInDays": "7"}), "expiresInDays"},
		{"expiresInDays above the bound", viewer(map[string]any{"expiresInDays": 36_501}), "expiresInDays"},
	})
	cs.badBodies(t, "personal token create", personalPath, []invalidInput{
		{"name missing", map[string]any{"expiresInDays": 5}, "name"},
		{"name above 80", map[string]any{"name": strings.Repeat("n", 81), "expiresInDays": 5}, "name"},
		{"expiresInDays missing", map[string]any{"name": "x"}, "expiresInDays"},
		{"expiresInDays zero", map[string]any{"name": "x", "expiresInDays": 0}, "expiresInDays"},
		{"expiresInDays above 365", map[string]any{"name": "x", "expiresInDays": 366}, "expiresInDays"},
		{"expiresInDays fractional", map[string]any{"name": "x", "expiresInDays": 1.5}, "expiresInDays"},
	})
	for _, c := range []struct{ name, projectID string }{
		{"answers 404 NOT_FOUND to a service key limited to an unknown project and mints nothing", uuid.NewString()},
		{"answers 404 NOT_FOUND to a service key limited to the project of another organization", cs.w.B.Tenant.ProjectID},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := harness.SnapshotWorld(t, cs.w)
			res := harness.API(t, cs.s, cs.owner(), http.MethodPost, serviceKeysPath, viewer(map[string]any{"projectId": c.projectID}))
			harness.AssertCode(t, res, 404, "NOT_FOUND")
			before.AssertUnchanged(t, cs.w)
		})
	}
}

// badBodies posts each body to path as the owner and expects 400 VALIDATION on its field, with nothing changed.
func (cs *credSuite) badBodies(t *testing.T, what, path string, cases []invalidInput) {
	for _, c := range cases {
		t.Run(what+": "+c.name+" gets 400 VALIDATION and nothing changes", func(t *testing.T) {
			before := harness.SnapshotWorld(t, cs.w)
			harness.AssertInvalid(t, harness.API(t, cs.s, cs.owner(), http.MethodPost, path, c.body), c.field)
			before.AssertUnchanged(t, cs.w)
		})
	}
}

func (cs *credSuite) otherOrganization(t *testing.T) {
	a, b := cs.w.A, cs.w.B
	listed := map[string]bool{}
	for _, k := range cs.serviceKeys(t) {
		listed[k.ID] = true
	}
	if !listed[a.ServiceKeys[harness.RoleAdmin].ID] {
		t.Error("the list lacks a key of the organization")
	}
	for _, key := range b.ServiceKeys {
		if listed[key.ID] {
			t.Errorf("the list shows the key %s of another organization", key.ID)
		}
	}
	before := harness.SnapshotWorld(t, cs.w)
	// a key of B, a personal token (of B and of A), and an unknown id are all "not found" on the service-key revoke
	for _, id := range []string{b.ServiceKeys[harness.RoleAdmin].ID, b.PersonalToken.ID, a.PersonalToken.ID, "no-such-key"} {
		harness.AssertCode(t, harness.API(t, cs.s, cs.owner(), http.MethodPost, serviceKeysPath+"/"+id+"/revoke", map[string]any{}), 404, "NOT_FOUND")
	}
	before.AssertUnchanged(t, cs.w)
	harness.Equal(t, "enabled", apikeyRow(t, b.ServiceKeys[harness.RoleAdmin].ID)["enabled"], true)
}
