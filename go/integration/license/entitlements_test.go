//go:build integration

// Package license tests the entitlements of an organization: the plan, the paid features and the named limits, from the
// environment, from an instance cert and from the certs of an organization.
package license

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// feature and the two routes are of the test build (go/internal/testbuild).
	feature   = "ctxflow_test_paid_feature"
	paidRoute = "/api/_test/paid-feature"
	// paidOperation is a huma operation gated on the same feature.
	paidOperation = "/api/v1/_test/paid-operation"
	limitRoute    = "/api/_test/limit"
	day           = 86_400 * time.Second
	// instanceAdminEmail is the verified email of the user of tenant A, listed as the instance admin of the server.
	instanceAdminEmail = "ent-instance-admin@example.test"
	notAMember         = "Not a member of the active organization"
)

// entitlementsBody is the body of GET /api/v1/entitlements (InstanceEntitlementsBody); the JSON names match the
// fields case-insensitively.
type entitlementsBody struct {
	Plan     string
	Features []featureBody
	// Limits are the named limits that have a value; one that is absent has no limit.
	Limits  map[string]float64
	License *licenseBody
}

type featureBody struct{ Name, Label string }

type licenseBody struct {
	Scope, Plan, State string
	Exp, SubEnd        float64
}

// withoutDates is the body with the dates of the license zeroed, after checking that they are set: a test cannot know
// the dates of a cert it did not sign.
func (e entitlementsBody) withoutDates(t *testing.T) entitlementsBody {
	t.Helper()
	if e.License != nil {
		if e.License.Exp == 0 || e.License.SubEnd == 0 {
			t.Errorf("license without dates: %+v", e.License)
		}
		l := *e.License
		l.Exp, l.SubEnd = 0, 0
		e.License = &l
	}
	return e
}

// freeNoLimits is what an instance with no named limit configured and no cert answers: only the limits that have a
// default (verify.per_day, score_fields.max, model_tests.per_day, model_lists.per_day, alert_tests.per_day, alert_deliveries.per_day, eval_run_turns.max,
// annotation_queues.max, annotation_queues_total.max, annotation_queue_items.max, model_prices.max, spans.warn_percent) appear, with their effective value.
var freeNoLimits = entitlementsBody{Plan: "free", Features: []featureBody{}, Limits: map[string]float64{"verify.per_day": 20, "audit.retention_days": 90, "score_fields.max": 50, "model_tests.per_day": 100, "model_lists.per_day": 500, "alert_tests.per_day": 100, "alert_deliveries.per_day": 1000, "eval_run_turns.max": 1000, "annotation_queues.max": 50, "annotation_queues_total.max": 500, "annotation_queue_items.max": 5000, "model_prices.max": 500, "spans.warn_percent": 80}}

// entSuite is what the cases of TestEntitlements share.
type entSuite struct {
	// plain has the named limits unset and no cert; limited has them set (and the test keyring for org certs).
	plain, limited *harness.Server
	// plainCookie and limitedCookie are sessions of one tenant, on each of the two.
	plainCookie, limitedCookie harness.Credential
	// licensed has a license stub and the test keyring (the license cases).
	licensed *harness.Server
	stub     *harness.LicenseStub
	key      harness.CertKey
	// A and B are two tenants of the licensed server; cookieA is its instance admin.
	tenantA, tenantB harness.Tenant
	cookieA, cookieB harness.Credential
	instanceID       string
}

func TestEntitlements(t *testing.T) {
	es := &entSuite{key: harness.NewCertKey(t)}
	es.setUp(t)
	t.Run("entitlements over HTTP", es.overHTTP)
	t.Run("entitlements with a license cert over HTTP", es.withCert)
	t.Run("license limits replace the configured ones, name by name", es.licenseLimits)
	t.Run("named limits at boot", func(t *testing.T) {
		t.Run("Node does not boot with an invalid named-limit value", es.invalidLimitAtBoot)
		t.Run("Node does not boot with a spans.warn_percent outside 1..100", es.warnPercentAtBoot)
		t.Run("spans.warn_percent from the environment sets warnAt", es.warnPercentFromEnv)
	})
	t.Run("metered-plan signal on GET /usage", es.meteredSignal)
	t.Run("MCP getUsage returns metered and warnAt", es.mcpGetUsage)
	t.Run("entitlements read by role (contract getEntitlements)", es.byRole)
}

