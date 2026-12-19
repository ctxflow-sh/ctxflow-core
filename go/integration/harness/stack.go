package harness

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// dbLogin holds the fixed logins of the test stack, set explicitly so a developer .env cannot change them.
var dbLogin = struct{ owner, app, admin string }{owner: "ctxflow", app: "ctxflow_app", admin: "postgres"}

// Directories of the checkout the suite runs in.
var (
	// GoDir is the go/ module directory.
	GoDir string
	// RepoRoot is the repository root (the parent of go/).
	RepoRoot string
)

func init() {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		panic("integration: cannot locate the source directory")
	}
	GoDir = filepath.Dir(filepath.Dir(filepath.Dir(file)))
	RepoRoot = filepath.Dir(GoDir)
}

// Stack is a migrated Postgres, the built binary and the template database the tests copy. One Stack serves a whole
// `go test` run: cmd/itrun makes it once and hands it to every package through Env.
type Stack struct {
	AdminURL string
	OwnerURL string
	AppURL   string
	// Bin is the built `ctxflow` binary.
	Bin string
	// Down removes the compose stack (nothing for an external database) and the template of an external one.
	Down func()
}

// Env is the environment that makes a test process use this stack without setting it up again.
func (s *Stack) Env() []string {
	return []string{
		"CTXFLOW_IT_ADMIN_URL=" + s.AdminURL, "CTXFLOW_IT_OWNER_URL=" + s.OwnerURL, "CTXFLOW_IT_APP_URL=" + s.AppURL,
		"CTXFLOW_IT_GO_BIN=" + s.Bin, "CTXFLOW_IT_PREPARED=1",
	}
}

// binaryPath is the binary under test: CTXFLOW_IT_GO_BIN (relative to go/) or go/bin/ctxflow.
func binaryPath() string {
	name := os.Getenv("CTXFLOW_IT_GO_BIN")
	if name == "" {
		name = "bin/ctxflow"
	}
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(GoDir, name)
}

// compose runs docker compose for one project; CTXFLOW_PG_PORT=0 lets Docker pick a free host port.
func compose(ctx context.Context, project string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", "compose")
	cmd.Args = append(cmd.Args, args...)
	cmd.Dir = RepoRoot
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"COMPOSE_PROJECT_NAME="+project,
		"CTXFLOW_PG_PORT=0",
		"CTXFLOW_OWNER_PASSWORD="+dbLogin.owner,
		"CTXFLOW_APP_PASSWORD="+dbLogin.app,
	)
	out, err := cmd.Output()
	return string(out), err
}

// externalURLs reads CTXFLOW_IT_{ADMIN,OWNER,APP}_URL: all three or none.
func externalURLs() (admin, owner, app string, external bool, err error) {
	names := []string{"CTXFLOW_IT_ADMIN_URL", "CTXFLOW_IT_OWNER_URL", "CTXFLOW_IT_APP_URL"}
	var given []string
	for _, n := range names {
		if os.Getenv(n) != "" {
			given = append(given, n)
		}
	}
	switch len(given) {
	case 0:
		return "", "", "", false, nil
	case len(names):
		return os.Getenv(names[0]), os.Getenv(names[1]), os.Getenv(names[2]), true, nil
	}
	return "", "", "", false, fmt.Errorf("set all of %s or none; got only %s", strings.Join(names, ", "), strings.Join(given, ", "))
}

// goEnv is the environment of `go build`: GOTMPDIR and GOCACHE default under ~/.cache because /tmp may be a
// small tmpfs (Go does not create its scratch dir).
func goEnv() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	env := os.Environ()
	for _, d := range []struct{ name, dir string }{{"GOTMPDIR", ".cache/go-tmp"}, {"GOCACHE", ".cache/go-build"}} {
		if os.Getenv(d.name) != "" {
			continue
		}
		if err := root.MkdirAll(d.dir, 0o750); err != nil {
			return nil, err
		}
		env = append(env, d.name+"="+filepath.Join(home, d.dir))
	}
	return env, nil
}

