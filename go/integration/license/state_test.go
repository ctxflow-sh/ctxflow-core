//go:build integration

// Package license tests the license of the instance: the pasted cert (V1), activation and renewal against the ctxflow
// hub (V2, with the stub), the hub the instance calls and links to, who may manage it, and a deployment with no license source.
package license

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// status is the body of GET /api/v1/license: the full shape of an instance admin. The reduced shape of everybody else
// leaves the instance fields at their zero value.
type status struct {
	CanManage        bool     `json:"canManage"`
	State            string   `json:"state"`
	InstanceID       string   `json:"instanceId"`
	Plan             *string  `json:"plan"`
	Features         []string `json:"features"`
	Exp              *int64   `json:"exp"`
	SubEnd           *int64   `json:"subEnd"`
	SubEndWarning    bool     `json:"subEndWarning"`
	LastRenewedAt    *int64   `json:"lastRenewedAt"`
	ClockSkewSeconds *int64   `json:"clockSkewSeconds"`
	ClockSkewWarning bool     `json:"clockSkewWarning"`
	KeyFromEnv       bool     `json:"keyFromEnv"`
}

// licenseStatus reads the license status as cred and checks the body against the contract.
func licenseStatus(t *testing.T, s *harness.Server, cred harness.Credential) status {
	t.Helper()
	r := harness.Get(t, s, cred, "/api/v1/license").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[status](t, r)
}

// assertFailure checks a refusal of the license routes: the HTTP status and the reason in the data of the envelope.
func assertFailure(t *testing.T, r harness.Resp, code int, reason string) {
	t.Helper()
	e := harness.AssertEnvelope(t, r, code)
	r.ValidateContract(t)
	harness.Equal[any](t, "reason", e.Data["reason"], reason)
}

// licensingDigest is the licensing tables as one text, to show that a refused call changed no row.
func licensingDigest(t *testing.T) string {
	t.Helper()
	return strings.Join(harness.Rows[string](t, `select doc from (
		select 'license:' || to_jsonb(l)::text as doc from licensing.instance_license l
		union all select 'seen:' || to_jsonb(i)::text from licensing.license_iat_seen i
		union all select 'org:' || to_jsonb(o)::text from licensing.org_license o
	) q order by doc`), "\n")
}

// resetLicense forgets the stored cert and the highest iat seen, so a case starts from a clean license.
func resetLicense(t *testing.T) {
	t.Helper()
	harness.Exec(t, `delete from licensing.instance_license`)
	harness.Exec(t, `delete from licensing.license_iat_seen`)
}

// clearInstance removes the instance row and the certs that hang from it, so the next admin read of the license
// creates the instance lazily.
func clearInstance(t *testing.T) {
	t.Helper()
	harness.Exec(t, `delete from licensing.instance_license`)
	harness.Exec(t, `delete from licensing.org_license`)
	harness.Exec(t, `delete from licensing.instance`)
}
