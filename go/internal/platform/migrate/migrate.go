// Package migrate applies the goose migrations of the core, adopts a database that drizzle migrated, and checks
// at boot that the schema is not behind the build.
//
// The migrator needs a direct connection to Postgres (not a transaction-mode pooler): the advisory lock that
// serializes runs is a session lock, and it must live as long as the run.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/ctxflow-sh/ctxflow-core/go/migrations"
)

const (
	// lockKey is the key of the session advisory lock. It is the one of scripts/db-migrate.ts, so the TypeScript
	// migrator and this one exclude each other while both exist.
	lockKey = "ctxflow:db-migrate"
	// lockPoll is how often a run that waits for the lock tries again.
	lockPoll = 500 * time.Millisecond
	// lockWait is the longest a run waits for another migrator.
	lockWait = 5 * time.Minute
	// lockTimeout is the lock_timeout of every connection: a stuck session must not block a migration forever.
	lockTimeout = "10000"
	// appRole is the role of the application: it may read the version table and nothing else.
	appRole = "ctxflow_app"
	// ownerRole owns the schema and runs the migrations.
	ownerRole = "ctxflow"
)

// ErrSchema matches (errors.Is) every error that says the schema is not ready for this build.
var ErrSchema = errors.New("the database schema is not ready")

type schemaError string

func (e schemaError) Error() string      { return string(e) }
func (schemaError) Is(target error) bool { return target == ErrSchema }

// ErrNotMigrated means the database has no goose bookkeeping and no drizzle bookkeeping: it was never migrated.
var ErrNotMigrated error = schemaError("the database is not migrated: run `ctxflow migrate`")

// ErrNotAdopted means a drizzle-migrated database that goose does not know yet.
var ErrNotAdopted error = schemaError("the database was migrated by drizzle and is not adopted: run `ctxflow migrate adopt`")

// Open returns a database handle for the migrator. url must be a direct connection of the owner role. Statements go
// over the simple protocol, so that a migration file may hold several statements.
func Open(url string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("%s is not a valid database URL", URLVar)
	}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.RuntimeParams["lock_timeout"] = lockTimeout
	return stdlib.OpenDB(*cfg), nil
}

// Migrator runs the migrations of an embedded filesystem on one database.
type Migrator struct {
	db       *sql.DB
	fsys     fs.FS
	manifest []Entry
	out      io.Writer
}

// New returns a migrator over the embedded migrations. Progress is written to out.
func New(db *sql.DB, out io.Writer) (*Migrator, error) {
	data, err := migrations.Manifest()
	if err != nil {
		return nil, fmt.Errorf("read drizzle manifest: %w", err)
	}
	manifest, err := parseManifest(data)
	if err != nil {
		return nil, err
	}
	return &Migrator{db: db, fsys: migrations.FS(), manifest: manifest, out: out}, nil
}

func (m *Migrator) provider() (*goose.Provider, error) {
	// No session locker: the run holds its own lock (see locked), the same one for every command.
	p, err := goose.NewProvider(goose.DialectPostgres, m.db, m.fsys)
	if err != nil {
		return nil, fmt.Errorf("open migrations: %w", err)
	}
	return p, nil
}

