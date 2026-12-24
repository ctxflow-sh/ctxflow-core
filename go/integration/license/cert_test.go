//go:build integration

package license

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	daySeconds = int64(86_400)
	// graceSeconds is how long a cert keeps its paid features after exp: 14 days.
	graceSeconds = 14 * daySeconds
	// certAdminEmail is the verified email of the signed-in user, listed as the instance admin of the server.
	certAdminEmail = "license-instance-admin@example.test"
)

// signature is one entry of the signatures of a cert.
type signature = map[string]any

// resign returns cert with its signatures replaced by edit(its signatures): a test uses it to break, add or drop a
// signature of a valid cert.
func resign(t *testing.T, cert string, edit func([]signature) []signature) string {
	t.Helper()
	var parsed struct {
		Payload    json.RawMessage `json:"payload"`
		Signatures []signature     `json:"signatures"`
	}
	if err := json.Unmarshal([]byte(cert), &parsed); err != nil {
		t.Fatalf("cert %q: %v", cert, err)
	}
	parsed.Signatures = edit(parsed.Signatures)
	out, err := json.Marshal(parsed)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// withSignature returns a cert of the payload whose signatures are the valid one of the active key, changed by edit.
func (c *certSuite) withSignatures(t *testing.T, edit func([]signature) []signature) string {
	t.Helper()
	return resign(t, c.cert(t, nil), edit)
}

// unknownAlg is a signature of an algorithm the core does not know.
var unknownAlg = signature{"alg": "ML-DSA-65", "kid": "x", "sig": "AAAA"}

// certSuite is what the cases of TestLicenseCert share.
type certSuite struct {
	s          *harness.Server
	cookie     harness.Credential
	instanceID string
	active     harness.CertKey
	standby    harness.CertKey
}

func now() int64 { return time.Now().Unix() }

// payload is a valid v1 payload bound to this instance; over replaces fields.
func (c *certSuite) payload(over map[string]any) map[string]any {
	p := map[string]any{
		"v": 1, "license_id": "lic_test", "scope": "instance", "instance_id": c.instanceID, "plan": "paid",
		"features": []string{"feature_a"}, "limits": map[string]any{}, "iat": now() - 100, "exp": now() + 10*daySeconds, "sub_end": now() + 300*daySeconds,
	}
	maps.Copy(p, over)
	return p
}

// cert is a cert signed by the active key.
func (c *certSuite) cert(t *testing.T, over map[string]any) string {
	t.Helper()
	return c.active.Sign(c.payload(over))
}

func (c *certSuite) postCert(t *testing.T, cert string) harness.Resp {
	t.Helper()
	return harness.API(t, c.s, c.cookie, http.MethodPost, "/api/v1/license/cert", map[string]any{"cert": cert})
}

// accept posts the cert and requires 200.
func (c *certSuite) accept(t *testing.T, cert string) harness.Resp {
	t.Helper()
	return c.postCert(t, cert).RequireStatus(t, http.StatusOK)
}

// replace posts a cert of another license than the stored one, confirms that it replaces it and requires 200.
func (c *certSuite) replace(t *testing.T, cert string) {
	t.Helper()
	harness.API(t, c.s, c.cookie, http.MethodPost, "/api/v1/license/cert", map[string]any{"cert": cert, "replace": true}).
		RequireStatus(t, http.StatusOK)
}

func (c *certSuite) status(t *testing.T) status { return licenseStatus(t, c.s, c.cookie) }

// expectRejected checks a refused cert: status, reason, and that the instance stays unlicensed.
func (c *certSuite) expectRejected(t *testing.T, cert string, reason string) {
	t.Helper()
	assertFailure(t, c.postCert(t, cert), http.StatusBadRequest, reason)
	harness.Equal(t, "state", c.status(t).State, "unlicensed")
}

func TestLicenseCert(t *testing.T) {
	c := &certSuite{active: harness.NewCertKey(t), standby: harness.NewCertKey(t)}
	// The first read of an instance admin creates the instance row: start from an instance that has none.
	clearInstance(t)
	c.s = harness.StartServer(t, harness.WithEnv("CTXFLOW_LICENSE_CACHE_SECONDS", "0"), harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", certAdminEmail),
		harness.WithTrustedKeys(c.active.Trusted(), c.standby.Trusted()))
	c.cookie = harness.Credential{Cookie: harness.SeedMember(t, harness.SeedTenant(t, "license"),
		harness.MemberOpts{Role: harness.RoleOwner, Email: certAdminEmail}).Cookie}
	c.instanceID = c.status(t).InstanceID
	// every case starts from a clean license
	each := func(t *testing.T, name string, fn func(*testing.T)) {
		t.Run(name, func(t *testing.T) {
			resetLicense(t)
			harness.Exec(t, `update licensing.instance set max_seen_now = 0`)
			fn(t)
		})
	}

	t.Run("license cert (V1)", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			fn   func(*testing.T)
		}{
			{"starts as unlicensed with a stable instance id", c.startsUnlicensed},
			{"accepts a valid cert and reports it", c.acceptsValid},
			{"rejects a payload with one byte changed", c.rejectsPayloadByte},
			{"rejects a signature with one byte changed", c.rejectsSignatureByte},
			{"rejects a kid that is not in the keyring", c.rejectsUnknownKid},
			{"ignores a signature of an unknown alg next to a valid Ed25519 one", c.ignoresUnknownAlg},
			{"rejects a cert with only a signature of an unknown alg", c.rejectsOnlyUnknownAlg},
			{"rejects a known (alg, kid) that fails even next to a valid one", c.rejectsForgedNextToValid},
			{"keeps a cert valid when the payload has a field the schema does not know", c.keepsUnknownField},
			{"accepts a cert signed over a payload with non-BMP keys and U+2028/U+2029 in strings", c.acceptsNonBMPPayload},
			{"rejects a cert bound to another instance", c.rejectsOtherInstance},
			{"rejects a cert with iat after exp", c.rejectsIatAfterExp},
			{"rejects a cert with an unknown version", c.rejectsUnknownVersion},
			{"rejects a cert older than the stored one of the same license", c.rejectsOlderCert},
			{"derives the four states from exp, sub_end and the highest clock seen", c.derivesStates},
			{"needs a signed-in session", c.needsSession},
		} {
			each(t, tc.name, tc.fn)
		}
	})
	t.Run("pasted cert: persisted effects (`license.cert.create`)", func(t *testing.T) {
		each(t, "lifecycle: stores the cert, keeps the renewal state for the same license and clears it for another", c.persistedLifecycle)
		each(t, "a rejected cert leaves the stored license and every licensing row as they were", c.rejectedLeavesRows)
		each(t, "a cert of another license asks before it replaces the stored one", c.asksBeforeReplacing)
	})
	t.Run("license routes by role (`license.*`)", func(t *testing.T) {
		w := harness.SeedWorld(t, c.s)
		c.routesByRole(t, w, each)
	})
}

