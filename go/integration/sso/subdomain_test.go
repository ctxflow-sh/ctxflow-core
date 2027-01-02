//go:build integration

package sso

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// raceRounds is how many times each race runs, each with a domain of its own.
const raceRounds = 10

type subdomainSuite struct{ e *env }

// AC8: a verified domain covers its subdomains.
func TestSubdomains(t *testing.T) {
	d := &subdomainSuite{e: startLicensed(t)}
	t.Run("AC8 another organization cannot add a subdomain or a parent of a verified domain", d.addCovered)
	t.Run("AC8 another organization cannot verify a pending subdomain or parent", d.verifyCovered)
	t.Run("AC8 the same organization may add its own subdomain and parent", d.ownOrg)
	t.Run("AC8 one of two organizations that verify a domain at the same time holds it", d.raceSame)
	t.Run("AC8 one of two organizations that verify a parent and a child at the same time holds it", d.raceParentChild)
	t.Run("AC8 a multi-label public suffix covers only the subdomains of the verified name", d.multiLabelSuffix)
	t.Run("AC5 two verifications of a domain by its organization at the same time both succeed", d.raceOwnVerify)
	t.Run("AC5 upper case and a trailing dot name the same domain", d.trailingDot)
}

// verified adds name to o and verifies it.
func (d *subdomainSuite) verified(t *testing.T, o org, name string) {
	t.Helper()
	pending := d.e.added(t, o, name)
	d.e.publish(t, pending)
	d.e.verify(t, o, name).RequireStatus(t, http.StatusOK)
}

func (d *subdomainSuite) addCovered(t *testing.T) {
	base, tree := newDomain(), newDomain()
	for _, tc := range []struct {
		name, held string
		taken      []string
		free       []string
	}{
		{
			"the parent is verified", base,
			[]string{"eu." + base, "a.b." + base, "EU." + strings.ToUpper(base)},
			[]string{"not" + base},
		},
		{
			"a child is verified", "a.eu." + tree,
			[]string{"eu." + tree, tree},
			[]string{"us." + tree, "b.eu." + tree},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := newOrg(t), newOrg(t)
			d.verified(t, a, tc.held)
			for _, name := range tc.taken {
				refused(t, func() harness.Resp { return d.e.add(t, b, name) }, http.StatusConflict, "SSO_DOMAIN_TAKEN", a, b)
			}
			for _, name := range tc.free {
				d.e.added(t, b, name)
			}
			// The cover ends with the verified domain.
			d.e.deleteDomain(t, a, tc.held).RequireStatus(t, http.StatusNoContent)
			d.e.added(t, b, tc.taken[0])
		})
	}
}

func (d *subdomainSuite) verifyCovered(t *testing.T) {
	for _, tc := range []struct{ name, winner, loser string }{
		{"pending child of a verified parent", "", "eu."},
		{"pending parent of a verified child", "eu.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b, base := newOrg(t), newOrg(t), newDomain()
			pending := d.e.added(t, b, tc.loser+base)
			d.verified(t, a, tc.winner+base)
			d.e.publish(t, pending)
			refused(t, func() harness.Resp { return d.e.verify(t, b, tc.loser+base) }, http.StatusConflict, "SSO_DOMAIN_TAKEN", a, b)
			harness.Equal(t, "holders of the refused domain", verifiedOrgs(t, tc.loser+base), []string{})
		})
	}
}

func (d *subdomainSuite) ownOrg(t *testing.T) {
	o, base := newOrg(t), newDomain()
	d.verified(t, o, "eu."+base)
	d.verified(t, o, base)
	d.verified(t, o, "a.eu."+base)
	d.e.added(t, o, "us."+base)
	harness.Equal(t, "domains", len(domainRows(t, o)), 4)
}

