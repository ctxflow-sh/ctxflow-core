//go:build integration

package license

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// usageBody is the body of GET /api/v1/usage.
type usageBody struct {
	Month   string `json:"month"`
	Spans   int    `json:"spans"`
	Quota   *int   `json:"quota"`
	HardCap *int   `json:"hardCap"`
	Metered bool   `json:"metered"`
	WarnAt  *int   `json:"warnAt"`
}

const meteredFeature = "spans_metered"

// certTenant is a new tenant, its owner session and an org cert made from over, pushed. The limited server (env quota
// 1000, factor 1.5) reads it.
func (es *entSuite) certTenant(t *testing.T, label string, over map[string]any) (harness.Tenant, harness.Credential) {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	cookie := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	harness.Equal(t, "push", es.pushOrgCert(t, es.orgCert(tenant.TenantID, over)).Status, http.StatusOK)
	return tenant, cookie
}

func (es *entSuite) usage(t *testing.T, cred harness.Credential) usageBody {
	t.Helper()
	r := harness.Get(t, es.limited, cred, "/api/v1/usage").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[usageBody](t, r)
}

// ingestSpans posts n one-span requests and returns the statuses.
func (es *entSuite) ingestSpans(t *testing.T, tenant harness.Tenant, n int) []int {
	t.Helper()
	var statuses []int
	for range n {
		statuses = append(statuses, harness.PostTraces(t, es.limited, tenant.Secret, oneSpan).Status)
	}
	return statuses
}

func (es *entSuite) meteredSignal(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"free cert with a hard cap factor of 1: 429 once the month reaches the quota, not metered, warning at 80 percent", es.freeHardCap},
		{"cert with the metered feature: no 429 for volume whether the factor comes from the cert or from the environment", es.meteredNoRefusal},
		{"warnAt follows spans.warn_percent of the cert, null turns the warning off, no quota gives none", es.warnVariants},
	} {
		t.Run(c.name, func(t *testing.T) {
			harness.ResetLicenses(t)
			c.run(t)
		})
	}
	t.Run("a metered organization lists the paid feature in its entitlements", func(t *testing.T) {
		harness.ResetLicenses(t)
		_, cookie := es.certTenant(t, "metered-ent", map[string]any{"features": []string{meteredFeature}})
		got := entitlements(t, es.limited, cookie)
		harness.Equal(t, "features", got.Features, []featureBody{{Name: meteredFeature, Label: "Metered span billing"}})
	})
	t.Run("another organization is not metered by this cert", func(t *testing.T) {
		harness.ResetLicenses(t)
		es.certTenant(t, "metered-other", map[string]any{"features": []string{meteredFeature}})
		other := harness.SeedTenant(t, "metered-other-free")
		cookie := harness.Credential{Cookie: harness.SeedSession(t, other)}
		got := es.usage(t, cookie)
		harness.Equal(t, "usage", [3]any{got.Metered, got.Quota, got.WarnAt}, [3]any{false, new(1000), new(800)})
	})
}

func (es *entSuite) freeHardCap(t *testing.T) {
	tenant, cookie := es.certTenant(t, "free-cap", map[string]any{
		"features": []string{}, "limits": map[string]any{"spans.per_month": 7, "spans.hard_cap_factor": 1},
	})
	before := harness.SnapshotTenant(t, tenant.TenantID)
	harness.Equal(t, "usage before", es.usage(t, cookie).Spans, 0)
	harness.AssertUnchanged(t, tenant.TenantID, before)

	statuses := es.ingestSpans(t, tenant, 8)
	harness.Equal(t, "statuses", statuses, []int{200, 200, 200, 200, 200, 200, 200, 429})
	got := es.usage(t, cookie)
	harness.Equal(t, "usage", got, usageBody{Month: got.Month, Spans: 7, Quota: new(7), HardCap: new(7), Metered: false, WarnAt: new(6)})
	counted := harness.One[int](t, `select sum(spans)::int from usage_counter where tenant_id = $1`, tenant.TenantID)
	harness.Equal(t, "usage_counter spans", counted, 7)
}

