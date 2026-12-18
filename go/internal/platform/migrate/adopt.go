package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/migrations"
)

// Adopt records the goose migrations that a database migrated by drizzle already has, without running them. The
// goose version is the one that matches the last applied drizzle migration (a 0.6.0 database is adopted at the
// baseline, the later goose files are left for `migrate`). It first checks that drizzle.__drizzle_migrations holds
// exactly the migrations of that version (nothing missing, changed or unknown). It leaves the drizzle bookkeeping in
// place. Running it twice is harmless.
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
	version, err := m.checkDrizzle(ctx)
	if err != nil {
		return err
	}
	return m.record(ctx, version)
}

// checkDrizzle refuses a database whose drizzle migrations are not exactly the ones of a goose version, and returns
// that version.
func (m *Migrator) checkDrizzle(ctx context.Context) (int64, error) {
	applied, err := readDrizzle(ctx, m.db)
	if err != nil {
		return 0, err
	}
	version := target(m.manifest, applied)
	want := upTo(m.manifest, version)
	if problems := compare(want, applied); len(problems) > 0 {
		return 0, fmt.Errorf("refusing to adopt: the drizzle migrations of the database are not the ones of goose version %d (%d expected, %d found):\n%s",
			version, len(want), len(applied), joinProblems(problems))
	}
	return version, nil
}

// record creates the version table, then records the goose versions up to version and takes the app role's write
// access away in one transaction: a failure leaves nothing recorded.
func (m *Migrator) record(ctx context.Context, version int64) error {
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
	for _, v := range versionsUpTo(m.manifest, version) {
		if _, err := tx.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)", v); err != nil {
			return fmt.Errorf("record version %d: %w", v, err)
		}
	}
	if err := restrictVersionTable(ctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	m.say("migrate: adopted: %d drizzle migrations verified, goose version %05d recorded.\n", len(upTo(m.manifest, version)), version)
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
