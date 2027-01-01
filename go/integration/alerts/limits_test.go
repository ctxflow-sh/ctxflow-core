//go:build integration

package alerts

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// AC3 and contract details: the limit counts the rules of every project of the organization, projects in their grace
// period included; 409 LIMIT_EXCEEDED, nothing written.
func TestRuleLimit(t *testing.T) {
	s := newServer(t, harness.WithEnv(limitEnv, "2"))
	w := harness.SeedWorld(t, s)
	owner, tenant := w.A.As(harness.RoleOwner), w.A.Tenant
	second := harness.CreateProject(t, s, owner, "Second")
	environment := harness.EnvRowsOf(t, second.ID)[0].ID
	third := latencyRule(tenant.EnvironmentID, "third")
	refused := func(t *testing.T) {
		t.Helper()
		before := harness.SnapshotWorld(t, w)
		got := harness.AssertCode(t, harness.API(t, s, owner, http.MethodPost, rulesPath(tenant.ProjectID), third),
			http.StatusConflict, "LIMIT_EXCEEDED")
		harness.Equal(t, "limit data", got.Data,
			map[string]any{"code": "limit_reached", "limit": "alert_rules.max", "max": float64(2)})
		before.AssertUnchanged(t, w)
	}

	first := createRule(t, s, owner, tenant.ProjectID, latencyRule(tenant.EnvironmentID, "first"))
	createRule(t, s, owner, second.ID, latencyRule(environment, "second"))
	refused(t)

	// the limit is per organization: another one is not affected
	createRule(t, s, w.B.As(harness.RoleOwner), w.B.Tenant.ProjectID, latencyRule(w.B.Tenant.EnvironmentID, "of B"))

	// a project in its grace period still counts
	harness.API(t, s, owner, http.MethodDelete, projectPath(second.ID), nil).RequireStatus(t, http.StatusOK)
	refused(t)

	// a deleted rule frees its place
	harness.API(t, s, owner, http.MethodDelete, rulePath(tenant.ProjectID, first.ID), nil).RequireStatus(t, http.StatusNoContent)
	createRule(t, s, owner, tenant.ProjectID, third)
}

// AC3: with no limit configured the rules are unlimited.
func TestRulesAreUnlimitedByDefault(t *testing.T) {
	f := newFixture(t, "alert-unlimited")
	for i := range 25 {
		f.create(t, latencyRule(f.tenant.EnvironmentID, "rule "+strconv.Itoa(i)))
	}
	harness.Equal(t, "rows", harness.One[int](t, `select count(*)::int from alert_rule where tenant_id = $1`, f.tenant.TenantID), 25)
}
