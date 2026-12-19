//go:build integration

package license

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestLicenseUnconfigured runs a deployment with no license key, no license server URL and no cert. It clears the
// licensing tables, so it is the last test of the package.
func TestLicenseUnconfigured(t *testing.T) {
	harness.Exec(t, `delete from licensing.instance_license`)
	harness.Exec(t, `delete from licensing.org_license`)
	harness.Exec(t, `delete from licensing.instance`)
	s := harness.StartServer(t)
	tenant := harness.SeedTenant(t, "license-none")
	cookie := harness.Credential{Cookie: harness.SeedSession(t, tenant)}

	t.Run("a deployment with no license source", func(t *testing.T) {
		t.Run("reports no license source, refuses the org cert refresh and writes nothing", func(t *testing.T) {
			r := harness.Get(t, s, cookie, "/api/v1/entitlements").RequireStatus(t, http.StatusOK)
			r.ValidateContract(t)
			body := r.Map(t)
			harness.AssertEqual(t, [3]any{body["plan"], body["license"], body["licenseSource"]}, [3]any{"free", nil, false}, "entitlements")

			harness.AssertEqual(t, harness.API(t, s, cookie, http.MethodPost, "/api/v1/license/org-cert/refresh", map[string]any{}).Status, http.StatusNotFound, "refresh status")
			harness.Get(t, s, cookie, "/api/v1/license").RequireStatus(t, http.StatusOK)
			harness.IngestFixtureInto(t, s, tenant, "ctxobs", harness.IngestOptions{})

			rows := harness.One[int](t, `select (select count(*) from licensing.instance)::int
				+ (select count(*) from licensing.instance_license)::int
				+ (select count(*) from licensing.org_license)::int`)
			harness.AssertEqual(t, rows, 0, "licensing rows")
		})
	})
}
