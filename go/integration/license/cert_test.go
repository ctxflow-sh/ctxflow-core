//go:build integration

package license

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// freeLicensed is the free plan of the server with a license source: its limits come from the environment.
var freeLicensed = entitlementsBody{
	Plan: "free", Features: []featureBody{}, Limits: map[string]float64{"export.per_day": 7}, LicenseSource: true,
}

var paidFeatures = []featureBody{{Name: feature, Label: "Test paid feature"}}

// makeCert signs a cert of this instance with the key of the suite; over replaces fields of the payload.
func (f *entSuite) makeCert(over map[string]any) string {
	now := time.Now()
	payload := map[string]any{
		"v": 1, "license_id": "lic_ent", "scope": "instance", "instance_id": f.instanceID, "plan": "paid",
		"features": []string{feature}, "limits": map[string]any{},
		"iat": now.Add(-100 * time.Second).Unix(), "exp": now.Add(10 * day).Unix(), "sub_end": now.Add(300 * day).Unix(),
	}
	for k, v := range over {
		payload[k] = v
	}
	return f.key.Sign(payload)
}

// orgCert is a cert for org (this instance unless over says otherwise).
func (f *entSuite) orgCert(org string, over map[string]any) string {
	cert := map[string]any{"scope": "org", "org_id": org}
	for k, v := range over {
		cert[k] = v
	}
	return f.makeCert(cert)
}

func (f *entSuite) pasteCert(t *testing.T, cert string) {
	t.Helper()
	r := harness.API(t, f.licensed, f.cookieA, http.MethodPost, "/api/v1/license/cert", map[string]any{"cert": cert})
	harness.Equal(t, "paste", r.Status, http.StatusOK)
}

// pushOrgCert is the push of the license server: no session, no origin; the signature is the credential.
func (f *entSuite) pushOrgCert(t *testing.T, cert string) harness.Resp {
	t.Helper()
	body, err := json.Marshal(map[string]string{"cert": cert})
	if err != nil {
		t.Fatal(err)
	}
	return harness.Raw(t, f.licensed, http.MethodPost, "/api/license/org-cert", map[string]string{"Content-Type": "application/json"}, body)
}

func (f *entSuite) paid(t *testing.T, cred harness.Credential) harness.Resp {
	t.Helper()
	return harness.Get(t, f.licensed, cred, paidRoute)
}

func (f *entSuite) expectNotLicensed(t *testing.T, cred harness.Credential) {
	t.Helper()
	assertRefusal(t, f.paid(t, cred), http.StatusForbidden, notLicensed)
}

func (f *entSuite) licensedBody(t *testing.T, cred harness.Credential) entitlementsBody {
	t.Helper()
	return entitlements(t, f.licensed, cred)
}

// paidBody is what an organization with the paid feature reads.
func paidBody(limits map[string]float64, scope string) entitlementsBody {
	return entitlementsBody{
		Plan: "paid", Features: paidFeatures, Limits: limits, LicenseSource: true,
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

func (f *entSuite) withCert(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"self-hosted: 403 without a cert, 200 with an instance cert, for every org", f.instanceCert},
		{"requires a session", f.certRequiresSession},
		{"org cert: the license server pushes an org cert, and only that org gets the feature", f.orgCertPushed},
		{"org cert: the owner pulls the org cert, a member cannot, and a cert of another org is refused", f.orgCertPulled},
		{"org cert: an org cert for an unknown org, another instance or the wrong scope is rejected", f.orgCertRejected},
		{"org cert: a chunked push over 64 KiB gets 413 and the server stays up", f.chunkedPush},
		{"org cert: an org cert older than the stored one is refused, for the same license and for another", f.olderCert},
		{"org cert: a removed member gets the requirePermission error, not the org plan", f.removedMember},
	} {
		t.Run(c.name, func(t *testing.T) {
			resetLicenses(t)
			c.run(t)
		})
	}
}

