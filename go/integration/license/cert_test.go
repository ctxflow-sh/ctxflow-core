//go:build integration

package license

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	day = int64(86_400)
	// certSigningPrefix is the prefix of the signed bytes: prefix || JCS(payload) (RFC 8785).
	certSigningPrefix = "ctxflow-license-v1\n"
	// graceSeconds is how long a cert keeps its paid features after exp: 14 days.
	graceSeconds = 14 * day
	// instanceAdminEmail is the verified email of the signed-in user, listed as the instance admin of the server.
	instanceAdminEmail = "license-instance-admin@example.test"
)

// testKey is an Ed25519 key pair; kid is 16 hex of the SHA-256 of the raw public key.
type testKey struct {
	kid       string
	private   ed25519.PrivateKey
	publicKey string
}

func newKey(t *testing.T) testKey {
	t.Helper()
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(pub)
	return testKey{kid: hex.EncodeToString(sum[:])[:16], private: private, publicKey: base64.RawURLEncoding.EncodeToString(pub)}
}

// signer says how one signature of a cert is made: with a key, or as the literal text raw.
type signer struct {
	alg, kid string
	key      ed25519.PrivateKey
	raw      string
}

// jcs encodes v as canonical JSON (RFC 8785) for the values of the certs: sorted keys, integers, no HTML escaping.
func jcs(t *testing.T, v any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// makeCert signs "ctxflow-license-v1\n" || JCS(payload) as each signer says and returns the cert as raw JSON text.
func makeCert(t *testing.T, payload map[string]any, signers ...signer) string {
	t.Helper()
	message := append([]byte(certSigningPrefix), jcs(t, payload)...)
	var signatures []map[string]any
	for _, s := range signers {
		sig := s.raw
		if s.key != nil {
			sig = base64.RawURLEncoding.EncodeToString(ed25519.Sign(s.key, message))
		}
		signatures = append(signatures, map[string]any{"alg": s.alg, "kid": s.kid, "sig": sig})
	}
	return string(jcs(t, map[string]any{"payload": payload, "signatures": signatures}))
}

// certSuite is what the cases of TestLicenseCert share.
type certSuite struct {
	s          *harness.Server
	cookie     harness.Credential
	instanceID string
	active     testKey
	standby    testKey
}

func now() int64 { return time.Now().Unix() }

// asActive signs with the active key.
func (c *certSuite) asActive() signer {
	return signer{alg: "Ed25519", kid: c.active.kid, key: c.active.private}
}

// payload is a valid v1 payload bound to this instance; over replaces fields.
func (c *certSuite) payload(over map[string]any) map[string]any {
	p := map[string]any{
		"v": 1, "license_id": "lic_test", "scope": "instance", "instance_id": c.instanceID, "plan": "paid",
		"features": []string{"feature_a"}, "limits": map[string]any{}, "iat": now() - 100, "exp": now() + 10*day, "sub_end": now() + 300*day,
	}
	for k, v := range over {
		p[k] = v
	}
	return p
}

// cert is a cert signed by the active key.
func (c *certSuite) cert(t *testing.T, over map[string]any) string {
	t.Helper()
	return makeCert(t, c.payload(over), c.asActive())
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

func (c *certSuite) status(t *testing.T) status { return licenseStatus(t, c.s, c.cookie) }

// expectRejected checks a refused cert: status, reason, and that the instance stays unlicensed.
func (c *certSuite) expectRejected(t *testing.T, cert string, code int, reason string) {
	t.Helper()
	assertFailure(t, c.postCert(t, cert), code, reason)
	harness.AssertEqual(t, c.status(t).State, "unlicensed", "state")
}

func TestLicenseCert(t *testing.T) {
	c := &certSuite{active: newKey(t), standby: newKey(t)}
	var keys []map[string]string
	for _, k := range []testKey{c.active, c.standby} {
		keys = append(keys, map[string]string{"alg": "Ed25519", "kid": k.kid, "publicKey": k.publicKey})
	}
	ring, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	c.s = harness.StartServer(t, harness.WithEnv("CTXFLOW_LICENSE_CACHE_SECONDS", "0"), harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", instanceAdminEmail),
		harness.WithEnv("CTXFLOW_TEST_PUBLIC_KEYS", string(ring)))
	c.cookie = harness.Credential{Cookie: harness.SeedMember(t, harness.SeedTenant(t, "license"),
		harness.MemberOpts{Role: harness.RoleOwner, Email: instanceAdminEmail}).Cookie}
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
	})
	t.Run("license routes by role (`license.*`)", func(t *testing.T) {
		w := harness.SeedWorld(t, c.s)
		c.routesByRole(t, w, each)
	})
}

func (c *certSuite) startsUnlicensed(t *testing.T) {
	first := c.status(t)
	harness.AssertEqual(t, first.State, "unlicensed", "state")
	if len(first.InstanceID) != len("inst_")+32 || !strings.HasPrefix(first.InstanceID, "inst_") {
		t.Errorf("instanceId %q is not inst_ and 32 hex characters", first.InstanceID)
	}
	harness.AssertEqual(t, c.status(t).InstanceID, first.InstanceID, "instanceId on the second read")
}

