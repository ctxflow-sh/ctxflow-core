//go:build integration

package license

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// activationSuite is what the cases of TestLicenseActivation share: the license server stub and the signed-in user,
// who is the instance admin of every core a case starts unless it says otherwise.
type activationSuite struct {
	stub   *harness.LicenseStub
	cookie harness.Credential
	// email is the verified email of the seeded user.
	email  string
	keySeq atomic.Int64
}

// startCore starts a built core against the stub; cacheSeconds is the window of its license cache. The core stops
// when the case ends, so a background sync or an env key cannot touch the next case.
func (a *activationSuite) startCore(t *testing.T, cacheSeconds int, env map[string]string) *harness.Server {
	t.Helper()
	ring, err := json.Marshal([]map[string]string{{"alg": "Ed25519", "kid": a.stub.Kid, "publicKey": a.stub.PublicKey}})
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{
		"CTXFLOW_TEST_PUBLIC_KEYS":      string(ring),
		"CTXFLOW_LICENSE_SERVER_URL":    a.stub.BaseURL,
		"CTXFLOW_LICENSE_CACHE_SECONDS": fmt.Sprint(cacheSeconds),
		"CTXFLOW_INSTANCE_ADMINS":       a.email,
	}
	for k, v := range env {
		vars[k] = v
	}
	return harness.StartServer(t, harness.WithEnvMap(vars))
}

// newLicense registers a license on the stub under a key of its own and returns the key.
func (a *activationSuite) newLicense(t *testing.T, over map[string]any) string {
	t.Helper()
	key := fmt.Sprintf("key-%d-%d", os.Getpid(), a.keySeq.Add(1))
	body := map[string]any{"key": key, "plan": "plan_a", "features": []string{"feature_a"}}
	for k, v := range over {
		body[k] = v
	}
	a.stub.Control(t, "/control/license", body)
	return key
}

func (a *activationSuite) status(t *testing.T, core *harness.Server) status {
	t.Helper()
	return licenseStatus(t, core, a.cookie)
}

func (a *activationSuite) post(t *testing.T, core *harness.Server, path string, body any) harness.Resp {
	t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	return harness.API(t, core, a.cookie, http.MethodPost, path, body)
}

// waitStatus polls until done holds for the status of core.
func (a *activationSuite) waitStatus(t *testing.T, core *harness.Server, done func(status) bool, timeout time.Duration) status {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		s := a.status(t, core)
		if done(s) {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("status never matched: %+v", s)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func (a *activationSuite) active(s status) bool { return s.State == "active" }

// callsTo lists the calls the stub received on the path.
func (a *activationSuite) callsTo(t *testing.T, path string) []harness.StubRequest {
	t.Helper()
	var calls []harness.StubRequest
	for _, r := range a.stub.Requests(t) {
		if r.Path == path {
			calls = append(calls, r)
		}
	}
	return calls
}

// sortedFields is the field names of a stub request, sorted.
func sortedFields(r harness.StubRequest) []string {
	f := slices.Clone(r.Fields)
	slices.Sort(f)
	return f
}

// clockAt makes the core believe the clock reached t (the max_seen_now mechanism of the state).
func clockAt(t *testing.T, at int64) {
	harness.Exec(t, `update licensing.instance set max_seen_now = $1`, at)
}

func TestLicenseActivation(t *testing.T) {
	a := &activationSuite{stub: harness.StartLicenseStub(t)}
	tenant := harness.SeedTenant(t, "license-act")
	owner := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleOwner})
	a.cookie, a.email = harness.Credential{Cookie: owner.Cookie}, owner.Email
	t.Run("license activation and renewal (V2)", func(t *testing.T) {
		each := func(name string, fn func(*testing.T)) {
			t.Run(name, func(t *testing.T) {
				harness.Exec(t, `delete from licensing.instance_license`)
				harness.Exec(t, `delete from licensing.license_iat_seen`)
				harness.Exec(t, `update licensing.instance set max_seen_now = 0, lock_until = null, lock_owner = null,
				last_attempt_at = null, clock_skew_seconds = null`)
				a.stub.Control(t, "/control/clear-requests", nil)
				a.stub.Control(t, "/control/clock", map[string]any{"offset_seconds": 0})
				a.stub.Start(t)
				fn(t)
			})
		}

		each("(a) activates from CTXFLOW_LICENSE_KEY at startup", a.activatesFromEnv)
		each("(b) activates with a key and with an activation token to the same state", a.activatesWithKeyAndToken)
		each("(c) Renew now brings a plan change without a restart, and flags a skewed clock", a.renewNow)
		each("(d) with the stub down it stays active until exp and in grace until exp + 14 days", a.stubDown)
		each("(e) a lost renew response and a retry do not break the license", a.lostRenewResponse)
		each("(h) only a verified email listed in CTXFLOW_INSTANCE_ADMINS manages the license", a.instanceAdmins)
		each("(g) maps 401, 409 and 410 of the license server to their results", a.mapsServerErrors)
		each("(f) two cores on the same database: one instance, one activation, one renewal per cycle", a.twoCores)
	})
}