// instanceIDPattern is the shape of an instance id: inst_ and 32 lowercase hex characters.
var instanceIDPattern = regexp.MustCompile(`^inst_[0-9a-f]{32}$`)

func (c *certSuite) startsUnlicensed(t *testing.T) {
	first := c.status(t)
	harness.Equal(t, "state", first.State, "unlicensed")
	if !instanceIDPattern.MatchString(first.InstanceID) {
		t.Errorf("instanceId %q does not match %s", first.InstanceID, instanceIDPattern)
	}
	harness.Equal(t, "instanceId on the second read", c.status(t).InstanceID, first.InstanceID)
}

func (c *certSuite) acceptsValid(t *testing.T) {
	c.accept(t, c.cert(t, nil))
	got := c.status(t)
	harness.Equal(t, "status", [3]any{got.State, harness.Deref(t, got.Plan, "plan"), got.SubEndWarning}, [3]any{"active", "paid", false})
	harness.Equal(t, "features", got.Features, []string{"feature_a"})
}

func (c *certSuite) rejectsPayloadByte(t *testing.T) {
	c.expectRejected(t, strings.Replace(c.cert(t, nil), `"paid"`, `"paie"`, 1), "bad_signature")
}

func (c *certSuite) rejectsSignatureByte(t *testing.T) {
	cert := c.withSignatures(t, func(sigs []signature) []signature {
		sig := fmt.Sprint(harness.First(t, sigs, "signatures")["sig"])
		first := "A"
		if strings.HasPrefix(sig, "A") {
			first = "B"
		}
		sigs[0]["sig"] = first + sig[1:]
		return sigs
	})
	c.expectRejected(t, cert, "bad_signature")
}

