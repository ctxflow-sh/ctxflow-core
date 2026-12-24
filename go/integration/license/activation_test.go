//go:build integration

package license

import (
	"encoding/json"
	"fmt"
	"maps"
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
		"CTXFLOW_HUB_URL":               a.stub.BaseURL,
		"CTXFLOW_LICENSE_CACHE_SECONDS": fmt.Sprint(cacheSeconds),
		"CTXFLOW_INSTANCE_ADMINS":       a.email,
	}
	maps.Copy(vars, env)
	return harness.StartServer(t, harness.WithEnvMap(vars))
}

// newLicense registers a license on the stub under a key of its own and returns the key.
func (a *activationSuite) newLicense(t *testing.T, over map[string]any) string {
	t.Helper()
	key := fmt.Sprintf("key-%d-%d", os.Getpid(), a.keySeq.Add(1))
	body := map[string]any{"key": key, "plan": "plan_a", "features": []string{"feature_a"}}
	maps.Copy(body, over)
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
	t.Helper()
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
	harness.Equal(t, "plan and features", [2]any{harness.Deref(t, got.Plan, "plan"), got.Features}, [2]any{"plan_a", []string{"feature_a"}})
	if got.LastRenewedAt == nil {
		t.Error("lastRenewedAt is null after the activation")
	}
	activations := a.callsTo(t, "/v1/activate")
	harness.Equal(t, "activations", len(activations), 1)
	// The body is the closed field list.
	harness.Equal(t, "activation fields", sortedFields(activations[0]), []string{"domain", "instance_id", "key", "version"})
}

func (a *activationSuite) activatesWithKeyAndToken(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	harness.Equal(t, "state", a.status(t, core).State, "unlicensed")
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key}).RequireStatus(t, http.StatusOK)
	fromKey := a.status(t, core)

	harness.Exec(t, `delete from licensing.instance_license`)
	harness.Exec(t, `delete from licensing.license_iat_seen`)
	harness.Equal(t, "state after the delete", a.status(t, core).State, "unlicensed")
	token := a.stub.Control(t, "/control/activation-token", map[string]any{"key": key})["activation_token"]
	a.post(t, core, "/api/v1/license/activate", map[string]any{"activation_token": token}).RequireStatus(t, http.StatusOK)
	fromToken := a.status(t, core)

	harness.Equal(t, "state from the key", fromKey.State, "active")
	same := func(s status) [4]any {
		return [4]any{s.State, s.InstanceID, harness.Deref(t, s.Plan, "plan"), s.Features}
	}
	harness.Equal(t, "state from the token", same(fromToken), same(fromKey))
	calls := a.callsTo(t, "/v1/activate")
	harness.First(t, calls, "activation calls")
	harness.Equal(t, "token activation fields", sortedFields(calls[len(calls)-1]), []string{"activation_token", "domain", "instance_id", "version"})
}

func (a *activationSuite) renewNow(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key})
	harness.Equal(t, "features", a.status(t, core).Features, []string{"feature_a"})

	a.stub.Control(t, "/control/license", map[string]any{"key": key, "plan": "plan_b", "features": []string{"feature_a", "feature_b"}})
	// The stub waits a second so the new cert has a later iat.
	time.Sleep(1100 * time.Millisecond)
	a.post(t, core, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	got := a.status(t, core)
	harness.Equal(t, "renewed status", [3]any{harness.Deref(t, got.Plan, "plan"), got.Features, got.ClockSkewWarning}, [3]any{"plan_b", []string{"feature_a", "feature_b"}, false})

	a.stub.Control(t, "/control/clock", map[string]any{"offset_seconds": 3600})
	time.Sleep(1100 * time.Millisecond)
	a.post(t, core, "/api/v1/license/renew", nil)
	skewed := a.status(t, core)
	harness.Equal(t, "clockSkewWarning", skewed.ClockSkewWarning, true)
	if skewed.ClockSkewSeconds == nil || *skewed.ClockSkewSeconds <= 3500 {
		t.Errorf("clockSkewSeconds = %v, want over 3500", skewed.ClockSkewSeconds)
	}
}

