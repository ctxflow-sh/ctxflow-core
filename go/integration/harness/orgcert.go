package harness

import (
	"net/http"
	"testing"
)

// PushOrgCert pushes an org cert to s as the hub does: no session and no origin, the signature is the credential.
func PushOrgCert(t testing.TB, s *Server, cert string) Resp {
	t.Helper()
	return Raw(t, s, http.MethodPost, "/api/license/org-cert", map[string]string{"Content-Type": "application/json"},
		[]byte(JSON(t, map[string]string{"cert": cert})))
}

// ResetLicenses empties the license tables, so that the next case starts with no cert.
func ResetLicenses(t testing.TB) {
	t.Helper()
	for _, table := range []string{"instance_license", "license_iat_seen", "org_license"} {
		Exec(t, `delete from licensing.`+table)
	}
}