func (c *certSuite) rejectsUnknownKid(t *testing.T) {
	cert := c.withSignatures(t, func(sigs []signature) []signature {
		harness.First(t, sigs, "signatures")["kid"] = "ffffffffffffffff"
		return sigs
	})
	c.expectRejected(t, cert, "missing_signature")
}

func (c *certSuite) ignoresUnknownAlg(t *testing.T) {
	c.accept(t, c.withSignatures(t, func(sigs []signature) []signature { return append([]signature{unknownAlg}, sigs...) }))
	harness.Equal(t, "state", c.status(t).State, "active")
}

func (c *certSuite) rejectsOnlyUnknownAlg(t *testing.T) {
	c.expectRejected(t, c.withSignatures(t, func([]signature) []signature { return []signature{unknownAlg} }), "missing_signature")
}

func (c *certSuite) rejectsForgedNextToValid(t *testing.T) {
	forged := signature{"alg": "Ed25519", "kid": c.standby.Trusted().Kid, "sig": "AAAA"}
	c.expectRejected(t, c.withSignatures(t, func(sigs []signature) []signature { return append(sigs, forged) }), "bad_signature")
}

func (c *certSuite) keepsUnknownField(t *testing.T) {
	c.accept(t, c.cert(t, map[string]any{"new_field": map[string]any{"nested": []any{1, "x", true}}}))
	harness.Equal(t, "state", c.status(t).State, "active")
}

// acceptsNonBMPPayload signs payloads whose canonical form (RFC 8785) depends on UTF-16 key order and on U+2028/U+2029
// staying unescaped: a signature over any other form fails to verify.
func (c *certSuite) acceptsNonBMPPayload(t *testing.T) {
	cert := c.cert(t, map[string]any{
		"plan":       "pa\u2028id\u2029<&>\U0001F600",
		"\U0001F600": "emoji key sorts before the next one",
		"\uFF5E":     "a\u2028b\u2029c \"q\" \\ \t",
	})
	c.accept(t, cert)
	got := c.status(t)
	harness.Equal(t, "state", got.State, "active")
	harness.Equal(t, "plan", harness.Deref(t, got.Plan, "plan"), "pa\u2028id\u2029<&>\U0001F600")
}

func (c *certSuite) rejectsOtherInstance(t *testing.T) {
	c.expectRejected(t, c.cert(t, map[string]any{"instance_id": "inst_other"}), "wrong_instance")
}

func (c *certSuite) rejectsIatAfterExp(t *testing.T) {
	c.expectRejected(t, c.cert(t, map[string]any{"iat": now() + 5*daySeconds, "exp": now() + daySeconds}), "iat_after_exp")
}

func (c *certSuite) rejectsUnknownVersion(t *testing.T) {
	c.expectRejected(t, c.cert(t, map[string]any{"v": 2}), "unknown_version")
}

func (c *certSuite) rejectsOlderCert(t *testing.T) {
	newer := c.cert(t, map[string]any{"iat": now() - 10, "plan": "paid"})
	older := c.cert(t, map[string]any{"iat": now() - 500, "plan": "other"})
	c.accept(t, newer)
	assertFailure(t, c.postCert(t, older), http.StatusConflict, "older_cert")
	harness.Equal(t, "plan", *c.status(t).Plan, "paid")
	// The same cert again, and another license with an older iat, are fine.
	c.accept(t, newer)
	c.replace(t, c.cert(t, map[string]any{"license_id": "lic_b", "iat": now() - 900}))
}