func (a *activationSuite) stubDown(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key})
	before := a.status(t, core)
	harness.Equal(t, "state", before.State, "active")
	exp := harness.Deref(t, before.Exp, "exp")

	a.stub.Control(t, "/control/stop", nil)
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusBadGateway, "unreachable")
	got := a.status(t, core)
	harness.Equal(t, "status with the stub down", [2]any{got.State, harness.Deref(t, got.Plan, "plan")}, [2]any{"active", "plan_a"})

	clockAt(t, exp+1)
	harness.Equal(t, "state past exp", a.status(t, core).State, "grace")
	// In grace, "Renew now" with the stub down fails and keeps the plan and features.
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusBadGateway, "unreachable")
	got = a.status(t, core)
	harness.Equal(t, "status in grace", [3]any{got.State, harness.Deref(t, got.Plan, "plan"), got.Features}, [3]any{"grace", "plan_a", []string{"feature_a"}})
	clockAt(t, exp+graceSeconds-1)
	harness.Equal(t, "state one second before the end of the grace", a.status(t, core).State, "grace")
	clockAt(t, exp+graceSeconds)
	expired := a.status(t, core)
	harness.Equal(t, "state at the end of the grace", expired.State, "expired")
	// The failed renewals never deleted the cert.
	harness.Equal(t, "stored certs", harness.One[int](t, `select count(*)::int from licensing.instance_license`), 1)
	harness.Equal(t, "plan", harness.Deref(t, expired.Plan, "plan"), "plan_a")
}

func (a *activationSuite) lostRenewResponse(t *testing.T) {
	key := a.newLicense(t, nil)
	core := a.startCore(t, 0, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key})

	a.stub.Control(t, "/control/drop-next", nil)
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusBadGateway, "unreachable")
	harness.Equal(t, "state", a.status(t, core).State, "active")

	time.Sleep(1100 * time.Millisecond)
	a.post(t, core, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	a.post(t, core, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "state after the retries", a.status(t, core).State, "active")

	renews := a.callsTo(t, "/v1/renew")
	harness.Equal(t, "renewals", len(renews), 3)
	// The retry presented the same token as the lost call; the next one the rotated token.
	harness.Equal(t, "token of the retry", renews[1].Token, renews[0].Token)
	if renews[2].Token == renews[1].Token {
		t.Error("the token was not rotated after the successful retry")
	}
}

func (a *activationSuite) instanceAdmins(t *testing.T) {
	key := a.newLicense(t, nil)
	activate := map[string]any{"key": key}

	// The user owns an org, but is not listed: 403, and `canManage` is false.
	other := a.startCore(t, 0, map[string]string{"CTXFLOW_INSTANCE_ADMINS": "someone-else@example.test"})
	harness.AssertCode(t, a.post(t, other, "/api/v1/license/activate", activate), http.StatusForbidden, "FORBIDDEN")
	// Not an admin: the reduced shape, without the instance id and the other admin fields.
	reduced := harness.Get(t, other, a.cookie, "/api/v1/license").RequireStatus(t, http.StatusOK).Map(t)
	harness.Equal(t, "reduced status", [2]any{reduced["canManage"], reduced["state"]}, [2]any{false, "unlicensed"})
	for _, field := range []string{"instanceId", "clockSkewSeconds", "keyFromEnv", "lastRenewedAt"} {
		if _, present := reduced[field]; present {
			t.Errorf("the reduced status holds %s", field)
		}
	}

	// Unset (fail closed): nobody is an instance admin.
	unset := a.startCore(t, 0, map[string]string{"CTXFLOW_INSTANCE_ADMINS": ""})
	harness.AssertCode(t, a.post(t, unset, "/api/v1/license/activate", activate), http.StatusForbidden, "FORBIDDEN")

	// Listed, with another case and spaces around it: allowed.
	listed := a.startCore(t, 0, map[string]string{"CTXFLOW_INSTANCE_ADMINS": " x@example.test , " + strings.ToUpper(a.email) + " "})
	harness.Equal(t, "canManage", a.status(t, listed).CanManage, true)
	a.post(t, listed, "/api/v1/license/activate", activate).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "state", a.status(t, listed).State, "active")

	// Listed but not verified: 403.
	harness.Exec(t, `update "user" set email_verified = false where email = $1`, a.email)
	t.Cleanup(func() { harness.Exec(t, `update "user" set email_verified = true where email = $1`, a.email) })
	harness.AssertCode(t, a.post(t, listed, "/api/v1/license/renew", nil), http.StatusForbidden, "FORBIDDEN")
}

