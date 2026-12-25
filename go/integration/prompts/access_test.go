//go:build integration

package prompts

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestPromptAccess(t *testing.T) {
	f := newSuite(t)
	t.Run("each role reads, creates and publishes as granted", f.roles)
	t.Run("two projects of one organization share nothing", f.projectIsolation)
	t.Run("two organizations share nothing", f.organizationIsolation)
}

// grant is what a permission level may do, written by hand from the role table.
type grant int

const (
	mayRead grant = iota + 1
	mayCreate
	mayPublish
)

// grants: viewer reads; member reads and creates; admin and owner read, create and publish.
var grants = map[string]grant{
	"cookie:viewer": mayRead, "cookie:member": mayCreate, "cookie:admin": mayPublish, "cookie:owner": mayPublish,
	"service-key:viewer": mayRead, "service-key:member": mayCreate, "service-key:admin": mayPublish,
	"personal-token:owner": mayPublish,
}

// needs is the grant each operation asks for.
var needs = map[string]grant{
	"list": mayRead, "get": mayRead, "versions": mayRead, "rollouts": mayRead,
	"create": mayCreate, "new version": mayCreate, "update": mayCreate, "publish": mayPublish,
}

func operations(tn harness.Tenant, promptID, newName string) []request {
	project := tn.ProjectID
	rollouts := rolloutsPath(project, tn.EnvironmentID, promptID)
	return []request{
		{"list", http.MethodGet, promptsPath(project), nil},
		{"get", http.MethodGet, promptPath(project, promptID), nil},
		{"versions", http.MethodGet, versionsPath(project, promptID), nil},
		{"rollouts", http.MethodGet, rollouts, nil},
		{"create", http.MethodPost, promptsPath(project), map[string]any{"name": newName, "text": "t"}},
		{"new version", http.MethodPost, versionsPath(project, promptID), map[string]any{"text": "t"}},
		{"update", http.MethodPatch, promptPath(project, promptID), map[string]any{"description": newName}},
		{"publish", http.MethodPost, rollouts, map[string]any{"variants": []variant{{1, 100}}}},
	}
}

func (f *suite) roles(t *testing.T) {
	tn := f.w.A.Tenant
	p := f.create(t, tn.ProjectID, "guarded", "one")
	f.publish(t, tn, p.ID, variant{1, 100})
	for _, c := range harness.APICredentials(f.w.A) {
		t.Run(c.Name, func(t *testing.T) {
			level, known := grants[c.Name]
			if !known {
				t.Fatalf("no expected grant for %s", c.Name)
			}
			name := strings.ReplaceAll(c.Name, ":", ".")
			for _, op := range operations(tn, p.ID, name) {
				t.Run(op.name, func(t *testing.T) {
					need, listed := needs[op.name]
					if !listed {
						t.Fatalf("no expected grant for %s", op.name)
					}
					f.attempt(t, c.Credential, op, level >= need)
				})
			}
			created := slices.ContainsFunc(promptRows(t, tn.ProjectID), func(r promptRow) bool { return r.Name == name })
			harness.Equal(t, "prompt row written", created, level >= mayCreate)
		})
	}
	t.Run("ingest key", func(t *testing.T) {
		before := harness.SnapshotWorld(t, f.w)
		for _, op := range operations(tn, p.ID, "by-ingest-key") {
			r := harness.API(t, f.s, harness.Bearer(f.w.A.IngestKey), op.method, op.path, op.body)
			harness.AssertCode(t, r, http.StatusUnauthorized, "UNAUTHORIZED")
		}
		before.AssertUnchanged(t, f.w)
	})
}

// attempt runs the operation: granted it answers 200 with a body of the contract, else 403 and nothing changes.
func (f *suite) attempt(t *testing.T, cred harness.Credential, op request, granted bool) {
	t.Helper()
	if granted {
		harness.API(t, f.s, cred, op.method, op.path, op.body).RequireStatus(t, http.StatusOK).ValidateContract(t)
		return
	}
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	harness.AssertCode(t, harness.API(t, f.s, cred, op.method, op.path, op.body), http.StatusForbidden, "FORBIDDEN")
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
}

// owned is a project with one prompt, published in its environment.
type owned struct {
	tn harness.Tenant
	p  prompt
}

