//go:build integration

package modelprices

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// priceRow is a row of the model_price table; the amounts are read without trailing zeros.
type priceRow struct {
	ID            string  `db:"id"`
	TenantID      string  `db:"tenant_id"`
	ProjectID     string  `db:"project_id"`
	Provider      string  `db:"provider"`
	Model         string  `db:"model"`
	Undated       bool    `db:"undated"`
	InputUsd      string  `db:"input_usd"`
	OutputUsd     string  `db:"output_usd"`
	CacheReadUsd  *string `db:"cache_read_usd"`
	CacheWriteUsd *string `db:"cache_write_usd"`
}

type suite struct {
	s *harness.Server
	w *harness.World
}

func TestModelPrices(t *testing.T) {
	s := harness.StartServer(t)
	f := &suite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("a price is created, read, changed and deleted", f.lifecycle)
	t.Run("a price that is not valid or repeated is refused and stores nothing", f.refused)
	t.Run("every role reads the prices", f.everyRoleReads)
	t.Run("owner and admin edit the prices", f.editors)
	t.Run("member and viewer get 403 on every edit", f.refusedRoles)
	t.Run("another organization gets 404 and changes nothing", f.isolation)
}

func (f *suite) owner() harness.Credential { return f.w.A.As(harness.RoleOwner) }

// newProject is a project of organization A of its own, so that no case sees the prices of another.
func (f *suite) newProject(t *testing.T, label string) string {
	t.Helper()
	return harness.SeedProject(t, f.w.A.Tenant, label).ProjectID
}

func body(model, input, output string) map[string]any {
	return map[string]any{"model": model, "inputUsd": input, "outputUsd": output}
}

func fullBody(input string) map[string]any {
	return map[string]any{"model": "model-a", "inputUsd": input, "outputUsd": "10", "cacheReadUsd": "0.5", "cacheWriteUsd": "4"}
}

func rows(t *testing.T, projectID string) []priceRow {
	t.Helper()
	return harness.Rows[priceRow](t, `select id, tenant_id, project_id, provider, model, valid_from is null as undated,
		trim_scale(input_usd)::text as input_usd, trim_scale(output_usd)::text as output_usd,
		trim_scale(cache_read_usd)::text as cache_read_usd, trim_scale(cache_write_usd)::text as cache_write_usd
		from model_price where project_id = $1 order by model, provider, valid_from nulls first`, projectID)
}

func (f *suite) list(t *testing.T, cred harness.Credential, projectID string) []harness.ModelPrice {
	t.Helper()
	return harness.OKExact[[]harness.ModelPrice](t, harness.API(t, f.s, cred, http.MethodGet, harness.ModelPricesPath(projectID), nil))
}

func (f *suite) update(t *testing.T, cred harness.Credential, projectID, priceID string, b map[string]any) harness.ModelPrice {
	t.Helper()
	path := harness.ModelPricesPath(projectID) + "/" + priceID
	return harness.OKExact[harness.ModelPrice](t, harness.API(t, f.s, cred, http.MethodPut, path, b))
}

func (f *suite) remove(t *testing.T, cred harness.Credential, projectID, priceID string) {
	t.Helper()
	harness.API(t, f.s, cred, http.MethodDelete, harness.ModelPricesPath(projectID)+"/"+priceID, nil).
		RequireStatus(t, http.StatusNoContent)
}

// assertPrice checks the answer against the values sent, then the row and the read back against the answer.
func (f *suite) assertPrice(t *testing.T, projectID string, got harness.ModelPrice, input string) {
	t.Helper()
	want := harness.ModelPrice{
		ID: got.ID, Model: "model-a", InputUsd: input, OutputUsd: "10", CacheReadUsd: new("0.5"), CacheWriteUsd: new("4"),
		CreatedAt: got.CreatedAt, UpdatedAt: got.UpdatedAt,
	}
	harness.Equal(t, "price of the answer", got, want)
	if got.ID == "" || got.CreatedAt == "" || got.UpdatedAt == "" {
		t.Errorf("price without id or times: %+v", got)
	}
	harness.Equal(t, "rows", rows(t, projectID), []priceRow{{
		ID: got.ID, TenantID: f.w.A.Tenant.TenantID, ProjectID: projectID, Model: "model-a", Undated: true,
		InputUsd: input, OutputUsd: "10", CacheReadUsd: new("0.5"), CacheWriteUsd: new("4"),
	}})
	harness.Equal(t, "read back", f.list(t, f.owner(), projectID), []harness.ModelPrice{got})
}

func (f *suite) lifecycle(t *testing.T) {
	project := f.newProject(t, "price-lifecycle")
	admin := f.w.A.As(harness.RoleAdmin)

	created := harness.CreateModelPrice(t, f.s, admin, project, fullBody("2"))
	f.assertPrice(t, project, created, "2")

	changed := f.update(t, admin, project, created.ID, fullBody("3"))
	harness.Equal(t, "id after the change", changed.ID, created.ID)
	f.assertPrice(t, project, changed, "3")

	f.remove(t, admin, project, created.ID)
	harness.Equal(t, "rows after the delete", len(rows(t, project)), 0)
	harness.Equal(t, "read back after the delete", f.list(t, f.owner(), project), []harness.ModelPrice{})
}

