//go:build integration

package license

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The plans of the two certs of the sum cases, so that a body shows which cert named it.
const (
	basePlan = "base"
	teamPlan = "team"
)

// certDates are the dates of a cert, in seconds.
type certDates struct{ iat, exp, subEnd int64 }

func activeDates(expIn, subEndIn time.Duration) certDates {
	now := time.Now()
	return certDates{now.Add(-100 * time.Second).Unix(), now.Add(expIn).Unix(), now.Add(subEndIn).Unix()}
}

// graceDates are the dates of a cert one day past its exp: still live.
func graceDates() certDates {
	now := time.Now().Unix()
	return certDates{now - 10*daySeconds, now - daySeconds, now + 200*daySeconds}
}

// expiredDates are the dates of a cert one day past the grace.
func expiredDates() certDates {
	now := time.Now().Unix()
	return certDates{now - 40*daySeconds, now - graceSeconds - daySeconds, now + 200*daySeconds}
}

func certOver(plan string, dates certDates, features []string, limits map[string]any) map[string]any {
	return map[string]any{
		"plan": plan, "features": features, "limits": limits,
		"iat": dates.iat, "exp": dates.exp, "sub_end": dates.subEnd,
	}
}

// installInstance pastes an instance cert of the base plan.
func (es *entSuite) installInstance(t *testing.T, dates certDates, features []string, limits map[string]any) {
	t.Helper()
	es.pasteCert(t, es.makeCert(certOver(basePlan, dates, features, limits)))
}

// installOrg pushes an org cert of the team plan for tenant.
func (es *entSuite) installOrg(t *testing.T, tenant harness.Tenant, dates certDates, features []string, limits map[string]any) {
	t.Helper()
	over := certOver(teamPlan, dates, features, limits)
	// A license of its own: the highest iat seen is kept per license.
	over["license_id"] = "lic_org_" + tenant.TenantID
	cert := es.orgCert(tenant.TenantID, over)
	harness.Equal(t, "push of the org cert", es.pushOrgCert(t, cert).Status, http.StatusOK)
}

// summed reads the entitlements with the dates of the license kept, and the features sorted by name: the contract
// fixes no order.
func (es *entSuite) summed(t *testing.T, cred harness.Credential) entitlementsBody {
	t.Helper()
	body := harness.OK[entitlementsBody](t, harness.Get(t, es.licensed, cred, "/api/v1/entitlements"))
	slices.SortFunc(body.Features, func(a, b featureBody) int { return cmp.Compare(a.Name, b.Name) })
	return body
}

// licenseOf is the license a body must report for a cert.
func licenseOf(scope, plan, state string, dates certDates) *licenseBody {
	return &licenseBody{Scope: scope, Plan: plan, State: state, Exp: float64(dates.exp), SubEnd: float64(dates.subEnd)}
}

// featuresOf are the feature entries of known names, sorted as summed returns them.
func featuresOf(names ...string) []featureBody {
	labels := map[string]string{feature: "Test paid feature", meteredFeature: "Metered span billing"}
	slices.Sort(names)
	out := []featureBody{}
	for _, name := range names {
		out = append(out, featureBody{Name: name, Label: labels[name]})
	}
	return out
}

// configuredWith is the configured limits of the licensed server with over applied; a nil value removes the limit.
func configuredWith(over map[string]any) map[string]float64 {
	limits := maps.Clone(freeLicensed.Limits)
	for name, value := range over {
		if value == nil {
			delete(limits, name)
			continue
		}
		limits[name] = float64(value.(int))
	}
	return limits
}

// TestEntitlementsSum checks that the entitlements of an organization are the sum of the live instance cert and the
// live org cert of that organization. It has its own servers: the org cert pushes of one server are rate limited.
func TestEntitlementsSum(t *testing.T) {
	es := &entSuite{key: harness.NewCertKey(t)}
	es.setUp(t)
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"AC-3: both live: union of the known features, plan and license of the org cert", es.sumFeatures},
		{"AC-4: both live: limits name by name, org cert, then instance cert, then configured", es.sumLimits},
		{"AC-5: live instance cert and expired org cert: the instance cert alone", es.sumExpiredOrg},
		{"AC-7: the paid route opens when the feature is in either live cert, and only then", es.sumPaidRoute},
		{"AC-8: the org cert of an organization never changes another organization", es.sumIsolation},
	} {
		t.Run(c.name, func(t *testing.T) {
			harness.ResetLicenses(t)
			c.run(t)
		})
	}
}

func (es *entSuite) sumFeatures(t *testing.T) {
	instance := activeDates(10*day, 300*day)
	for _, c := range []struct {
		name          string
		inInstance    []string
		inOrg         []string
		orgDates      certDates
		orgState      string
		wantFeatureOf []string
	}{
		{
			"one feature in each cert, unknown names dropped",
			[]string{feature, "unknown_of_instance"},
			[]string{meteredFeature, "unknown_of_org"},
			activeDates(20*day, 200*day), "active",
			[]string{feature, meteredFeature},
		},
		{
			"a feature in both certs appears once",
			[]string{feature, meteredFeature},
			[]string{feature},
			activeDates(20*day, 200*day), "active",
			[]string{feature, meteredFeature},
		},
		{
			"an org cert in grace is live",
			[]string{feature},
			[]string{meteredFeature},
			graceDates(), "grace",
			[]string{feature, meteredFeature},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			harness.ResetLicenses(t)
			es.installInstance(t, instance, c.inInstance, map[string]any{})
			es.installOrg(t, es.tenantA, c.orgDates, c.inOrg, map[string]any{})
			harness.Equal(t, "entitlements", es.summed(t, es.cookieA), entitlementsBody{
				Plan: teamPlan, Features: featuresOf(c.wantFeatureOf...), Limits: configuredWith(nil),
				License: licenseOf("org", teamPlan, c.orgState, c.orgDates),
			})
		})
	}
}