func (es *entSuite) meteredNoRefusal(t *testing.T) {
	for _, c := range []struct {
		name   string
		limits map[string]any
	}{
		{"factor in the cert", map[string]any{"spans.per_month": 3, "spans.hard_cap_factor": 1}},
		{"factor in the environment", map[string]any{"spans.per_month": 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tenant, cookie := es.certTenant(t, "metered-cap", map[string]any{"features": []string{meteredFeature}, "limits": c.limits})
			statuses := es.ingestSpans(t, tenant, 9)
			harness.Equal(t, "statuses", statuses, []int{200, 200, 200, 200, 200, 200, 200, 200, 200})
			got := es.usage(t, cookie)
			harness.Equal(t, "usage", got, usageBody{Month: got.Month, Spans: 9, Quota: new(3), HardCap: nil, Metered: true, WarnAt: nil})
			counted := harness.One[int](t, `select sum(spans)::int from usage_counter where tenant_id = $1`, tenant.TenantID)
			harness.Equal(t, "usage_counter spans", counted, 9)
		})
	}
}

func (es *entSuite) warnVariants(t *testing.T) {
	for _, c := range []struct {
		name   string
		limits map[string]any
		want   usageBody
		// warnLimit is the effective spans.warn_percent that GET /entitlements reports (absent when null).
		warnLimit *float64
	}{
		{"percent set by the cert", map[string]any{"spans.per_month": 7, "spans.warn_percent": 50}, usageBody{Quota: new(7), WarnAt: new(4)}, new(float64(50))},
		{"percent 100 warns at the quota", map[string]any{"spans.per_month": 7, "spans.warn_percent": 100}, usageBody{Quota: new(7), WarnAt: new(7)}, new(float64(100))},
		{"percent 1 rounds up", map[string]any{"spans.per_month": 7, "spans.warn_percent": 1}, usageBody{Quota: new(7), WarnAt: new(1)}, new(float64(1))},
		{"percent null turns the warning off", map[string]any{"spans.per_month": 7, "spans.warn_percent": nil}, usageBody{Quota: new(7)}, nil},
		{"default 80 when the cert does not set it", map[string]any{"spans.per_month": 7}, usageBody{Quota: new(7), WarnAt: new(6)}, new(float64(80))},
		{"no quota: no warning", map[string]any{"spans.per_month": nil, "spans.warn_percent": 50}, usageBody{WarnAt: nil}, new(float64(50))},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The factor is lifted so that the hard cap does not enter the case.
			c.limits["spans.hard_cap_factor"] = nil
			_, cookie := es.certTenant(t, "warn", map[string]any{"features": []string{}, "limits": c.limits})
			got := es.usage(t, cookie)
			c.want.Month = got.Month
			harness.Equal(t, "usage", got, c.want)
			limits := entitlements(t, es.limited, cookie).Limits
			value, ok := limits["spans.warn_percent"]
			harness.Equal(t, "effective warn_percent", [2]any{ok, value}, [2]any{c.warnLimit != nil, zero(c.warnLimit)})
		})
	}
}

