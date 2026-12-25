//go:build integration

package prompts

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// refusals is a project with one prompt of two versions, the first one published.
type refusals struct {
	*suite
	tn harness.Tenant
	p  prompt
}

func TestPromptRefusalsAndStates(t *testing.T) {
	r := &refusals{suite: newSuite(t)}
	r.tn = r.newProject(t, "refusals")
	r.p = r.create(t, r.tn.ProjectID, "taken", "one")
	r.addVersion(t, r.tn.ProjectID, r.p.ID, "two")
	r.publish(t, r.tn, r.p.ID, variant{1, 100})
	t.Run("a body outside the limits is refused and writes nothing", r.invalid)
	t.Run("a name in use is refused and writes nothing", r.nameInUse)
	t.Run("an unknown project, environment, prompt or version is not found", r.unknown)
	t.Run("the limits themselves are accepted", r.limits)
	t.Run("an archived prompt is hidden, frozen and still live until restored", r.archive)
}

// refused checks that each request answers the error and leaves the organization as it was.
func (r *refusals) refused(t *testing.T, status int, code string, requests []request) {
	t.Helper()
	r.unchangedBy(t, requests, func(t *testing.T, resp harness.Resp) { harness.AssertCode(t, resp, status, code) })
}

// refusedOn is refused for a body outside the limits, with the issue on field.
func (r *refusals) refusedOn(t *testing.T, field string, requests ...request) {
	t.Helper()
	r.unchangedBy(t, requests, func(t *testing.T, resp harness.Resp) { harness.AssertInvalid(t, resp, field) })
}

func (r *refusals) unchangedBy(t *testing.T, requests []request, check func(*testing.T, harness.Resp)) {
	t.Helper()
	for _, q := range requests {
		t.Run(q.name, func(t *testing.T) {
			before := harness.SnapshotTenant(t, r.tn.TenantID)
			check(t, harness.API(t, r.s, r.owner(), q.method, q.path, q.body))
			harness.AssertUnchanged(t, r.tn.TenantID, before)
		})
	}
}

func long(n int) string { return strings.Repeat("a", n) }

func (r *refusals) invalid(t *testing.T) {
	t.Run("prompt", r.invalidPrompt)
	t.Run("version and update", r.invalidChange)
	t.Run("publication", r.invalidPublication)
}

func (r *refusals) invalidPrompt(t *testing.T) {
	create := func(name string, body map[string]any) request {
		return request{name, http.MethodPost, promptsPath(r.tn.ProjectID), body}
	}
	named := func(name, value string) request {
		return create(name, map[string]any{"name": value, "text": "t"})
	}
	with := func(name, key string, value any) request {
		body := map[string]any{"name": "fresh", "text": "t"}
		body[key] = value
		return create(name, body)
	}
	r.refusedOn(t, "name",
		create("no name", map[string]any{"text": "t"}),
		named("empty name", ""),
		named("upper case name", "Fresh"),
		named("name starting with a dash", "-fresh"),
		named("name starting with a dot", ".fresh"),
		named("name starting with an underscore", "_fresh"),
		named("name with a space", "fre sh"),
		named("name with a slash", "fre/sh"),
		named("name of 129 characters", long(129)),
	)
	r.refusedOn(t, "text",
		create("no text", map[string]any{"name": "fresh"}),
		with("empty text", "text", ""),
		with("text of 100001 characters", "text", long(100001)),
	)
	r.refusedOn(t, "description", with("description of 501 characters", "description", long(501)))
	r.refusedOn(t, "note", with("note of 501 characters", "note", long(501)))
}

