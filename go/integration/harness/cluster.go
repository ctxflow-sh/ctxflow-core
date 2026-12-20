package harness

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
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

// composeYAML defines the shared container. It does not depend on the checkout (no bind mount, no variable), so every
// worktree describes the same container and nothing can make compose recreate it. 1000 connections: many packages and
// runs share it. The roles are created by createRoles, not by an initdb script.
const composeYAML = `services:
  postgres:
    image: postgres:17
    command: ["postgres", "-c", "max_connections=1000", "-c", "shared_buffers=256MB"]
    environment:
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD: postgres
      POSTGRES_DB: ctxflow
    ports:
      - "127.0.0.1::5432"
    volumes:
      - pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -h 127.0.0.1 -U postgres"]
      interval: 1s
      retries: 30
volumes:
  pgdata:
`

// writeComposeFile writes composeYAML to a fixed path outside the checkouts and returns it. The caller holds the lock.
func writeComposeFile() (string, error) {
	dir := filepath.Join(os.TempDir(), "ctxflow-it")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "docker-compose.yml")
	tmp := path + "." + newRunID()
	if err := os.WriteFile(tmp, []byte(composeYAML), 0o600); err != nil {
		return "", err
	}
	return path, os.Rename(tmp, path)
}

// ensureSharedPostgres makes sure the container of sharedProject runs and returns the three URLs of its `ctxflow`
// database. A running container is never touched (compose would recreate it on any config difference and cut every
// connection); a stopped one is started as it is; a missing one is created. The roles are created when they are missing.
func ensureSharedPostgres(ctx context.Context) (admin, owner, app string, err error) {
	unlock, err := lockFile()
	if err != nil {
		return "", "", "", fmt.Errorf("lock: %w", err)
	}
	defer unlock()
	file, err := writeComposeFile()
	if err != nil {
		return "", "", "", err
	}
	if err = startContainer(ctx, file); err != nil {
		return "", "", "", err
	}
	mapped, err := compose(ctx, file, "port", "postgres", "5432")
	if err != nil {
		return "", "", "", fmt.Errorf("compose port: %w", err)
	}
	mapped = strings.TrimSpace(mapped)
	at := "localhost:" + mapped[strings.LastIndex(mapped, ":")+1:] + "/ctxflow"
	admin = "postgres://postgres:" + dbLogin.admin + "@" + at
	owner = "postgres://ctxflow:" + dbLogin.owner + "@" + at
	app = "postgres://ctxflow_app:" + dbLogin.app + "@" + at
	if err = waitReady(ctx, admin); err != nil {
		return "", "", "", err
	}
	return admin, owner, app, createRoles(ctx, file, admin)
}

// startContainer starts the container only if it is not running.
func startContainer(ctx context.Context, file string) error {
	running, err := compose(ctx, file, "ps", "-q", "--status", "running", "postgres")
	if err != nil {
		return fmt.Errorf("compose ps: %w", err)
	}
	if strings.TrimSpace(running) != "" {
		return nil
	}
	existing, err := compose(ctx, file, "ps", "-aq", "postgres")
	if err != nil {
		return fmt.Errorf("compose ps: %w", err)
	}
	verb := []string{"up", "-d", "--wait", "postgres"}
	if strings.TrimSpace(existing) != "" {
		verb = []string{"start", "postgres"}
	}
	if _, err = compose(ctx, file, verb...); err != nil {
		return fmt.Errorf("compose %s: %w", verb[0], err)
	}
	return nil
}

// createRoles runs docker/initdb/01-roles.sh (idempotent) inside the container when the five roles are not there yet.
func createRoles(ctx context.Context, file, adminURL string) error {
	conn, err := pgx.Connect(ctx, onDatabase(adminURL, "postgres"))
	if err != nil {
		return err
	}
	var have int
	err = conn.QueryRow(ctx, "select count(*) from pg_roles where rolname like 'ctxflow%'").Scan(&have)
	_ = conn.Close(ctx)
	if err != nil || have >= 5 {
		return err
	}
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	script, err := root.Open("docker/initdb/01-roles.sh")
	if err != nil {
		return err
	}
	defer func() { _ = script.Close() }()
	id, err := compose(ctx, file, "ps", "-q", "postgres")
	if err != nil {
		return fmt.Errorf("compose ps: %w", err)
	}
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i")
	cmd.Args = append(cmd.Args, "-e", "POSTGRES_USER=postgres", "-e", "POSTGRES_DB=ctxflow",
		"-e", "CTXFLOW_OWNER_PASSWORD="+dbLogin.owner, "-e", "CTXFLOW_APP_PASSWORD="+dbLogin.app, strings.TrimSpace(id), "sh", "-s")
	cmd.Stdin, cmd.Stderr = script, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("create roles: %w", err)
	}
	return nil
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
	_ = os.Remove(builtBinary(runID))
}
