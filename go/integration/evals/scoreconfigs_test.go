//go:build integration

package evals

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// field is a score field as the API returns it.
type field struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ValueType   string  `json:"valueType"`
	AppliesTo   string  `json:"appliesTo"`
	Description string  `json:"description"`
	Position    int     `json:"position"`
	Annotatable bool    `json:"annotatable"`
	CreatedAt   string  `json:"createdAt"`
	ArchivedAt  *string `json:"archivedAt"`
}

// fieldRow is a row of the score_config table.
type fieldRow struct {
	ID          string     `db:"id"`
	TenantID    string     `db:"tenant_id"`
	ProjectID   string     `db:"project_id"`
	Name        string     `db:"name"`
	ValueType   string     `db:"value_type"`
	AppliesTo   string     `db:"applies_to"`
	Description string     `db:"description"`
	Position    int        `db:"position"`
	Annotatable bool       `db:"annotatable"`
	CreatedBy   *string    `db:"created_by"`
	ArchivedAt  *time.Time `db:"archived_at"`
}

// defaultFields are the fields every project has, in their order: name, value type, what it applies to, description.
var defaultFields = [][4]string{
	{"rating", "like", "answer", "Was the answer good?"},
	{"correctness", "number", "answer", "Is the answer true?"},
	{"groundedness", "number", "answer", "Does the context support the answer?"},
	{"notes", "text", "answer", "Anything the team should know"},
	{"resolved", "like", "conversation", "Did the conversation solve what the user asked for?"},
}

// maxFields is the default of the limit score_fields.max.
const maxFields = 50

type suite struct {
	s *harness.Server
	w *harness.World
}

func TestScoreConfigs(t *testing.T) {
	s := harness.StartServer(t)
	f := &suite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("a new project has the five default fields", f.defaults)
	t.Run("a field is added, described, reordered, archived and restored", f.lifecycle)
	t.Run("no request changes the value type", f.valueType)
	t.Run("member and viewer list and get 403 on every configuration", f.refusedRoles)
	t.Run("owner and admin configure", f.configuringRoles)
	t.Run("concurrent creates of one name leave one row", f.concurrentCreates)
	t.Run("another organization or project sees and changes nothing", f.isolation)
	t.Run("the 51st active field is refused", f.limit)
}

func configs(projectID string) string {
	return harness.ProjectsPath + "/" + projectID + "/score-configs"
}

func (f *suite) owner() harness.Credential { return f.w.A.As(harness.RoleOwner) }

// newProject creates a project of organization A through the API, one per case so that no case sees another's fields.
func (f *suite) newProject(t *testing.T, name string) string {
	t.Helper()
	return harness.CreateProject(t, f.s, f.owner(), name).ID
}

// list reads the fields of the project as the owner; suffix is the query.
func (f *suite) list(t *testing.T, projectID, suffix string) []field {
	t.Helper()
	return harness.OK[[]field](t, harness.API(t, f.s, f.owner(), http.MethodGet, configs(projectID)+suffix, nil))
}

func (f *suite) create(t *testing.T, cred harness.Credential, projectID string, body map[string]any) field {
	t.Helper()
	return harness.OK[field](t, harness.API(t, f.s, cred, http.MethodPost, configs(projectID), body))
}

func (f *suite) patch(t *testing.T, projectID, id string, body map[string]any) field {
	t.Helper()
	return harness.OK[field](t, harness.API(t, f.s, f.owner(), http.MethodPatch, configs(projectID)+"/"+id, body))
}

// act archives or restores a field.
func (f *suite) act(t *testing.T, cred harness.Credential, projectID, id, action string) field {
	t.Helper()
	return harness.OK[field](t, harness.API(t, f.s, cred, http.MethodPost, configs(projectID)+"/"+id+"/"+action, nil))
}

func rows(t *testing.T, projectID string) []fieldRow {
	t.Helper()
	return harness.Rows[fieldRow](t, `select id, tenant_id, project_id, name, value_type, applies_to, description, position, annotatable,
		created_by, archived_at from score_config where project_id = $1 order by position, name`, projectID)
}