func (f *suite) owned(t *testing.T, cred harness.Credential, tn harness.Tenant, versions int) owned {
	t.Helper()
	as := func(path string, body any) harness.Resp {
		return harness.API(t, f.s, cred, http.MethodPost, path, body)
	}
	p := harness.OK[prompt](t, as(promptsPath(tn.ProjectID), map[string]any{"name": "shared-name", "text": tn.ProjectID}))
	for range versions - 1 {
		harness.OK[version](t, as(versionsPath(tn.ProjectID, p.ID), map[string]any{"text": "more"}))
	}
	harness.OK[rollout](t, as(rolloutsPath(tn.ProjectID, tn.EnvironmentID, p.ID), map[string]any{"variants": []variant{{1, 100}}}))
	return owned{tn, p}
}

// crossed lists the calls of a caller of project mine that name something of project theirs.
func crossed(mine, theirs owned) []request {
	one := map[string]any{"variants": []variant{{1, 100}}}
	var out []request
	// their prompt under my project
	for _, op := range operations(mine.tn, theirs.p.ID, "unused") {
		if op.name != "list" && op.name != "create" {
			op.name = "their prompt: " + op.name
			out = append(out, op)
		}
	}
	withTheirEnv := rolloutsPath(mine.tn.ProjectID, theirs.tn.EnvironmentID, mine.p.ID)
	return append(out,
		request{name: "publish in their environment", method: http.MethodPost, path: withTheirEnv, body: one},
		request{name: "rollouts of their environment", method: http.MethodGet, path: withTheirEnv},
		request{
			name: "publish their prompt in their environment through my project", method: http.MethodPost,
			path: rolloutsPath(mine.tn.ProjectID, theirs.tn.EnvironmentID, theirs.p.ID), body: one,
		},
	)
}

// assertNotFound checks that every call answers 404 and changes nothing in either organization.
func (f *suite) assertNotFound(t *testing.T, cred harness.Credential, calls []request) {
	t.Helper()
	for _, op := range calls {
		t.Run(op.name, func(t *testing.T) {
			before := harness.SnapshotWorld(t, f.w)
			harness.AssertCode(t, harness.API(t, f.s, cred, op.method, op.path, op.body), http.StatusNotFound, "NOT_FOUND")
			before.AssertUnchanged(t, f.w)
		})
	}
}

func (f *suite) projectIsolation(t *testing.T) {
	// the first has two versions, the second one: the number 2 exists only in the other project
	first := f.owned(t, f.owner(), f.newProject(t, "iso-one"), 2)
	second := f.owned(t, f.owner(), f.newProject(t, "iso-two"), 1)
	for _, o := range []owned{first, second} {
		listed := harness.Only(t, f.list(t, o.tn.ProjectID, ""), "prompts of the project")
		harness.Equal(t, "own prompt only", listed.ID, o.p.ID)
		harness.Equal(t, "live environment", harness.Only(t, listed.Live, "live").EnvironmentID, o.tn.EnvironmentID)
	}
	f.assertNotFound(t, f.owner(), crossed(first, second))
	f.assertNotFound(t, f.owner(), crossed(second, first))
	f.assertNotFound(t, f.owner(), []request{{
		name: "a version number of another prompt", method: http.MethodPost,
		path: rolloutsPath(second.tn.ProjectID, second.tn.EnvironmentID, second.p.ID),
		body: map[string]any{"variants": []variant{{2, 100}}},
	}})
}

func (f *suite) organizationIsolation(t *testing.T) {
	foreign := f.w.B.As(harness.RoleOwner)
	mine := f.owned(t, f.owner(), f.newProject(t, "org-a"), 2)
	theirs := f.owned(t, foreign, f.w.B.Tenant, 1)
	listed := harness.OK[[]prompt](t, harness.API(t, f.s, foreign, http.MethodGet, promptsPath(theirs.tn.ProjectID), nil))
	harness.Equal(t, "prompts of the other organization", harness.Pluck(listed, func(p prompt) string { return p.ID }), []string{theirs.p.ID})
	for _, c := range []struct {
		name string
		cred harness.Credential
	}{
		{"session", foreign},
		{"service key", harness.Bearer(f.w.B.ServiceKeys[harness.RoleAdmin].Secret)},
		{"personal token", harness.Bearer(f.w.B.PersonalToken.Secret)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.assertNotFound(t, c.cred, operations(mine.tn, mine.p.ID, "intruder"))
			f.assertNotFound(t, c.cred, crossed(theirs, mine))
		})
	}
}