func (es *entSuite) setUp(t *testing.T) {
	es.plain = harness.StartServer(t)
	es.limited = harness.StartServer(t, harness.WithEnvMap(map[string]string{
		"CTXFLOW_LIMITS_SPANS_PER_MONTH":       "1000",
		"CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR": "1.5",
		"CTXFLOW_LIMITS_EXPORT_PER_DAY":        "3",
		// The org certs of the license limits cases: read at every request, signed with the key.
		"CTXFLOW_LICENSE_CACHE_SECONDS":      "0",
		"CTXFLOW_ENTITLEMENTS_CACHE_SECONDS": "0",
	}), harness.WithTrustedKeys(es.key.Trusted()))
	tenant := harness.SeedTenant(t, "ent")
	es.plainCookie = harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	es.limitedCookie = harness.Credential{Cookie: harness.SeedSession(t, tenant)}

	es.stub = harness.StartLicenseStub(t)
	es.licensed = harness.StartServer(t, harness.WithEnvMap(map[string]string{
		"CTXFLOW_LICENSE_CACHE_SECONDS":      "0",
		"CTXFLOW_HUB_URL":                    es.stub.BaseURL,
		"CTXFLOW_ENTITLEMENTS_CACHE_SECONDS": "0",
		"CTXFLOW_INSTANCE_ADMINS":            instanceAdminEmail,
		// The free plan takes its limits from the named-limit env vars; the cert replaces them.
		"CTXFLOW_LIMITS_EXPORT_PER_DAY": "7",
	}), harness.WithTrustedKeys(es.key.Trusted(), es.stub.Trusted()))
	es.tenantA, es.tenantB = harness.SeedTenant(t, "ent-a"), harness.SeedTenant(t, "ent-b")
	es.cookieA = harness.Credential{Cookie: harness.SeedMember(t, es.tenantA, harness.MemberOpts{Role: harness.RoleOwner, Email: instanceAdminEmail}).Cookie}
	es.cookieB = harness.Credential{Cookie: harness.SeedSession(t, es.tenantB)}
	status := harness.GetJSON[struct{ InstanceID string }](t, es.licensed, es.cookieA, "/api/v1/license")
	es.instanceID = status.InstanceID
}

// entitlements reads GET /api/v1/entitlements as cred on s, checks the body against the spec and returns it.
func entitlements(t *testing.T, s *harness.Server, cred harness.Credential) entitlementsBody {
	t.Helper()
	return harness.OK[entitlementsBody](t, harness.Get(t, s, cred, "/api/v1/entitlements")).withoutDates(t)
}

// assertRefusal checks a refused request: the status and the data of the error envelope.
func assertRefusal(t *testing.T, r harness.Resp, status int, data map[string]any) {
	t.Helper()
	harness.Equal(t, "refusal data", harness.AssertEnvelope(t, r, status).Data, data)
}

// notLicensed is the data of the 403 a paid route answers without the feature.
var notLicensed = map[string]any{"code": "feature_not_licensed", "feature": feature}

func limitReached(limit string, limitMax float64) map[string]any {
	return map[string]any{"code": "limit_reached", "limit": limit, "max": limitMax}
}

// assertNotAMember checks that a user who left the active organization is refused.
func assertNotAMember(t *testing.T, r harness.Resp) {
	t.Helper()
	e := harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
	harness.Equal(t, "message", e.Message, notAMember)
}

