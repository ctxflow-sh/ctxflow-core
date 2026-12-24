//go:build integration

package license

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestLicenseUnconfigured runs a deployment with no license key, no hub URL and no cert. It clears the
// licensing tables, so it is the last test of the package.
//
// With no license source there is no license call and no row.
func TestLicenseUnconfigured(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"CTXFLOW_HUB_URL unset", map[string]string{}},
		{"CTXFLOW_HUB_URL empty", map[string]string{"CTXFLOW_HUB_URL": ""}},
	} {
		t.Run("a deployment with no license source, "+tc.name, func(t *testing.T) {
			noLicenseSource(t, tc.env)
		})
	}
}

// noLicenseSource checks that the deployment reports no license source, refuses the org cert refresh, writes
// nothing and calls nobody.
func noLicenseSource(t *testing.T, env map[string]string) {
	clearInstance(t)
	proxy := startProxyRecorder(t)
	s := harness.StartServer(t, harness.WithEnvMap(proxy.env()), harness.WithEnvMap(env))
	tenant := harness.SeedTenant(t, "license-none")
	cookie := harness.Credential{Cookie: harness.SeedSession(t, tenant)}

	r := harness.Get(t, s, cookie, "/api/v1/entitlements").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	body := r.Map(t)
	harness.Equal(t, "entitlements", [3]any{body["plan"], body["license"], body["licenseSource"]}, [3]any{"free", nil, false})

	harness.Equal(t, "refresh status", harness.API(t, s, cookie, http.MethodPost, "/api/v1/license/org-cert/refresh", map[string]any{}).Status, http.StatusNotFound)
	harness.Get(t, s, cookie, "/api/v1/license").RequireStatus(t, http.StatusOK)
	harness.IngestFixtureInto(t, s, tenant, "ctxobs", harness.IngestOptions{})

	// A call made in the background of a request has time to reach the proxy.
	time.Sleep(2 * time.Second)
	harness.Equal(t, "outgoing calls", len(proxy.recorded()), 0)
	rows := harness.One[int](t, `select (select count(*) from licensing.instance)::int
		+ (select count(*) from licensing.instance_license)::int
		+ (select count(*) from licensing.org_license)::int`)
	harness.Equal(t, "licensing rows", rows, 0)
}
