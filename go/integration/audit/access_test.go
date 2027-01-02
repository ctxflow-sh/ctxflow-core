//go:build integration

package audit

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// insufficientPrivilege is the SQLSTATE of a missing grant and of a row-level security violation.
const insufficientPrivilege = "42501"

// visible counts, as the app role scoped to scope, the audit rows of tenantID.
func visible(t *testing.T, scope, projectID, tenantID string) int {
	t.Helper()
	var n int
	err := harness.AppTx(t, scope, projectID, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `select count(*)::int from audit_event where tenant_id = $1`, tenantID).Scan(&n)
	})
	if err != nil {
		t.Fatalf("read as the app role: %v", err)
	}
	return n
}

// AC-5: RLS isolates the rows by app.tenant_id, and the app role can neither update nor delete them.
func TestRowSecurity(t *testing.T) {
	l := newLicensing(t)
	l.instanceCert(t, featureRecord)
	a := newLicensedOrg(t, l.s, "audit-rls-a")
	b := newLicensedOrg(t, l.s, "audit-rls-b")
	a.record(t, http.MethodPatch, harness.ProjectsPath+"/"+a.org.ProjectID, map[string]any{"name": "renamed"})
	rows := events(t, a.tenant)

	t.Run("AC-5: a transaction of organization B sees no row of A", func(t *testing.T) {
		harness.Equal(t, "seen by B", visible(t, b.tenant, "", a.tenant), 0)
		harness.Equal(t, "seen by A", visible(t, a.tenant, "", a.tenant), 1)
		harness.Equal(t, "seen by A scoped to a project", visible(t, a.tenant, b.org.ProjectID, a.tenant), 1)
	})
	t.Run("AC-5: B cannot insert a row for A", func(t *testing.T) {
		err := harness.AppExec(t, b.tenant, "", `insert into audit_event (id, tenant_id, occurred_at, actor_kind, action,
			target_type, target_id) values ('forged', $1, now(), 'system', 'project.renamed', 'project', 'x')`, a.tenant)
		harness.Equal(t, "SQLSTATE", harness.PgCode(err), insufficientPrivilege)
	})
	for _, c := range []struct{ name, sql string }{
		{"update", `update audit_event set action = 'project.deleted' where tenant_id = $1`},
		{"delete", `delete from audit_event where tenant_id = $1`},
	} {
		t.Run("AC-5: the app role cannot "+c.name, func(t *testing.T) {
			harness.Equal(t, "SQLSTATE", harness.PgCode(harness.AppExec(t, a.tenant, "", c.sql, a.tenant)), insufficientPrivilege)
		})
	}
	harness.Equal(t, "rows of A afterwards", events(t, a.tenant), rows)
}
