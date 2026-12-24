//go:build integration

package license

import (
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestLicenseUnconfigured runs a deployment with no license key, no hub URL and no cert, behind https. It clears
// the licensing tables, so it is the last test of the package.
//
// The organization is on the free plan and can upgrade; only the action of a person calls the hub.
func TestLicenseUnconfigured(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"CTXFLOW_HUB_URL unset", map[string]string{}},
		{"CTXFLOW_HUB_URL empty", map[string]string{"CTXFLOW_HUB_URL": ""}},
	} {
		t.Run("a deployment with no license, "+tc.name, func(t *testing.T) {
			noLicense(t, tc.env)
		})
	}
}

// noLicense checks that the owner gets the free plan with a purchase link, that nothing calls the hub until the
// owner refreshes the organization cert, and that the only licensing row is the one of the instance.
func noLicense(t *testing.T, env map[string]string) {
	clearInstance(t)
	proxy := startProxyRecorder(t)
	vars := proxy.env()
	vars["CTXFLOW_BASE_URL"] = secureBaseURL
	maps.Copy(vars, env)
	s := harness.StartServer(t, harness.WithEnvMap(vars))
	tenant := harness.SeedTenant(t, "license-none")
	owner := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner})
	// Behind https the session cookie has the __Secure- prefix.
	cookie := harness.Credential{Cookie: "__Secure-" + owner.Cookie}

	r := harness.Get(t, s, cookie, "/api/v1/entitlements").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	body := r.Map(t)
	harness.Equal(t, "entitlements", [2]any{body["plan"], body["license"]}, [2]any{"free", nil})
	links := harness.Decode[hubLinks](t, r)
	harness.AssertSubstring(t, "purchase link", &links.PurchaseURL, publicHub+"/buy/org?")
	harness.Equal(t, "instance rows", harness.One[int](t, `select count(*)::int from licensing.instance`), 1)

	harness.Get(t, s, cookie, "/api/v1/license").RequireStatus(t, http.StatusOK)
	harness.IngestFixtureInto(t, s, tenant, "ctxobs", harness.IngestOptions{})

	// A call made in the background of a request has time to reach the proxy.
	time.Sleep(2 * time.Second)
	harness.Equal(t, "calls before a refresh", len(proxy.recorded()), 0)

	refresh := harness.Raw(t, s, http.MethodPost, "/api/v1/license/org-cert/refresh",
		map[string]string{"Cookie": cookie.Cookie, "Origin": secureBaseURL, "Content-Type": "application/json"}, []byte(`{}`))
	assertFailure(t, refresh, http.StatusBadGateway, "unreachable")
	harness.Equal(t, "calls on refresh", proxy.recorded(), []string{publicHubConnect})

	rows := harness.One[[]int32](t, `select array[(select count(*) from licensing.instance),
		(select count(*) from licensing.instance_license),
		(select count(*) from licensing.org_license)]::int[]`)
	harness.Equal(t, "instance, instance license and organization license rows", rows, []int32{1, 0, 0})
}