func (r *refusals) invalidChange(t *testing.T) {
	newVersion := func(name string, body map[string]any) request {
		return request{name, http.MethodPost, versionsPath(r.tn.ProjectID, r.p.ID), body}
	}
	patch := func(name string, body map[string]any) request {
		return request{name, http.MethodPatch, promptPath(r.tn.ProjectID, r.p.ID), body}
	}
	r.refusedOn(t, "text",
		newVersion("version without text", map[string]any{}),
		newVersion("version with empty text", map[string]any{"text": ""}),
		newVersion("version text too long", map[string]any{"text": long(100001)}),
	)
	r.refusedOn(t, "note", newVersion("version note too long", map[string]any{"text": "t", "note": long(501)}))
	r.refusedOn(t, "description", patch("patched description too long", map[string]any{"description": long(501)}))
	r.refusedOn(t, "archived", patch("archived that is not a boolean", map[string]any{"archived": "yes"}))
}

func (r *refusals) invalidPublication(t *testing.T) {
	path := rolloutsPath(r.tn.ProjectID, r.tn.EnvironmentID, r.p.ID)
	publish := func(name string, variants any) request {
		return request{name, http.MethodPost, path, map[string]any{"variants": variants}}
	}
	eleven := make([]variant, 11)
	for i := range eleven {
		eleven[i] = variant{i + 1, 9}
	}
	eleven[10].Weight = 10
	r.refusedOn(t, "variants",
		request{"publication without variants", http.MethodPost, path, map[string]any{}},
		publish("no variant", []variant{}),
		publish("eleven variants", eleven),
		publish("a repeated version", []variant{{1, 50}, {1, 50}}),
		publish("weights that sum 99", []variant{{1, 50}, {2, 49}}),
		publish("weights that sum 101", []variant{{1, 50}, {2, 51}}),
		publish("one weight below 100", []variant{{1, 99}}),
	)
	r.refusedOn(t, "weight",
		publish("a weight of 0", []variant{{1, 100}, {2, 0}}),
		publish("a weight of 101", []variant{{1, 101}}),
		publish("a negative weight", []variant{{1, 150}, {2, -50}}),
		publish("a fractional weight", []map[string]any{{"version": 1, "weight": 50.5}, {"version": 2, "weight": 49.5}}),
	)
	r.refusedOn(t, "version", publish("version 0", []variant{{0, 100}}))
}

func (r *refusals) nameInUse(t *testing.T) {
	r.refused(t, http.StatusConflict, "CONFLICT", []request{
		{"create with the name of a prompt", http.MethodPost, promptsPath(r.tn.ProjectID), map[string]any{"name": "taken", "text": "t"}},
	})
}

func (r *refusals) unknown(t *testing.T) {
	project, env, id := r.tn.ProjectID, r.tn.EnvironmentID, r.p.ID
	none := uuid.NewString()
	one := map[string]any{"variants": []variant{{1, 100}}}
	text := map[string]any{"text": "t"}
	r.refused(t, http.StatusNotFound, "NOT_FOUND", []request{
		{"list of an unknown project", http.MethodGet, promptsPath(none), nil},
		{"create in an unknown project", http.MethodPost, promptsPath(none), map[string]any{"name": "fresh", "text": "t"}},
		{"get", http.MethodGet, promptPath(project, none), nil},
		{"update", http.MethodPatch, promptPath(project, none), map[string]any{"description": "d"}},
		{"versions", http.MethodGet, versionsPath(project, none), nil},
		{"new version", http.MethodPost, versionsPath(project, none), text},
		{"publish of an unknown prompt", http.MethodPost, rolloutsPath(project, env, none), one},
		{"rollouts of an unknown prompt", http.MethodGet, rolloutsPath(project, env, none), nil},
		{"publish in an unknown environment", http.MethodPost, rolloutsPath(project, none, id), one},
		{"rollouts of an unknown environment", http.MethodGet, rolloutsPath(project, none, id), nil},
		{"publish of an unknown version", http.MethodPost, rolloutsPath(project, env, id), map[string]any{"variants": []variant{{3, 100}}}},
		{
			"publish of a known and an unknown version", http.MethodPost, rolloutsPath(project, env, id),
			map[string]any{"variants": []variant{{1, 50}, {3, 50}}},
		},
	})
}

