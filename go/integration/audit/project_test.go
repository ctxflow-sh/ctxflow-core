//go:build integration

package audit

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// projectSuite is organization A of a world, licensed by an instance cert, and its owner, who reads each row back.
type projectSuite struct {
	call
	w     *harness.World
	owner actor
}

func newProjectSuite(t *testing.T) *projectSuite {
	t.Helper()
	l := newLicensing(t)
	l.instanceCert(t, featureRecord, featureLog)
	w := harness.SeedWorld(t, l.s)
	return &projectSuite{
		s: l.s, tenant: w.A.Tenant.TenantID, cred: w.A.As(harness.RoleOwner), reader: w.A.As(harness.RoleOwner),
		w:     w,
		owner: userActor(t, w.A.UserIDs[harness.RoleOwner]),
	}
}

func TestProjectActions(t *testing.T) {
	f := newProjectSuite(t)
	t.Run("AC-1: project.created, renamed, settings_updated, deleted, restored, purge_requested", f.projects)
	t.Run("AC-1: environment.created, renamed, settings_updated, deleted, restored, purge_requested", f.environments)
	t.Run("AC-1: api_key.created, rotated, revoked", f.apiKeys)
	t.Run("AC-1: service_key and personal_token created and revoked", f.credentials)
	t.Run("AC-7: a service key is the actor of kind service_key, with its id and name", f.serviceKeyActor)
}

func (f *projectSuite) projects(t *testing.T) {
	r, e := f.record(t, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "audited"})
	id := harness.IDOf(t, r)
	path := harness.ProjectsPath + "/" + id
	w := func(action string, diffs ...diff) want {
		return want{action: action, actor: f.owner, project: id, targets: []string{id}, labels: []string{"audited two"}, diffs: diffs}
	}
	created := w("project.created")
	created.labels = []string{"audited"}
	check(t, f.tenant, e, created)
	harness.Equal(t, "created read back", namedIn(t, f.call, harness.ProjectsPath, id), "audited")

	_, e = f.record(t, http.MethodPatch, path, map[string]any{"name": "audited two"})
	renamed := w("project.renamed", diff{"audited", "audited two"})
	renamed.labels = []string{"audited", "audited two"}
	check(t, f.tenant, e, renamed)
	harness.Equal(t, "renamed read back", namedIn(t, f.call, harness.ProjectsPath, id), "audited two")

	stored := func() bool {
		return harness.OK[harness.Project](t, harness.Get(t, f.s, f.cred, path)).StoreText
	}
	was := stored()
	_, e = f.record(t, http.MethodPatch, path+"/settings", map[string]any{"storeText": !was})
	check(t, f.tenant, e, w("project.settings_updated", diff{was, !was}))
	harness.Equal(t, "setting read back", stored(), !was)

	_, e = f.record(t, http.MethodDelete, path, nil)
	check(t, f.tenant, e, w("project.deleted"))
	assertAbsent(t, f.call, harness.ProjectsPath, id)

	_, e = f.record(t, http.MethodPost, path+"/restore", nil)
	check(t, f.tenant, e, w("project.restored"))
	harness.Equal(t, "restored read back", namedIn(t, f.call, harness.ProjectsPath, id), "audited two")

	f.record(t, http.MethodDelete, path, nil)
	_, e = f.record(t, http.MethodPost, path+"/purge", nil)
	check(t, f.tenant, e, w("project.purge_requested"))
	harness.WaitPurgeIdle(t, f.s)
	assertAbsent(t, f.call, harness.ProjectsPath, id)
}

func (f *projectSuite) environments(t *testing.T) {
	project := f.w.A.Tenant.ProjectID
	base := harness.ProjectsPath + "/" + project + "/environments"
	r, e := f.record(t, http.MethodPost, base, map[string]any{"name": "staging"})
	id := harness.IDOf(t, r)
	path := base + "/" + id
	w := func(action string, diffs ...diff) want {
		return want{
			action: action, actor: f.owner, project: project, env: id, targets: []string{id}, labels: []string{"qa"},
			diffs: diffs,
		}
	}
	created := w("environment.created")
	created.labels = []string{"staging"}
	check(t, f.tenant, e, created)
	harness.Equal(t, "created read back", namedIn(t, f.call, base, id), "staging")

	_, e = f.record(t, http.MethodPatch, path, map[string]any{"name": "qa"})
	renamed := w("environment.renamed", diff{"staging", "qa"})
	renamed.labels = []string{"staging", "qa"}
	check(t, f.tenant, e, renamed)
	harness.Equal(t, "renamed read back", namedIn(t, f.call, base, id), "qa")

	_, e = f.record(t, http.MethodPatch, path+"/settings", map[string]any{"ledgerRetentionDays": 30})
	check(t, f.tenant, e, w("environment.settings_updated"))
	settings := harness.OK[struct {
		LedgerRetentionDays *int `json:"ledgerRetentionDays"`
	}](t, harness.Get(t, f.s, f.cred, path+"/settings"))
	harness.Equal(t, "setting read back", harness.Deref(t, settings.LedgerRetentionDays, "ledgerRetentionDays"), 30)

	_, e = f.record(t, http.MethodDelete, path, nil)
	check(t, f.tenant, e, w("environment.deleted"))
	assertAbsent(t, f.call, base, id)

	_, e = f.record(t, http.MethodPost, path+"/restore", nil)
	check(t, f.tenant, e, w("environment.restored"))
	harness.Equal(t, "restored read back", namedIn(t, f.call, base, id), "qa")

	f.record(t, http.MethodDelete, path, nil)
	_, e = f.record(t, http.MethodPost, path+"/purge", nil)
	check(t, f.tenant, e, w("environment.purge_requested"))
	harness.WaitPurgeIdle(t, f.s)
	assertAbsent(t, f.call, base, id)
}

