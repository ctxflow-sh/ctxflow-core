//go:build integration

package license

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// routesByRole checks the license routes for the users of an organization that is not the instance admin, and for
// callers with no usable credential. Each case starts from a clean license (each).
func (c *certSuite) routesByRole(t *testing.T, w *harness.World, each func(*testing.T, string, func(*testing.T))) {
	c.adminRoutesRefused(t, w, each)
	c.orgCertRefreshRefused(t, w, each)
	c.reducedStatus(t, w, each)
	c.noUsableCredential(t, each)
}

func (c *certSuite) adminRoutesRefused(t *testing.T, w *harness.World, each func(*testing.T, string, func(*testing.T))) {
	for _, role := range harness.OrgRoles {
		for _, route := range []struct {
			path string
			body any
		}{
			{"/api/v1/license/activate", map[string]any{"key": "k"}},
			{"/api/v1/license/cert", map[string]any{"cert": "{}"}},
			{"/api/v1/license/renew", map[string]any{}},
		} {
			each(t, fmt.Sprintf("%s of an organization that is not the instance admin: %s is 403, nothing changed", role, route.path), func(t *testing.T) {
				c.accept(t, c.cert(t, nil))
				before := licensingDigest(t)
				beforeA := harness.SnapshotTenant(t, w.A.Tenant.TenantID)
				harness.AssertErrorCode(t, harness.API(t, c.s, w.A.As(role), http.MethodPost, route.path, route.body), http.StatusForbidden, "FORBIDDEN")
				harness.AssertEqual(t, licensingDigest(t), before, "licensing rows")
				harness.AssertUnchanged(t, w.A.Tenant.TenantID, beforeA)
			})
		}
	}
}

func (c *certSuite) orgCertRefreshRefused(t *testing.T, w *harness.World, each func(*testing.T, string, func(*testing.T))) {
	for _, role := range harness.OrgRoles[1:] {
		each(t, string(role)+" cannot refresh the org cert (owner only): 403, nothing changed", func(t *testing.T) {
			before := licensingDigest(t)
			harness.AssertErrorCode(t, harness.API(t, c.s, w.A.As(role), http.MethodPost, "/api/v1/license/org-cert/refresh", map[string]any{}), http.StatusForbidden, "FORBIDDEN")
			harness.AssertEqual(t, licensingDigest(t), before, "licensing rows")
		})
	}
}

func (c *certSuite) reducedStatus(t *testing.T, w *harness.World, each func(*testing.T, string, func(*testing.T))) {
	for _, role := range harness.OrgRoles {
		each(t, string(role)+" reads the reduced license status: canManage false, no instance fields", func(t *testing.T) {
			r := harness.Get(t, c.s, w.A.As(role), "/api/v1/license").RequireStatus(t, http.StatusOK)
			r.ValidateContract(t)
			body := r.Map(t)
			harness.AssertEqual(t, [2]any{body["canManage"], body["state"]}, [2]any{false, "unlicensed"}, "reduced status")
			for _, field := range []string{"instanceId", "lastRenewedAt", "keyFromEnv"} {
				if _, present := body[field]; present {
					t.Errorf("the reduced status holds %s", field)
				}
			}
		})
	}
}

func (c *certSuite) noUsableCredential(t *testing.T, each func(*testing.T, string, func(*testing.T))) {
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/license"}, {http.MethodPost, "/api/v1/license/activate"}, {http.MethodPost, "/api/v1/license/cert"},
		{http.MethodPost, "/api/v1/license/renew"}, {http.MethodPost, "/api/v1/license/org-cert/refresh"},
	}
	for _, r := range routes {
		each(t, r.method+" "+r.path+" with no credential and the exact Origin is 401 UNAUTHORIZED", func(t *testing.T) {
			headers := map[string]string{"Origin": c.s.BaseURL, "Content-Type": "application/json"}
			var body []byte
			if r.method == http.MethodPost {
				body = []byte("{}")
			}
			harness.AssertErrorCode(t, harness.Raw(t, c.s, r.method, r.path, headers, body), http.StatusUnauthorized, "UNAUTHORIZED")
		})
	}
	for _, r := range routes {
		each(t, r.method+" "+r.path+" with an invalid Bearer credential is 401", func(t *testing.T) {
			var body any
			if r.method == http.MethodPost {
				body = map[string]any{}
			}
			harness.AssertEqual(t, harness.API(t, c.s, harness.Bearer("not-a-credential"), r.method, r.path, body).Status, http.StatusUnauthorized, "status")
		})
	}
}