func (es *entSuite) sumLimits(t *testing.T) {
	es.installInstance(t, activeDates(10*day, 300*day), []string{}, map[string]any{
		"export.per_day":   11,  // the org cert says null
		"verify.per_day":   30,  // the org cert says less
		"members.max":      3,   // the org cert says more
		"score_fields.max": 60,  // the org cert does not set it
		"model_prices.max": nil, // no limit, the org cert does not set it
		"projects.max":     nil, // the org cert sets a value
	})
	es.installOrg(t, es.tenantA, activeDates(20*day, 200*day), []string{}, map[string]any{
		"export.per_day":      nil,
		"verify.per_day":      15,
		"members.max":         8,
		"projects.max":        4,
		"model_tests.per_day": 200, // the instance cert does not set it
	})
	harness.Equal(t, "limits", es.summed(t, es.cookieA).Limits, configuredWith(map[string]any{
		"export.per_day": nil, "verify.per_day": 15, "members.max": 8, "projects.max": 4,
		"score_fields.max": 60, "model_prices.max": nil, "model_tests.per_day": 200,
	}))

	// The limit check uses the same values.
	at := func(limit string, current int) harness.Resp {
		return harness.Get(t, es.licensed, es.cookieA, limitRoute+"?limit="+limit+"&current="+strconv.Itoa(current))
	}
	harness.Equal(t, "null of the org cert", at("export.per_day", 1000).Status, http.StatusOK)
	assertRefusal(t, at("verify.per_day", 15), http.StatusConflict, limitReached("verify.per_day", 15))
	harness.Equal(t, "below the org value", at("members.max", 7).Status, http.StatusOK)
	assertRefusal(t, at("score_fields.max", 60), http.StatusConflict, limitReached("score_fields.max", 60))
}

func (es *entSuite) sumExpiredOrg(t *testing.T) {
	instance := activeDates(10*day, 300*day)
	es.installInstance(t, instance, []string{feature}, map[string]any{"verify.per_day": 30})
	es.installOrg(t, es.tenantA, expiredDates(), []string{meteredFeature}, map[string]any{"verify.per_day": 40, "export.per_day": nil})
	harness.Equal(t, "stored org certs", orgLicenseCount(t), 1)
	harness.Equal(t, "entitlements", es.summed(t, es.cookieA), entitlementsBody{
		Plan: basePlan, Features: featuresOf(feature), Limits: configuredWith(map[string]any{"verify.per_day": 30}),
		License: licenseOf("instance", basePlan, "active", instance),
	})
}

func (es *entSuite) sumPaidRoute(t *testing.T) {
	for _, c := range []struct {
		name              string
		inInstance, inOrg []string
		open              bool
	}{
		{"feature only in the instance cert", []string{feature}, []string{meteredFeature}, true},
		{"feature only in the org cert", []string{meteredFeature}, []string{feature}, true},
		{"feature in neither cert", []string{meteredFeature}, []string{meteredFeature}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			harness.ResetLicenses(t)
			es.installInstance(t, activeDates(10*day, 300*day), c.inInstance, map[string]any{})
			es.installOrg(t, es.tenantA, activeDates(20*day, 200*day), c.inOrg, map[string]any{})
			if c.open {
				res := es.paid(t, es.cookieA)
				harness.Equal(t, "paid route", [2]any{res.Status, res.Map(t)}, [2]any{200, map[string]any{"ok": true}})
				return
			}
			es.expectNotLicensed(t, es.cookieA)
		})
	}
}

func (es *entSuite) sumIsolation(t *testing.T) {
	instance, orgA, orgB := activeDates(10*day, 300*day), activeDates(20*day, 200*day), activeDates(30*day, 100*day)
	es.installInstance(t, instance, []string{}, map[string]any{"verify.per_day": 30})
	es.installOrg(t, es.tenantA, orgA, []string{feature}, map[string]any{"verify.per_day": 40, "export.per_day": nil})

	harness.Equal(t, "B has the instance cert alone", es.summed(t, es.cookieB), entitlementsBody{
		Plan: basePlan, Features: []featureBody{}, Limits: configuredWith(map[string]any{"verify.per_day": 30}),
		License: licenseOf("instance", basePlan, "active", instance),
	})
	es.expectNotLicensed(t, es.cookieB)

	wantA := entitlementsBody{
		Plan: teamPlan, Features: featuresOf(feature), Limits: configuredWith(map[string]any{"verify.per_day": 40, "export.per_day": nil}),
		License: licenseOf("org", teamPlan, "active", orgA),
	}
	harness.Equal(t, "A", es.summed(t, es.cookieA), wantA)

	// The org cert of B changes B only.
	es.installOrg(t, es.tenantB, orgB, []string{meteredFeature}, map[string]any{"verify.per_day": 50})
	harness.Equal(t, "B with its own org cert", es.summed(t, es.cookieB), entitlementsBody{
		Plan: teamPlan, Features: featuresOf(meteredFeature), Limits: configuredWith(map[string]any{"verify.per_day": 50}),
		License: licenseOf("org", teamPlan, "active", orgB),
	})
	es.expectNotLicensed(t, es.cookieB)
	harness.Equal(t, "A after the org cert of B", es.summed(t, es.cookieA), wantA)
}