func (c *certSuite) derivesStates(t *testing.T) {
	assertState := func(want string) {
		t.Helper()
		harness.Equal(t, "state", c.status(t).State, want)
	}
	// active, with the sub_end warning inside 7 days
	c.accept(t, c.cert(t, map[string]any{"exp": now() + daySeconds, "sub_end": now() + 5*daySeconds}))
	got := c.status(t)
	harness.Equal(t, "active with a warning", [2]any{got.State, got.SubEndWarning}, [2]any{"active", true})

	// grace: past exp, inside 14 days
	resetLicense(t)
	c.accept(t, c.cert(t, map[string]any{"iat": now() - 10*daySeconds, "exp": now() - daySeconds}))
	assertState("grace")

	// expired: past exp + 14 days
	resetLicense(t)
	c.accept(t, c.cert(t, map[string]any{"iat": now() - 40*daySeconds, "exp": now() - graceSeconds - daySeconds}))
	assertState("expired")

	// a clock moved back does not return active: the instance already saw a later time
	resetLicense(t)
	c.accept(t, c.cert(t, map[string]any{"exp": now() + 3600}))
	assertState("active")
	harness.Exec(t, `update licensing.instance set max_seen_now = $1`, now()+7200)
	assertState("grace")
}

func (c *certSuite) needsSession(t *testing.T) {
	harness.Equal(t, "status", harness.Raw(t, c.s, http.MethodGet, "/api/v1/license", nil, nil).Status, http.StatusUnauthorized)
}

// storedLicense is the row of licensing.instance_license.
type storedLicense struct {
	LicenseID     string     `db:"license_id"`
	Iat           string     `db:"iat"`
	RenewalToken  *string    `db:"renewal_token"`
	LastRenewedAt *time.Time `db:"last_renewed_at"`
	CertRaw       string     `db:"cert_raw"`
}

const storedLicenseSQL = `select license_id, iat::text as iat, renewal_token, last_renewed_at, cert_raw from licensing.instance_license`

