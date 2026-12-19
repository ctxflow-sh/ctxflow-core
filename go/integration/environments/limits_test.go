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
	before, _ := harness.FindEnvRow(t, tenant.EnvironmentID)
	for _, days := range []any{31, nil} {
		over := harness.AssertErrorCode(t, call(http.MethodPatch, route, map[string]any{"ledgerRetentionDays": days}), http.StatusConflict, "LIMIT_EXCEEDED")
		harness.AssertEqual(t, over.Data, limit, "limit data")
	}
	after, _ := harness.FindEnvRow(t, tenant.EnvironmentID)
	harness.AssertEqual(t, after, before, "environment row after the refusals")
	ok := call(http.MethodPatch, route, map[string]any{"ledgerRetentionDays": 30}).RequireStatus(t, http.StatusOK)
	harness.AssertEqual(t, ok.Map(t), map[string]any{"ledgerRetentionDays": float64(30)}, "settings")
	after, _ = harness.FindEnvRow(t, tenant.EnvironmentID)
	harness.AssertEqual(t, after.LedgerRetentionDays, ptr(30), "row ledger_retention_days")
	// a new environment takes the limit as its retention
	created := environment(t, call(http.MethodPost, base(tenant.ProjectID), map[string]any{"name": "Capped"}))
	harness.AssertEqual(t, created.LedgerRetentionDays, ptr(30), "ledgerRetentionDays of a new environment")
	row, _ := harness.FindEnvRow(t, created.ID)
	harness.AssertEqual(t, row.LedgerRetentionDays, ptr(30), "row ledger_retention_days of a new environment")
	// the limit is checked after the existence of the environment
	harness.AssertErrorCode(t, call(http.MethodPatch, base(tenant.ProjectID)+"/env-missing/settings", map[string]any{"ledgerRetentionDays": 31}), http.StatusNotFound, "NOT_FOUND")
}