func (a *activationSuite) mapsServerErrors(t *testing.T) {
	core := a.startCore(t, 0, nil)
	assertFailure(t, a.post(t, core, "/api/v1/license/activate", map[string]any{"key": "no-such-key"}), http.StatusBadRequest, "invalid_credential")

	full := a.newLicense(t, map[string]any{"max_instances": 1})
	a.stub.Control(t, "/control/bind", map[string]any{"key": full, "instance_id": "inst_other"})
	assertFailure(t, a.post(t, core, "/api/v1/license/activate", map[string]any{"key": full}), http.StatusConflict, "max_instances")
	harness.Equal(t, "state", a.status(t, core).State, "unlicensed")

	key := a.newLicense(t, nil)
	a.post(t, core, "/api/v1/license/activate", map[string]any{"key": key}).RequireStatus(t, http.StatusOK)
	a.stub.Control(t, "/control/cancel", map[string]any{"key": key})
	assertFailure(t, a.post(t, core, "/api/v1/license/renew", nil), http.StatusGone, "license_cancelled")
	// The cert is kept: the state follows exp, not the cancellation.
	kept := a.status(t, core)
	harness.Equal(t, "state after the cancellation", kept.State, "active")
	clockAt(t, harness.Deref(t, kept.Exp, "exp")+1)
	harness.Equal(t, "state past exp", a.status(t, core).State, "grace")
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
	harness.Equal(t, "instance id", sa.InstanceID, sb.InstanceID)
	harness.Equal(t, "instances", harness.One[int](t, `select count(*)::int from licensing.instance`), 1)
	activations := a.callsTo(t, "/v1/activate")
	harness.Equal(t, "activations", len(activations), 1)
	harness.Equal(t, "activated key", activations[0].Key, key)

	// A plan change renewed through one node reaches the other inside the cache window.
	a.stub.Control(t, "/control/license", map[string]any{"key": key, "features": []string{"feature_a", "feature_b"}})
	time.Sleep(1100 * time.Millisecond)
	// The background activation and sync of the nodes hold the license lease for a moment; a renew while it is held
	// answers busy by design. Wait until no node holds it.
	harness.Eventually(t, 10*time.Second, func() (bool, bool) {
		free := harness.One[bool](t, `select lock_owner is null or lock_until < now() from licensing.instance`)
		return free, free
	})
	a.post(t, first, "/api/v1/license/renew", nil).RequireStatus(t, http.StatusOK)
	seenByB := a.waitStatus(t, second, func(s status) bool { return slices.Contains(s.Features, "feature_b") }, 6*time.Second)
	harness.Equal(t, "state on the second node", seenByB.State, "active")

	// A renewal falls due: a request on either node starts the renewal, and only one renews.
	harness.Equal(t, "renewals", len(a.callsTo(t, "/v1/renew")), 1)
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
	harness.Equal(t, "renewals after the cycle", len(a.callsTo(t, "/v1/renew")), 2)
	if age := time.Now().Unix() - harness.Deref(t, a.status(t, first).LastRenewedAt, "lastRenewedAt"); age >= daySeconds {
		t.Errorf("lastRenewedAt is %d s old, want under a day", age)
	}
}