func row(t *testing.T, projectID, id string) fieldRow {
	t.Helper()
	return harness.Find(t, rows(t, projectID), "row "+id, func(r fieldRow) bool { return r.ID == id })
}

// assertStored checks that the row of the field holds what the API returned.
func (f *suite) assertStored(t *testing.T, projectID string, want field) {
	t.Helper()
	r := row(t, projectID, want.ID)
	harness.Equal(t, "row tenant", r.TenantID, f.w.A.Tenant.TenantID)
	harness.Equal(t, "row values", [3]string{r.Name, r.ValueType, r.Description}, [3]string{want.Name, want.ValueType, want.Description})
	harness.Equal(t, "row applies_to", r.AppliesTo, want.AppliesTo)
	harness.Equal(t, "row position", r.Position, want.Position)
	harness.Equal(t, "row annotatable", r.Annotatable, want.Annotatable)
	harness.Equal(t, "row archived", r.ArchivedAt != nil, want.ArchivedAt != nil)
}

func nameOf(f field) string { return f.Name }

func byName(t *testing.T, fields []field, name string) field {
	t.Helper()
	return harness.Only(t, harness.Select(fields, func(f field) bool { return f.Name == name }), "field "+name)
}

func defaultNames() []string {
	return harness.Pluck(defaultFields, func(d [4]string) string { return d[0] })
}

// AC1
func (f *suite) defaults(t *testing.T) {
	p := f.newProject(t, "Defaults")
	listed := f.list(t, p, "")
	harness.Equal(t, "default fields", harness.Pluck(listed, func(x field) [4]string {
		return [4]string{x.Name, x.ValueType, x.AppliesTo, x.Description}
	}), defaultFields)
	harness.Equal(t, "rows", len(rows(t, p)), len(defaultFields))
	for _, x := range listed {
		f.assertStored(t, p, x)
		harness.Equal(t, "created_by of the default field "+x.Name, row(t, p, x.ID).CreatedBy, nil)
		harness.Equal(t, "archivedAt", x.ArchivedAt, nil)
	}
}

// AC2
func (f *suite) lifecycle(t *testing.T) {
	p := f.newProject(t, "Lifecycle")
	added := f.addField(t, p)
	f.describeField(t, p, added)
	f.reorder(t, p)
	f.archiveAndRestore(t, p, added.ID)
	f.addConversationField(t, p)
}

// addConversationField adds a field of a whole conversation; without appliesTo a field is of an answer.
func (f *suite) addConversationField(t *testing.T, p string) {
	t.Helper()
	added := f.create(t, f.owner(), p, map[string]any{"name": "handover", "valueType": "like", "appliesTo": "conversation"})
	harness.Equal(t, "appliesTo", added.AppliesTo, "conversation")
	f.assertStored(t, p, added)
	harness.Equal(t, "read back", byName(t, f.list(t, p, ""), "handover"), added)
}

func (f *suite) addField(t *testing.T, p string) field {
	t.Helper()
	added := f.create(t, f.owner(), p, map[string]any{"name": "tone", "valueType": "number", "description": "Is the tone right?", "annotatable": true})
	harness.Equal(t, "created", [3]string{added.Name, added.ValueType, added.Description}, [3]string{"tone", "number", "Is the tone right?"})
	harness.Equal(t, "created annotatable", added.Annotatable, true)
	harness.Equal(t, "created appliesTo", added.AppliesTo, "answer")
	harness.Equal(t, "created archivedAt", added.ArchivedAt, nil)
	f.assertStored(t, p, added)
	if row(t, p, added.ID).CreatedBy == nil {
		t.Error("created_by of an added field is null, as of a default field")
	}
	harness.Equal(t, "read back", byName(t, f.list(t, p, ""), "tone"), added)
	return added
}

func (f *suite) describeField(t *testing.T, p string, added field) {
	t.Helper()
	got := f.patch(t, p, added.ID, map[string]any{"description": "Is it polite?", "annotatable": false})
	want := added
	want.Description, want.Annotatable = "Is it polite?", false
	harness.Equal(t, "described", got, want)
	f.assertStored(t, p, got)
	harness.Equal(t, "read back", byName(t, f.list(t, p, ""), "tone"), got)
}

