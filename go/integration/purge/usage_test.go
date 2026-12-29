//go:build integration

package purge

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// usageCap is the spans per month of the limited server; the factor 1 makes the hard cap the same number.
const usageCap = 3

// threeSpans is one request with usageCap spans of distinct traces: it takes the month total exactly to the cap.
func threeSpans(offset int) map[string]any {
	spans := make([]harness.OTLPSpan, 0, usageCap)
	for i := 1; i <= usageCap; i++ {
		spans = append(spans, harness.NewSpan(harness.SpanOptions{Name: "usage-span", Trace: offset + i, Span: offset + i}))
	}
	return harness.RequestBody("usage-it", spans...)
}

// TestUsageSurvivesDelete checks that the month usage of an organization does not go down when an environment or a
// project is deleted and purged, and that the hard cap still refuses ingest.
func TestUsageSurvivesDelete(t *testing.T) {
	f := &suite{s: harness.StartServer(t, harness.WithEnvMap(map[string]string{
		"CTXFLOW_LIMITS_SPANS_PER_MONTH":       "3",
		"CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR": "1",
		"CTXFLOW_ENTITLEMENTS_CACHE_SECONDS":   "0",
	}))}
	t.Run("an environment purge keeps the month usage and the hard cap", f.usageAfterEnvironmentPurge)
	t.Run("a project purge keeps the month usage and the hard cap", f.usageAfterProjectPurge)
}

// ingestToCap posts usageCap spans into the environment and checks the usage and that the cap now refuses ingest.
func (f *suite) ingestToCap(t *testing.T, cookie string, into, other harness.Tenant) {
	t.Helper()
	harness.PostTraces(t, f.s, into.Secret, threeSpans(0)).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "usage after ingest", f.monthSpans(t, cookie), usageCap)
	harness.Equal(t, "ingest into another environment at the cap", harness.PostOneSpan(t, f.s, other.Secret), http.StatusTooManyRequests)
}

// assertCapKept checks the usage and the cap after the purge, with the counter rows of the purged environment in place.
func (f *suite) assertCapKept(t *testing.T, cookie string, purged, other harness.Tenant, counterBefore int) {
	t.Helper()
	harness.Equal(t, "usage_counter rows of the purged environment", counterRowsOf(t, purged.EnvironmentID), counterBefore)
	harness.Equal(t, "month usage after the purge", f.monthSpans(t, cookie), usageCap)
	before := harness.SnapshotTenant(t, other.TenantID)
	harness.Equal(t, "ingest at the cap after the purge", harness.PostOneSpan(t, f.s, other.Secret), http.StatusTooManyRequests)
	harness.AssertUnchanged(t, other.TenantID, before)
	harness.Equal(t, "usage after the refused ingest", f.monthSpans(t, cookie), usageCap)
}

func (f *suite) usageAfterEnvironmentPurge(t *testing.T) {
	e1, cookie := harness.SeedOwnedTenant(t, "usage-env")
	e2 := harness.SeedEnvironment(t, e1, "e2")
	f.ingestToCap(t, cookie, e1, e2)
	counterBefore := counterRowsOf(t, e1.EnvironmentID)
	harness.Equal(t, "counter rows of E1", counterBefore, 1)

	f.mustDelete(t, cookie, harness.ProjectsPath+"/"+e1.ProjectID+"/environments/"+e1.EnvironmentID)
	harness.Equal(t, "month usage after the delete", f.monthSpans(t, cookie), usageCap)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where id = $1`, e1.EnvironmentID)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from environment where id = $1`, e1.EnvironmentID) == 0
	}, 0)

	f.assertCapKept(t, cookie, e1, e2, counterBefore)
}

func (f *suite) usageAfterProjectPurge(t *testing.T) {
	e1, cookie := harness.SeedOwnedTenant(t, "usage-prj")
	// A second project of the same organization, with its own environment.
	otherProject := "prj-other-" + e1.ProjectID
	harness.Exec(t, `insert into project (id, tenant_id, name, slug) values ($1, $2, 'other', $1)`, otherProject, e1.TenantID)
	inOther := e1
	inOther.ProjectID = otherProject
	e2 := harness.SeedEnvironment(t, inOther, "e2")
	f.ingestToCap(t, cookie, e1, e2)
	counterBefore := counterRowsOf(t, e1.EnvironmentID)
	harness.Equal(t, "counter rows of the project", counterBefore, 1)

	f.mustDelete(t, cookie, harness.ProjectsPath+"/"+e1.ProjectID)
	harness.Equal(t, "month usage after the delete", f.monthSpans(t, cookie), usageCap)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where project_id = $1`, e1.ProjectID)
	harness.Exec(t, `update project set deleted_at = now() - interval '8 days' where id = $1`, e1.ProjectID)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from project where id = $1`, e1.ProjectID) == 0
	}, 0)
	harness.Equal(t, "environments of the purged project", harness.One[int](t, `select count(*)::int from environment where project_id = $1`, e1.ProjectID), 0)

	f.assertCapKept(t, cookie, e1, e2, counterBefore)
}