func (f *entSuite) instanceCert(t *testing.T) {
	f.expectNotLicensed(t, f.cookieA)
	harness.Equal(t, "free", f.licensedBody(t, f.cookieA), freeLicensed)
	f.pasteCert(t, f.makeCert(map[string]any{"limits": map[string]any{"spans.per_month": 5000, "unknown_limit": 9}}))
	res := f.paid(t, f.cookieA)
	harness.Equal(t, "paid route", [2]any{res.Status, res.Map(t)}, [2]any{200, map[string]any{"ok": true}})
	harness.Equal(t, "paid route of another org", f.paid(t, f.cookieB).Status, http.StatusOK)
	// The cert's value for a name it sets, the configured one for the rest.
	harness.Equal(t, "paid", f.licensedBody(t, f.cookieA), paidBody(map[string]float64{"spans.per_month": 5000, "export.per_day": 7}, "instance"))
}

func (f *entSuite) certRequiresSession(t *testing.T) {
	for _, path := range []string{paidRoute, "/api/v1/entitlements"} {
		harness.Equal(t, path, harness.Raw(t, f.licensed, http.MethodGet, path, nil, nil).Status, http.StatusUnauthorized)
	}
}

// setOrgLicense makes the stub license org with the paid feature on this instance.
func (f *entSuite) setOrgLicense(t *testing.T, extra map[string]any) {
	t.Helper()
	body := map[string]any{"org_id": f.tenantA.TenantID, "instance_id": f.instanceID, "plan": "paid", "features": []string{feature}}
	for k, v := range extra {
		body[k] = v
	}
	f.stub.Control(t, "/control/org-license", body)
}

func (f *entSuite) orgCertPushed(t *testing.T) {
	f.setOrgLicense(t, map[string]any{"limits": map[string]any{"export.per_day": 3}})
	pushed := f.stub.Control(t, "/control/push-org-cert", map[string]any{"org_id": f.tenantA.TenantID, "core_url": f.licensed.BaseURL})
	harness.Equal(t, "push", pushed, map[string]any{"status": float64(200)})
	harness.Equal(t, "paid route of A", f.paid(t, f.cookieA).Status, http.StatusOK)
	f.expectNotLicensed(t, f.cookieB)
	harness.Equal(t, "A", f.licensedBody(t, f.cookieA), paidBody(map[string]float64{"export.per_day": 3}, "org"))
	harness.Equal(t, "B", f.licensedBody(t, f.cookieB), freeLicensed)
}

func (f *entSuite) orgCertPulled(t *testing.T) {
	orgA, orgB := f.tenantA.TenantID, f.tenantB.TenantID
	refresh := func(cred harness.Credential) harness.Resp {
		return harness.API(t, f.licensed, cred, http.MethodPost, "/api/v1/license/org-cert/refresh", map[string]any{})
	}
	memberOfA := harness.Credential{Cookie: harness.SeedMember(t, f.tenantA, harness.MemberOpts{Role: harness.RoleMember}).Cookie}
	f.setOrgLicense(t, nil)
	harness.Equal(t, "refresh as a member", refresh(memberOfA).Status, http.StatusForbidden)
	f.expectNotLicensed(t, f.cookieA)
	owner := refresh(f.cookieA)
	harness.Equal(t, "refresh as the owner", [2]any{owner.Status, owner.Map(t)}, [2]any{200, map[string]any{"orgId": orgA}})
	harness.Equal(t, "paid route of A", f.paid(t, f.cookieA).Status, http.StatusOK)
	f.expectNotLicensed(t, f.cookieB)

	// The license server answers a request for org A with a cert that names org B.
	harness.Exec(t, `delete from licensing.org_license`)
	f.setOrgLicense(t, map[string]any{"cert_org_id": orgB})
	harness.Equal(t, "reason", reason(t, refresh(f.cookieA), http.StatusBadRequest), "wrong_org")
	harness.Equal(t, "stored org certs", orgLicenseCount(t), 0)
	f.expectNotLicensed(t, f.cookieA)
	f.expectNotLicensed(t, f.cookieB)
}