// key is what a read back compares of a key.
type key struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	RevokedAt *string `json:"revokedAt"`
}

func keyIn(t *testing.T, c call, path, id string) key {
	t.Helper()
	return listed(t, c, path, id, func(k key) string { return k.ID })
}

func (f *projectSuite) apiKeys(t *testing.T) {
	a := f.w.A.Tenant
	base := harness.ProjectsPath + "/" + a.ProjectID + "/environments/" + a.EnvironmentID + "/api-keys"
	w := func(action, label string, targets ...string) want {
		return want{
			action: action, actor: f.owner, project: a.ProjectID, env: a.EnvironmentID, targets: targets,
			labels: []string{label},
		}
	}
	r, e := f.record(t, http.MethodPost, base, map[string]any{"name": "audited key"})
	first := harness.IDOf(t, r)
	created := w("api_key.created", "audited key", first)
	created.secrets = []string{"secret"}
	check(t, f.tenant, e, created)
	harness.Equal(t, "created read back", keyIn(t, f.call, base, first).Name, "audited key")

	r, e = f.record(t, http.MethodPost, base+"/"+first+"/rotate", map[string]any{"name": "rotated key"})
	second := harness.IDOf(t, r)
	rotated := w("api_key.rotated", "audited key", first, second)
	rotated.labels = append(rotated.labels, "rotated key")
	check(t, f.tenant, e, rotated)
	harness.Equal(t, "rotated read back", keyIn(t, f.call, base, second).Name, "rotated key")

	_, e = f.record(t, http.MethodPost, base+"/"+second+"/revoke", nil)
	check(t, f.tenant, e, w("api_key.revoked", "rotated key", second))
	if keyIn(t, f.call, base, second).RevokedAt == nil {
		t.Error("the revoked key reads as active")
	}
}

func (f *projectSuite) credentials(t *testing.T) {
	for _, c := range []struct {
		target, path, name string
		body               map[string]any
	}{
		{"service_key", orgAPI + "/service-keys", "ci", map[string]any{"name": "ci", "role": "member"}},
		{"personal_token", api + "/account/personal-tokens", "laptop", map[string]any{"name": "laptop", "expiresInDays": 30}},
	} {
		t.Run(c.target, func(t *testing.T) {
			r, e := f.record(t, http.MethodPost, c.path, c.body)
			id := harness.IDOf(t, r)
			check(t, f.tenant, e, want{
				action: c.target + ".created", actor: f.owner, targets: []string{id}, labels: []string{c.name},
				secrets: []string{"secret"},
			})
			listed(t, f.call, c.path, id, func(k key) string { return k.ID })
			_, e = f.record(t, http.MethodPost, c.path+"/"+id+"/revoke", nil)
			check(t, f.tenant, e, want{
				action: c.target + ".revoked", actor: f.owner, targets: []string{id}, labels: []string{c.name},
			})
			for _, k := range harness.OK[[]key](t, harness.Get(t, f.s, f.cred, c.path)) {
				if k.ID == id && k.RevokedAt == nil {
					t.Error("the revoked credential reads as active")
				}
			}
		})
	}
}

func (f *projectSuite) serviceKeyActor(t *testing.T) {
	admin := f.w.A.ServiceKeys[harness.RoleAdmin]
	machine := f.call
	machine.cred = harness.Bearer(admin.Secret)
	r, e := machine.record(t, http.MethodPost, harness.ProjectsPath, map[string]any{"name": "by machine"})
	id := harness.IDOf(t, r)
	check(t, f.tenant, e, want{
		action: "project.created", actor: actor{"service_key", admin.ID, "world-admin"}, project: id, targets: []string{id},
		labels: []string{"by machine"},
	})
	harness.Equal(t, "read back", namedIn(t, f.call, harness.ProjectsPath, id), "by machine")
}
