//go:build integration

package sso

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type licenseSuite struct {
	e    *env
	idp  *harness.FakeOIDC
	name string
}

// AC1: the sso feature gates every operation.
func TestLicense(t *testing.T) {
	l := &licenseSuite{e: startEnv(t), idp: harness.NewFakeOIDC(t), name: newDomain()}
	t.Run("AC1 without a cert every operation is 403 feature_not_licensed and stores nothing", l.noCert)
	t.Run("AC1 a cert without the sso feature does not open it", l.otherFeature)
	t.Run("AC1 an instance cert with sso opens every operation; removing it closes them and keeps the data", l.instanceCert)
	t.Run("AC1 an org cert with sso opens the operations for that organization only", l.orgCert)
}

func (l *licenseSuite) assertAllRefused(t *testing.T, o org) {
	t.Helper()
	for _, op := range operations(l.idp.URL, l.name) {
		t.Run(op.id, func(t *testing.T) {
			got := refused(t, func() harness.Resp { return op.call(t, l.e, o) }, http.StatusForbidden, "LICENSE_REQUIRED", o)
			harness.Equal(t, "data", got.Data, map[string]any{"code": "feature_not_licensed", "feature": "sso"})
		})
	}
}

func (l *licenseSuite) noCert(t *testing.T) {
	resetLicense(t)
	o := newOrg(t)
	l.assertAllRefused(t, o)
	harness.Equal(t, "connections", len(connectionRows(t, o)), 0)
	harness.Equal(t, "domains", len(domainRows(t, o)), 0)
}

func (l *licenseSuite) otherFeature(t *testing.T) {
	resetLicense(t)
	l.e.grant(t, "feature_a")
	l.assertAllRefused(t, newOrg(t))
}

// assertWorks runs every operation once, in the order that lets each one succeed.
func (l *licenseSuite) assertWorks(t *testing.T, o org) {
	t.Helper()
	name := newDomain()
	l.e.read(t, o)
	l.e.save(t, o, body(l.idp.URL, nil))
	l.e.publish(t, l.e.added(t, o, name))
	l.e.verify(t, o, name).RequireStatus(t, http.StatusOK)
	l.e.deleteDomain(t, o, name).RequireStatus(t, http.StatusNoContent)
	l.e.deleteConnection(t, o).RequireStatus(t, http.StatusNoContent)
}

func (l *licenseSuite) instanceCert(t *testing.T) {
	resetLicense(t)
	l.e.grant(t, "sso")
	o := newOrg(t)
	entitlements := harness.GetJSON[struct {
		Features []struct{ Name, Label string }
	}](t, l.e.s, o.cred, "/api/v1/entitlements")
	harness.Equal(t, "features", entitlements.Features, []struct{ Name, Label string }{{"sso", "Single sign-on"}})
	l.assertWorks(t, o)

	l.e.save(t, o, body(l.idp.URL, nil))
	l.e.added(t, o, l.name)
	resetLicense(t)
	l.assertAllRefused(t, o)
}

func (l *licenseSuite) orgCert(t *testing.T) {
	resetLicense(t)
	a, b := newOrg(t), newOrg(t)
	harness.API(t, l.e.s, harness.Anonymous, http.MethodPost, "/api/license/org-cert", map[string]any{"cert": l.e.cert(a.id, "sso")}).
		RequireStatus(t, http.StatusOK)
	l.assertWorks(t, a)
	l.assertAllRefused(t, b)
}