func (c *certSuite) acceptsValid(t *testing.T) {
	c.accept(t, c.cert(t, nil))
	got := c.status(t)
	harness.AssertEqual(t, [3]any{got.State, *got.Plan, got.SubEndWarning}, [3]any{"active", "paid", false}, "status")
	harness.AssertEqual(t, got.Features, []string{"feature_a"}, "features")
}

func (c *certSuite) rejectsPayloadByte(t *testing.T) {
	c.expectRejected(t, strings.Replace(c.cert(t, nil), `"paid"`, `"paie"`, 1), http.StatusBadRequest, "bad_signature")
}

func (c *certSuite) rejectsSignatureByte(t *testing.T) {
	var parsed struct {
		Payload    map[string]any      `json:"payload"`
		Signatures []map[string]string `json:"signatures"`
	}
	if err := json.Unmarshal([]byte(c.cert(t, nil)), &parsed); err != nil {
		t.Fatal(err)
	}
	sig := parsed.Signatures[0]["sig"]
	first := "A"
	if strings.HasPrefix(sig, "A") {
		first = "B"
	}
	parsed.Signatures[0]["sig"] = first + sig[1:]
	c.expectRejected(t, string(jcs(t, parsed)), http.StatusBadRequest, "bad_signature")
}

func (c *certSuite) rejectsUnknownKid(t *testing.T) {
	s := c.asActive()
	s.kid = "ffffffffffffffff"
	c.expectRejected(t, makeCert(t, c.payload(nil), s), http.StatusBadRequest, "missing_signature")
}

func (c *certSuite) ignoresUnknownAlg(t *testing.T) {
	c.accept(t, makeCert(t, c.payload(nil), signer{alg: "ML-DSA-65", kid: "x", raw: "AAAA"}, c.asActive()))
	harness.AssertEqual(t, c.status(t).State, "active", "state")
}

func (c *certSuite) rejectsOnlyUnknownAlg(t *testing.T) {
	c.expectRejected(t, makeCert(t, c.payload(nil), signer{alg: "ML-DSA-65", kid: "x", raw: "AAAA"}), http.StatusBadRequest, "missing_signature")
}

func (c *certSuite) rejectsForgedNextToValid(t *testing.T) {
	forged := signer{alg: "Ed25519", kid: c.standby.kid, raw: "AAAA"}
	c.expectRejected(t, makeCert(t, c.payload(nil), c.asActive(), forged), http.StatusBadRequest, "bad_signature")
}

func (c *certSuite) keepsUnknownField(t *testing.T) {
	c.accept(t, c.cert(t, map[string]any{"new_field": map[string]any{"nested": []any{1, "x", true}}}))
	harness.AssertEqual(t, c.status(t).State, "active", "state")
}

func (c *certSuite) rejectsOtherInstance(t *testing.T) {
	c.expectRejected(t, c.cert(t, map[string]any{"instance_id": "inst_other"}), http.StatusBadRequest, "wrong_instance")
}

func (c *certSuite) rejectsIatAfterExp(t *testing.T) {
	c.expectRejected(t, c.cert(t, map[string]any{"iat": now() + 5*day, "exp": now() + day}), http.StatusBadRequest, "iat_after_exp")
}

func (c *certSuite) rejectsUnknownVersion(t *testing.T) {
	c.expectRejected(t, c.cert(t, map[string]any{"v": 2}), http.StatusBadRequest, "unknown_version")
}

func (c *certSuite) rejectsOlderCert(t *testing.T) {
	newer := c.cert(t, map[string]any{"iat": now() - 10, "plan": "paid"})
	older := c.cert(t, map[string]any{"iat": now() - 500, "plan": "other"})
	c.accept(t, newer)
	assertFailure(t, c.postCert(t, older), http.StatusConflict, "older_cert")
	harness.AssertEqual(t, *c.status(t).Plan, "paid", "plan")
	// The same cert again, and another license with an older iat, are fine.
	c.accept(t, newer)
	c.accept(t, c.cert(t, map[string]any{"license_id": "lic_b", "iat": now() - 900}))
}

func (c *certSuite) derivesStates(t *testing.T) {
	assertState := func(want string) {
		t.Helper()
		harness.AssertEqual(t, c.status(t).State, want, "state")
	}
	// active, with the sub_end warning inside 30 days
	c.accept(t, c.cert(t, map[string]any{"exp": now() + day, "sub_end": now() + 10*day}))
	got := c.status(t)
	harness.AssertEqual(t, [2]any{got.State, got.SubEndWarning}, [2]any{"active", true}, "active with a warning")

	// grace: past exp, inside 14 days
	resetLicense(t)
	c.accept(t, c.cert(t, map[string]any{"iat": now() - 10*day, "exp": now() - day}))
	assertState("grace")

	// expired: past exp + 14 days
	resetLicense(t)
	c.accept(t, c.cert(t, map[string]any{"iat": now() - 40*day, "exp": now() - graceSeconds - day}))
	assertState("expired")

	// a clock moved back does not return active: the instance already saw a later time
	resetLicense(t)
	c.accept(t, c.cert(t, map[string]any{"exp": now() + 3600}))
	assertState("active")
	harness.Exec(t, `update licensing.instance set max_seen_now = $1`, now()+7200)
	assertState("grace")
}