func (a *activationSuite) activatesFromEnv(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, map[string]string{"CTXFLOW_LICENSE_KEY": key})
	got := a.waitStatus(t, core, a.active, 20*time.Second)
	harness.AssertEqual(t, [2]any{*got.Plan, got.Features}, [2]any{"plan_a", []string{"feature_a"}}, "plan and features")
	if got.LastRenewedAt == nil {
		t.Error("lastRenewedAt is null after the activation")
	}
	activations := a.callsTo(t, "/v1/activate")
	harness.AssertEqual(t, len(activations), 1, "activations")
	// The body is the closed field list.
	harness.AssertEqual(t, sortedFields(activations[0]), []string{"domain", "instance_id", "key", "version"}, "activation fields")
}

func (a *activationSuite) activatesWithKeyAndToken(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	harness.AssertEqual(t, a.status(t, core).State, "unlicensed", "state")
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key}).RequireStatus(t, http.StatusOK)
	fromKey := a.status(t, core)

	harness.Exec(t, `delete from licensing.instance_license`)
	harness.Exec(t, `delete from licensing.license_iat_seen`)
	harness.AssertEqual(t, a.status(t, core).State, "unlicensed", "state after the delete")
	token := a.stub.Control(t, "/control/activation-token", map[string]any{"key": key})["activation_token"]
	a.post(t, core, "/api/v1/license/activate", map[string]any{"activation_token": token}).RequireStatus(t, http.StatusOK)
	fromToken := a.status(t, core)

	harness.AssertEqual(t, fromKey.State, "active", "state from the key")
	same := func(s status) [4]any { return [4]any{s.State, s.InstanceID, *s.Plan, s.Features} }
	harness.AssertEqual(t, same(fromToken), same(fromKey), "state from the token")
	calls := a.callsTo(t, "/v1/activate")
	harness.AssertEqual(t, sortedFields(calls[len(calls)-1]), []string{"activation_token", "domain", "instance_id", "version"}, "token activation fields")
}

func (a *activationSuite) renewNow(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key})
	harness.AssertEqual(t, a.status(t, core).Features, []string{"feature_a"}, "features")

	a.stub.Control(t, "/control/license", map[string]any{"key": key, "plan": "plan_b", "features": []string{"feature_a", "feature_b"}})
	// The stub waits a second so the new cert has a later iat.
	time.Sleep(1100 * time.Millisecond)
	a.post(t, core, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	got := a.status(t, core)
	harness.AssertEqual(t, [3]any{*got.Plan, got.Features, got.ClockSkewWarning}, [3]any{"plan_b", []string{"feature_a", "feature_b"}, false}, "renewed status")

	a.stub.Control(t, "/control/clock", map[string]any{"offset_seconds": 3600})
	time.Sleep(1100 * time.Millisecond)
	a.post(t, core, "/api/v1/license/renew", nil)
	skewed := a.status(t, core)
	harness.AssertEqual(t, skewed.ClockSkewWarning, true, "clockSkewWarning")
	if skewed.ClockSkewSeconds == nil || *skewed.ClockSkewSeconds <= 3500 {
		t.Errorf("clockSkewSeconds = %v, want over 3500", skewed.ClockSkewSeconds)
	}
}

