package migrate

import (
	"context"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/migrations"
)

// Adopt records the baseline as applied on a database that drizzle migrated, without running it. It first checks
// that drizzle.__drizzle_migrations holds exactly the migrations the baseline contains (nothing missing, changed or
// unknown). It leaves the drizzle bookkeeping in place. Running it twice is harmless.
func (m *Migrator) Adopt(ctx context.Context) error {
	return m.locked(ctx, func(ctx context.Context) error {
		st, err := readState(ctx, m.db)
		if err != nil {
			return err
		}
		if st.goose && st.current >= migrations.BaselineVersion {
			_, _ = fmt.Fprintln(m.out, "migrate: already adopted, nothing to do.")
			return nil
		}
		if !st.drizzle {
			return errors.New("nothing to adopt: the database has no drizzle bookkeeping; use `ctxflow migrate` on an empty database")
		}
		applied, err := m.readDrizzle(ctx)
		if err != nil {
			return err
		}
		if problems := compare(m.manifest, applied); len(problems) > 0 {
			return fmt.Errorf("refusing to adopt: the drizzle migrations of the database are not the ones of the baseline (%d expected, %d found):\n%s",
				len(m.manifest), len(applied), joinProblems(problems))
		}
		p, err := m.provider()
		if err != nil {
			return err
		}
		if _, err := p.GetDBVersion(ctx); err != nil { // creates the version table
			return fmt.Errorf("create the version table: %w", err)
		}
		if _, err := m.db.ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)", migrations.BaselineVersion); err != nil {
			return fmt.Errorf("record the baseline: %w", err)
		}
		if err := m.restrictVersionTable(ctx); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(m.out, "migrate: adopted: %d drizzle migrations verified, baseline %05d recorded.\n", len(m.manifest), migrations.BaselineVersion)
		return nil
	})
}

func (m *Migrator) readDrizzle(ctx context.Context) ([]Applied, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT hash, coalesce(created_at, 0) FROM drizzle.__drizzle_migrations ORDER BY created_at")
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
