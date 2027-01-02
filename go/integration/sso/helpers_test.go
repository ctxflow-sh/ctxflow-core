//go:build integration

package sso

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	settingsPath   = "/api/v1/sso"
	connectionPath = "/api/v1/sso/connection"
	domainsPath    = "/api/v1/sso/domains"

	clientSecret = "it-client-secret-7Qm2Zp9K"
	txtPrefix    = "ctxflow-verification="
	txtLabel     = "_ctxflow-verification."
)

// The bodies of the contract.
type connection struct {
	Issuer            string    `json:"issuer"`
	ClientID          string    `json:"clientId"`
	ClientSecretLast4 string    `json:"clientSecretLast4"`
	DefaultRole       string    `json:"defaultRole"`
	Enabled           bool      `json:"enabled"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

type domain struct {
	Domain     string     `json:"domain"`
	Status     string     `json:"status"`
	TxtName    string     `json:"txtName"`
	TxtValue   string     `json:"txtValue"`
	VerifiedAt *time.Time `json:"verifiedAt"`
	CreatedAt  time.Time  `json:"createdAt"`
}

type settings struct {
	RedirectURI string      `json:"redirectUri"`
	Connection  *connection `json:"connection"`
	Domains     []domain    `json:"domains"`
}

// The rows of the two tables.
type connectionRow struct {
	Issuer      string    `db:"issuer"`
	ClientID    string    `db:"client_id"`
	Sealed      string    `db:"client_secret_sealed"`
	Last4       string    `db:"client_secret_last4"`
	DefaultRole string    `db:"default_role"`
	Enabled     bool      `db:"enabled"`
	CreatedAt   time.Time `db:"created_at"`
	UpdatedAt   time.Time `db:"updated_at"`
}

type domainRow struct {
	Domain     string     `db:"domain"`
	Token      string     `db:"verification_token"`
	VerifiedAt *time.Time `db:"verified_at"`
}

// env is a server that accepts license certs of key, with the instance admin who pastes them.
type env struct {
	s          *harness.Server
	key        harness.CertKey
	admin      harness.Credential
	instanceID string
	// options start another server on the same license setup.
	options []harness.ServerOption
}

// org is an organization with the session of one of its members.
type org struct {
	id   string
	cred harness.Credential
}

// startEnv starts a server with no license, where a private identity provider is allowed.
func startEnv(t *testing.T) *env {
	t.Helper()
	resetLicense(t)
	email := "sso-instance-admin-" + uuid.NewString() + "@example.test"
	e := &env{key: harness.NewCertKey(t)}
	e.options = []harness.ServerOption{
		harness.WithTrustedKeys(e.key.Trusted()),
		harness.WithEnvMap(map[string]string{
			"CTXFLOW_VERSION_CHECK":              "off",
			"CTXFLOW_INSTANCE_ADMINS":            email,
			"CTXFLOW_LICENSE_CACHE_SECONDS":      "0",
			"CTXFLOW_ENTITLEMENTS_CACHE_SECONDS": "0",
		}),
	}
	e.s = harness.StartServer(t, append(e.options, harness.WithEnv("CTXFLOW_SSO_PRIVATE_IDP", "on"))...)
	tenant := harness.SeedTenant(t, "sso-admin")
	e.admin = harness.Credential{Cookie: harness.SeedMember(t, tenant, harness.MemberOpts{Email: email}).Cookie}
	e.instanceID = harness.GetJSON[struct{ InstanceID string }](t, e.s, e.admin, "/api/v1/license").InstanceID
	return e
}

// startLicensed is startEnv with an instance cert that grants single sign-on.
func startLicensed(t *testing.T) *env {
	t.Helper()
	e := startEnv(t)
	e.grant(t, "sso")
	return e
}

// resetLicense removes every stored cert (no API route does it).
func resetLicense(t *testing.T) {
	t.Helper()
	for _, table := range []string{"instance_license", "org_license", "license_iat_seen"} {
		harness.Exec(t, `delete from licensing.`+table)
	}
}

// cert signs a cert of this instance with the given features; orgID makes it a cert of one organization.
func (e *env) cert(orgID string, features ...string) string {
	now := time.Now()
	payload := map[string]any{
		"v": 1, "license_id": "lic_sso", "scope": "instance", "instance_id": e.instanceID, "plan": "paid",
		"features": features, "limits": map[string]any{},
		"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(10 * 24 * time.Hour).Unix(), "sub_end": now.Add(300 * 24 * time.Hour).Unix(),
	}
	if orgID != "" {
		payload["scope"], payload["org_id"] = "org", orgID
	}
	return e.key.Sign(payload)
}

// grant pastes an instance cert with the features, as the instance admin.
func (e *env) grant(t *testing.T, features ...string) {
	t.Helper()
	harness.API(t, e.s, e.admin, http.MethodPost, "/api/v1/license/cert", map[string]any{"cert": e.cert("", features...)}).
		RequireStatus(t, http.StatusOK)
}

// newOrg seeds an organization of its own and signs in its owner.
func newOrg(t *testing.T) org {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, "sso")
	return org{id: tenant.TenantID, cred: harness.Credential{Cookie: cookie}}
}

func worldOrg(w harness.WorldOrg, role harness.Role) org {
	return org{id: w.Tenant.TenantID, cred: harness.Credential{Cookie: w.Cookies[role]}}
}

// newDomain is a registrable domain nobody else uses.
func newDomain() string { return "it-" + strings.ReplaceAll(uuid.NewString(), "-", "") + ".com" }

// body is a valid connection body; over replaces fields, a nil value removes one.
func body(issuer string, over map[string]any) map[string]any {
	b := map[string]any{"issuer": issuer, "clientId": "it-client", "clientSecret": clientSecret, "defaultRole": "member", "enabled": true}
	for field, value := range over {
		if value == nil {
			delete(b, field)
			continue
		}
		b[field] = value
	}
	return b
}

func domainPath(name string) string { return domainsPath + "/" + url.PathEscape(name) }

// unconfigured is the settings of an organization with no connection and no domain.
func (e *env) unconfigured() settings {
	return settings{RedirectURI: e.s.BaseURL + "/api/auth/sso/callback", Domains: []domain{}}
}

func (e *env) read(t *testing.T, o org) settings {
	t.Helper()
	return harness.OKExact[settings](t, harness.Get(t, e.s, o.cred, settingsPath))
}

func (e *env) put(t *testing.T, o org, b map[string]any) harness.Resp {
	t.Helper()
	return harness.API(t, e.s, o.cred, http.MethodPut, connectionPath, b)
}

func (e *env) save(t *testing.T, o org, b map[string]any) connection {
	t.Helper()
	return harness.OKExact[connection](t, e.put(t, o, b))
}

func (e *env) deleteConnection(t *testing.T, o org) harness.Resp {
	t.Helper()
	return harness.API(t, e.s, o.cred, http.MethodDelete, connectionPath, nil)
}

func (e *env) add(t *testing.T, o org, name string) harness.Resp {
	t.Helper()
	return harness.API(t, e.s, o.cred, http.MethodPost, domainsPath, map[string]any{"domain": name})
}

func (e *env) added(t *testing.T, o org, name string) domain {
	t.Helper()
	r := e.add(t, o, name).RequireStatus(t, http.StatusCreated)
	r.ValidateContract(t)
	return harness.Decode[domain](t, r)
}

func (e *env) verify(t *testing.T, o org, name string) harness.Resp {
	t.Helper()
	return harness.API(t, e.s, o.cred, http.MethodPost, domainPath(name)+"/verify", nil)
}

func (e *env) deleteDomain(t *testing.T, o org, name string) harness.Resp {
	t.Helper()
	return harness.API(t, e.s, o.cred, http.MethodDelete, domainPath(name), nil)
}

// setTXT sets the TXT answers of a name in the DNS of the test build.
func (e *env) setTXT(t *testing.T, name string, values ...string) {
	t.Helper()
	if values == nil {
		values = []string{}
	}
	r := harness.API(t, e.s, harness.Anonymous, http.MethodPost, "/api/_test/dns/txt", map[string]any{"name": name, "values": values})
	if r.Status/100 != 2 {
		t.Fatalf("set TXT %s -> %d: %s", name, r.Status, r.Body)
	}
}

// publish sets the TXT record that d asks for.
func (e *env) publish(t *testing.T, d domain) {
	t.Helper()
	e.setTXT(t, d.TxtName, d.TxtValue)
}

// operation is one operation of the single sign-on API.
type operation struct {
	id   string
	call func(*testing.T, *env, org) harness.Resp
}

// operations are the six operations, with valid input for an organization that has the domain name.
func operations(issuer, name string) []operation {
	return []operation{
		{"getSsoSettings", func(t *testing.T, e *env, o org) harness.Resp { return harness.Get(t, e.s, o.cred, settingsPath) }},
		{"putSsoConnection", func(t *testing.T, e *env, o org) harness.Resp {
			return e.put(t, o, body(issuer, map[string]any{"clientId": "changed-client"}))
		}},
		{"deleteSsoConnection", func(t *testing.T, e *env, o org) harness.Resp { return e.deleteConnection(t, o) }},
		{"addSsoDomain", func(t *testing.T, e *env, o org) harness.Resp { return e.add(t, o, newDomain()) }},
		{"verifySsoDomain", func(t *testing.T, e *env, o org) harness.Resp { return e.verify(t, o, name) }},
		{"deleteSsoDomain", func(t *testing.T, e *env, o org) harness.Resp { return e.deleteDomain(t, o, name) }},
	}
}

// refused asserts a declared error and that no row of any of the organizations changed.
func refused(t *testing.T, call func() harness.Resp, status int, code string, orgs ...org) harness.Envelope {
	t.Helper()
	before := make([]harness.TenantSnapshot, len(orgs))
	for i, o := range orgs {
		before[i] = harness.SnapshotTenant(t, o.id)
	}
	r := call()
	envelope := harness.AssertDefined(t, r, status, code)
	r.ValidateContract(t)
	for i, o := range orgs {
		harness.AssertUnchanged(t, o.id, before[i])
	}
	return envelope
}

func connectionRows(t *testing.T, o org) []connectionRow {
	t.Helper()
	return harness.Rows[connectionRow](t, `select issuer, client_id, client_secret_sealed, client_secret_last4, default_role, enabled,
		created_at, updated_at from sso_connection where tenant_id = $1`, o.id)
}

func domainRows(t *testing.T, o org) []domainRow {
	t.Helper()
	return harness.Rows[domainRow](t, `select domain, verification_token, verified_at from sso_domain where tenant_id = $1 order by domain`, o.id)
}

// sameInstant is true when a and b differ by less than the precision of a JSON time.
func sameInstant(a, b time.Time) bool { return a.Sub(b).Abs() < time.Millisecond }

// recent fails unless at is within five minutes of now.
func recent(t *testing.T, what string, at time.Time) {
	t.Helper()
	if time.Since(at).Abs() > 5*time.Minute {
		t.Errorf("%s: %s is not about now", what, at)
	}
}
