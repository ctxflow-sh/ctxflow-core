package harness

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// sharedProject is the compose project of the long-lived Postgres every local run uses. It is never removed by the
// harness: `docker compose -p ctxflow-it down -v` (from the repository root) removes it by hand.
const sharedProject = "ctxflow-it"

// Names of the databases of one run. The run database is migrated once and is the template its package databases
// are copied from; a package database holds the run id so a leftover can be tied to its run.
const (
	runDBPrefix = "it_run_"
	pkgDBPrefix = "it_pkg_"
)

// newRunID returns a random id for one run.
func newRunID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func runDBName(runID string) string { return runDBPrefix + runID }

// pkgDBName is the name of a database of the run: its package database or an empty instance.
func pkgDBName(runID, suffix string) string { return pkgDBPrefix + runID + "_" + suffix }

// lockFile serializes the first start of the shared container between processes. The returned func releases it.
func lockFile() (func(), error) {
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "ctxflow-it.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// ensureSharedPostgres makes sure the container of sharedProject runs (it starts it only when it is not running, so a
// started one is never touched) and returns the three URLs of its `ctxflow` database.
func ensureSharedPostgres(ctx context.Context) (admin, owner, app string, err error) {
	unlock, err := lockFile()
	if err != nil {
		return "", "", "", fmt.Errorf("lock: %w", err)
	}
	defer unlock()
	running, err := compose(ctx, sharedProject, "ps", "-q", "--status", "running", "postgres")
	if err != nil {
		return "", "", "", fmt.Errorf("compose ps: %w", err)
	}
	if strings.TrimSpace(running) == "" {
		if _, err = compose(ctx, sharedProject, "up", "-d", "--wait", "postgres"); err != nil {
			return "", "", "", fmt.Errorf("compose up: %w", err)
		}
	}
	mapped, err := compose(ctx, sharedProject, "port", "postgres", "5432")
	if err != nil {
		return "", "", "", fmt.Errorf("compose port: %w", err)
	}
	mapped = strings.TrimSpace(mapped)
	at := "localhost:" + mapped[strings.LastIndex(mapped, ":")+1:] + "/ctxflow"
	admin = "postgres://postgres:" + dbLogin.admin + "@" + at
	return admin, "postgres://ctxflow:" + dbLogin.owner + "@" + at, "postgres://ctxflow_app:" + dbLogin.app + "@" + at,
		waitReady(ctx, admin)
}

// waitReady waits until the server accepts a connection.
func waitReady(ctx context.Context, adminURL string) error {
	deadline := time.Now().Add(60 * time.Second)
	for {
		conn, err := pgx.Connect(ctx, adminURL)
		if err == nil {
			return conn.Close(ctx)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("postgres is not ready: %w", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// leaseKey is the SQL of the advisory lock key of a run: a session lock on `postgres`, held by the run for its whole
// life. Postgres drops it when the connection ends, even if the process was killed, so it is the proof that a run is gone.
const leaseKey = "hashtextextended($1, 0)"

// acquireLease opens the lease connection of a run and takes its lock.
func acquireLease(ctx context.Context, adminURL, runID string) (*pgx.Conn, error) {
	conn, err := pgx.Connect(ctx, onDatabase(adminURL, "postgres"))
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := conn.QueryRow(ctx, "select pg_try_advisory_lock("+leaseKey+")", runDBName(runID)).Scan(&ok); err != nil || !ok {
		_ = conn.Close(ctx)
		return nil, errors.Join(errors.New("run lease is taken"), err)
	}
	return conn, nil
}

// sweepDeadRuns drops the databases of the runs that are gone: a run database whose lease can be taken has no live run
// behind it. A run that is alive keeps its lease, so its databases are never touched.
func sweepDeadRuns(ctx context.Context, adminURL string) error {
	conn, err := pgx.Connect(ctx, onDatabase(adminURL, "postgres"))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, "select datname from pg_database where starts_with(datname, $1)", runDBPrefix)
	if err != nil {
		return err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, run := range runs {
		var ok bool
		if err := conn.QueryRow(ctx, "select pg_try_advisory_lock("+leaseKey+")", run).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			continue
		}
		dropRunDatabases(adminURL, strings.TrimPrefix(run, runDBPrefix))
		_, _ = conn.Exec(ctx, "select pg_advisory_unlock("+leaseKey+")", run)
	}
	return nil
}

// createRunDatabase creates the database of a run, owned by the owner role (the migrations run as it).
func createRunDatabase(ctx context.Context, adminURL, runID string) error {
	conn, err := pgx.Connect(ctx, onDatabase(adminURL, "postgres"))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "create database "+pgx.Identifier{runDBName(runID)}.Sanitize()+" owner "+pgx.Identifier{dbLogin.owner}.Sanitize())
	return err
}

// dropRunDatabases drops every database of a run: its package databases, its empty instances and the run database.
func dropRunDatabases(adminURL, runID string) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, onDatabase(adminURL, "postgres"))
	if err != nil {
		return
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, "select datname from pg_database where starts_with(datname, $1)", pkgDBPrefix+runID+"_")
	if err == nil {
		names, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		for _, name := range names {
			dropDatabase(adminURL, name)
		}
	}
	dropDatabase(adminURL, runDBName(runID))
}
