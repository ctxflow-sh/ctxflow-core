//go:build integration

package environments

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (f *suite) planLimit(t *testing.T) {
	owner := f.lw.A.As(harness.RoleOwner)
	tenant := f.lw.A.Tenant
	route := base(tenant.ProjectID) + "/" + tenant.EnvironmentID + "/settings"
	call := func(method, route string, body any) harness.Resp {
		return harness.API(t, f.limited, owner, method, route, body)
	}
	limit := map[string]any{"code": "limit_reached", "limit": "retention.max_days", "max": float64(30)}
	before := harness.EnvRowOf(t, tenant.EnvironmentID)
	for _, days := range []any{31, nil} {
		over := harness.AssertCode(t, call(http.MethodPatch, route, map[string]any{"ledgerRetentionDays": days}), http.StatusConflict, "LIMIT_EXCEEDED")
		harness.Equal(t, "limit data", over.Data, limit)
	}
	after := harness.EnvRowOf(t, tenant.EnvironmentID)
	harness.Equal(t, "environment row after the refusals", after, before)
	ok := call(http.MethodPatch, route, map[string]any{"ledgerRetentionDays": 30}).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "settings", ok.Map(t), map[string]any{"ledgerRetentionDays": float64(30)})
	after = harness.EnvRowOf(t, tenant.EnvironmentID)
	harness.Equal(t, "row ledger_retention_days", after.LedgerRetentionDays, harness.Ptr(30))
	// a new environment takes the limit as its retention
	created := environment(t, call(http.MethodPost, base(tenant.ProjectID), map[string]any{"name": "Capped"}))
	harness.Equal(t, "ledgerRetentionDays of a new environment", created.LedgerRetentionDays, harness.Ptr(30))
	row := harness.EnvRowOf(t, created.ID)
	harness.Equal(t, "row ledger_retention_days of a new environment", row.LedgerRetentionDays, harness.Ptr(30))
	// the limit is checked after the existence of the environment
	harness.AssertCode(t, call(http.MethodPatch, base(tenant.ProjectID)+"/env-missing/settings", map[string]any{"ledgerRetentionDays": 31}), http.StatusNotFound, "NOT_FOUND")
}
