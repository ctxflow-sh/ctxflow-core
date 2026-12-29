//go:build integration

// Package cli tests the API commands of the binary: it runs the built `ctxflow` as a user does, with only the URL of a
// real server and a token in its environment.
package cli

import (
	"os"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }

// client is the environment of a user of the API commands: the server and the token, nothing else.
func client(s *harness.Server, token string) map[string]string {
	return map[string]string{"CTXFLOW_API_URL": s.BaseURL, "CTXFLOW_TOKEN": token}
}

// run runs a command that must succeed and returns its standard output.
func run(t *testing.T, env map[string]string, args ...string) string {
	t.Helper()
	res := harness.RunClient(t, env, args...)
	if res.ExitCode != 0 {
		t.Fatalf("ctxflow %v: exit %d\nstdout: %s\nstderr: %s", args, res.ExitCode, res.Stdout, res.Stderr)
	}
	return res.Stdout
}
