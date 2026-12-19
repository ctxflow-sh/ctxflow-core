//go:build integration

package retention

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func (f *textSuite) projectSettings(t *testing.T) {
	w := harness.SeedWorld(t, f.s)
	t.Run("roles on PATCH settings", func(t *testing.T) { f.settingsRoles(t, w) })
	t.Run("another organization's project is 404 and neither organization changes", func(t *testing.T) { f.settingsOtherOrganization(t, w) })
	t.Run("invalid input gets 400 VALIDATION and writes nothing", func(t *testing.T) { f.settingsInvalid(t, w) })
	t.Run("refuses a retention above retention.max_days with 409 LIMIT_EXCEEDED and accepts the maximum", f.settingsOverMax)
}

// settingsRoles checks what each credential gets on PATCH settings, and that a refusal changes nothing.
func (f *textSuite) settingsRoles(t *testing.T, w *harness.World) {
	for _, c := range []struct {
		name   string
		status int
		code   string
	}{
		{"cookie:owner", http.StatusOK, ""},
		{"cookie:admin", http.StatusOK, ""},
		{"cookie:member", http.StatusForbidden, "FORBIDDEN"},
		{"cookie:viewer", http.StatusForbidden, "FORBIDDEN"},
		{"service-key:admin", http.StatusOK, ""},
		{"personal-token:owner", http.StatusOK, ""},
		{"service-key:viewer", http.StatusForbidden, "FORBIDDEN"},
		{"service-key:member", http.StatusForbidden, "FORBIDDEN"},
		{"ingest-key", http.StatusUnauthorized, "UNAUTHORIZED"},
	} {
		t.Run(c.name+" gets "+http.StatusText(c.status), func(t *testing.T) {
			before := harness.SnapshotTenant(t, w.A.Tenant.TenantID)
			r := f.patchSettings(t, harness.CredentialNamed(t, w.A, c.name), w.A.Tenant.ProjectID, map[string]any{"textRetentionDays": 30})
			if c.status == http.StatusOK {
				harness.Equal(t, "answer", harness.OKExact[textSettings](t, r), textSettings{StoreText: true, TextRetentionDays: 30})
				return
			}
			harness.AssertDefined(t, r, c.status, c.code)
			harness.AssertUnchanged(t, w.A.Tenant.TenantID, before)
		})
	}
}

func (f *textSuite) settingsOtherOrganization(t *testing.T, w *harness.World) {
	before := harness.SnapshotWorld(t, w)
	r := f.patchSettings(t, w.A.As(harness.RoleOwner), w.B.Tenant.ProjectID, map[string]any{"storeText": false})
	harness.AssertDefined(t, r, http.StatusNotFound, "NOT_FOUND")
	before.AssertUnchanged(t, w)
}

func (f *textSuite) settingsInvalid(t *testing.T, w *harness.World) {
	for _, c := range []struct {
		name string
		body map[string]any
	}{
		{"empty body", map[string]any{}},
		{"storeText not a boolean", map[string]any{"storeText": "yes"}},
		{"retention not an integer", map[string]any{"textRetentionDays": 1.5}},
		{"retention 0", map[string]any{"textRetentionDays": 0}},
		{"retention 3651", map[string]any{"textRetentionDays": 3651}},
		{"retention a string", map[string]any{"textRetentionDays": "7"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := harness.SnapshotTenant(t, w.A.Tenant.TenantID)
			r := f.patchSettings(t, w.A.As(harness.RoleOwner), w.A.Tenant.ProjectID, c.body)
			harness.AssertDefined(t, r, http.StatusBadRequest, "VALIDATION")
			harness.AssertUnchanged(t, w.A.Tenant.TenantID, before)
		})
	}
}

func (f *textSuite) settingsOverMax(t *testing.T) {
	capped := harness.StartServer(t, harness.WithEnv("CTXFLOW_LIMITS_RETENTION_MAX_DAYS", "100"))
	w := harness.SeedWorld(t, capped)
	owner := w.A.As(harness.RoleOwner)
	projectID := w.A.Tenant.ProjectID
	patch := func(days int) harness.Resp {
		return harness.API(t, capped, owner, http.MethodPatch, settingsPath(projectID), map[string]any{"textRetentionDays": days})
	}
	before := harness.SnapshotTenant(t, w.A.Tenant.TenantID)
	over := harness.AssertDefined(t, patch(101), http.StatusConflict, "LIMIT_EXCEEDED")
	harness.Equal(t, "limit data", over.Data, map[string]any{"code": "limit_reached", "limit": "retention.max_days", "max": float64(100)})
	harness.AssertUnchanged(t, w.A.Tenant.TenantID, before)
	harness.Equal(t, "answer at the maximum", harness.OKExact[textSettings](t, patch(100)), textSettings{StoreText: true, TextRetentionDays: 100})
	project := harness.OK[textSettings](t, harness.Get(t, capped, owner, "/api/v1/projects/"+projectID))
	harness.Equal(t, "retention of the project", project.TextRetentionDays, 100)
}