func (f *entSuite) orgCertRejected(t *testing.T) {
	for _, c := range []struct{ cert, reason string }{
		{f.orgCert("org-that-does-not-exist", nil), "unknown_org"},
		{f.orgCert(f.tenantA.TenantID, map[string]any{"instance_id": "inst_someone_else"}), "wrong_instance"},
		// An instance cert is not an org cert.
		{f.makeCert(nil), "wrong_scope"},
	} {
		harness.Equal(t, c.reason, reason(t, f.pushOrgCert(t, c.cert), http.StatusBadRequest), c.reason)
	}
	f.expectNotLicensed(t, f.cookieA)
	harness.Equal(t, "stored org certs", orgLicenseCount(t), 0)
}

// chunkedPush sends a body over 64 KiB with no Content-Length (chunked), which no limit on a declared length can see.
func (f *entSuite) chunkedPush(t *testing.T) {
	body := io.NopCloser(io.MultiReader(
		strings.NewReader(`{"cert":"`+strings.Repeat("x", 40_000)), strings.NewReader(strings.Repeat("y", 40_000)), strings.NewReader(`"}`)))
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, f.licensed.BaseURL+"/api/license/org-cert", body)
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
	harness.Equal(t, "health", harness.Raw(t, f.licensed, http.MethodGet, "/api/v1/health", nil, nil).Status, http.StatusOK)
}

func (f *entSuite) olderCert(t *testing.T) {
	orgA := f.tenantA.TenantID
	newer := f.orgCert(orgA, map[string]any{"license_id": "lic_one", "iat": time.Now().Add(-10 * time.Second).Unix()})
	harness.Equal(t, "push", f.pushOrgCert(t, newer).Status, http.StatusOK)
	for _, id := range []string{"lic_one", "lic_two"} {
		older := f.orgCert(orgA, map[string]any{"license_id": id, "iat": time.Now().Add(-500 * time.Second).Unix()})
		harness.Equal(t, id, reason(t, f.pushOrgCert(t, older), http.StatusConflict), "older_cert")
	}
	type stored struct {
		LicenseID string `db:"license_id"`
		CertRaw   string `db:"cert_raw"`
	}
	harness.Equal(t, "stored", harness.Rows[stored](t, `select license_id, cert_raw from licensing.org_license where org_id = $1`, orgA),
		[]stored{{LicenseID: "lic_one", CertRaw: newer}})
	harness.Equal(t, "paid route", f.paid(t, f.cookieA).Status, http.StatusOK)
}

func (f *entSuite) removedMember(t *testing.T) {
	orgA := f.tenantA.TenantID
	// One session per route: the first refusal clears the active org of its session.
	var sessions []harness.Credential
	for range 3 {
		sessions = append(sessions, harness.Credential{Cookie: harness.SeedMember(t, f.tenantA, harness.MemberOpts{Role: harness.RoleMember}).Cookie})
	}
	onEntitlements, onRoute, stillMember := sessions[0], sessions[1], sessions[2]
	harness.Equal(t, "push", f.pushOrgCert(t, f.orgCert(orgA, nil)).Status, http.StatusOK)
	harness.Equal(t, "member", f.paid(t, stillMember).Status, http.StatusOK)
	harness.Exec(t, `delete from member where organization_id = $1 and role = 'member'`, orgA)
	assertNotAMember(t, harness.Get(t, f.licensed, onEntitlements, "/api/v1/entitlements"))
	assertNotAMember(t, f.paid(t, onRoute))
}

// oneSpan is an OTLP request with one span.
var oneSpan = harness.RequestBody("it", harness.NewSpan(harness.SpanOptions{Name: "license-limits", Trace: 1, Span: 1, At: "2023-11-14T22:13:20Z"}))