// reorder gives every field the position of the reverse order.
func (f *suite) reorder(t *testing.T, p string) {
	t.Helper()
	order := []string{"tone", "resolved", "notes", "groundedness", "correctness", "rating"}
	before := f.list(t, p, "")
	for i, name := range order {
		got := f.patch(t, p, byName(t, before, name).ID, map[string]any{"position": i + 1})
		harness.Equal(t, "position of "+name, got.Position, i+1)
		f.assertStored(t, p, got)
	}
	harness.Equal(t, "order after the moves", harness.Pluck(f.list(t, p, ""), nameOf), order)
}

func (f *suite) archiveAndRestore(t *testing.T, p, id string) {
	t.Helper()
	before := harness.Find(t, f.list(t, p, ""), "the field", func(x field) bool { return x.ID == id })

	archived := f.act(t, f.owner(), p, id, "archive")
	if archived.ArchivedAt == nil {
		t.Fatalf("archived field without archivedAt: %+v", archived)
	}
	f.assertStored(t, p, archived)
	harness.AssertLacks(t, "default list", harness.Pluck(f.list(t, p, ""), nameOf), before.Name)
	harness.AssertLacks(t, "list with includeArchived=false", harness.Pluck(f.list(t, p, "?includeArchived=false"), nameOf), before.Name)
	all := f.list(t, p, "?includeArchived=true")
	harness.Equal(t, "archived field in the full list", byName(t, all, before.Name), archived)
	harness.Equal(t, "full list size", len(all), len(defaultFields)+1)

	f.assertNameTaken(t, p, before.Name)

	restored := f.act(t, f.owner(), p, id, "restore")
	harness.Equal(t, "restored", restored, before)
	f.assertStored(t, p, restored)
	harness.Equal(t, "read back", byName(t, f.list(t, p, ""), before.Name), restored)
}

// assertNameTaken checks that a create of the name is a CONFLICT that writes nothing.
func (f *suite) assertNameTaken(t *testing.T, p, name string) {
	t.Helper()
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	for _, valueType := range []string{"number", "text"} {
		r := harness.API(t, f.s, f.owner(), http.MethodPost, configs(p), map[string]any{"name": name, "valueType": valueType})
		harness.AssertCode(t, r, http.StatusConflict, "CONFLICT")
	}
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
}

// AC3: whatever the answer to a request that names a value type or what a field applies to, both stay as stored.
func (f *suite) valueType(t *testing.T) {
	p := f.newProject(t, "Value type")
	rating := byName(t, f.list(t, p, ""), "rating")
	route := configs(p) + "/" + rating.ID
	other := map[string]any{"valueType": "text"}
	for _, c := range []struct {
		name, method, route string
		body                map[string]any
	}{
		{"patch of the type alone", http.MethodPatch, route, other},
		{"patch of the type and the description", http.MethodPatch, route, map[string]any{"valueType": "number", "description": "Changed"}},
		{"patch of what it applies to", http.MethodPatch, route, map[string]any{"appliesTo": "conversation"}},
		{"create of the same name", http.MethodPost, configs(p), map[string]any{"name": "rating", "valueType": "text"}},
		{"archive with a type", http.MethodPost, route + "/archive", other},
		{"restore with a type", http.MethodPost, route + "/restore", other},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := harness.API(t, f.s, f.owner(), c.method, c.route, c.body)
			if r.Status >= http.StatusInternalServerError {
				t.Errorf("status %d: %s", r.Status, r.Body)
			}
			harness.Equal(t, "row value_type", row(t, p, rating.ID).ValueType, "like")
			harness.Equal(t, "row applies_to", row(t, p, rating.ID).AppliesTo, "answer")
			harness.Equal(t, "listed value type", byName(t, f.list(t, p, "?includeArchived=true"), "rating").ValueType, "like")
		})
	}
}

// operation is one configuration call on a project and one of its fields.
type operation struct {
	name, method, route string
	body                any
}

func operations(projectID, fieldID string) []operation {
	one := configs(projectID) + "/" + fieldID
	return []operation{
		{"create", http.MethodPost, configs(projectID), map[string]any{"name": "denied", "valueType": "like"}},
		{"update", http.MethodPatch, one, map[string]any{"description": "Denied", "position": 9, "annotatable": false}},
		{"archive", http.MethodPost, one + "/archive", nil},
		{"restore", http.MethodPost, one + "/restore", nil},
	}
}