func (es *entSuite) overHTTP(t *testing.T) {
	t.Run("free plan: limits come from the named-limit env vars, a limit with a default always, the others only when set", func(t *testing.T) {
		harness.Equal(t, "plain", entitlements(t, es.plain, es.plainCookie), freeNoLimits)
		limited := freeNoLimits
		limited.Limits = map[string]float64{"spans.per_month": 1000, "spans.hard_cap_factor": 1.5, "export.per_day": 3, "verify.per_day": 20, "audit.retention_days": 90, "score_fields.max": 50, "model_tests.per_day": 100, "model_lists.per_day": 500, "alert_tests.per_day": 100, "alert_deliveries.per_day": 1000, "eval_run_turns.max": 1000, "annotation_queues.max": 50, "annotation_queues_total.max": 500, "annotation_queue_items.max": 5000, "model_prices.max": 500, "spans.warn_percent": 80}
		harness.Equal(t, "limited", entitlements(t, es.limited, es.limitedCookie), limited)
	})
	t.Run("requireFeature fails closed: 403 feature_not_licensed on the free plan", func(t *testing.T) {
		assertRefusal(t, harness.Get(t, es.plain, es.plainCookie, paidRoute), http.StatusForbidden, notLicensed)
		assertRefusal(t, harness.Get(t, es.plain, es.plainCookie, paidOperation), http.StatusForbidden, notLicensed)
	})
	t.Run("checkLimit: 409 limit_reached from the limit on, through the test-build route", func(t *testing.T) {
		at := func(s *harness.Server, cred harness.Credential, current int) harness.Resp {
			return harness.Get(t, s, cred, limitRoute+"?limit=export.per_day&current="+strconv.Itoa(current))
		}
		harness.Equal(t, "below the limit", at(es.limited, es.limitedCookie, 2).Status, http.StatusOK)
		assertRefusal(t, at(es.limited, es.limitedCookie, 3), http.StatusConflict, limitReached("export.per_day", 3))
		// An unset limit never refuses.
		harness.Equal(t, "unset limit", at(es.plain, es.plainCookie, 99).Status, http.StatusOK)
	})
	t.Run("a user who is not a member of the active org gets 403 on /api/v1/entitlements and on a gated route", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "ent-removed")
		harness.SeedSession(t, tenant) // the owner the organization must keep
		// One session per route: the first refusal clears the active org of its session.
		sessions := []string{
			harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember}).Cookie,
			harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember}).Cookie,
		}
		harness.Exec(t, `delete from member where organization_id = $1 and role = 'member'`, tenant.TenantID)
		for i, path := range []string{"/api/v1/entitlements", paidRoute} {
			assertNotAMember(t, harness.Get(t, es.plain, harness.Credential{Cookie: sessions[i]}, path))
		}
	})
}

func (es *entSuite) invalidLimitAtBoot(t *testing.T) {
	got := harness.StartRefused(t, harness.WithEnv("CTXFLOW_LIMITS_EXPORT_PER_DAY", "not-a-number"))
	if got.Code == 0 {
		t.Error("the server booted with an invalid named limit")
	}
	if !strings.Contains(got.Output, "CTXFLOW_LIMITS_EXPORT_PER_DAY must be") {
		t.Errorf("the output does not name the variable: %s", got.Output)
	}
}

func (es *entSuite) byRole(t *testing.T) {
	w := harness.SeedWorld(t, es.plain)
	for _, role := range harness.OrgRoles {
		t.Run(string(role)+" of the org reads the free plan with no features, and nothing changes", func(t *testing.T) {
			before := harness.SnapshotTenant(t, w.A.Tenant.TenantID)
			got := entitlements(t, es.plain, harness.Credential{Cookie: w.A.Cookies[role]})
			harness.Equal(t, "plan", [3]any{got.Plan, len(got.Features), got.License == nil}, [3]any{"free", 0, true})
			harness.AssertUnchanged(t, w.A.Tenant.TenantID, before)
		})
	}
	t.Run("answers the free plan with no features to a user with no organization", func(t *testing.T) {
		got := entitlements(t, es.plain, harness.Credential{Cookie: harness.SeedUser(t).Cookie})
		harness.Equal(t, "plan", [2]any{got.Plan, len(got.Features)}, [2]any{"free", 0})
	})
	t.Run("answers 401 UNAUTHORIZED with no session", func(t *testing.T) {
		harness.AssertCode(t, harness.Raw(t, es.plain, http.MethodGet, "/api/v1/entitlements", nil, nil), http.StatusUnauthorized, "UNAUTHORIZED")
	})
}
