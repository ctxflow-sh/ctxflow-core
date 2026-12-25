//go:build integration

package notifications

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The kinds of the license.
const (
	kindSubEnd  = "license.sub_end"
	kindGrace   = "license.grace"
	kindExpired = "license.expired"
)

const day = 24 * time.Hour

// licenseSuite walks the license of the instance through its states. The steps share the license and run in order.
type licenseSuite struct {
	*suite
	key        harness.CertKey
	instanceID string
	// hub answers the version check.
	hub *harness.LicenseStub
	// admin and second are instance administrators; their role in the organization is the lowest.
	admin, second person
	// owner owns the organization and is not an instance administrator.
	owner person
	// iat grows with each cert, so that none is older than the stored one.
	iat int64
	// base is the one instant the dates of every cert count from, so that two certs of the same offsets hold the
	// same dates.
	base time.Time
	// held is set once a cert is pasted. Each cert is of another license, so from then on a paste replaces one.
	held bool
}

// resetLicense leaves the instance with no license, as the other tests of the package expect it.
func resetLicense(t *testing.T) {
	t.Helper()
	harness.Exec(t, `delete from licensing.instance_license`)
	harness.Exec(t, `delete from licensing.license_iat_seen`)
	harness.Exec(t, `update licensing.instance set max_seen_now = 0`)
}

func TestLicenseNotifications(t *testing.T) {
	adminEmail := "admin-" + uuid.NewString() + "@example.test"
	secondEmail := "admin-" + uuid.NewString() + "@example.test"
	key := harness.NewCertKey(t)
	hub := harness.StartLicenseStub(t)
	s := harness.StartServer(t, harness.WithTrustedKeys(key.Trusted()), harness.WithEnvMap(map[string]string{
		"CTXFLOW_LIMITS_SPANS_PER_MONTH":       "10",
		"CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR": "2",
		"CTXFLOW_LICENSE_CACHE_SECONDS":        "0",
		"CTXFLOW_INSTANCE_ADMINS":              adminEmail + "," + secondEmail,
		"CTXFLOW_HUB_URL":                      hub.BaseURL,
		"CTXFLOW_TEST_VERSION":                 runningVersion,
	}))
	f := &licenseSuite{suite: &suite{s: s, w: harness.SeedWorld(t, s)}, key: key, hub: hub, iat: time.Now().Add(-100 * day).Unix(), base: time.Now()}
	tenant := harness.SeedTenant(t, "license-notices")
	admin := func(email string) person {
		m := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleViewer, Email: email})
		return person{tenant: tenant, id: m.UserID, cred: harness.Credential{Cookie: m.Cookie}}
	}
	f.admin, f.second, f.owner = admin(adminEmail), admin(secondEmail), member(t, tenant, harness.RoleOwner)
	resetLicense(t)
	t.Cleanup(func() { resetLicense(t) })
	forgetVersionCheck(t)
	status := harness.OK[struct {
		InstanceID string `json:"instanceId"`
	}](t, harness.Get(t, s, f.admin.cred, "/api/v1/license"))
	f.instanceID = status.InstanceID

	t.Run("no license, and an active one far from its end: no notification", f.quiet)
	t.Run("subscription ending: license.sub_end for instance administrators only, back when the date changes", f.subEnd)
	t.Run("grace: license.grace, back when the expiry date changes, also after a delete", f.grace)
	t.Run("expired: license.expired, critical and blocking, in the banner", f.expired)
	t.Run("expired, a serious advisory and the quota at the hard cap: security, license, quota in the banner", f.bannerPriority)
}

// paste stores a cert that expires expIn after base and whose subscription ends subEndIn after base, and checks the
// state the license answers.
func (f *licenseSuite) paste(t *testing.T, expIn, subEndIn time.Duration, state string) {
	t.Helper()
	f.iat++
	cert := f.key.Sign(map[string]any{
		"v": 1, "license_id": "lic_" + uuid.NewString(), "scope": "instance", "instance_id": f.instanceID, "plan": "paid",
		"features": []string{}, "limits": map[string]any{}, "iat": f.iat, "exp": f.base.Add(expIn).Unix(),
		"sub_end": f.base.Add(subEndIn).Unix(),
	})
	body := map[string]any{"cert": cert}
	if f.held {
		body["replace"] = true
	}
	harness.API(t, f.s, f.admin.cred, http.MethodPost, "/api/v1/license/cert", body).
		RequireStatus(t, http.StatusOK)
	f.held = true
	got := harness.OK[struct {
		State string `json:"state"`
	}](t, harness.Get(t, f.s, f.admin.cred, "/api/v1/license"))
	harness.Equal(t, "license state", got.State, state)
}

// hiddenFromOthers checks that the owner of an organization who is not an instance administrator does not see ref.
func (f *licenseSuite) hiddenFromOthers(t *testing.T, ref string) {
	t.Helper()
	f.assertEmpty(t, f.owner)
	f.assertUnseen(t, f.owner, ref)
}

func (f *licenseSuite) quiet(t *testing.T) {
	f.assertEmpty(t, f.admin)
	f.paste(t, 200*day, 300*day, "active")
	f.assertEmpty(t, f.admin)
}