// refused checks that every operation of cred on the field answers the error and changes nothing in either organization.
func (f *suite) refused(t *testing.T, cred harness.Credential, projectID, fieldID string, status int, code string) {
	t.Helper()
	before := harness.SnapshotWorld(t, f.w)
	for _, op := range operations(projectID, fieldID) {
		t.Run(op.name, func(t *testing.T) {
			harness.AssertCode(t, harness.API(t, f.s, cred, op.method, op.route, op.body), status, code)
		})
	}
	before.AssertUnchanged(t, f.w)
}

// AC4
func (f *suite) refusedRoles(t *testing.T) {
	p := f.newProject(t, "Refused roles")
	fields := f.list(t, p, "")
	// one active and one archived field, so that archive and restore both have a field they would change
	archived := f.act(t, f.owner(), p, byName(t, fields, "notes").ID, "archive")
	active := byName(t, fields, "rating")
	for _, name := range []string{"cookie:member", "cookie:viewer", "service-key:member", "service-key:viewer"} {
		t.Run(name, func(t *testing.T) {
			cred := harness.CredentialNamed(t, f.w.A, name)
			listed := harness.OK[[]field](t, harness.API(t, f.s, cred, http.MethodGet, configs(p), nil))
			harness.Equal(t, "listed", harness.Pluck(listed, nameOf), []string{"rating", "correctness", "groundedness", "resolved"})
			f.refused(t, cred, p, active.ID, http.StatusForbidden, "FORBIDDEN")
			f.refused(t, cred, p, archived.ID, http.StatusForbidden, "FORBIDDEN")
		})
	}
	t.Run("ingest key", func(t *testing.T) {
		cred := harness.Bearer(f.w.A.IngestKey)
		harness.AssertCode(t, harness.API(t, f.s, cred, http.MethodGet, configs(p), nil), http.StatusUnauthorized, "UNAUTHORIZED")
		f.refused(t, cred, p, active.ID, http.StatusUnauthorized, "UNAUTHORIZED")
	})
}

// AC4
func (f *suite) configuringRoles(t *testing.T) {
	p := f.newProject(t, "Configuring roles")
	for i, name := range []string{"cookie:owner", "cookie:admin", "service-key:admin", "personal-token:owner"} {
		t.Run(name, func(t *testing.T) {
			cred := harness.CredentialNamed(t, f.w.A, name)
			added := f.create(t, cred, p, map[string]any{"name": fmt.Sprintf("by_%d", i), "valueType": "like"})
			one := configs(p) + "/" + added.ID
			got := harness.OK[field](t, harness.API(t, f.s, cred, http.MethodPatch, one, map[string]any{"description": name}))
			harness.Equal(t, "description", got.Description, name)
			f.assertStored(t, p, got)
			f.assertStored(t, p, f.act(t, cred, p, added.ID, "archive"))
			restored := f.act(t, cred, p, added.ID, "restore")
			harness.Equal(t, "restored", restored, got)
			f.assertStored(t, p, restored)
		})
	}
}

// AC5: several rounds, each with its own name, so that the two requests do overlap in some of them.
func (f *suite) concurrentCreates(t *testing.T) {
	p := f.newProject(t, "Concurrent")
	for round := range 15 {
		name := fmt.Sprintf("race_%d", round)
		body := map[string]any{"name": name, "valueType": "like"}
		answers := harness.APIConcurrently(t, f.s, f.owner(), http.MethodPost, configs(p), []any{body, body})
		created := harness.Select(answers, func(r harness.Resp) bool { return r.Status == http.StatusOK })
		others := harness.Select(answers, func(r harness.Resp) bool { return r.Status != http.StatusOK })
		winner := harness.OK[field](t, harness.Only(t, created, "created answers of "+name))
		harness.AssertCode(t, harness.Only(t, others, "refused answers of "+name), http.StatusConflict, "CONFLICT")
		stored := harness.Only(t, harness.Select(rows(t, p), func(r fieldRow) bool { return r.Name == name }), "rows of "+name)
		harness.Equal(t, "stored id", stored.ID, winner.ID)
		harness.Equal(t, "read back", byName(t, f.list(t, p, ""), name), winner)
	}
}