func (c *certSuite) needsSession(t *testing.T) {
	harness.AssertEqual(t, harness.Raw(t, c.s, http.MethodGet, "/api/v1/license", nil, nil).Status, http.StatusUnauthorized, "status")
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
	harness.AssertEqual(t, [2]any{got.State, *got.Plan}, [2]any{"active", "paid"}, "response")

	stored := harness.One[storedLicense](t, storedLicenseSQL)
	harness.AssertEqual(t, [4]any{stored.LicenseID, stored.Iat, stored.RenewalToken, stored.LastRenewedAt},
		[4]any{"lic_test", fmt.Sprint(iat), (*string)(nil), (*time.Time)(nil)}, "stored license")
	var raw struct {
		Payload map[string]any `json:"payload"`
	}
	if err := json.Unmarshal([]byte(stored.CertRaw), &raw); err != nil {
		t.Fatal(err)
	}
	harness.AssertEqual(t, [2]any{raw.Payload["license_id"], raw.Payload["plan"]}, [2]any{"lic_test", "paid"}, "stored cert")
	harness.AssertEqual(t, harness.One[string](t, `select max_iat::text from licensing.license_iat_seen where license_id = 'lic_test'`), fmt.Sprint(iat), "max_iat")
	if clock := harness.One[int64](t, `select max_seen_now from licensing.instance`); clock < now()-5 {
		t.Errorf("max_seen_now = %d, want at least now - 5", clock)
	}

	// The same license, newer: the renewal token and the renewal time stay (set here as an activation would).
	harness.Exec(t, `update licensing.instance_license set renewal_token = 'tok-kept', last_renewed_at = now()`)
	c.accept(t, c.cert(t, map[string]any{"iat": iat + 50, "plan": "paid-2"}))
	kept := harness.One[storedLicense](t, storedLicenseSQL)
	harness.AssertEqual(t, [2]any{kept.RenewalToken, kept.Iat}, [2]any{ptrTo("tok-kept"), fmt.Sprint(iat + 50)}, "kept renewal state")
	if kept.LastRenewedAt == nil {
		t.Error("last_renewed_at was cleared")
	}
	harness.AssertEqual(t, *c.status(t).Plan, "paid-2", "plan")

	// Another license: both are cleared and the high-water mark of each license is kept.
	c.accept(t, c.cert(t, map[string]any{"license_id": "lic_other", "iat": iat + 60}))
	swapped := harness.One[storedLicense](t, storedLicenseSQL)
	harness.AssertEqual(t, [3]any{swapped.LicenseID, swapped.RenewalToken, swapped.LastRenewedAt}, [3]any{"lic_other", (*string)(nil), (*time.Time)(nil)}, "swapped license")
	marks := harness.Rows[string](t, `select license_id from licensing.license_iat_seen where license_id in ('lic_test', 'lic_other') order by license_id`)
	harness.AssertEqual(t, marks, []string{"lic_other", "lic_test"}, "high-water marks")
	read := c.status(t)
	harness.AssertEqual(t, [2]any{read.State, read.LastRenewedAt}, [2]any{"active", (*int64)(nil)}, "read back")
}

func ptrTo[T any](v T) *T { return &v }

func (c *certSuite) rejectedLeavesRows(t *testing.T) {
	c.accept(t, c.cert(t, nil))
	before := licensingDigest(t)
	harness.Exec(t, `update licensing.instance set max_seen_now = 0`)
	for _, tc := range []struct {
		cert   string
		code   int
		reason string
	}{
		{makeCert(t, c.payload(nil), signer{alg: "Ed25519", kid: c.active.kid, raw: "AAAA"}), http.StatusBadRequest, "bad_signature"},
		{c.cert(t, map[string]any{"scope": "org", "org_id": "x"}), http.StatusBadRequest, "wrong_scope"},
		{c.cert(t, map[string]any{"iat": now() - 9000}), http.StatusConflict, "older_cert"},
	} {
		assertFailure(t, c.postCert(t, tc.cert), tc.code, tc.reason)
	}
	harness.AssertEqual(t, licensingDigest(t), before, "licensing rows")
	// The trace a refusal leaves by design: the clock mark moved.
	if clock := harness.One[int64](t, `select max_seen_now from licensing.instance`); clock < now()-5 {
		t.Errorf("max_seen_now = %d, want at least now - 5", clock)
	}
	harness.AssertEqual(t, c.status(t).State, "active", "state")
}
