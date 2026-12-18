package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
)

// defaultAdminURL is the superuser of docker-compose.yml.
const defaultAdminURL = "postgres://postgres@localhost:5432/postgres"

type config struct {
	adminURL string
	repo     string // repository root (the parent of go/)
	// Passwords of the roles of the scratch databases, random for each run.
	ownerPassword string
	appPassword   string
}

func randomPassword() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random password: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func loadConfig(getenv func(string) string) (config, error) {
	c := config{adminURL: defaultAdminURL, repo: ".."}
	if v := getenv("CTXFLOW_BASELINE_ADMIN_URL"); v != "" {
		c.adminURL = v
	}
	var err error
	if c.ownerPassword, err = randomPassword(); err != nil {
		return c, err
	}
	c.appPassword, err = randomPassword()
	return c, err
}

const (
	baselineFile = "00001_baseline.sql"
	manifestFile = "drizzle_manifest.json"
	// baselineLastTag is the last drizzle migration the baseline contains: the 0.6.0 state. The later drizzle migrations
	// are the goose file of version 2 (00002_project_kind.sql, written by hand).
	baselineLastTag = "0101_oauth_provider"
)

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