func (a *activationSuite) stubDown(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key})
	before := a.status(t, core)
	harness.AssertEqual(t, before.State, "active", "state")
	exp := *before.Exp

	a.stub.Control(t, "/control/stop", nil)
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusBadGateway, "unreachable")
	got := a.status(t, core)
	harness.AssertEqual(t, [2]any{got.State, *got.Plan}, [2]any{"active", "plan_a"}, "status with the stub down")

	clockAt(t, exp+1)
	harness.AssertEqual(t, a.status(t, core).State, "grace", "state past exp")
	// In grace, "Renew now" with the stub down fails and keeps the plan and features.
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusBadGateway, "unreachable")
	got = a.status(t, core)
	harness.AssertEqual(t, [3]any{got.State, *got.Plan, got.Features}, [3]any{"grace", "plan_a", []string{"feature_a"}}, "status in grace")
	clockAt(t, exp+graceSeconds-1)
	harness.AssertEqual(t, a.status(t, core).State, "grace", "state one second before the end of the grace")
	clockAt(t, exp+graceSeconds)
	expired := a.status(t, core)
	harness.AssertEqual(t, expired.State, "expired", "state at the end of the grace")
	// The failed renewals never deleted the cert.
	harness.AssertEqual(t, harness.One[int](t, `select count(*)::int from licensing.instance_license`), 1, "stored certs")
	harness.AssertEqual(t, *expired.Plan, "plan_a", "plan")
}

func (a *activationSuite) lostRenewResponse(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key})

	a.stub.Control(t, "/control/drop-next", nil)
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusBadGateway, "unreachable")
	harness.AssertEqual(t, a.status(t, core).State, "active", "state")

	time.Sleep(1100 * time.Millisecond)
	a.post(t, core, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	a.post(t, core, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	harness.AssertEqual(t, a.status(t, core).State, "active", "state after the retries")

	renews := a.callsTo(t, "/v1/renew")
	harness.AssertEqual(t, len(renews), 3, "renewals")
	// The retry presented the same token as the lost call; the next one the rotated token.
	harness.AssertEqual(t, renews[1].Token, renews[0].Token, "token of the retry")
	if renews[2].Token == renews[1].Token {
		t.Error("the token was not rotated after the successful retry")
	}
}

func (a *activationSuite) instanceAdmins(t *testing.T) {
	key := a.newLicense(t, nil)
	activate := map[string]any{"key": key}

	// The user owns an org, but is not listed: 403, and `canManage` is false.
	other := a.startCore(t, 0, map[string]string{"CTXFLOW_INSTANCE_ADMINS": "someone-else@example.test"})
	harness.AssertErrorCode(t, a.post(t, other, "/api/v1/license/activate", activate), http.StatusForbidden, "FORBIDDEN")
	// Not an admin: the reduced shape, without the instance id and the other admin fields.
	reduced := harness.Get(t, other, a.cookie, "/api/v1/license").RequireStatus(t, http.StatusOK).Map(t)
	harness.AssertEqual(t, [2]any{reduced["canManage"], reduced["state"]}, [2]any{false, "unlicensed"}, "reduced status")
	for _, field := range []string{"instanceId", "clockSkewSeconds", "keyFromEnv", "lastRenewedAt"} {
		if _, present := reduced[field]; present {
			t.Errorf("the reduced status holds %s", field)
		}
	}

	// Unset (fail closed): nobody is an instance admin.
	unset := a.startCore(t, 0, map[string]string{"CTXFLOW_INSTANCE_ADMINS": ""})
	harness.AssertErrorCode(t, a.post(t, unset, "/api/v1/license/activate", activate), http.StatusForbidden, "FORBIDDEN")

	// Listed, with another case and spaces around it: allowed.
	listed := a.startCore(t, 0, map[string]string{"CTXFLOW_INSTANCE_ADMINS": " x@example.test , " + strings.ToUpper(a.email) + " "})
	harness.AssertEqual(t, a.status(t, listed).CanManage, true, "canManage")
	a.post(t, listed, "/api/v1/license/activate", activate).RequireStatus(t, http.StatusOK)
	harness.AssertEqual(t, a.status(t, listed).State, "active", "state")

	// Listed but not verified: 403.
	harness.Exec(t, `update "user" set email_verified = false where email = $1`, a.email)
	t.Cleanup(func() { harness.Exec(t, `update "user" set email_verified = true where email = $1`, a.email) })
	harness.AssertErrorCode(t, a.post(t, listed, "/api/v1/license/renew", nil), http.StatusForbidden, "FORBIDDEN")
}

func (a *activationSuite) mapsServerErrors(t *testing.T) {
	core := a.startCore(t, 0, nil)
	assertFailure(t, a.post(t, core, "/api/v1/license/activate", map[string]any{"key": "no-such-key"}), http.StatusBadRequest, "invalid_credential")

	full := a.newLicense(t, map[string]any{"max_instances": 1})
	a.stub.Control(t, "/control/bind", map[string]any{"key": full, "instance_id": "inst_other"})
	assertFailure(t, a.post(t, core, "/api/v1/license/activate", map[string]any{"key": full}), http.StatusConflict, "max_instances")
	harness.AssertEqual(t, a.status(t, core).State, "unlicensed", "state")

	key := a.newLicense(t, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key}).RequireStatus(t, http.StatusOK)
	a.stub.Control(t, "/control/cancel", map[string]any{"key": key})
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusGone, "license_cancelled")
	// The cert is kept: the state follows exp, not the cancellation.
	kept := a.status(t, core)
	harness.AssertEqual(t, kept.State, "active", "state after the cancellation")
	clockAt(t, *kept.Exp+1)
	harness.AssertEqual(t, a.status(t, core).State, "grace", "state past exp")
	// The instance holds a license: replacing it needs the explicit confirmation.
	assertFailure(t, a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key}), http.StatusConflict, "replace_required")
	assertFailure(t, a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key, "replace": true}), http.StatusGone, "license_cancelled")
}

