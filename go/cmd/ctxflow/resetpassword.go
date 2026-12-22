package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/background"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	platformmail "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
)

const (
	codeUserNotFound = "user_not_found"
	codeNoPassword   = "no_password"
)

const resetUsage = `usage: ctxflow reset-password --email <email> [--json]

  Prints a single-use link that sets a new password for the user with this email, with no mail and no sign-in. The
  link expires in 30 minutes. Opening it and setting the password signs the user in and ends their other sessions.
  It works against the database (CTXFLOW_DATABASE_URL, the ctxflow_app role) and needs CTXFLOW_BASE_URL. The user
  must have a password; CTXFLOW_AUTH_METHODS must include password.

  --email <email>     the user to recover
  --json              print one JSON object on stdout instead of lines`

// resetPasswordArgs is the parsed command line of `ctxflow reset-password`.
type resetPasswordArgs struct {
	email      string
	json, help bool
}

func parseResetPasswordArgs(args []string) (resetPasswordArgs, error) {
	var a resetPasswordArgs
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.email, "email", "", "")
	fs.BoolVar(&a.json, "json", false, "")
	fs.BoolVar(&a.help, "help", false, "")
	fs.BoolVar(&a.help, "h", false, "")
	if err := fs.Parse(args); err != nil {
		return a, err
	}
	if fs.NArg() > 0 {
		return a, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	a.email = strings.ToLower(strings.TrimSpace(a.email))
	return a, nil
}

// resetPasswordOut is the JSON object of a link that was issued.
type resetPasswordOut struct {
	Email     string `json:"email"`
	Link      string `json:"link"`
	ExpiresAt string `json:"expiresAt"`
}

// issueResetLink opens the database and issues the link. Its error is coded and holds no database URL.
func issueResetLink(ctx context.Context, email, base string, getenv func(string) string) (auth.OperatorReset, error) {
	dbURL := strings.TrimSpace(getenv(databaseURLVar))
	if dbURL == "" {
		return auth.OperatorReset{}, coded(codeInvalidConfig, errors.New(databaseURLVar+" is not set (Postgres URL of the ctxflow_app role)"))
	}
	methods, err := auth.ParseMethods(getenv("CTXFLOW_AUTH_METHODS"), false)
	if err != nil {
		return auth.OperatorReset{}, coded(codeInvalidConfig, err)
	}
	if !methods.Has(auth.MethodPassword) {
		return auth.OperatorReset{}, coded(codePasswordDisabled, errors.New("CTXFLOW_AUTH_METHODS does not include password: the new password could not sign in"))
	}
	pool, err := db.Open(ctx, db.Config{URL: dbURL})
	if err != nil {
		return auth.OperatorReset{}, redactedError(coded(codeConnectionFailed, err), dbURL)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return auth.OperatorReset{}, redactedError(coded(codeConnectionFailed, err), dbURL)
	}
	logger := slog.New(slog.DiscardHandler)
	mailer, err := platformmail.New(platformmail.Config{}, logger)
	if err != nil {
		return auth.OperatorReset{}, coded(codeInvalidConfig, err)
	}
	accounts := auth.NewAccounts(pool, auth.AccountsConfig{
		BaseURL: base, Methods: auth.Methods{auth.MethodPassword},
	}, mailer, nil, &background.Group{}, logger)
	reset, err := accounts.IssueOperatorReset(ctx, email)
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		return reset, coded(codeUserNotFound, fmt.Errorf("no user with the email %s", email))
	case errors.Is(err, auth.ErrNoPassword):
		return reset, coded(codeNoPassword, fmt.Errorf("%s has no password: the user signs in with an email link, Google or GitHub", email))
	case err != nil:
		return reset, redactedError(coded(codeStepFailed, err), dbURL)
	}
	return reset, nil
}

// runResetPassword is the `ctxflow reset-password` subcommand: it returns the exit code.
func runResetPassword(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	a, err := parseResetPasswordArgs(args)
	if err != nil {
		a.json = jsonRequested(args)
		return failResetPassword(a, coded(codeInvalidInput, err), out, errOut)
	}
	if a.help {
		say(out, "%s\n", resetUsage)
		return exitOK
	}
	base := strings.TrimRight(strings.TrimSpace(getenv(baseURLVar)), "/")
	switch {
	case !auth.ValidEmail(a.email):
		return failResetPassword(a, coded(codeInvalidInput, fmt.Errorf("--email %q is not an email address", a.email)), out, errOut)
	case base == "":
		return failResetPassword(a, coded(codeInvalidInput, errors.New(baseURLVar+" is not set (the public URL of the server)")), out, errOut)
	}
	reset, err := issueResetLink(ctx, a.email, base, getenv)
	if err != nil {
		return failResetPassword(a, err, out, errOut)
	}
	if a.json {
		printJSON(out, resetPasswordOut{Email: reset.Email, Link: reset.Link, ExpiresAt: reset.ExpiresAt.Format(time.RFC3339)})
		return exitOK
	}
	say(out, "Password reset link for %s (expires in 30 minutes, works once):\n%s\n", reset.Email, reset.Link)
	return exitOK
}

// failResetPassword reports a failure: the line on stderr and, with --json, the object on stdout.
func failResetPassword(a resetPasswordArgs, err error, out, errOut io.Writer) int {
	code := codeStepFailed
	if ce, ok := errors.AsType[*codedError](err); ok {
		code = ce.code
	}
	msg := errorLine(err)
	if a.json {
		printJSON(out, setupFailureOut{Error: msg, Code: code})
	}
	say(errOut, "reset-password: %s\n", msg)
	if code == codeInvalidInput && !a.json {
		say(errOut, "%s\n", resetUsage)
	}
	return exitFailed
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
