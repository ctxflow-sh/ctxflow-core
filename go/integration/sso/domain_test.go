//go:build integration

package sso

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type domainSuite struct{ e *env }

// AC5: add, verify and delete of email domains.
func TestDomains(t *testing.T) {
	d := &domainSuite{e: startLicensed(t)}
	t.Run("AC5 add, verify, verify again, delete", d.lifecycle)
	t.Run("AC5 a domain is lowercased and turned into punycode", d.normalized)
	t.Run("AC5 public email domains and names that are no registrable host are 422", d.notAllowed)
	t.Run("AC5 a body without domain is 400", d.missingDomain)
	t.Run("AC5 the same domain twice in an organization is 409", d.duplicate)
	t.Run("AC5 an organization holds at most 20 domains", d.limit)
	t.Run("AC5 only the exact TXT value at the name verifies", d.txtMismatch)
	t.Run("AC5 one organization only holds a domain verified", d.verifiedOnce)
	t.Run("AC5 an unknown domain is 404", d.unknown)
}

// assertPending checks a domain just added: the answer, its row and the read back.
func (d *domainSuite) assertPending(t *testing.T, o org, got domain, name string) {
	t.Helper()
	harness.Equal(t, "domain", []any{got.Domain, got.Status, got.TxtName, got.VerifiedAt == nil}, []any{name, "pending", txtLabel + name, true})
	token, found := strings.CutPrefix(got.TxtValue, txtPrefix)
	if !found || len(token) < 16 {
		t.Errorf("txtValue %q, want %s and a random token", got.TxtValue, txtPrefix)
	}
	recent(t, "createdAt", got.CreatedAt)
	harness.Equal(t, "rows", domainRows(t, o), []domainRow{{Domain: name, Token: token}})
	harness.Equal(t, "read back", d.e.read(t, o).Domains, []domain{got})
}

func (d *domainSuite) lifecycle(t *testing.T) {
	o, name := newOrg(t), newDomain()
	pending := d.e.added(t, o, name)
	d.assertPending(t, o, pending, name)
	refused(t, func() harness.Resp { return d.e.verify(t, o, name) }, http.StatusConflict, "SSO_DOMAIN_NOT_VERIFIED", o)

	// The record may stand among others at the name.
	d.e.setTXT(t, pending.TxtName, "v=spf1 -all", pending.TxtValue)
	verified := harness.OKExact[domain](t, d.e.verify(t, o, name))
	if verified.VerifiedAt == nil {
		t.Fatal("no verifiedAt")
	}
	recent(t, "verifiedAt", *verified.VerifiedAt)
	want := pending
	want.Status, want.VerifiedAt = "verified", verified.VerifiedAt
	harness.Equal(t, "verified", verified, want)
	rows := domainRows(t, o)
	if len(rows) != 1 || rows[0].VerifiedAt == nil || !sameInstant(*rows[0].VerifiedAt, *verified.VerifiedAt) {
		t.Errorf("rows after verify: %+v", rows)
	}
	harness.Equal(t, "read back", d.e.read(t, o).Domains, []domain{verified})

	// A verified domain stays as it is, whatever DNS says now.
	d.e.setTXT(t, pending.TxtName)
	before := harness.SnapshotTenant(t, o.id)
	harness.Equal(t, "verify again", harness.OKExact[domain](t, d.e.verify(t, o, name)), verified)
	harness.AssertUnchanged(t, o.id, before)

	d.e.deleteDomain(t, o, name).RequireStatus(t, http.StatusNoContent)
	harness.Equal(t, "rows after delete", len(domainRows(t, o)), 0)
	harness.Equal(t, "read after delete", d.e.read(t, o).Domains, []domain{})
	refused(t, func() harness.Resp { return d.e.deleteDomain(t, o, name) }, http.StatusNotFound, "NOT_FOUND", o)
}

func (d *domainSuite) normalized(t *testing.T) {
	label := strings.TrimSuffix(newDomain(), ".com")
	for _, tc := range []struct{ name, given, want string }{
		{"upper case", strings.ToUpper(label) + ".COM", label + ".com"},
		{"international name", label + ".Bücher.com", label + ".xn--bcher-kva.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newOrg(t)
			d.assertPending(t, o, d.e.added(t, o, tc.given), tc.want)
		})
	}
}

func (d *domainSuite) notAllowed(t *testing.T) {
	o := newOrg(t)
	names := []string{
		"gmail.com", "googlemail.com", "outlook.com", "hotmail.com", "live.com", "yahoo.com", "icloud.com", "proton.me",
		"protonmail.com", "gmx.com", "aol.com", "GMail.com", "mail.gmail.com",
		"192.168.1.10", "::1", "https://acme-sso.com", "acme-sso.com:443", "acme-sso.com/path", "user@acme-sso.com",
		"acme sso.com", "localhost", "com", "co.uk",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			refused(t, func() harness.Resp { return d.e.add(t, o, name) }, http.StatusUnprocessableEntity, "SSO_DOMAIN_NOT_ALLOWED", o)
		})
	}
	harness.Equal(t, "rows", len(domainRows(t, o)), 0)
}

