package main

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
)

const (
	defaultAdminURL = "postgres://postgres:postgres@localhost:5432/postgres"
	// Dev passwords of the roles that docker/initdb/01-roles.sh sets.
	ownerPassword = "ctxflow"
	appPassword   = "ctxflow_app"
)

type config struct {
	adminURL string
	repo     string // repository root (the parent of go/)
	psql     string
	pgDump   string
}

func loadConfig(getenv func(string) string) config {
	c := config{adminURL: defaultAdminURL, repo: "..", psql: "psql", pgDump: "pg_dump"}
	if v := getenv("CTXFLOW_BASELINE_ADMIN_URL"); v != "" {
		c.adminURL = v
	}
	if v := getenv("PSQL"); v != "" {
		c.psql = v
	}
	if v := getenv("PG_DUMP"); v != "" {
		c.pgDump = v
	}
	return c
}

func (c config) baselinePath() string { return filepath.Join("migrations", "00001_baseline.sql") }
func (c config) manifestPath() string { return filepath.Join("migrations", "drizzle_manifest.json") }

// withLogin returns the admin URL with another database and, when user is not empty, another login.
func withLogin(adminURL, user, password, database string) (string, error) {
	u, err := url.Parse(adminURL)
	if err != nil {
		return "", fmt.Errorf("admin URL: %w", err)
	}
	if user != "" {
		u.User = url.UserPassword(user, password)
	}
	u.Path = "/" + database
	return u.String(), nil
}

// output executes a command and returns its stdout; a failure carries stderr.
func output(cmd *exec.Cmd) (string, error) {
	cmd.Stderr = nil
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("%s: %w\n%s", cmd.Path, err, ee.Stderr)
		}
		return "", fmt.Errorf("%s: %w", cmd.Path, err)
	}
	return string(out), nil
}