func (a *activationSuite) twoCores(t *testing.T) {
	key := a.newLicense(t, nil)
	first := a.startCore(t, 2, map[string]string{"CTXFLOW_LICENSE_KEY": key})
	second := a.startCore(t, 2, map[string]string{"CTXFLOW_LICENSE_KEY": key})
	sa := a.waitStatus(t, first, a.active, 20*time.Second)
	sb := a.waitStatus(t, second, a.active, 20*time.Second)
	harness.AssertEqual(t, sa.InstanceID, sb.InstanceID, "instance id")
	harness.AssertEqual(t, harness.One[int](t, `select count(*)::int from licensing.instance`), 1, "instances")
	activations := a.callsTo(t, "/v1/activate")
	harness.AssertEqual(t, len(activations), 1, "activations")
	harness.AssertEqual(t, activations[0].Key, key, "activated key")

	// A plan change renewed through one node reaches the other inside the cache window.
	a.stub.Control(t, "/control/license", map[string]any{"key": key, "features": []string{"feature_a", "feature_b"}})
	time.Sleep(1100 * time.Millisecond)
	a.post(t, first, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	seenByB := a.waitStatus(t, second, func(s status) bool { return slices.Contains(s.Features, "feature_b") }, 6*time.Second)
	harness.AssertEqual(t, seenByB.State, "active", "state on the second node")

	// A renewal falls due: a request on either node starts the renewal, and only one renews.
	harness.AssertEqual(t, len(a.callsTo(t, "/v1/renew")), 1, "renewals")
	harness.Exec(t, `update licensing.instance_license set last_renewed_at = now() - interval '8 days'`)
	deadline := time.Now().Add(30 * time.Second)
	for len(a.callsTo(t, "/v1/renew")) <= 1 {
		// Reading the status on both nodes is what starts the renewal on each.
		a.status(t, first)
		a.status(t, second)
		if time.Now().After(deadline) {
			t.Fatal("the on-demand renewal never ran")
		}
		time.Sleep(time.Second)
	}
	time.Sleep(3 * time.Second)
	harness.AssertEqual(t, len(a.callsTo(t, "/v1/renew")), 2, "renewals after the cycle")
	if age := time.Now().Unix() - *a.status(t, first).LastRenewedAt; age >= day {
		t.Errorf("lastRenewedAt is %d s old, want under a day", age)
	}
}
