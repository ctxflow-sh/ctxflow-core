//go:build integration

package integration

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
	GoDir = filepath.Dir(filepath.Dir(file))
	RepoRoot = filepath.Dir(GoDir)
}

// stack is a migrated test database and the built binary.
type stack struct {
	adminURL string
	ownerURL string
	appURL   string
	bin      string
	// down removes the compose stack; it does nothing for an external database.
	down func()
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
func compose(project string, args ...string) (string, error) {
	cmd := exec.CommandContext(context.Background(), "docker", "compose")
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

// buildBinary builds the server once with the testbuild tag (the test-only routes). The web app is not
// bundled: no integration test reads it, and a build without it embeds a placeholder.
func buildBinary(out string) error {
	env, err := goEnv()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(context.Background(), "go", "build", "-tags", "testbuild", "-o")
	cmd.Args = append(cmd.Args, out, "./cmd/ctxflow")
	cmd.Dir = GoDir
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// migrate applies the goose migrations to the empty database as the owner role.
func migrate(bin, ownerURL string) error {
	cmd := exec.CommandContext(context.Background(), bin, "migrate")
	cmd.Env = append(os.Environ(), "CTXFLOW_DATABASE_MIGRATION_URL="+ownerURL)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// setupStack starts Postgres, builds the binary and migrates the database. With all three
// CTXFLOW_IT_{ADMIN,OWNER,APP}_URL variables set (CI) it uses that database; with only some of them it fails;
// with none it starts the compose postgres under the project ctxflow-it-<pid> on a free port and removes it
// (with its volume) on stop. CTXFLOW_IT_GO_BIN names a prebuilt binary and skips the build.
func setupStack() (st *stack, err error) {
	admin, owner, app, external, err := externalURLs()
	if err != nil {
		return nil, err
	}
	project := fmt.Sprintf("ctxflow-it-%d", os.Getpid())
	st = &stack{down: func() {
		if !external {
			_, _ = compose(project, "down", "-v")
		}
	}}
	defer func() {
		if err != nil {
			st.down()
			st = nil
		}
	}()
	if !external {
		if _, err = compose(project, "up", "-d", "--wait", "postgres"); err != nil {
			return nil, fmt.Errorf("compose up: %w", err)
		}
		var mapped string
		if mapped, err = compose(project, "port", "postgres", "5432"); err != nil {
			return nil, fmt.Errorf("compose port: %w", err)
		}
		mapped = strings.TrimSpace(mapped)
		at := "localhost:" + mapped[strings.LastIndex(mapped, ":")+1:] + "/ctxflow"
		admin = "postgres://postgres:" + dbLogin.admin + "@" + at
		owner = "postgres://ctxflow:" + dbLogin.owner + "@" + at
		app = "postgres://ctxflow_app:" + dbLogin.app + "@" + at
	}
	st.adminURL, st.ownerURL, st.appURL = admin, owner, app
	st.bin = binaryPath()
	if os.Getenv("CTXFLOW_IT_GO_BIN") == "" {
		if err = buildBinary(st.bin); err != nil {
			return nil, fmt.Errorf("build: %w", err)
		}
	} else if _, statErr := os.Stat(st.bin); statErr != nil {
		return nil, errors.New("CTXFLOW_IT_GO_BIN: " + statErr.Error())
	}
	if err = migrate(st.bin, st.ownerURL); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return st, nil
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