// buildBinary builds the server once with the testbuild tag (the test-only routes). The web app is not bundled (that
// needs node): the servers serve a placeholder index.html from CTXFLOW_SPA_DIR instead, see writeSPAPlaceholder.
func buildBinary(ctx context.Context, out string) error {
	env, err := goEnv()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-tags", "testbuild", "-o")
	cmd.Args = append(cmd.Args, out, "./cmd/ctxflow")
	cmd.Dir = GoDir
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// migrate applies the goose migrations to the empty database as the owner role.
func migrate(ctx context.Context, bin, ownerURL string) error {
	cmd := exec.CommandContext(ctx, bin, "migrate")
	cmd.Env = append(os.Environ(), "CTXFLOW_DATABASE_MIGRATION_URL="+ownerURL)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// SetupStack starts Postgres, builds the binary, migrates the database and makes the template. With all three
// CTXFLOW_IT_{ADMIN,OWNER,APP}_URL variables set (CI) it uses that database; with only some of them it fails;
// with none it starts the compose postgres under the project ctxflow-it-<pid> on a free port and removes it
// (with its volume) on Down. A failure, or the cancel of ctx (an interrupt), removes what was started before it returns. CTXFLOW_IT_GO_BIN names a prebuilt binary and skips the build.
func SetupStack(ctx context.Context) (_ *Stack, err error) {
	admin, owner, app, external, err := externalURLs()
	if err != nil {
		return nil, err
	}
	project := fmt.Sprintf("ctxflow-it-%d", os.Getpid())
	st := &Stack{}
	st.Down = func() {
		if !external {
			_, _ = compose(context.Background(), project, "down", "-v")
		} else {
			dropDatabase(st.AdminURL, templateDB)
		}
	}
	defer func() {
		if err != nil {
			st.Down()
		}
	}()
	if !external {
		if admin, owner, app, err = startPostgres(ctx, project); err != nil {
			return nil, err
		}
	}
	st.AdminURL, st.OwnerURL, st.AppURL = admin, owner, app
	st.Bin = binaryPath()
	if err = prepareBinary(ctx, st.Bin); err != nil {
		return nil, err
	}
	if err = migrate(ctx, st.Bin, st.OwnerURL); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err = createTemplate(st.AdminURL); err != nil {
		return nil, fmt.Errorf("template: %w", err)
	}
	return st, nil
}

// prepareBinary builds the binary, or checks the prebuilt one named by CTXFLOW_IT_GO_BIN.
func prepareBinary(ctx context.Context, bin string) error {
	if os.Getenv("CTXFLOW_IT_GO_BIN") == "" {
		if err := buildBinary(ctx, bin); err != nil {
			return fmt.Errorf("build: %w", err)
		}
		return nil
	}
	if _, err := os.Stat(bin); err != nil {
		return errors.New("CTXFLOW_IT_GO_BIN: " + err.Error())
	}
	return nil
}

// startPostgres starts the compose postgres of the project on a free port and returns the three URLs.
func startPostgres(ctx context.Context, project string) (admin, owner, app string, err error) {
	if _, err = compose(ctx, project, "up", "-d", "--wait", "postgres"); err != nil {
		return "", "", "", fmt.Errorf("compose up: %w", err)
	}
	mapped, err := compose(ctx, project, "port", "postgres", "5432")
	if err != nil {
		return "", "", "", fmt.Errorf("compose port: %w", err)
	}
	mapped = strings.TrimSpace(mapped)
	at := "localhost:" + mapped[strings.LastIndex(mapped, ":")+1:] + "/ctxflow"
	return "postgres://postgres:" + dbLogin.admin + "@" + at,
		"postgres://ctxflow:" + dbLogin.owner + "@" + at,
		"postgres://ctxflow_app:" + dbLogin.app + "@" + at, nil
}

// templateDB is the migrated database with no user in it that nothing ever connects to: every test package and every
// NewEmptyInstance copies it (a database cannot be copied while anyone is connected to it).
const templateDB = "ctxflow_it_template"

// postgresErrorObjectInUse is SQLSTATE 55006: the template database has connections.
const postgresErrorObjectInUse = "55006"

// createTemplate copies the freshly migrated database into templateDB, before any client connects to it. A template left
// by an interrupted run of an external database is dropped first: it may hold older migrations.
func createTemplate(adminURL string) error {
	u, err := url.Parse(adminURL)
	if err != nil {
		return err
	}
	dropDatabase(adminURL, templateDB)
	return copyDatabase(adminURL, templateDB, strings.TrimPrefix(u.Path, "/"))
}

// copyDatabase makes the database name from the template database source. Two copies at once both read the template,
// and Postgres allows one session on it: it retries while the template is busy.
func copyDatabase(adminURL, name, source string) error {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, onDatabase(adminURL, "postgres"))
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	stmt := "create database " + pgx.Identifier{name}.Sanitize() + " template " + pgx.Identifier{source}.Sanitize()
	for attempt := 1; ; attempt++ {
		_, err = conn.Exec(ctx, stmt)
		var pgErr *pgconn.PgError
		if err == nil || !errors.As(err, &pgErr) || pgErr.Code != postgresErrorObjectInUse || attempt >= 80 {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// dropDatabase removes a database, forcing its connections closed.
func dropDatabase(adminURL, name string) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, onDatabase(adminURL, "postgres"))
	if err != nil {
		return
	}
	defer func() { _ = conn.Close(ctx) }()
	_, _ = conn.Exec(ctx, "drop database if exists "+pgx.Identifier{name}.Sanitize()+" with (force)")
}

// SPADir is the directory the test servers serve the web app from (CTXFLOW_SPA_DIR).
var SPADir string

// writeSPAPlaceholder writes a minimal web app (an index.html): the app routes (/oauth/consent, /login...) answer as
// in production, with the index, without a vite build or node. No integration test asserts on the app itself.
func writeSPAPlaceholder() (string, error) {
	dir, err := os.MkdirTemp("", "ctxflow-it-spa-")
	if err != nil {
		return "", err
	}
	const index = "<!doctype html><html><head><title>ctxflow</title></head><body><div id=\"app\"></div></body></html>\n"
	return dir, os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0o600)
}

// onDatabase returns the same server URL on another database.
func onDatabase(rawURL, name string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		panic("integration: bad database URL: " + err.Error())
	}
	u.Path = "/" + name
	return u.String()
}
