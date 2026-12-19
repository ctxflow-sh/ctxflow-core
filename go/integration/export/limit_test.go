//go:build integration

package export

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// exportUsage is the exports of the usage read: what the day has used of the limit.
type exportUsage struct {
	Used  int
	Limit *int
}

// usedToday is the export count of the tenant for today (UTC); nil while no export was counted.
func usedToday(t *testing.T, tenantID string) *int {
	t.Helper()
	rows := harness.Rows[int](t, `select used::int from limit_counter
		where tenant_id = $1 and name = 'export.per_day' and period = (now() at time zone 'utc')::date`, tenantID)
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// assertUsed checks the counter row of the tenant and the usage the owner reads back.
func assertUsed(t *testing.T, f *suite, org harness.WorldOrg, want int) {
	t.Helper()
	harness.Equal(t, "counter", usedToday(t, org.Tenant.TenantID), &want)
	usage := harness.OK[struct{ Exports exportUsage }](t, harness.Get(t, f.s, org.As(harness.RoleOwner), "/api/v1/usage")).Exports
	harness.Equal(t, "usage", usage.Used, want)
	harness.Equal(t, "limit", usage.Limit, new(2))
}

// TestProjectExportDailyLimit checks the daily limit of the export.
func TestProjectExportDailyLimit(t *testing.T) {
	f := &suite{s: harness.StartServer(t, harness.WithEnv("CTXFLOW_LIMITS_EXPORT_PER_DAY", "2"))}
	w := harness.SeedWorld(t, f.s)
	t.Run("counts each export, answers 429 RATE_LIMITED with retry-after when used up, and refused calls do not count", func(t *testing.T) {
		f.limit(t, w)
	})
}

func (f *suite) limit(t *testing.T, w *harness.World) {
	a := w.A
	owner := a.As(harness.RoleOwner)
	harness.Equal(t, "counter before", usedToday(t, a.Tenant.TenantID), (*int)(nil))
	usage := harness.OK[struct{ Exports exportUsage }](t, harness.Get(t, f.s, owner, "/api/v1/usage")).Exports
	harness.Equal(t, "usage before", usage, exportUsage{Used: 0, Limit: new(2)})

	// Refused calls (403, 404, 400) leave no count.
	harness.Equal(t, "member", f.get(t, a.As(harness.RoleMember), a.Tenant.ProjectID, "").Status, http.StatusForbidden)
	harness.Equal(t, "other organization", f.get(t, owner, w.B.Tenant.ProjectID, "").Status, http.StatusNotFound)
	harness.Equal(t, "bad query", f.get(t, owner, a.Tenant.ProjectID, "?format=csv").Status, http.StatusBadRequest)
	harness.Equal(t, "counter after refusals", usedToday(t, a.Tenant.TenantID), (*int)(nil))

	// A key limited to another project gets 404 before the counter moves.
	project2 := harness.CreateProject(t, f.s, owner, "second project")
	limitedKey := harness.OK[harness.MintedSecret](t, harness.API(t, f.s, owner, http.MethodPost, "/api/v1/organization/service-keys",
		map[string]any{"name": "limited", "role": "admin", "projectId": project2.ID}))
	notMine := f.get(t, harness.Bearer(limitedKey.Secret), a.Tenant.ProjectID, "")
	assertEnvelope(t, notMine, http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "counter after the limited key", usedToday(t, a.Tenant.TenantID), (*int)(nil))

	// Two exports are counted: row, usage read back.
	for _, expected := range []int{1, 2} {
		harness.Equal(t, "export "+strconv.Itoa(expected), f.get(t, owner, a.Tenant.ProjectID, "").Status, http.StatusOK)
		assertUsed(t, f, a, expected)
	}
	// A service key of the same organization shares the count.
	before := harness.SnapshotTenant(t, a.Tenant.TenantID)
	third := f.get(t, harness.Bearer(a.ServiceKeys[harness.RoleAdmin].Secret), a.Tenant.ProjectID, "")
	assertEnvelope(t, third, http.StatusTooManyRequests, "RATE_LIMITED")
	retryAfter, err := strconv.Atoi(third.Header.Get("Retry-After"))
	if err != nil || retryAfter < 1 || retryAfter > 86_400 {
		t.Errorf("retry-after %q, want a number of seconds from 1 to 86400", third.Header.Get("Retry-After"))
	}
	harness.AssertUnchanged(t, a.Tenant.TenantID, before)
	assertUsed(t, f, a, 2)

	// Another organization has its own count.
	harness.Equal(t, "other organization", f.get(t, w.B.As(harness.RoleOwner), w.B.Tenant.ProjectID, "").Status, http.StatusOK)
	harness.Equal(t, "counter of the other organization", usedToday(t, w.B.Tenant.TenantID), new(1))
	harness.Equal(t, "counter", usedToday(t, a.Tenant.TenantID), new(2))
}