// licensedTenant is a tenant, its owner session and an org cert with limits, pushed: the limited server reads it.
func (f *entSuite) licensedTenant(t *testing.T, label string, limits map[string]any) (harness.Tenant, harness.Credential) {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	cookie := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	harness.Equal(t, "push", f.pushOrgCert(t, f.orgCert(tenant.TenantID, map[string]any{"limits": limits})).Status, http.StatusOK)
	return tenant, cookie
}

// licenseLimits checks, on the limited server (spans.per_month 1000, factor 1.5, export.per_day 3), that the limits of
// an org cert replace the configured ones name by name.
func (f *entSuite) licenseLimits(t *testing.T) {
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"ingest: the cert sets spans.per_month, the configured factor still applies: 429 at cert value x factor", f.certSpanLimit},
		{"export: a null in the cert lifts the configured limit for that org only", f.certExportLimit},
		{"members.max and projects.max: 409 limit_reached from the cert, what exists stays", f.certCountLimits},
		{"retention.max_days: 409 limit_reached above the limit (ledger and text), saved at the limit", f.certRetentionLimit},
	} {
		t.Run(c.name, func(t *testing.T) {
			resetLicenses(t)
			c.run(t)
		})
	}
}

func (f *entSuite) certSpanLimit(t *testing.T) {
	tenant, _ := f.licensedTenant(t, "lim-spans", map[string]any{"spans.per_month": 2})
	// Cap = 2 x 1.5 = 3: three requests below it, the fourth refused (not at 1000, not at 2).
	for i := range 3 {
		harness.Equal(t, "request "+strconv.Itoa(i+1), harness.PostTraces(t, f.limited, tenant.Secret, oneSpan).Status, http.StatusOK)
	}
	refused := harness.PostTraces(t, f.limited, tenant.Secret, oneSpan)
	harness.Equal(t, "fourth request", refused.Status, http.StatusTooManyRequests)
	if refused.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
}

func (f *entSuite) certExportLimit(t *testing.T) {
	licensedOrg, licensedCookie := f.licensedTenant(t, "lim-export", map[string]any{"export.per_day": nil})
	plainTenant := harness.SeedTenant(t, "lim-export-free")
	plainCookie := harness.Credential{Cookie: harness.SeedSession(t, plainTenant)}
	exportOf := func(cred harness.Credential, tenant harness.Tenant) int {
		return harness.Get(t, f.limited, cred, "/api/v1/projects/"+tenant.ProjectID+"/export").Status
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

func (f *entSuite) certCountLimits(t *testing.T) {
	// The seeded org has its owner and one project: members 1 of 2, projects 1 of 1.
	tenant, cookie := f.licensedTenant(t, "lim-count", map[string]any{"members.max": 2, "projects.max": 1})
	invite := func(email string) harness.Resp {
		return harness.API(t, f.limited, cookie, http.MethodPost, "/api/v1/auth/organization/invite-member", map[string]any{"email": email, "role": "member"})
	}
	harness.Equal(t, "first invitation", invite("first@example.test").Status, http.StatusOK)
	// The pending invitation holds the second seat.
	assertRefusal(t, invite("second@example.test"), http.StatusConflict, limitReached("members.max", 2))
	assertRefusal(t, harness.API(t, f.limited, cookie, http.MethodPost, "/api/v1/projects", map[string]any{"name": "Second project"}),
		http.StatusConflict, limitReached("projects.max", 1))
	harness.Equal(t, "members", harness.One[int](t, `select count(*)::int from member where organization_id = $1`, tenant.TenantID), 1)
	projects := harness.GetJSON[[]struct{ ID string }](t, f.limited, cookie, "/api/v1/projects")
	harness.Equal(t, "projects", projects, []struct{ ID string }{{tenant.ProjectID}})
}

func (f *entSuite) certRetentionLimit(t *testing.T) {
	tenant, cookie := f.licensedTenant(t, "lim-retention", map[string]any{"retention.max_days": 30})
	patch := func(path, field string, days int) harness.Resp {
		return harness.API(t, f.limited, cookie, http.MethodPatch, path, map[string]any{field: days})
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
