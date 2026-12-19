//go:build integration

// Package db tests what the database itself enforces: row-level security of the tenant tables and of the span read
// tables for the app role, and the append-only ledger.
package db

import (
	"context"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// sqlStateInsufficientPrivilege (42501) is the SQLSTATE of a refused statement: both "permission denied" and "violates
// row-level security policy".
const sqlStateInsufficientPrivilege = "42501"

// rlsContext is the settings the app puts on a transaction: a tenant with or without a project.
type rlsContext struct {
	name                string
	tenantID, projectID string
	// seesOwn is what org A may see in this context.
	seesOwn bool
}

// ids runs a query that returns one text column in the context of c and returns the values (never nil).
func (c rlsContext) ids(t *testing.T, sql string, args ...any) []string {
	t.Helper()
	out := []string{}
	err := harness.AppTx(t, c.tenantID, c.projectID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

// exec runs a statement in the context of c and returns the rows it changed and its error.
func (c rlsContext) exec(t *testing.T, sql string, args ...any) (int64, error) {
	t.Helper()
	var changed int64
	err := harness.AppTx(t, c.tenantID, c.projectID, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, args...)
		changed = tag.RowsAffected()
		return err
	})
	return changed, err
}

// ledgerRow inserts one row of the ledger of the tenant, as the superuser.
func ledgerRow(t *testing.T, tenant harness.Tenant, seq int) {
	t.Helper()
	harness.Exec(t, ledgerInsert, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID, seq, "c"+strconv.Itoa(seq), "h"+strconv.Itoa(seq))
}

const ledgerInsert = `insert into evidence_event (tenant_id, project_id, environment_id, seq, kind, content_hash, payload, hash)
	values ($1, $2, $3, $4, 'span', $5, '{}', $6)`

func TestRLS(t *testing.T) {
	a, b := harness.SeedTenant(t, "a"), harness.SeedTenant(t, "b")
	ledgerRow(t, a, 1)
	ledgerRow(t, b, 1)
	contexts := []rlsContext{
		{"tenant A and project A", a.TenantID, a.ProjectID, true},
		{"tenant A only (no project)", a.TenantID, "", true},
		{"tenant A and project B", a.TenantID, b.ProjectID, false},
	}
	for _, c := range contexts {
		t.Run("RLS with the context of org A: "+c.name, func(t *testing.T) {
			t.Run("does not read rows of org B", func(t *testing.T) { doesNotReadOrgB(t, c, a, b) })
			t.Run("reads only the ledger of its own tenant and project", func(t *testing.T) { readsOwnLedger(t, c, a) })
			t.Run("cannot update or delete rows of org B", func(t *testing.T) { cannotChangeOrgB(t, c, b) })
			t.Run("cannot insert rows for org B (RLS violation, 42501)", func(t *testing.T) { cannotInsertForOrgB(t, c, b) })
		})
	}
	t.Run("ledger is append-only for the app role", func(t *testing.T) {
		t.Run("gets permission denied (42501) on UPDATE and DELETE of its own rows", func(t *testing.T) {
			own := contexts[0]
			_, err := own.exec(t, `update evidence_event set hash = 'forged' where tenant_id = $1`, a.TenantID)
			harness.Equal(t, "update", harness.PgCode(err), sqlStateInsufficientPrivilege)
			_, err = own.exec(t, `delete from evidence_event where tenant_id = $1`, a.TenantID)
			harness.Equal(t, "delete", harness.PgCode(err), sqlStateInsufficientPrivilege)
			harness.Equal(t, "hash", harness.One[string](t, `select hash from evidence_event where tenant_id = $1`, a.TenantID), "h1")
		})
	})
}

func doesNotReadOrgB(t *testing.T, c rlsContext, a, b harness.Tenant) {
	wantProjects, wantKeys := []string{}, []string{}
	if c.seesOwn {
		wantProjects, wantKeys = []string{a.ProjectID}, []string{a.KeyID}
	}
	harness.Equal(t, "projects", c.ids(t, `select id from project`), wantProjects)
	harness.Equal(t, "keys", c.ids(t, `select id from api_key`), wantKeys)
	harness.Equal(t, "B's project", c.ids(t, `select id from project where id = $1`, b.ProjectID), []string{})
	harness.Equal(t, "B's key", c.ids(t, `select id from api_key where id = $1`, b.KeyID), []string{})
	harness.Equal(t, "B's events", c.ids(t, `select id::text from evidence_event where tenant_id = $1`, b.TenantID), []string{})
}

func readsOwnLedger(t *testing.T, c rlsContext, a harness.Tenant) {
	// The ledger policy needs tenant AND project: a tenant-only context sees nothing.
	want := []string{}
	if c.seesOwn && c.projectID != "" {
		want = []string{a.TenantID}
	}
	harness.Equal(t, "events", c.ids(t, `select tenant_id from evidence_event`), want)
}

func cannotChangeOrgB(t *testing.T, c rlsContext, b harness.Tenant) {
	for _, s := range []struct {
		name, sql string
		arg       string
	}{
		{"update project", `update project set name = 'hacked' where id = $1`, b.ProjectID},
		{"update key", `update api_key set revoked_at = now() where id = $1`, b.KeyID},
		{"delete key", `delete from api_key where id = $1`, b.KeyID},
		{"delete project", `delete from project where id = $1`, b.ProjectID},
	} {
		t.Run(s.name, func(t *testing.T) {
			changed, err := c.exec(t, s.sql, s.arg)
			if err != nil || changed != 0 {
				t.Errorf("changed %d rows, error %v; want 0 and none", changed, err)
			}
		})
	}
	harness.Equal(t, "project name", harness.One[string](t, `select name from project where id = $1`, b.ProjectID), "b")
	if revoked := harness.One[bool](t, `select revoked_at is not null from api_key where id = $1`, b.KeyID); revoked {
		t.Error("B's key was revoked")
	}
}

func cannotInsertForOrgB(t *testing.T, c rlsContext, b harness.Tenant) {
	for _, s := range []struct {
		name, sql string
		args      []any
	}{
		{"project", `insert into project (id, tenant_id, name, slug) values ('x-prj', $1, 'x', 'x')`, []any{b.TenantID}},
		{"api key", `insert into api_key (id, tenant_id, project_id, environment_id, name, prefix, hash)
			values ('x-key', $1, $2, $3, 'x', 'ctx_x', 'x')`, []any{b.TenantID, b.ProjectID, b.EnvironmentID}},
		{"ledger event", ledgerInsert, []any{b.TenantID, b.ProjectID, b.EnvironmentID, 2, "c2", "h2"}},
	} {
		t.Run("insert "+s.name, func(t *testing.T) {
			_, err := c.exec(t, s.sql, s.args...)
			harness.Equal(t, "SQLSTATE", harness.PgCode(err), sqlStateInsufficientPrivilege)
		})
	}
}