func (f *suite) refused(t *testing.T) {
	project := f.newProject(t, "price-refused")
	dated := body("model-a", "2", "10")
	dated["provider"], dated["validFrom"] = "openai", harness.Day(-379)+"T00:00:00Z"
	undated := body("model-a", "2", "10")
	harness.CreateModelPrice(t, f.s, f.owner(), project, dated)
	harness.CreateModelPrice(t, f.s, f.owner(), project, undated)
	stored := rows(t, project)
	harness.Equal(t, "stored prices", len(stored), 2)

	for _, c := range []struct {
		name   string
		body   map[string]any
		status int
		code   string
	}{
		{"a negative price", body("model-b", "-1", "10"), http.StatusBadRequest, "VALIDATION"},
		{"no model", map[string]any{"inputUsd": "2", "outputUsd": "10"}, http.StatusBadRequest, "VALIDATION"},
		{"the same provider, model and date", dated, http.StatusConflict, "CONFLICT"},
		{"the same model, both with no provider and no date", undated, http.StatusConflict, "CONFLICT"},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
			r := harness.API(t, f.s, f.owner(), http.MethodPost, harness.ModelPricesPath(project), c.body)
			harness.AssertCode(t, r, c.status, c.code)
			harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
			harness.Equal(t, "rows", rows(t, project), stored)
		})
	}
}

func (f *suite) everyRoleReads(t *testing.T) {
	project := f.newProject(t, "price-readers")
	price := harness.CreateModelPrice(t, f.s, f.owner(), project, fullBody("2"))
	for _, role := range harness.OrgRoles {
		t.Run(string(role), func(t *testing.T) {
			harness.Equal(t, "prices", f.list(t, f.w.A.As(role), project), []harness.ModelPrice{price})
		})
	}
}

func (f *suite) editors(t *testing.T) {
	for _, role := range []harness.Role{harness.RoleOwner, harness.RoleAdmin} {
		t.Run(string(role), func(t *testing.T) {
			project := f.newProject(t, "price-editor-"+string(role))
			cred := f.w.A.As(role)
			created := harness.CreateModelPrice(t, f.s, cred, project, fullBody("2"))
			f.assertPrice(t, project, created, "2")
			f.assertPrice(t, project, f.update(t, cred, project, created.ID, fullBody("3")), "3")
			f.remove(t, cred, project, created.ID)
			harness.Equal(t, "rows after the delete", len(rows(t, project)), 0)
		})
	}
}

// call is one request on the prices that has to be refused.
type call struct {
	name, method, path string
	body               any
}

func edits(projectID, priceID string) []call {
	one := harness.ModelPricesPath(projectID) + "/" + priceID
	return []call{
		{"create", http.MethodPost, harness.ModelPricesPath(projectID), body("model-b", "1", "3")},
		{"update", http.MethodPut, one, fullBody("9")},
		{"delete", http.MethodDelete, one, nil},
	}
}

// assertRefused sends the calls as cred: each gets the status and the code, and no row of either organization changes.
func (f *suite) assertRefused(t *testing.T, cred harness.Credential, status int, code string, calls []call) {
	t.Helper()
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			before := harness.SnapshotWorld(t, f.w)
			harness.AssertCode(t, harness.API(t, f.s, cred, c.method, c.path, c.body), status, code)
			before.AssertUnchanged(t, f.w)
		})
	}
}

func (f *suite) refusedRoles(t *testing.T) {
	project := f.newProject(t, "price-refused-roles")
	price := harness.CreateModelPrice(t, f.s, f.owner(), project, fullBody("2"))
	for _, role := range []harness.Role{harness.RoleMember, harness.RoleViewer} {
		t.Run(string(role), func(t *testing.T) {
			f.assertRefused(t, f.w.A.As(role), http.StatusForbidden, "FORBIDDEN", edits(project, price.ID))
		})
	}
}

func (f *suite) isolation(t *testing.T) {
	project := f.newProject(t, "price-isolation")
	price := harness.CreateModelPrice(t, f.s, f.owner(), project, fullBody("2"))
	other := f.w.B.As(harness.RoleOwner)

	t.Run("with the project of the price", func(t *testing.T) {
		list := call{"list", http.MethodGet, harness.ModelPricesPath(project), nil}
		f.assertRefused(t, other, http.StatusNotFound, "NOT_FOUND", append(edits(project, price.ID), list))
	})
	t.Run("with its own project and the id of the price", func(t *testing.T) {
		// the create of its own project is allowed, so only the calls that name the price
		f.assertRefused(t, other, http.StatusNotFound, "NOT_FOUND", edits(f.w.B.Tenant.ProjectID, price.ID)[1:])
	})
	harness.Equal(t, "the price is as it was", f.list(t, f.owner(), project), []harness.ModelPrice{price})
}