func (c *certSuite) persistedLifecycle(t *testing.T) {
	iat := now() - 100
	first := c.accept(t, c.cert(t, map[string]any{"iat": iat}))
	first.ValidateContract(t)
	got := harness.Decode[status](t, first)
	harness.Equal(t, "response", [2]any{got.State, harness.Deref(t, got.Plan, "plan")}, [2]any{"active", "paid"})

	stored := harness.One[storedLicense](t, storedLicenseSQL)
	harness.Equal(t, "stored license", [4]any{stored.LicenseID, stored.Iat, stored.RenewalToken, stored.LastRenewedAt}, [4]any{"lic_test", fmt.Sprint(iat), (*string)(nil), (*time.Time)(nil)})
	var raw struct {
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal([]byte(stored.CertRaw), &raw); err != nil {
		t.Fatal(err)
	}
	harness.Equal(t, "stored cert", [2]any{raw.Payload["license_id"], raw.Payload["plan"]}, [2]any{"lic_test", "paid"})
	harness.Equal(t, "max_iat", harness.One[string](t, `select max_iat::text from licensing.license_iat_seen where license_id = 'lic_test'`), fmt.Sprint(iat))
	if clock := harness.One[int64](t, `select max_seen_now from licensing.instance`); clock < now()-5 {
		t.Errorf("max_seen_now = %d, want at least now - 5", clock)
	}

	// The same license, newer: the renewal token and the renewal time stay (set here as an activation would).
	harness.Exec(t, `update licensing.instance_license set renewal_token = 'tok-kept', last_renewed_at = now()`)
	c.accept(t, c.cert(t, map[string]any{"iat": iat + 50, "plan": "paid-2"}))
	kept := harness.One[storedLicense](t, storedLicenseSQL)
	harness.Equal(t, "kept renewal state", [2]any{kept.RenewalToken, kept.Iat}, [2]any{new("tok-kept"), fmt.Sprint(iat + 50)})
	if kept.LastRenewedAt == nil {
		t.Error("last_renewed_at was cleared")
	}
	harness.Equal(t, "plan", *c.status(t).Plan, "paid-2")

	// Another license: both are cleared and the high-water mark of each license is kept.
	c.replace(t, c.cert(t, map[string]any{"license_id": "lic_other", "iat": iat + 60}))
	swapped := harness.One[storedLicense](t, storedLicenseSQL)
	harness.Equal(t, "swapped license", [3]any{swapped.LicenseID, swapped.RenewalToken, swapped.LastRenewedAt}, [3]any{"lic_other", (*string)(nil), (*time.Time)(nil)})
	marks := harness.Rows[string](t, `select license_id from licensing.license_iat_seen where license_id in ('lic_test', 'lic_other') order by license_id`)
	harness.Equal(t, "high-water marks", marks, []string{"lic_other", "lic_test"})
	read := c.status(t)
	harness.Equal(t, "read back", [2]any{read.State, read.LastRenewedAt}, [2]any{"active", (*int64)(nil)})
}

func (c *certSuite) rejectedLeavesRows(t *testing.T) {
	c.accept(t, c.cert(t, nil))
	before := licensingDigest(t)
	harness.Exec(t, `update licensing.instance set max_seen_now = 0`)
	for _, tc := range []struct {
		cert   string
		code   int
		reason string
	}{
		{c.withSignatures(t, func(sigs []signature) []signature {
			harness.First(t, sigs, "signatures")["sig"] = "AAAA"
			return sigs
		}), http.StatusBadRequest, "bad_signature"},
		{c.cert(t, map[string]any{"scope": "org", "org_id": "x"}), http.StatusBadRequest, "wrong_scope"},
		{c.cert(t, map[string]any{"iat": now() - 9000}), http.StatusConflict, "older_cert"},
	} {
		assertFailure(t, c.postCert(t, tc.cert), tc.code, tc.reason)
	}
	harness.Equal(t, "licensing rows", licensingDigest(t), before)
	// The trace a refusal leaves by design: the clock mark moved.
	if clock := harness.One[int64](t, `select max_seen_now from licensing.instance`); clock < now()-5 {
		t.Errorf("max_seen_now = %d, want at least now - 5", clock)
	}
	harness.Equal(t, "state", c.status(t).State, "active")
}

// asksBeforeReplacing checks that only a cert of another license needs `replace`, that the question changes
// neither the license nor its renewal, and that a bad cert gets its own error and not the question.
func (c *certSuite) asksBeforeReplacing(t *testing.T) {
	iat := now() - 100
	c.accept(t, c.cert(t, map[string]any{"iat": iat}))
	// The stored license renews, as an activation would leave it.
	harness.Exec(t, `update licensing.instance_license set renewal_token = 'tok-kept', last_renewed_at = now()`)
	// A newer cert of the same license needs no confirmation.
	c.accept(t, c.cert(t, map[string]any{"iat": iat + 10, "plan": "paid-2"}))
	before, read := licensingDigest(t), c.status(t)
	harness.Equal(t, "plan", harness.Deref(t, read.Plan, "plan"), "paid-2")

	other := map[string]any{"license_id": "lic_other", "iat": iat + 20, "plan": "other"}
	for _, body := range []map[string]any{
		{"cert": c.cert(t, other)},
		{"cert": c.cert(t, other), "replace": false},
	} {
		r := harness.API(t, c.s, c.cookie, http.MethodPost, "/api/v1/license/cert", body)
		assertFailure(t, r, http.StatusConflict, "replace_required")
	}
	forged := strings.Replace(c.cert(t, other), `"other"`, `"othes"`, 1)
	assertFailure(t, c.postCert(t, forged), http.StatusBadRequest, "bad_signature")
	foreign := maps.Clone(other)
	foreign["instance_id"] = "inst_other"
	assertFailure(t, c.postCert(t, c.cert(t, foreign)), http.StatusBadRequest, "wrong_instance")
	harness.Equal(t, "licensing rows", licensingDigest(t), before)
	harness.Equal(t, "read back", c.status(t), read)

	c.replace(t, c.cert(t, other))
	stored := harness.One[storedLicense](t, storedLicenseSQL)
	harness.Equal(t, "replaced license", [4]any{stored.LicenseID, stored.Iat, stored.RenewalToken, stored.LastRenewedAt},
		[4]any{"lic_other", fmt.Sprint(iat + 20), (*string)(nil), (*time.Time)(nil)})
	replaced := c.status(t)
	harness.Equal(t, "plan after the replacement", harness.Deref(t, replaced.Plan, "plan"), "other")

	// An older cert of the license that was replaced is refused as older, without the question.
	after := licensingDigest(t)
	assertFailure(t, c.postCert(t, c.cert(t, map[string]any{"iat": iat})), http.StatusConflict, "older_cert")
	harness.Equal(t, "licensing rows after the older cert", licensingDigest(t), after)
}
