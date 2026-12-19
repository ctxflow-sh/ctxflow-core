//go:build integration

package projects

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// limitData is the data of the error of a plan limit.
func limitData(limit string, max float64) map[string]any {
	return map[string]any{"code": "limit_reached", "limit": limit, "max": max}
}

func (f *suite) limits(t *testing.T) {
	tenant := f.lw.A.Tenant
	owner := f.lw.A.As(harness.RoleOwner)
	call := func(method, route string, body any) harness.Resp {
		return harness.API(t, f.limited, owner, method, route, body)
	}
	assertTenantProjects := func(want int) {
		t.Helper()
		harness.AssertEqual(t, countProjects(t, tenant.TenantID), want, "projects of the organization")
	}

	// the seeded project and one created make the limit of 2
	second := harness.CreateProject(t, f.limited, owner, "Second")
	// the default text retention (30) is capped by the plan limit (20)
	harness.AssertEqual(t, second.TextRetentionDays, 20, "capped text retention")
	refused := harness.AssertErrorCode(t, call(http.MethodPost, harness.ProjectsPath, map[string]any{"name": "Third"}), http.StatusConflict, "LIMIT_EXCEEDED")
	harness.AssertEqual(t, refused.Data, limitData("projects.max", 2), "limit data")
	assertTenantProjects(2)

	// a project in its grace period still counts
	call(http.MethodDelete, path(second.ID, ""), nil).RequireStatus(t, http.StatusOK)
	harness.AssertErrorCode(t, call(http.MethodPost, harness.ProjectsPath, map[string]any{"name": "Third"}), http.StatusConflict, "LIMIT_EXCEEDED")
	assertTenantProjects(2)
	// restoring it never goes over the limit
	call(http.MethodPost, path(second.ID, "/restore"), map[string]any{}).RequireStatus(t, http.StatusOK)

	// retention above the limit is refused and writes nothing
	before, _ := harness.FindProjectRow(t, second.ID)
	over := harness.AssertErrorCode(t, call(http.MethodPatch, path(second.ID, "/settings"), map[string]any{"textRetentionDays": 21}), http.StatusConflict, "LIMIT_EXCEEDED")
	harness.AssertEqual(t, over.Data, limitData("retention.max_days", 20), "limit data")
	after, _ := harness.FindProjectRow(t, second.ID)
	harness.AssertEqual(t, after, before, "project row after a refused setting")
	ok := call(http.MethodPatch, path(second.ID, "/settings"), map[string]any{"textRetentionDays": 20}).RequireStatus(t, http.StatusOK)
	ok.ValidateContract(t)
	harness.AssertEqual[any](t, ok.Map(t)["textRetentionDays"], float64(20), "textRetentionDays")
	// the environments of a new project take the ledger retention capped at the limit
	var days []int
	for _, e := range harness.EnvRowsOf(t, second.ID) {
		days = append(days, *e.LedgerRetentionDays)
	}
	harness.AssertEqual(t, days, []int{20, 20, 20}, "ledger retention of the new environments")
}