func (d *domainSuite) missingDomain(t *testing.T) {
	o := newOrg(t)
	refused(t, func() harness.Resp {
		return harness.API(t, d.e.s, o.cred, http.MethodPost, domainsPath, map[string]any{})
	}, http.StatusBadRequest, "VALIDATION", o)
}

func (d *domainSuite) duplicate(t *testing.T) {
	o, name := newOrg(t), newDomain()
	first := d.e.added(t, o, name)
	for _, again := range []string{name, strings.ToUpper(name)} {
		refused(t, func() harness.Resp { return d.e.add(t, o, again) }, http.StatusConflict, "CONFLICT", o)
	}
	d.e.publish(t, first)
	d.e.verify(t, o, name).RequireStatus(t, http.StatusOK)
	refused(t, func() harness.Resp { return d.e.add(t, o, name) }, http.StatusConflict, "CONFLICT", o)
}

func (d *domainSuite) limit(t *testing.T) {
	o := newOrg(t)
	names := make([]string, 20)
	for i := range names {
		names[i] = newDomain()
		d.e.added(t, o, names[i])
	}
	refused(t, func() harness.Resp { return d.e.add(t, o, newDomain()) }, http.StatusConflict, "CONFLICT", o)
	slices.Sort(names)
	harness.Equal(t, "rows", harness.Pluck(domainRows(t, o), func(r domainRow) string { return r.Domain }), names)
	// Removing one frees its place.
	d.e.deleteDomain(t, o, names[0]).RequireStatus(t, http.StatusNoContent)
	d.e.added(t, o, newDomain())
}

func (d *domainSuite) txtMismatch(t *testing.T) {
	o, name := newOrg(t), newDomain()
	pending := d.e.added(t, o, name)
	token := strings.TrimPrefix(pending.TxtValue, txtPrefix)
	for i, tc := range []struct{ name, record, value string }{
		{"another token", pending.TxtName, txtPrefix + "another-token"},
		{"the token alone", pending.TxtName, token},
		{"text before the value", pending.TxtName, "x" + pending.TxtValue},
		{"text after the value", pending.TxtName, pending.TxtValue + "x"},
		{"record at the domain itself", name, pending.TxtValue},
	} {
		t.Run(fmt.Sprintf("%d %s", i, tc.name), func(t *testing.T) {
			d.e.setTXT(t, pending.TxtName)
			d.e.setTXT(t, tc.record, tc.value)
			refused(t, func() harness.Resp { return d.e.verify(t, o, name) }, http.StatusConflict, "SSO_DOMAIN_NOT_VERIFIED", o)
		})
	}
}

// verifiedOrgs are the organizations that hold name verified.
func verifiedOrgs(t *testing.T, name string) []string {
	t.Helper()
	return harness.Rows[string](t, `select tenant_id from sso_domain where domain = $1 and verified_at is not null`, name)
}

func (d *domainSuite) verifiedOnce(t *testing.T) {
	a, b, c, name := newOrg(t), newOrg(t), newOrg(t), newDomain()
	ofA, ofB := d.e.added(t, a, name), d.e.added(t, b, name)
	if ofA.TxtValue == ofB.TxtValue {
		t.Errorf("two organizations got the same token %q", ofA.TxtValue)
	}
	d.e.publish(t, ofA)
	d.e.verify(t, a, name).RequireStatus(t, http.StatusOK)

	d.e.setTXT(t, ofB.TxtName, ofA.TxtValue, ofB.TxtValue)
	refused(t, func() harness.Resp { return d.e.verify(t, b, name) }, http.StatusConflict, "SSO_DOMAIN_TAKEN", a, b)
	refused(t, func() harness.Resp { return d.e.add(t, c, name) }, http.StatusConflict, "SSO_DOMAIN_TAKEN", a, c)
	harness.Equal(t, "holders", verifiedOrgs(t, name), []string{a.id})

	d.e.deleteDomain(t, a, name).RequireStatus(t, http.StatusNoContent)
	d.e.verify(t, b, name).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "holders after A removed it", verifiedOrgs(t, name), []string{b.id})
}

func (d *domainSuite) unknown(t *testing.T) {
	o, name := newOrg(t), newDomain()
	refused(t, func() harness.Resp { return d.e.verify(t, o, name) }, http.StatusNotFound, "NOT_FOUND", o)
	refused(t, func() harness.Resp { return d.e.deleteDomain(t, o, name) }, http.StatusNotFound, "NOT_FOUND", o)
}