// locked runs fn while this process holds the migration advisory lock of the database.
func (m *Migrator) locked(ctx context.Context, fn func(context.Context) error) (err error) {
	conn, err := m.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if err := checkOwner(ctx, conn); err != nil {
		return err
	}
	// The timeout bounds the wait for the lock only; fn runs under the caller's context.
	waitCtx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()
	waited := false
	for {
		var got bool
		if err := conn.QueryRowContext(waitCtx, "SELECT pg_try_advisory_lock(hashtextextended($1, 0))", lockKey).Scan(&got); err != nil {
			return fmt.Errorf("take the migration lock: %w", err)
		}
		if got {
			break
		}
		if !waited {
			m.say("migrate: another migrator holds the lock, waiting\n")
			waited = true
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("wait for the migration lock: %w", waitCtx.Err())
		case <-time.After(lockPoll):
		}
	}
	defer func() {
		// The session lock goes away with the connection; this unlock is for a clean exit.
		_, uerr := conn.ExecContext(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock(hashtextextended($1, 0))", lockKey)
		err = errors.Join(err, uerr)
	}()
	return fn(ctx)
}

// state is what the database says about its migrations.
type state struct {
	goose   bool  // the goose version table exists
	drizzle bool  // the drizzle bookkeeping table exists
	current int64 // highest applied goose version, 0 when none
}

func readState(ctx context.Context, db *sql.DB) (state, error) {
	var s state
	// pg_class, not to_regclass('drizzle...'): it needs no USAGE on the drizzle schema.
	err := db.QueryRowContext(ctx, `SELECT to_regclass('goose_db_version') IS NOT NULL,
		EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		        WHERE n.nspname = 'drizzle' AND c.relname = '__drizzle_migrations')`).Scan(&s.goose, &s.drizzle)
	if err != nil {
		return s, fmt.Errorf("read the migration state: %w", err)
	}
	if !s.goose {
		return s, nil
	}
	err = db.QueryRowContext(ctx, "SELECT coalesce(max(version_id), 0) FROM goose_db_version WHERE is_applied").Scan(&s.current)
	if err != nil {
		return s, fmt.Errorf("read the goose version: %w", err)
	}
	return s, nil
}

// Up applies the pending migrations. A drizzle-migrated database that is not adopted is refused.
func (m *Migrator) Up(ctx context.Context) error {
	return m.locked(ctx, m.up)
}

func (m *Migrator) up(ctx context.Context) error {
	p, err := m.prepare(ctx)
	if err != nil {
		return err
	}
	results, err := p.Up(ctx)
	for _, r := range results {
		if r.Error == nil {
			m.say("migrate: applied %s (%s)\n", r.Source.Path, r.Duration.Round(time.Millisecond))
		}
	}
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	if len(results) == 0 {
		m.say("migrate: nothing to apply.\n")
	}
	return nil
}

// prepare refuses an unadopted drizzle database, then creates the version table and takes its privileges away from
// the app role before any migration runs.
func (m *Migrator) prepare(ctx context.Context) (*goose.Provider, error) {
	st, err := readState(ctx, m.db)
	if err != nil {
		return nil, err
	}
	if st.drizzle && st.current == 0 {
		return nil, ErrNotAdopted
	}
	p, err := m.provider()
	if err != nil {
		return nil, err
	}
	if _, err := p.GetDBVersion(ctx); err != nil { // creates the version table
		return nil, err
	}
	if err := restrictVersionTable(ctx, m.db); err != nil {
		return nil, err
	}
	return p, nil
}

func (m *Migrator) say(format string, args ...any) {
	_, _ = fmt.Fprintf(m.out, format, args...)
}

// execer is what both *sql.DB and *sql.Tx offer.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// restrictVersionTable leaves the app role with SELECT on the version table. The default privileges of the owner
// would let it write there, and a write there would corrupt the migrations.
func restrictVersionTable(ctx context.Context, q execer) error {
	_, err := q.ExecContext(ctx, `
		REVOKE ALL ON TABLE goose_db_version FROM `+appRole+`;
		GRANT SELECT ON TABLE goose_db_version TO `+appRole+`;
		DO $$ BEGIN
		  EXECUTE format('REVOKE ALL ON SEQUENCE %s FROM `+appRole+`', pg_get_serial_sequence('goose_db_version', 'id'));
		END $$;`)
	if err != nil {
		return fmt.Errorf("restrict the version table: %w", err)
	}
	return nil
}

// checkOwner refuses any login but the owner role: another role (a superuser above all) would own the version table
// and lock the owner out.
func checkOwner(ctx context.Context, conn *sql.Conn) error {
	var user string
	var super bool
	err := conn.QueryRowContext(ctx, "SELECT current_user, (SELECT rolsuper FROM pg_roles WHERE rolname = current_user)").Scan(&user, &super)
	if err != nil {
		return fmt.Errorf("read the current role: %w", err)
	}
	if user != ownerRole || super {
		return fmt.Errorf("migrate must run as the owner role %s, not a superuser or another role (connected as %s)", ownerRole, user)
	}
	return nil
}

// Status prints the state of every embedded migration. It does not change the database.
func (m *Migrator) Status(ctx context.Context) error {
	st, err := readState(ctx, m.db)
	if err != nil {
		return err
	}
	if !st.goose {
		if st.drizzle {
			return ErrNotAdopted
		}
		return ErrNotMigrated
	}
	p, err := m.provider()
	if err != nil {
		return err
	}
	rows, err := p.Status(ctx)
	if err != nil {
		return fmt.Errorf("read the status: %w", err)
	}
	for _, r := range rows {
		applied := "pending"
		if r.State == goose.StateApplied {
			applied = "applied " + r.AppliedAt.Format(time.RFC3339)
		}
		m.say("%-40s %s\n", r.Source.Path, applied)
	}
	return nil
}

// Verify is the boot guard: it returns an error matching ErrSchema when the schema is behind the embedded migrations,
// or when the database was migrated by drizzle and is not adopted. ahead is true when the database has migrations this
// build does not know (an older build started after an upgrade, or the TypeScript server applied a newer drizzle
// migration after the adoption): the caller should log a warning and go on. It only reads, as the app role.
func Verify(ctx context.Context, db *sql.DB) (ahead bool, err error) {
	st, err := readState(ctx, db)
	if err != nil {
		return false, err
	}
	if !st.goose || st.current == 0 {
		if st.drizzle {
			return false, ErrNotAdopted
		}
		return false, ErrNotMigrated
	}
	latest, err := latestVersion(migrations.FS())
	if err != nil {
		return false, err
	}
	if st.current < latest {
		return false, schemaError(fmt.Sprintf("the database schema (version %d) is older than this build (version %d): run `ctxflow migrate`", st.current, latest))
	}
	if st.current > latest || !st.drizzle {
		return st.current > latest, nil
	}
	return drizzleAhead(ctx, db)
}

// drizzleAhead is true when drizzle.__drizzle_migrations holds a migration the baseline does not contain.
func drizzleAhead(ctx context.Context, db *sql.DB) (bool, error) {
	data, err := migrations.Manifest()
	if err != nil {
		return false, fmt.Errorf("read drizzle manifest: %w", err)
	}
	manifest, err := parseManifest(data)
	if err != nil {
		return false, err
	}
	applied, err := readDrizzle(ctx, db)
	if err != nil {
		return false, err
	}
	return len(unknown(manifest, applied)) > 0, nil
}

// latestVersion is the highest version among the migration files of fsys (named NNNNN_name.sql).
func latestVersion(fsys fs.FS) (int64, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return 0, fmt.Errorf("list migrations: %w", err)
	}
	var latest int64
	for _, name := range names {
		prefix, _, _ := strings.Cut(name, "_")
		v, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("migration %q: name must start with its version number", name)
		}
		latest = max(latest, v)
	}
	if latest == 0 {
		return 0, errors.New("no embedded migrations")
	}
	return latest, nil
}
