//go:build integration

package license

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// freeLicensed is the free plan of the server: its limits come from the environment.
var freeLicensed = entitlementsBody{
	Plan: "free", Features: []featureBody{}, Limits: map[string]float64{"export.per_day": 7, "verify.per_day": 20, "audit.retention_days": 90, "score_fields.max": 50, "model_tests.per_day": 100, "model_lists.per_day": 500, "alert_tests.per_day": 100, "alert_deliveries.per_day": 1000, "eval_run_turns.max": 1000, "annotation_queues.max": 50, "annotation_queues_total.max": 500, "annotation_queue_items.max": 5000, "model_prices.max": 500, "spans.warn_percent": 80},
}

var paidFeatures = []featureBody{{Name: feature, Label: "Test paid feature"}}

// makeCert signs a cert of this instance with the key of the suite; over replaces fields of the payload.
func (es *entSuite) makeCert(over map[string]any) string {
	now := time.Now()
	payload := map[string]any{
		"v": 1, "license_id": "lic_ent", "scope": "instance", "instance_id": es.instanceID, "plan": "paid",
		"features": []string{feature}, "limits": map[string]any{},
		"iat": now.Add(-100 * time.Second).Unix(), "exp": now.Add(10 * day).Unix(), "sub_end": now.Add(300 * day).Unix(),
	}
	maps.Copy(payload, over)
	return es.key.Sign(payload)
}

// orgCert is a cert for org (this instance unless over says otherwise).
func (es *entSuite) orgCert(org string, over map[string]any) string {
	cert := map[string]any{"scope": "org", "org_id": org}
	maps.Copy(cert, over)
	return es.makeCert(cert)
}

func (es *entSuite) pasteCert(t *testing.T, cert string) {
	t.Helper()
	r := harness.API(t, es.licensed, es.cookieA, http.MethodPost, "/api/v1/license/cert", map[string]any{"cert": cert})
	harness.Equal(t, "paste", r.Status, http.StatusOK)
}

// pushOrgCert is the push of the hub: no session, no origin; the signature is the credential.
func (es *entSuite) pushOrgCert(t *testing.T, cert string) harness.Resp {
	t.Helper()
	body, err := json.Marshal(map[string]string{"cert": cert})
	if err != nil {
		t.Fatal(err)
	}
	return harness.Raw(t, es.licensed, http.MethodPost, "/api/license/org-cert", map[string]string{"Content-Type": "application/json"}, body)
}

// paid reads the paid route; the paid operation (huma) must answer the same status and body.
func (es *entSuite) paid(t *testing.T, cred harness.Credential) harness.Resp {
	t.Helper()
	route := harness.Get(t, es.licensed, cred, paidRoute)
	op := harness.Get(t, es.licensed, cred, paidOperation)
	harness.Equal(t, "paid operation status", op.Status, route.Status)
	if op.Status == http.StatusOK {
		harness.Equal(t, "paid operation body", op.Map(t), map[string]any{"ok": true})
	} else {
		assertRefusal(t, op, http.StatusForbidden, notLicensed)
	}
	return route
}

func (es *entSuite) expectNotLicensed(t *testing.T, cred harness.Credential) {
	t.Helper()
	assertRefusal(t, es.paid(t, cred), http.StatusForbidden, notLicensed)
}

func (es *entSuite) licensedBody(t *testing.T, cred harness.Credential) entitlementsBody {
	t.Helper()
	return entitlements(t, es.licensed, cred)
}

// paidBody is what an organization with the paid feature reads.
func paidBody(limits map[string]float64, scope string) entitlementsBody {
	return entitlementsBody{
		Plan: "paid", Features: paidFeatures, Limits: limits,
		License: &licenseBody{Scope: scope, Plan: "paid", State: "active"},
	}
}

// resetLicenses empties the license tables, so that each case starts with no cert.
func resetLicenses(t *testing.T) {
	t.Helper()
	for _, table := range []string{"instance_license", "license_iat_seen", "org_license"} {
		harness.Exec(t, `delete from licensing.`+table)
	}
}