func (f *licenseSuite) subEnd(t *testing.T) {
	f.paste(t, 5*day, 5*day, "active")
	n := f.condition(t, f.admin, "inbox")
	assertCondition(t, n, kindSubEnd, "warning", "instance", false)
	harness.Equal(t, "summary", f.summary(t, f.admin), summary{Unread: 1})
	harness.Equal(t, "the other administrator", f.condition(t, f.second, "inbox"), n)
	f.hiddenFromOthers(t, n.Ref)

	f.patchTimeless(t, f.admin, f.second, map[string]any{"archived": true}, with(n, false, true))
	harness.Equal(t, "archived box", f.condition(t, f.admin, "archived"), with(n, false, true))
	harness.Equal(t, "inbox of the other administrator", f.condition(t, f.second, "inbox"), n)

	// A renewal that keeps the date is the same notification.
	f.paste(t, 5*day, 5*day, "active")
	harness.Equal(t, "still archived", f.condition(t, f.admin, "archived"), with(n, false, true))

	f.paste(t, 6*day, 6*day, "active")
	next := f.condition(t, f.admin, "inbox")
	assertCondition(t, next, kindSubEnd, "warning", "instance", false)
	if next.Ref == n.Ref {
		t.Error("another subscription end date kept the ref")
	}
	f.assertUnseen(t, f.admin, n.Ref)
}

func (f *licenseSuite) grace(t *testing.T) {
	before := f.condition(t, f.admin, "inbox")
	f.paste(t, -day, 300*day, "grace")
	n := f.condition(t, f.admin, "inbox")
	assertCondition(t, n, kindGrace, "warning", "instance", false)
	f.assertUnseen(t, f.admin, before.Ref)
	f.hiddenFromOthers(t, n.Ref)

	f.patchTimeless(t, f.admin, f.second, map[string]any{"read": true}, with(n, true, false))
	harness.Equal(t, "summary once read", f.summary(t, f.admin), summary{})
	f.remove(t, f.admin, f.second, n.Ref)
	f.assertEmpty(t, f.admin)
	harness.Equal(t, "the other administrator keeps it", f.condition(t, f.second, "inbox"), n)

	f.paste(t, -3*day, 300*day, "grace")
	next := f.condition(t, f.admin, "inbox")
	assertCondition(t, next, kindGrace, "warning", "instance", false)
	if next.Ref == n.Ref {
		t.Error("another expiry date kept the ref")
	}
}

func (f *licenseSuite) expired(t *testing.T) {
	f.paste(t, -30*day, 300*day, "expired")
	n := f.condition(t, f.admin, "inbox")
	assertCondition(t, n, kindExpired, "critical", "instance", true)
	got := f.summary(t, f.admin)
	banner := timeless(t, *harness.Deref(t, &got.Banner, "banner"))
	got.Banner = nil
	harness.Equal(t, "summary", got, summary{Unread: 1, Critical: 1})
	harness.Equal(t, "banner", banner, n)
	f.hiddenFromOthers(t, n.Ref)

	f.assertStays(t, f.admin, n)
	f.patchTimeless(t, f.admin, f.second, map[string]any{"read": true}, with(n, true, false))
	harness.Equal(t, "read back", f.condition(t, f.admin, "inbox"), with(n, true, false))
}

// assertStays checks that the blocking condition n of p can be neither archived nor deleted: 409, and nothing changes.
func (f *suite) assertStays(t *testing.T, p person, n notification) {
	t.Helper()
	for _, c := range []struct {
		method string
		body   any
	}{{http.MethodPatch, map[string]any{"archived": true}}, {http.MethodDelete, nil}} {
		state := stateOf(t, p)
		r := harness.API(t, f.s, p.cred, c.method, itemRoute(n.Ref), c.body)
		harness.AssertCode(t, r, http.StatusConflict, "CONFLICT")
		harness.Equal(t, "rows", stateOf(t, p), state)
		harness.Equal(t, "read back", f.condition(t, p, "inbox"), n)
	}
}

// assertBanner checks which notification is in the banner of p and how many more block.
func (f *suite) assertBanner(t *testing.T, p person, kind string, more int) {
	t.Helper()
	got := f.summary(t, p)
	harness.Equal(t, "banner kind", harness.Deref(t, got.Banner, "banner").Kind, kind)
	harness.Equal(t, "more", got.More, more)
}

func (f *licenseSuite) bannerPriority(t *testing.T) {
	f.fill(t, f.owner, hardCap)
	f.assertBanner(t, f.admin, kindExpired, 1)
	f.assertBanner(t, f.owner, kindCap, 0)
	kinds := harness.Pluck(f.list(t, f.second, ""), func(n notification) string { return n.Kind })
	harness.Equal(t, "both, critical, by kind", kinds, []string{kindExpired, kindCap})

	// A serious advisory of the running version goes before both.
	harness.CheckVersion(t, f.s, f.hub, hubAnswer(nextVersion, false, true, advisory("high", nextVersion, "banner")))
	f.assertBanner(t, f.admin, kindSecurity, 2)
	f.assertBanner(t, f.owner, kindCap, 0)

	f.paste(t, 200*day, 300*day, "active")
	f.assertBanner(t, f.admin, kindSecurity, 1)

	harness.CheckVersion(t, f.s, f.hub, hubAnswer(runningVersion, false, true))
	f.assertBanner(t, f.admin, kindCap, 0)
}
