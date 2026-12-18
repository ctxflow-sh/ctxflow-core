package migrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// URLVar is the environment variable with the URL of the owner role (direct connection).
const URLVar = "CTXFLOW_DATABASE_MIGRATION_URL"

const usage = "usage: ctxflow migrate [up|status|adopt]"

// Run is the `ctxflow migrate` subcommand. args are the arguments after `migrate`; the default is `up`.
func Run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	cmd := "up"
	if len(args) > 0 {
		cmd, args = args[0], args[1:]
	}
	if len(args) > 0 {
		return errors.New(usage)
	}
	url := getenv(URLVar)
	if url == "" {
		return fmt.Errorf("%s is not set (URL of the owner role, direct connection)", URLVar)
	}
	db, err := Open(url)
	if err != nil {
		return fmt.Errorf("%s: %w", URLVar, err)
	}
	defer func() { _ = db.Close() }()
	m, err := New(db, out)
	if err != nil {
		return err
	}
	var run func(context.Context) error
	switch cmd {
	case "up":
		run = m.Up
	case "status":
		run = m.Status
	case "adopt":
		run = m.Adopt
	default:
		return fmt.Errorf("unknown migrate command %q; %s", cmd, usage)
	}
	if err := run(ctx); err != nil {
		// The URL holds the owner password: it must not reach a log through an error text.
		return errors.New(strings.ReplaceAll(err.Error(), url, "<url>"))
	}
	return nil
}