func zero(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// warnPercentAtBoot checks that an env value outside 1..100 stops the start and names the variable.
func (es *entSuite) warnPercentAtBoot(t *testing.T) {
	for _, value := range []string{"0", "101", "-5", "50.5", "abc"} {
		t.Run(value, func(t *testing.T) {
			got := harness.StartRefused(t, harness.WithEnv("CTXFLOW_LIMITS_SPANS_WARN_PERCENT", value))
			if got.Code == 0 {
				t.Error("the server booted with an invalid spans.warn_percent")
			}
			if !strings.Contains(got.Output, "CTXFLOW_LIMITS_SPANS_WARN_PERCENT") {
				t.Errorf("the output does not name the variable: %s", got.Output)
			}
		})
	}
}

// warnPercentFromEnv checks the env value moves warnAt and the effective limit, for an organization with a quota.
func (es *entSuite) warnPercentFromEnv(t *testing.T) {
	s := harness.StartServer(t, harness.WithEnvMap(map[string]string{
		"CTXFLOW_LIMITS_SPANS_PER_MONTH": "10", "CTXFLOW_LIMITS_SPANS_WARN_PERCENT": "25",
	}))
	cookie := harness.Credential{Cookie: harness.SeedSession(t, harness.SeedTenant(t, "warn-env"))}
	r := harness.Get(t, s, cookie, "/api/v1/usage").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	got := harness.Decode[usageBody](t, r)
	harness.Equal(t, "usage", [3]any{got.Quota, got.WarnAt, got.Metered}, [3]any{new(10), new(3), false})
	harness.Equal(t, "effective", entitlements(t, s, cookie).Limits["spans.warn_percent"], 25.0)
}

// mcpGetUsage checks that the MCP tool getUsage returns metered and warnAt, for a metered and for a free organization.
func (es *entSuite) mcpGetUsage(t *testing.T) {
	harness.ResetLicenses(t)
	w := harness.SeedWorld(t, es.limited)
	harness.Equal(t, "push", es.pushOrgCert(t, es.orgCert(w.A.Tenant.TenantID, map[string]any{
		"features": []string{meteredFeature}, "limits": map[string]any{"spans.per_month": 5},
	})).Status, http.StatusOK)
	es.checkUsageDocs(t, w)
	for _, c := range []struct {
		name string
		org  harness.WorldOrg
		want usageBody
	}{
		{"metered", w.A, usageBody{Quota: new(5), HardCap: nil, Metered: true, WarnAt: nil}},
		{"free", w.B, usageBody{Quota: new(1000), HardCap: new(1500), Metered: false, WarnAt: new(800)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			key := c.org.ServiceKeys[harness.RoleAdmin].Secret
			got := harness.ToolJSON[usageBody](t, harness.CallTool(t, es.limited, key, "getUsage", map[string]any{}))
			c.want.Month = got.Month
			harness.Equal(t, "tool answer", got, c.want)
			rest := harness.Decode[usageBody](t, harness.Get(t, es.limited, harness.Bearer(key), "/api/v1/usage").RequireStatus(t, http.StatusOK))
			harness.Equal(t, "REST answer", rest, got)
		})
	}
}

// checkUsageDocs checks that the getUsage tool description and the usage schema of the API document explain the fields.
func (es *entSuite) checkUsageDocs(t *testing.T, w *harness.World) {
	t.Helper()
	// The tool description (tools/list) explains the new fields.
	for _, tool := range harness.ListTools(t, es.limited, w.A.ServiceKeys[harness.RoleAdmin].Secret) {
		if tool.Name != "getUsage" {
			continue
		}
		for _, field := range []string{"metered", "warnAt"} {
			if !strings.Contains(tool.Description, field) {
				t.Errorf("the getUsage tool description does not mention %s: %q", field, tool.Description)
			}
		}
	}
	es.checkUsageSchema(t, w)
}

// checkUsageSchema checks that the usage schema of the API document describes the fields.
func (es *entSuite) checkUsageSchema(t *testing.T, w *harness.World) {
	t.Helper()
	doc := harness.Decode[struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct{ Description string }
			}
		}
	}](t, harness.Get(t, es.limited, w.A.As(harness.RoleViewer), "/api/v1/openapi.json").RequireStatus(t, http.StatusOK))
	found := false
	for _, schema := range doc.Components.Schemas {
		if _, ok := schema.Properties["warnAt"]; !ok {
			continue
		}
		found = true
		for _, field := range []string{"metered", "warnAt", "hardCap"} {
			if schema.Properties[field].Description == "" {
				t.Errorf("the usage schema has no description for %s", field)
			}
		}
	}
	if !found {
		t.Error("no schema with warnAt in the API document")
	}
}
