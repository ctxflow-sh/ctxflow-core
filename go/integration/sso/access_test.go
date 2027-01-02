//go:build integration

package sso

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type accessSuite struct {
	e   *env
	idp *harness.FakeOIDC
	w   *harness.World
	// name is the pending domain of organization A.
	name string
}

// AC2 and AC6: who may call, and no organization reaches another.
func TestAccess(t *testing.T) {
	x := &accessSuite{e: startLicensed(t), idp: harness.NewFakeOIDC(t), name: newDomain()}
	x.w = harness.SeedWorld(t, x.e.s)
	owner := worldOrg(x.w.A, harness.RoleOwner)
	x.e.save(t, owner, body(x.idp.URL, nil))
	x.e.added(t, owner, x.name)

	t.Run("AC2 member and viewer get 403 on every operation and nothing changes", x.memberAndViewer)
	t.Run("AC2 no session gets 401", x.anonymous)
	t.Run("AC2 owner and admin succeed on every operation", x.ownerAndAdmin)
	t.Run("AC6 organization B never reads or changes the configuration of A", x.isolation)
	t.Run("AC6 row-level security hides the connection of A from B", x.rowSecurity)
}

func (x *accessSuite) memberAndViewer(t *testing.T) {
	for _, role := range []harness.Role{harness.RoleMember, harness.RoleViewer} {
		for _, op := range operations(x.idp.URL, x.name) {
			t.Run(string(role)+" "+op.id, func(t *testing.T) {
				o := worldOrg(x.w.A, role)
				refused(t, func() harness.Resp { return op.call(t, x.e, o) }, http.StatusForbidden, "FORBIDDEN", o)
			})
		}
	}
}

func (x *accessSuite) anonymous(t *testing.T) {
	a := worldOrg(x.w.A, harness.RoleOwner)
	nobody := org{id: a.id, cred: harness.Anonymous}
	for _, op := range operations(x.idp.URL, x.name) {
		t.Run(op.id, func(t *testing.T) {
			refused(t, func() harness.Resp { return op.call(t, x.e, nobody) }, http.StatusUnauthorized, "UNAUTHORIZED", a)
		})
	}
}

func (x *accessSuite) ownerAndAdmin(t *testing.T) {
	for _, role := range []harness.Role{harness.RoleOwner, harness.RoleAdmin} {
		t.Run(string(role), func(t *testing.T) {
			tenant := harness.SeedTenant(t, "sso-role")
			o := org{id: tenant.TenantID, cred: harness.Credential{Cookie: harness.SeedMember(t, tenant, harness.MemberOpts{Role: role}).Cookie}}
			name := newDomain()
			harness.Equal(t, "empty", x.e.read(t, o), settings{Domains: []domain{}})
			x.e.save(t, o, body(x.idp.URL, nil))
			x.e.publish(t, x.e.added(t, o, name))
			x.e.verify(t, o, name).RequireStatus(t, http.StatusOK)
			x.e.deleteDomain(t, o, name).RequireStatus(t, http.StatusNoContent)
			x.e.deleteConnection(t, o).RequireStatus(t, http.StatusNoContent)
		})
	}
}

func (x *accessSuite) isolation(t *testing.T) {
	a, b := worldOrg(x.w.A, harness.RoleOwner), worldOrg(x.w.B, harness.RoleOwner)
	beforeA := harness.SnapshotTenant(t, a.id)

	harness.Equal(t, "B reads nothing of A", x.e.read(t, b), settings{Domains: []domain{}})
	refused(t, func() harness.Resp { return x.e.deleteConnection(t, b) }, http.StatusNotFound, "NOT_FOUND", a, b)
	refused(t, func() harness.Resp { return x.e.verify(t, b, x.name) }, http.StatusNotFound, "NOT_FOUND", a, b)
	refused(t, func() harness.Resp { return x.e.deleteDomain(t, b, x.name) }, http.StatusNotFound, "NOT_FOUND", a, b)
	// B has no connection: the secret of A does not stand for B's.
	refused(t, func() harness.Resp { return x.e.put(t, b, body(x.idp.URL, map[string]any{"clientSecret": nil})) },
		http.StatusBadRequest, "VALIDATION", a, b)

	x.e.save(t, b, body(x.idp.URL, map[string]any{"clientId": "client-of-b"}))
	harness.Equal(t, "B reads its own", x.e.read(t, b).Connection.ClientID, "client-of-b")
	harness.Equal(t, "A reads its own", x.e.read(t, a).Connection.ClientID, "it-client")
	x.e.deleteConnection(t, b).RequireStatus(t, http.StatusNoContent)
	harness.AssertUnchanged(t, a.id, beforeA)
}

func (x *accessSuite) rowSecurity(t *testing.T) {
	var visible int
	err := harness.AppTx(t, x.w.B.Tenant.TenantID, "", func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*)::int from sso_connection where tenant_id = $1`, x.w.A.Tenant.TenantID).Scan(&visible)
	})
	if err != nil {
		t.Fatalf("read as the app role: %v", err)
	}
	harness.Equal(t, "rows of A seen by B", visible, 0)
	harness.Equal(t, "rows of A", len(connectionRows(t, worldOrg(x.w.A, harness.RoleOwner))), 1)
}
