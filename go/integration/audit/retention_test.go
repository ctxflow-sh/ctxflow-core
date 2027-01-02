//go:build integration

package audit

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// purgeKind is the cleanup kind of the trail, named as the other cleanups are (alerts.purge): the specification does
	// not give the name.
	purgeKind    = "audit.purge"
	limitName    = "audit.retention_days"
	retentionEnv = "CTXFLOW_LIMITS_AUDIT_RETENTION_DAYS"
)

// aged records one row per age for the organization and dates each that many days ago. The API cannot date a row in
// the past and the table is append only, so SQL does it with the triggers off. It returns the ids by age.
func aged(t *testing.T, o licensedOrg, ages ...int) map[int]string {
	t.Helper()
	ids := map[int]string{}
	for _, age := range ages {
		_, e := o.record(t, http.MethodPatch, harness.ProjectsPath+"/"+o.org.ProjectID,
			map[string]any{"name": "age " + strconv.Itoa(age)})
		harness.ExecWithoutTriggers(t, `update audit_event set occurred_at = now() - make_interval(days => $2) where id = $1`,
			e.ID, age)
		ids[age] = e.ID
	}
	return ids
}

// assertKept checks that the rows left are those of the kept ages.
func assertKept(t *testing.T, what string, o licensedOrg, ids map[int]string, kept ...int) {
	t.Helper()
	left := harness.Pluck(events(t, o.tenant), func(e event) string { return e.ID })
	want := []string{}
	for _, age := range kept {
		want = append(want, ids[age])
	}
	harness.Equal(t, what, left, want)
}

// AC-6: the cleanup deletes the rows older than the effective audit.retention_days of each organization, and no other.
func TestRetention(t *testing.T) {
	t.Run("AC-6: 90 days by default, the limit of the org cert over it", func(t *testing.T) {
		l := newLicensing(t)
		byDefault := newLicensedOrg(t, l.s, "audit-keep-default")
		shorter := newLicensedOrg(t, l.s, "audit-keep-cert")
		l.orgCert(t, byDefault.tenant, map[string]any{}, featureLog)
		l.orgCert(t, shorter.tenant, map[string]any{limitName: 30}, featureLog)
		long := aged(t, byDefault, 200, 91, 89, 0)
		short := aged(t, shorter, 45, 31, 29, 0)
		harness.RunKindOK(t, l.s, purgeKind)
		assertKept(t, "default limit", byDefault, long, 89, 0)
		assertKept(t, "limit of 30", shorter, short, 29, 0)
	})
	t.Run("AC-6: the limit of the environment variable", func(t *testing.T) {
		l := newLicensing(t, harness.WithEnv(retentionEnv, "10"))
		o := newLicensedOrg(t, l.s, "audit-keep-env")
		l.orgCert(t, o.tenant, map[string]any{}, featureLog)
		ids := aged(t, o, 30, 11, 9, 0)
		harness.RunKindOK(t, l.s, purgeKind)
		assertKept(t, "limit of 10", o, ids, 9, 0)
	})
	t.Run("AC-6: the last 7 days are kept, whatever the limit says", func(t *testing.T) {
		l := newLicensing(t, harness.WithEnv(retentionEnv, "1"))
		o := newLicensedOrg(t, l.s, "audit-keep-floor")
		l.orgCert(t, o.tenant, map[string]any{}, featureLog)
		ids := aged(t, o, 8, 6, 0)
		harness.RunKindOK(t, l.s, purgeKind)
		assertKept(t, "limit of 1", o, ids, 6, 0)
	})
}
