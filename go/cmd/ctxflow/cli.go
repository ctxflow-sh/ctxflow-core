package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// failureOut is the JSON object of a command that failed, with --json.
type failureOut struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// printJSON writes v as one indented JSON object.
func printJSON(out io.Writer, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		say(out, "{\"error\":%q,\"code\":%q}\n", err.Error(), codeStepFailed)
		return
	}
	say(out, "%s\n", b)
}

// parseFlags parses args with fs, which has the flags of a subcommand, and adds -help and -h into help. Flag errors are
// returned, not printed; an argument that is not a flag is an error.
func parseFlags(fs *flag.FlagSet, args []string, help *bool) error {
	fs.SetOutput(io.Discard)
	fs.BoolVar(help, "help", false, "")
	fs.BoolVar(help, "h", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	return nil
}

// appDatabaseURL is CTXFLOW_DATABASE_URL (the ctxflow_app role); an unset one is a coded invalid_config error.
func appDatabaseURL(getenv func(string) string) (string, error) {
	dbURL := strings.TrimSpace(getenv(databaseURLVar))
	if dbURL == "" {
		return "", coded(codeInvalidConfig, errors.New(databaseURLVar+" is not set (Postgres URL of the ctxflow_app role)"))
	}
	return dbURL, nil
}

// openAppDatabase opens the pool and pings it. A database that cannot be reached is a connection_failed error that
// never holds dbURL.
func openAppDatabase(ctx context.Context, dbURL string) (*db.Pool, error) {
	pool, err := db.Open(ctx, db.Config{URL: dbURL})
	if err != nil {
		return nil, redactedError(coded(codeConnectionFailed, err), dbURL)
	}
	// The pool connects on first use: ping now, so a database that cannot be reached is a connection failure.
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, redactedError(coded(codeConnectionFailed, err), dbURL)
	}
	return pool, nil
}

// checkPasswordEnabled refuses when the server's sign-in methods (CTXFLOW_AUTH_METHODS, parsed like the server does)
// leave out the password; consequence says what would not work.
func checkPasswordEnabled(getenv func(string) string, consequence string) error {
	methods, err := auth.ParseMethods(getenv("CTXFLOW_AUTH_METHODS"), false)
	if err != nil {
		return coded(codeInvalidConfig, err)
	}
	if !methods.Has(auth.MethodPassword) {
		return coded(codePasswordDisabled, errors.New("CTXFLOW_AUTH_METHODS does not include password: "+consequence))
	}
	return nil
}
