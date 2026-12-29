//go:build integration

package prompts

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestPromptDetails(t *testing.T) {
	f := newSuite(t)
	t.Run("the author is the user id, or the service key", f.authors)
	t.Run("a description and a note that were not given are empty", f.emptyTexts)
	t.Run("prompts come by name, variants by version, live by environment age", f.orders)
	t.Run("an archived prompt keeps its first date and takes a description", f.archivedChanges)
}

// authorCase is a credential that creates, with the author every answer must name.
type authorCase struct {
	credential, name, author string
	publishes                bool
}

func (f *suite) authors(t *testing.T) {
	a := f.w.A
	owner, member := a.UserIDs[harness.RoleOwner], a.UserIDs[harness.RoleMember]
	for _, c := range []authorCase{
		{"cookie:owner", "by-owner", owner, true},
		{"cookie:member", "by-member", member, false},
		{"personal-token:owner", "by-token", owner, true},
		{"service-key:admin", "by-admin-key", "service:" + a.ServiceKeys[harness.RoleAdmin].ID, true},
		{"service-key:member", "by-member-key", "service:" + a.ServiceKeys[harness.RoleMember].ID, false},
	} {
		t.Run(c.credential, func(t *testing.T) { f.author(t, c) })
	}
}

func (f *suite) author(t *testing.T, c authorCase) {
	t.Helper()
	tn := f.w.A.Tenant
	cred := harness.CredentialNamed(t, f.w.A, c.credential)
	post := func(path string, body any) harness.Resp {
		return harness.API(t, f.s, cred, http.MethodPost, path, body)
	}
	p := harness.OK[prompt](t, post(promptsPath(tn.ProjectID), map[string]any{"name": c.name, "text": "one"}))
	second := harness.OK[version](t, post(versionsPath(tn.ProjectID, p.ID), map[string]any{"text": "two"}))
	want := []string{c.author, c.author}
	harness.Equal(t, "createdBy of the new version", second.CreatedBy, c.author)
	read := f.versions(t, tn.ProjectID, p.ID)
	harness.Equal(t, "createdBy read back", harness.Pluck(read, func(v version) string { return v.CreatedBy }), want)
	harness.Equal(t, "created_by of the version rows", harness.Pluck(versionRows(t, p.ID), func(r versionRow) string {
		return harness.Deref(t, r.CreatedBy, "created_by")
	}), want)
	if !c.publishes {
		return
	}
	path := rolloutsPath(tn.ProjectID, tn.EnvironmentID, p.ID)
	made := harness.OK[rollout](t, post(path, map[string]any{"variants": []variant{{1, 100}}}))
	harness.Equal(t, "createdBy of the publication", made.CreatedBy, c.author)
	harness.Equal(t, "listed publication", harness.Only(t, f.rollouts(t, tn, p.ID), "rollouts"), made)
	row := harness.Only(t, rolloutRows(t, p.ID, tn.EnvironmentID), "publication rows")
	harness.Equal(t, "created_by row", harness.Deref(t, row.CreatedBy, "created_by"), c.author)
}

func (f *suite) emptyTexts(t *testing.T) {
	tn := f.newProject(t, "empty-texts")
	p := f.create(t, tn.ProjectID, "bare", "one")
	harness.Equal(t, "description", p.Description, "")
	harness.Equal(t, "description read back", f.get(t, tn.ProjectID, p.ID).Description, "")
	second := f.addVersion(t, tn.ProjectID, p.ID, "two")
	harness.Equal(t, "note of the new version", second.Note, "")
	read := f.versions(t, tn.ProjectID, p.ID)
	harness.Equal(t, "notes read back", harness.Pluck(read, func(v version) string { return v.Note }), []string{"", ""})
}

func (f *suite) orders(t *testing.T) {
	first := f.newProject(t, "orders")
	// created in an order that is neither that of their names nor that of the publications below
	second := harness.SeedEnvironment(t, first, "zz-orders")
	third := harness.SeedEnvironment(t, first, "aa-orders")
	ids := map[string]string{}
	for _, name := range []string{"charlie", "alpha", "delta", "bravo"} {
		ids[name] = f.create(t, first.ProjectID, name, "one").ID
	}
	id := ids["alpha"]
	f.addVersion(t, first.ProjectID, id, "two")
	f.addVersion(t, first.ProjectID, id, "three")
	want := []variant{{1, 20}, {2, 30}, {3, 50}}
	for _, env := range []harness.Tenant{third, first, second} {
		made := f.publish(t, env, id, variant{3, 50}, variant{1, 20}, variant{2, 30})
		harness.Equal(t, "variants of the answer", made.Variants, want)
		harness.Equal(t, "variants of the history", harness.Only(t, f.rollouts(t, env, id), "rollouts").Variants, want)
	}
	listed := f.list(t, first.ProjectID, "")
	harness.Equal(t, "prompts by name", harness.Pluck(listed, func(p prompt) string { return p.Name }),
		[]string{"alpha", "bravo", "charlie", "delta"})
	oldest := []string{first.EnvironmentID, second.EnvironmentID, third.EnvironmentID}
	assertLive(t, f.get(t, first.ProjectID, id), oldest, want)
	assertLive(t, harness.First(t, listed, "prompts"), oldest, want)
}

// assertLive checks the environments of live, in order, and the variants of each.
func assertLive(t *testing.T, p prompt, environments []string, variants []variant) {
	t.Helper()
	harness.Equal(t, "live by environment creation",
		harness.Pluck(p.Live, func(l live) string { return l.EnvironmentID }), environments)
	for _, l := range p.Live {
		harness.Equal(t, "variants of live", l.Variants, variants)
	}
}

func (f *suite) archivedChanges(t *testing.T) {
	tn := f.newProject(t, "archived-changes")
	p := f.create(t, tn.ProjectID, "twice", "one")
	archived := f.patch(t, tn.ProjectID, p.ID, map[string]any{"archived": true})
	stored := promptRowOf(t, tn.ProjectID, p.ID).ArchivedAt
	harness.Deref(t, stored, "archived_at")

	again := f.patch(t, tn.ProjectID, p.ID, map[string]any{"archived": true})
	harness.Equal(t, "archived again", again, archived)
	harness.AssertSameNullableTime(t, "first archive date", promptRowOf(t, tn.ProjectID, p.ID).ArchivedAt, stored)

	described := f.patch(t, tn.ProjectID, p.ID, map[string]any{"description": "still editable"})
	want := archived
	want.Description = "still editable"
	harness.Equal(t, "described while archived", described, want)
	harness.Equal(t, "read back", f.get(t, tn.ProjectID, p.ID), want)
	row := promptRowOf(t, tn.ProjectID, p.ID)
	harness.Equal(t, "row description", harness.Deref(t, row.Description, "description"), "still editable")
	harness.AssertSameNullableTime(t, "archive date", row.ArchivedAt, stored)
}
