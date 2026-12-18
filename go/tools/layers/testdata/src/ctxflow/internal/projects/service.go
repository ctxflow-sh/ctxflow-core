package projects

import (
	"context"
	"database/sql" // want `import "database/sql": the Postgres drivers are only for`

	"ctxflow/internal/platform/db"
)

var _ sql.DB

type runner interface {
	Exec(ctx context.Context, q string, args ...any) error
}

func generic[T runner](ctx context.Context, t T) {
	h := t.Exec // want `Exec takes SQL text`
	_ = h(ctx, "select 1")
}

func attacks(ctx context.Context, tx db.TenantTx, p *db.Pool) {
	q := db.Q(tx)                  // want `db.Q runs SQL`
	_, _ = q.Exec(ctx, "select 1") // want `Exec takes SQL text`
	f := db.Q(tx).Exec             // want `db.Q runs SQL` `Exec takes SQL text`
	_, _ = f(ctx, "select 1")
	g := db.Queryer.Exec // want `db.Queryer runs SQL` `Exec takes SQL text`
	_ = g
	run := helper(tx).Query // want `Query takes SQL text` 
	_ = run
	_ = db.WithTenantSwitch(ctx, p, nil) // want `db.WithTenantSwitch is only for internal/purge`
	_ = db.Open                          // want `db.Open is not available`
}

// Exported is a service function of another package.
func Exported() {}