func (r *refusals) limits(t *testing.T) {
	tn := r.newProject(t, "limits")
	wide := func(n int) string { return strings.Repeat("é", n) }
	for _, name := range []string{"a", "0.b_c-d", strings.Repeat("n", 128)} {
		harness.Equal(t, "name", r.create(t, tn.ProjectID, name, "t").Name, name)
	}
	p := send[prompt](t, r.suite, http.MethodPost, promptsPath(tn.ProjectID),
		map[string]any{"name": "big", "text": wide(100000), "description": wide(500), "note": wide(500)})
	harness.Equal(t, "description", p.Description, wide(500))
	row := harness.Only(t, versionRows(t, p.ID), "versions")
	harness.Equal(t, "stored text and note", [2]string{row.Text, harness.Deref(t, row.Note, "note")}, [2]string{wide(100000), wide(500)})
	read := harness.Only(t, r.versions(t, tn.ProjectID, p.ID), "versions")
	harness.Equal(t, "read text and note", [2]string{read.Text, read.Note}, [2]string{wide(100000), wide(500)})
	harness.Equal(t, "variables of a text without any", len(read.Variables), 0)
	ten := []variant{{1, 91}}
	for n := 2; n <= 10; n++ {
		r.addVersion(t, tn.ProjectID, p.ID, "t")
		ten = append(ten, variant{n, 1})
	}
	got := r.publish(t, tn, p.ID, ten...)
	harness.Equal(t, "ten variants", got.Variants, ten)
	harness.Equal(t, "variant rows", variantRows(t, got.ID), ten)
}

func (r *refusals) archive(t *testing.T) {
	project := r.tn.ProjectID
	before := r.get(t, project, r.p.ID)
	history := r.rollouts(t, r.tn, r.p.ID)
	versions := r.versions(t, project, r.p.ID)

	archived := r.patch(t, project, r.p.ID, map[string]any{"archived": true})
	at := harness.Deref(t, archived.ArchivedAt, "archivedAt")
	harness.AssertTimeText(t, "archivedAt", at, harness.Deref(t, promptRowOf(t, project, r.p.ID).ArchivedAt, "archived_at"))
	want := before
	want.ArchivedAt = archived.ArchivedAt
	harness.Equal(t, "nothing else changes", archived, want)
	harness.Equal(t, "default list", len(r.list(t, project, "")), 0)
	harness.Equal(t, "list without archived", len(r.list(t, project, "?includeArchived=false")), 0)
	harness.Equal(t, "full list", r.list(t, project, "?includeArchived=true"), []prompt{archived})
	harness.Equal(t, "get", r.get(t, project, r.p.ID), archived)
	harness.Equal(t, "rollouts are still there", r.rollouts(t, r.tn, r.p.ID), history)
	harness.Equal(t, "versions are still there", r.versions(t, project, r.p.ID), versions)

	r.refused(t, http.StatusConflict, "CONFLICT", []request{
		{"new version", http.MethodPost, versionsPath(project, r.p.ID), map[string]any{"text": "three"}},
		{"publication", http.MethodPost, rolloutsPath(project, r.tn.EnvironmentID, r.p.ID), map[string]any{"variants": []variant{{2, 100}}}},
		{"the name is still in use", http.MethodPost, promptsPath(project), map[string]any{"name": "taken", "text": "t"}},
	})

	restored := r.patch(t, project, r.p.ID, map[string]any{"archived": false})
	harness.Equal(t, "restored", restored, before)
	harness.Equal(t, "row archived_at", promptRowOf(t, project, r.p.ID).ArchivedAt, nil)
	harness.Equal(t, "listed again", r.list(t, project, ""), []prompt{before})
	described := r.patch(t, project, r.p.ID, map[string]any{"description": "new words"})
	want = before
	want.Description = "new words"
	harness.Equal(t, "described", described, want)
	harness.Equal(t, "row description", harness.Deref(t, promptRowOf(t, project, r.p.ID).Description, "description"), "new words")
	harness.Equal(t, "read back", r.get(t, project, r.p.ID), described)
	harness.Equal(t, "version after the restore", r.addVersion(t, project, r.p.ID, "three").Version, 3)
	r.publish(t, r.tn, r.p.ID, variant{3, 100})
}