// race publishes the records of both pending domains and verifies them at the same time: one organization wins.
func (d *subdomainSuite) race(t *testing.T, orgs [2]org, names [2]string) {
	t.Helper()
	pending := [2]domain{d.e.added(t, orgs[0], names[0]), d.e.added(t, orgs[1], names[1])}
	if pending[0].TxtName == pending[1].TxtName {
		d.e.setTXT(t, pending[0].TxtName, pending[0].TxtValue, pending[1].TxtValue)
	} else {
		d.e.publish(t, pending[0])
		d.e.publish(t, pending[1])
	}
	answers := harness.APIToEach(t, d.e.s, []harness.Credential{orgs[0].cred, orgs[1].cred}, http.MethodPost,
		[]string{domainPath(names[0]) + "/verify", domainPath(names[1]) + "/verify"})
	statuses := []int{answers[0].Status, answers[1].Status}
	if !slices.Equal(slices.Sorted(slices.Values(statuses)), []int{http.StatusOK, http.StatusConflict}) {
		t.Fatalf("statuses %v, want one 200 and one 409: %s | %s", statuses, answers[0].Body, answers[1].Body)
	}
	winner := slices.Index(statuses, http.StatusOK)
	loser := 1 - winner
	harness.AssertDefined(t, answers[loser], http.StatusConflict, "SSO_DOMAIN_TAKEN")
	holders := verifiedOrgs(t, names[0])
	if names[1] != names[0] {
		holders = append(holders, verifiedOrgs(t, names[1])...)
	}
	harness.Equal(t, "holders", holders, []string{orgs[winner].id})
}

func (d *subdomainSuite) raceSame(t *testing.T) {
	orgs := [2]org{newOrg(t), newOrg(t)}
	for range raceRounds {
		name := newDomain()
		d.race(t, orgs, [2]string{name, name})
	}
}

func (d *subdomainSuite) raceParentChild(t *testing.T) {
	orgs := [2]org{newOrg(t), newOrg(t)}
	for round := range raceRounds {
		base := newDomain()
		names := [2]string{base, "eu." + base}
		// Each organization takes each side in turn.
		if round%2 == 1 {
			names = [2]string{"eu." + base, base}
		}
		d.race(t, orgs, names)
	}
}

func (d *subdomainSuite) multiLabelSuffix(t *testing.T) {
	a, b := newOrg(t), newOrg(t)
	label := strings.TrimSuffix(newDomain(), ".com") + ".co.uk"
	held, child := "acme-"+label, "eu.acme-"+label
	pending := d.e.added(t, b, child)
	d.verified(t, a, held)
	d.e.publish(t, pending)
	refused(t, func() harness.Resp { return d.e.verify(t, b, child) }, http.StatusConflict, "SSO_DOMAIN_TAKEN", a, b)
	refused(t, func() harness.Resp { return d.e.add(t, b, "us.acme-"+label) }, http.StatusConflict, "SSO_DOMAIN_TAKEN", a, b)
	// Another name under the same public suffix is not covered.
	d.verified(t, b, "other-"+label)
}

func (d *subdomainSuite) raceOwnVerify(t *testing.T) {
	o := newOrg(t)
	for range raceRounds {
		name := newDomain()
		d.e.publish(t, d.e.added(t, o, name))
		answers := harness.APIAsEach(t, d.e.s, []harness.Credential{o.cred, o.cred}, http.MethodPost, domainPath(name)+"/verify")
		for _, answer := range answers {
			got := harness.OKExact[domain](t, answer)
			harness.Equal(t, "verified", []string{got.Domain, got.Status}, []string{name, "verified"})
		}
		harness.Equal(t, "holders", verifiedOrgs(t, name), []string{o.id})
	}
}

func (d *subdomainSuite) trailingDot(t *testing.T) {
	o, other, name := newOrg(t), newOrg(t), newDomain()
	written := strings.ToUpper(name) + "."
	pending := d.e.added(t, o, written)
	harness.Equal(t, "added", []string{pending.Domain, pending.TxtName}, []string{name, txtLabel + name})
	harness.Equal(t, "stored", harness.Pluck(domainRows(t, o), func(r domainRow) string { return r.Domain }), []string{name})
	for _, again := range []string{name, name + "."} {
		refused(t, func() harness.Resp { return d.e.add(t, o, again) }, http.StatusConflict, "CONFLICT", o)
	}

	d.e.publish(t, pending)
	verified := harness.OKExact[domain](t, d.e.verify(t, o, written))
	harness.Equal(t, "verified", []string{verified.Domain, verified.Status}, []string{name, "verified"})
	harness.Equal(t, "holders", verifiedOrgs(t, name), []string{o.id})
	for _, covered := range []string{written, "EU." + written} {
		refused(t, func() harness.Resp { return d.e.add(t, other, covered) }, http.StatusConflict, "SSO_DOMAIN_TAKEN", o, other)
	}

	d.e.deleteDomain(t, o, written).RequireStatus(t, http.StatusNoContent)
	harness.Equal(t, "rows after delete", len(domainRows(t, o)), 0)
}
