package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/migrations"
)

// Adopt records the baseline as applied on a database that drizzle migrated, without running it. It first checks
// that drizzle.__drizzle_migrations holds exactly the migrations the baseline contains (nothing missing, changed or
// unknown). It leaves the drizzle bookkeeping in place. Running it twice is harmless.
func (m *Migrator) Adopt(ctx context.Context) error {
	return m.locked(ctx, m.adopt)
}

func (m *Migrator) adopt(ctx context.Context) error {
	st, err := readState(ctx, m.db)
	if err != nil {
		return err
	}
	if st.goose && st.current >= migrations.BaselineVersion {
		// Restrict again: an earlier run may have stopped before it did.
		if err := restrictVersionTable(ctx, m.db); err != nil {
			return err
		}
		m.say("migrate: already adopted, nothing to do.\n")
		return nil
	}
	if !st.drizzle {
		return errors.New("nothing to adopt: the database has no drizzle bookkeeping; use `ctxflow migrate` on an empty database")
	}
	if err := m.checkDrizzle(ctx); err != nil {
		return err
	}
	return m.record(ctx)
}

// checkDrizzle refuses a database whose drizzle migrations are not exactly the ones of the baseline.
func (m *Migrator) checkDrizzle(ctx context.Context) error {
	applied, err := readDrizzle(ctx, m.db)
	if err != nil {
		return err
	}
	if problems := compare(m.manifest, applied); len(problems) > 0 {
		return fmt.Errorf("refusing to adopt: the drizzle migrations of the database are not the ones of the baseline (%d expected, %d found):\n%s",
			len(m.manifest), len(applied), joinProblems(problems))
	}
	return nil
}

// record creates the version table, then records the baseline and takes the app role's write access away in one
// transaction: a failure leaves the baseline unrecorded.
func (m *Migrator) record(ctx context.Context) error {
	p, err := m.provider()
	if err != nil {
		return err
	}
	if _, err := p.GetDBVersion(ctx); err != nil { // creates the version table
		return err
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)", migrations.BaselineVersion); err != nil {
		return fmt.Errorf("record the baseline: %w", err)
	}
	if err := restrictVersionTable(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	m.say("migrate: adopted: %d drizzle migrations verified, baseline %05d recorded.\n", len(m.manifest), migrations.BaselineVersion)
	return nil
}

// readDrizzle reads drizzle.__drizzle_migrations.
func readDrizzle(ctx context.Context, db *sql.DB) ([]Applied, error) {
	rows, err := db.QueryContext(ctx, "SELECT hash, coalesce(created_at, 0) FROM drizzle.__drizzle_migrations ORDER BY created_at")
	if err != nil {
		return nil, fmt.Errorf("read drizzle.__drizzle_migrations: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Applied
	for rows.Next() {
		var a Applied
		if err := rows.Scan(&a.Hash, &a.CreatedAt); err != nil {
			return nil, fmt.Errorf("read drizzle.__drizzle_migrations: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