// AC6
func (f *suite) isolation(t *testing.T) {
	mine, sibling := f.newProject(t, "Isolated"), f.newProject(t, "Sibling")
	custom := f.create(t, f.owner(), mine, map[string]any{"name": "private_field", "valueType": "text"})
	gone := f.act(t, f.owner(), mine, f.create(t, f.owner(), mine, map[string]any{"name": "old_field", "valueType": "text"}).ID, "archive")
	foreign := f.w.B.As(harness.RoleOwner)
	theirs := f.w.B.Tenant.ProjectID

	t.Run("another organization does not list them", func(t *testing.T) {
		for _, cred := range []harness.Credential{foreign, harness.Bearer(f.w.B.ServiceKeys[harness.RoleAdmin].Secret)} {
			harness.AssertCode(t, harness.API(t, f.s, cred, http.MethodGet, configs(mine)+"?includeArchived=true", nil), http.StatusNotFound, "NOT_FOUND")
		}
	})
	for _, c := range []struct {
		name    string
		cred    harness.Credential
		project string
	}{
		{"another organization on the project", foreign, mine},
		{"another organization with the field id under its own project", foreign, theirs},
		{"another project of the organization", f.owner(), sibling},
	} {
		for _, id := range []string{custom.ID, gone.ID} {
			t.Run(c.name, func(t *testing.T) { f.cannotChange(t, c.cred, c.project, id) })
		}
	}
	t.Run("another organization cannot create in the project", func(t *testing.T) {
		before := harness.SnapshotWorld(t, f.w)
		r := harness.API(t, f.s, foreign, http.MethodPost, configs(mine), map[string]any{"name": "intruder", "valueType": "like"})
		harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
		before.AssertUnchanged(t, f.w)
	})
	harness.Equal(t, "fields of the sibling project", harness.Pluck(f.list(t, sibling, "?includeArchived=true"), nameOf), defaultNames())
}

// cannotChange checks that update, archive and restore of the field through the project are NOT_FOUND.
func (f *suite) cannotChange(t *testing.T, cred harness.Credential, projectID, fieldID string) {
	t.Helper()
	before := harness.SnapshotWorld(t, f.w)
	for _, op := range operations(projectID, fieldID)[1:] {
		harness.AssertCode(t, harness.API(t, f.s, cred, op.method, op.route, op.body), http.StatusNotFound, "NOT_FOUND")
	}
	before.AssertUnchanged(t, f.w)
}

// AC7
func (f *suite) limit(t *testing.T) {
	p := f.newProject(t, "Limit")
	var last field
	for i := len(defaultFields); i < maxFields; i++ {
		last = f.create(t, f.owner(), p, map[string]any{"name": fmt.Sprintf("field_%d", i), "valueType": "number"})
	}
	harness.Equal(t, "active fields", len(f.list(t, p, "")), maxFields)

	f.assertOverLimit(t, http.MethodPost, configs(p), map[string]any{"name": "one_too_many", "valueType": "number"})
	harness.Equal(t, "rows", len(rows(t, p)), maxFields)

	// an archived field is not active: it frees one place, and its restore would be the 51st
	f.act(t, f.owner(), p, last.ID, "archive")
	f.create(t, f.owner(), p, map[string]any{"name": "takes_the_place", "valueType": "number"})
	f.assertOverLimit(t, http.MethodPost, configs(p)+"/"+last.ID+"/restore", nil)
	harness.Equal(t, "active fields after a refused restore", len(f.list(t, p, "")), maxFields)
}

func (f *suite) assertOverLimit(t *testing.T, method, route string, body any) {
	t.Helper()
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	refused := harness.AssertCode(t, harness.API(t, f.s, f.owner(), method, route, body), http.StatusConflict, "LIMIT_EXCEEDED")
	harness.Equal(t, "limit data", refused.Data, map[string]any{"code": "limit_reached", "limit": "score_fields.max", "max": float64(maxFields)})
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
}