func orgLicenseCount(t *testing.T) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from licensing.org_license`)
}

// reason is the reason a refused cert carries.
func reason(t *testing.T, r harness.Resp, status int) string {
	t.Helper()
	reason, _ := harness.AssertEnvelope(t, r, status).Data["reason"].(string)
	return reason
}

func (es *entSuite) withCert(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"self-hosted: 403 without a cert, 200 with an instance cert, for every org", es.instanceCert},
		{"self-hosted: a cert in grace still opens the paid route, a cert past the grace does not", es.certGrace},
		{"requires a session", es.certRequiresSession},
		{"org cert: the hub pushes an org cert, and only that org gets the feature", es.orgCertPushed},
		{"org cert: the owner pulls the org cert, a member cannot, and a cert of another org is refused", es.orgCertPulled},
		{"org cert: an org cert for an unknown org, another instance or the wrong scope is rejected", es.orgCertRejected},
		{"org cert: a chunked push over 64 KiB gets 413 and the server stays up", es.chunkedPush},
		{"org cert: an org cert older than the stored one is refused, for the same license and for another", es.olderCert},
		{"org cert: a removed member gets the requirePermission error, not the org plan", es.removedMember},
	} {
		t.Run(c.name, func(t *testing.T) {
			resetLicenses(t)
			c.run(t)
		})
	}
}

func (es *entSuite) instanceCert(t *testing.T) {
	es.expectNotLicensed(t, es.cookieA)
	harness.Equal(t, "free", es.licensedBody(t, es.cookieA), freeLicensed)
	es.pasteCert(t, es.makeCert(map[string]any{"limits": map[string]any{"spans.per_month": 5000, "unknown_limit": 9}}))
	res := es.paid(t, es.cookieA)
	harness.Equal(t, "paid route", [2]any{res.Status, res.Map(t)}, [2]any{200, map[string]any{"ok": true}})
	harness.Equal(t, "paid route of another org", es.paid(t, es.cookieB).Status, http.StatusOK)
	// The cert's value for a name it sets, the configured one (or the default) for the rest.
	harness.Equal(t, "paid", es.licensedBody(t, es.cookieA), paidBody(map[string]float64{"spans.per_month": 5000, "export.per_day": 7, "verify.per_day": 20, "audit.retention_days": 90, "score_fields.max": 50, "model_tests.per_day": 100, "model_lists.per_day": 500, "alert_tests.per_day": 100, "alert_deliveries.per_day": 1000, "eval_run_turns.max": 1000, "annotation_queues.max": 50, "annotation_queues_total.max": 500, "annotation_queue_items.max": 5000, "model_prices.max": 500, "spans.warn_percent": 80}, "instance"))
}

// certGrace moves exp into the 14 days of grace, then past them: the paid route follows the entitlements read back.
func (es *entSuite) certGrace(t *testing.T) {
	nowSec := time.Now().Unix()
	es.pasteCert(t, es.makeCert(map[string]any{"iat": nowSec - 10*daySeconds, "exp": nowSec - daySeconds}))
	harness.Equal(t, "paid route in grace", es.paid(t, es.cookieA).Status, http.StatusOK)
	harness.Equal(t, "paid route in grace, another org", es.paid(t, es.cookieB).Status, http.StatusOK)
	inGrace := es.licensedBody(t, es.cookieA)
	harness.Equal(t, "in grace", [3]any{inGrace.Plan, inGrace.Features, inGrace.License.State}, [3]any{"paid", paidFeatures, "grace"})

	resetLicenses(t)
	es.pasteCert(t, es.makeCert(map[string]any{"iat": nowSec - 40*daySeconds, "exp": nowSec - graceSeconds - daySeconds}))
	es.expectNotLicensed(t, es.cookieA)
	es.expectNotLicensed(t, es.cookieB)
	harness.Equal(t, "past the grace", es.licensedBody(t, es.cookieA).Features, []featureBody{})
}

func (es *entSuite) certRequiresSession(t *testing.T) {
	for _, path := range []string{paidRoute, paidOperation, "/api/v1/entitlements"} {
		harness.Equal(t, path, harness.Raw(t, es.licensed, http.MethodGet, path, nil, nil).Status, http.StatusUnauthorized)
	}
}

// setOrgLicense makes the stub license org with the paid feature on this instance.
func (es *entSuite) setOrgLicense(t *testing.T, extra map[string]any) {
	t.Helper()
	body := map[string]any{"org_id": es.tenantA.TenantID, "instance_id": es.instanceID, "plan": "paid", "features": []string{feature}}
	maps.Copy(body, extra)
	es.stub.Control(t, "/control/org-license", body)
}

func (es *entSuite) orgCertPushed(t *testing.T) {
	es.setOrgLicense(t, map[string]any{"limits": map[string]any{"export.per_day": 3}})
	pushed := es.stub.Control(t, "/control/push-org-cert", map[string]any{"org_id": es.tenantA.TenantID, "core_url": es.licensed.BaseURL})
	harness.Equal(t, "push", pushed, map[string]any{"status": float64(200)})
	harness.Equal(t, "paid route of A", es.paid(t, es.cookieA).Status, http.StatusOK)
	es.expectNotLicensed(t, es.cookieB)
	harness.Equal(t, "A", es.licensedBody(t, es.cookieA), paidBody(map[string]float64{"export.per_day": 3, "verify.per_day": 20, "audit.retention_days": 90, "score_fields.max": 50, "model_tests.per_day": 100, "model_lists.per_day": 500, "alert_tests.per_day": 100, "alert_deliveries.per_day": 1000, "eval_run_turns.max": 1000, "annotation_queues.max": 50, "annotation_queues_total.max": 500, "annotation_queue_items.max": 5000, "model_prices.max": 500, "spans.warn_percent": 80}, "org"))
	harness.Equal(t, "B", es.licensedBody(t, es.cookieB), freeLicensed)
}

func (es *entSuite) orgCertPulled(t *testing.T) {
	orgA, orgB := es.tenantA.TenantID, es.tenantB.TenantID
	refresh := func(cred harness.Credential) harness.Resp {
		return harness.API(t, es.licensed, cred, http.MethodPost, "/api/v1/license/org-cert/refresh", map[string]any{})
	}
	memberOfA := harness.Credential{Cookie: harness.SeedMember(t, es.tenantA, harness.MemberOpts{Role: harness.RoleMember}).Cookie}
	es.setOrgLicense(t, nil)
	harness.Equal(t, "refresh as a member", refresh(memberOfA).Status, http.StatusForbidden)
	es.expectNotLicensed(t, es.cookieA)
	owner := refresh(es.cookieA)
	harness.Equal(t, "refresh as the owner", [2]any{owner.Status, owner.Map(t)}, [2]any{200, map[string]any{"orgId": orgA}})
	harness.Equal(t, "paid route of A", es.paid(t, es.cookieA).Status, http.StatusOK)
	es.expectNotLicensed(t, es.cookieB)

	// The hub answers a request for org A with a cert that names org B.
	harness.Exec(t, `delete from licensing.org_license`)
	es.setOrgLicense(t, map[string]any{"cert_org_id": orgB})
	harness.Equal(t, "reason", reason(t, refresh(es.cookieA), http.StatusBadRequest), "wrong_org")
	harness.Equal(t, "stored org certs", orgLicenseCount(t), 0)
	es.expectNotLicensed(t, es.cookieA)
	es.expectNotLicensed(t, es.cookieB)
}

func (es *entSuite) orgCertRejected(t *testing.T) {
	for _, c := range []struct{ name, cert, reason string }{
		{"unknown org", es.orgCert("org-that-does-not-exist", nil), "unknown_org"},
		{"another instance", es.orgCert(es.tenantA.TenantID, map[string]any{"instance_id": "inst_someone_else"}), "wrong_instance"},
		// An instance cert is not an org cert.
		{"wrong scope", es.makeCert(nil), "wrong_scope"},
	} {
		t.Run(c.name, func(t *testing.T) {
			harness.Equal(t, "reason", reason(t, es.pushOrgCert(t, c.cert), http.StatusBadRequest), c.reason)
		})
	}
	es.expectNotLicensed(t, es.cookieA)
	harness.Equal(t, "stored org certs", orgLicenseCount(t), 0)
}

// chunkedPush sends a body over 64 KiB with no Content-Length (chunked), which no limit on a declared length can see.
func (es *entSuite) chunkedPush(t *testing.T) {
	body := io.NopCloser(io.MultiReader(
		strings.NewReader(`{"cert":"`+strings.Repeat("x", 40_000)), strings.NewReader(strings.Repeat("y", 40_000)), strings.NewReader(`"}`)))
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, es.licensed.BaseURL+"/api/license/org-cert", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	harness.Equal(t, "status", resp.StatusCode, http.StatusRequestEntityTooLarge)
	harness.Equal(t, "health", harness.Raw(t, es.licensed, http.MethodGet, "/api/v1/health", nil, nil).Status, http.StatusOK)
}

func (es *entSuite) olderCert(t *testing.T) {
	orgA := es.tenantA.TenantID
	newer := es.orgCert(orgA, map[string]any{"license_id": "lic_one", "iat": time.Now().Add(-10 * time.Second).Unix()})
	harness.Equal(t, "push", es.pushOrgCert(t, newer).Status, http.StatusOK)
	for _, id := range []string{"lic_one", "lic_two"} {
		older := es.orgCert(orgA, map[string]any{"license_id": id, "iat": time.Now().Add(-500 * time.Second).Unix()})
		harness.Equal(t, id, reason(t, es.pushOrgCert(t, older), http.StatusConflict), "older_cert")
	}
	type stored struct {
		LicenseID string `db:"license_id"`
		CertRaw   string `db:"cert_raw"`
	}
	harness.Equal(t, "stored", harness.Rows[stored](t, `select license_id, cert_raw from licensing.org_license where org_id = $1`, orgA),
		[]stored{{LicenseID: "lic_one", CertRaw: newer}})
	harness.Equal(t, "paid route", es.paid(t, es.cookieA).Status, http.StatusOK)
}

func (es *entSuite) removedMember(t *testing.T) {
	orgA := es.tenantA.TenantID
	// One session per route: the first refusal clears the active org of its session.
	var sessions []harness.Credential
	for range 3 {
		sessions = append(sessions, harness.Credential{Cookie: harness.SeedMember(t, es.tenantA, harness.MemberOpts{Role: harness.RoleMember}).Cookie})
	}
	onEntitlements, onRoute, stillMember := sessions[0], sessions[1], sessions[2]
	harness.Equal(t, "push", es.pushOrgCert(t, es.orgCert(orgA, nil)).Status, http.StatusOK)
	harness.Equal(t, "member", es.paid(t, stillMember).Status, http.StatusOK)
	harness.Exec(t, `delete from member where organization_id = $1 and role = 'member'`, orgA)
	assertNotAMember(t, harness.Get(t, es.licensed, onEntitlements, "/api/v1/entitlements"))
	assertNotAMember(t, es.paid(t, onRoute))
}

// oneSpan is an OTLP request with one span.
var oneSpan = harness.RequestBody("it", harness.NewSpan(harness.SpanOptions{Name: "license-limits", Trace: 1, Span: 1, At: harness.SpanStartAt}))

// licensedTenant is a tenant, its owner session and an org cert with limits, pushed: the limited server reads it.
func (es *entSuite) licensedTenant(t *testing.T, label string, limits map[string]any) (harness.Tenant, harness.Credential) {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	cookie := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	harness.Equal(t, "push", es.pushOrgCert(t, es.orgCert(tenant.TenantID, map[string]any{"limits": limits})).Status, http.StatusOK)
	return tenant, cookie
}

// licenseLimits checks, on the limited server (spans.per_month 1000, factor 1.5, export.per_day 3), that the limits of
// an org cert replace the configured ones name by name.
func (es *entSuite) licenseLimits(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"ingest: the cert sets spans.per_month, the configured factor still applies: 429 at cert value x factor", es.certSpanLimit},
		{"export: a null in the cert lifts the configured limit for that org only", es.certExportLimit},
		{"members.max and projects.max: 409 limit_reached from the cert, what exists stays", es.certCountLimits},
		{"retention.max_days: 409 limit_reached above the limit (ledger and text), saved at the limit", es.certRetentionLimit},
	} {
		t.Run(c.name, func(t *testing.T) {
			resetLicenses(t)
			c.run(t)
		})
	}
}

func (es *entSuite) certSpanLimit(t *testing.T) {
	tenant, _ := es.licensedTenant(t, "lim-spans", map[string]any{"spans.per_month": 2})
	// Cap = 2 x 1.5 = 3: three requests below it, the fourth refused (not at 1000, not at 2).
	for range 3 {
		harness.IngestOK(t, es.limited, tenant.Secret, oneSpan)
	}
	refused := harness.PostTraces(t, es.limited, tenant.Secret, oneSpan)
	harness.Equal(t, "fourth request", refused.Status, http.StatusTooManyRequests)
	if refused.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
}

func (es *entSuite) certExportLimit(t *testing.T) {
	licensedOrg, licensedCookie := es.licensedTenant(t, "lim-export", map[string]any{"export.per_day": nil})
	plainTenant := harness.SeedTenant(t, "lim-export-free")
	plainCookie := harness.Credential{Cookie: harness.SeedSession(t, plainTenant)}
	exportOf := func(cred harness.Credential, tenant harness.Tenant) int {
		return harness.Get(t, es.limited, cred, "/api/v1/projects/"+tenant.ProjectID+"/export").Status
	}
	// The configured limit is 3 a day: the licensed org goes past it.
	for range 5 {
		harness.Equal(t, "licensed org", exportOf(licensedCookie, licensedOrg), http.StatusOK)
	}
	for range 3 {
		harness.Equal(t, "free org", exportOf(plainCookie, plainTenant), http.StatusOK)
	}
	harness.Equal(t, "free org over its limit", exportOf(plainCookie, plainTenant), http.StatusTooManyRequests)
}

func (es *entSuite) certCountLimits(t *testing.T) {
	// The seeded org has its owner and one project: members 1 of 2, projects 1 of 1.
	tenant, cookie := es.licensedTenant(t, "lim-count", map[string]any{"members.max": 2, "projects.max": 1})
	invite := func(email string) harness.Resp {
		return harness.API(t, es.limited, cookie, http.MethodPost, "/api/v1/auth/organization/invite-member", map[string]any{"email": email, "role": "member"})
	}
	harness.Equal(t, "first invitation", invite("first@example.test").Status, http.StatusOK)
	// The pending invitation holds the second seat.
	assertRefusal(t, invite("second@example.test"), http.StatusConflict, limitReached("members.max", 2))
	assertRefusal(t, harness.API(t, es.limited, cookie, http.MethodPost, "/api/v1/projects", map[string]any{"name": "Second project"}),
		http.StatusConflict, limitReached("projects.max", 1))
	harness.Equal(t, "members", harness.One[int](t, `select count(*)::int from member where organization_id = $1`, tenant.TenantID), 1)
	projects := harness.GetJSON[[]struct{ ID string }](t, es.limited, cookie, "/api/v1/projects")
	harness.Equal(t, "projects", projects, []struct{ ID string }{{tenant.ProjectID}})
}

func (es *entSuite) certRetentionLimit(t *testing.T) {
	tenant, cookie := es.licensedTenant(t, "lim-retention", map[string]any{"retention.max_days": 30})
	patch := func(path, field string, days int) harness.Resp {
		return harness.API(t, es.limited, cookie, http.MethodPatch, path, map[string]any{field: days})
	}
	ledger := "/api/v1/projects/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID + "/settings"
	text := "/api/v1/projects/" + tenant.ProjectID + "/settings"
	assertRefusal(t, patch(ledger, "ledgerRetentionDays", 31), http.StatusConflict, limitReached("retention.max_days", 30))
	equal := patch(ledger, "ledgerRetentionDays", 30)
	harness.Equal(t, "ledger at the limit", [2]any{equal.Status, equal.Map(t)}, [2]any{200, map[string]any{"ledgerRetentionDays": float64(30)}})
	// The text retention of the project has the same ceiling.
	assertRefusal(t, patch(text, "textRetentionDays", 31), http.StatusConflict, limitReached("retention.max_days", 30))
	textEqual := patch(text, "textRetentionDays", 30)
	harness.Equal(t, "text at the limit", [2]any{textEqual.Status, textEqual.Map(t)["textRetentionDays"]}, [2]any{200, float64(30)})
}
