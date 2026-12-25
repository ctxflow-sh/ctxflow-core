package main

import (
	"context"
	"flag"
	"io"
	"log/slog"
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/oauth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// baseURLVar is the environment variable with the public URL of the server.
const baseURLVar = "CTXFLOW_BASE_URL"

const oauthClientUsage = `usage: ctxflow oauth-client <command> [options]

  add --name <name> --redirect-uri <uri> [--redirect-uri <uri> ...] [--confidential]
      registers a client. A public client (default) uses PKCE and no secret; --confidential also
      prints a client secret, once, for a client that keeps one (a web connector). A loopback
      redirect (http://127.0.0.1/callback) accepts any port.
  list
      every client: id, how it registered (cimd, cli, dcr, builtin), state and name.
  disable <client_id>
      the client can no longer authorize or refresh; its existing access tokens stop at the next request.
  remove <client_id>
      deletes the client, its consents and its tokens.

The builtin client (ctxflow-cli) is created by the server when it starts with OAuth on. disable cuts it at once
for the whole instance, and a restart keeps it disabled; after remove, the next start creates it again.`

// stringList is a flag that can be given more than once.
type stringList []string

func (l *stringList) String() string     { return strings.Join(*l, ",") }
func (l *stringList) Set(v string) error { *l = append(*l, v); return nil }

// redirectProblem says what is wrong with a redirect URI the server will accept at authorize: absolute, no credentials, no fragment.
func redirectProblem(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || !u.IsAbs() {
		return uri + ": not an absolute URI"
	}
	if u.User != nil || strings.Contains(uri, "#") {
		return uri + ": a redirect URI has no credentials and no fragment"
	}
	return ""
}

// oauthClientArgs is the parsed command line after the command word.
type oauthClientArgs struct {
	name         string
	redirects    stringList
	confidential bool
	help         bool
	rest         []string
}

func parseOAuthClientArgs(args []string) (oauthClientArgs, error) {
	var a oauthClientArgs
	fs := flag.NewFlagSet("oauth-client", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&a.name, "name", "", "")
	fs.Var(&a.redirects, "redirect-uri", "")
	fs.BoolVar(&a.confidential, "confidential", false, "")
	fs.BoolVar(&a.help, "help", false, "")
	// The flag package stops at the first positional argument; parse again after each one so that flags may follow it.
	for rest := args; ; {
		if err := fs.Parse(rest); err != nil {
			return a, err
		}
		if fs.NArg() == 0 {
			break
		}
		a.rest = append(a.rest, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	a.name = strings.TrimSpace(a.name)
	return a, nil
}

// addProblem says what is wrong with the input of `add`, if anything.
func addProblem(a oauthClientArgs, base string) string {
	if a.name == "" {
		return "--name is required"
	}
	if len(a.redirects) == 0 {
		return "at least one --redirect-uri is required"
	}
	if base == "" {
		return baseURLVar + " is not set (the public URL of the server)"
	}
	for _, r := range a.redirects {
		if p := redirectProblem(r); p != "" {
			return p
		}
	}
	return ""
}

// runOAuthClient is the `ctxflow oauth-client` subcommand: it returns the exit code. It works against the database
// (CTXFLOW_DATABASE_URL), with no running server; CTXFLOW_BASE_URL names the resource a new client is linked to.
func runOAuthClient(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	fail := func(format string, v ...any) int {
		say(errOut, "oauth-client: "+format+"\n", v...)
		return exitFailed
	}
	failUsage := func(format string, v ...any) int {
		say(errOut, "oauth-client: "+format+"\n%s\n", append(v, oauthClientUsage)...)
		return exitFailed
	}
	if len(args) == 0 {
		say(out, "%s\n", oauthClientUsage)
		return exitFailed
	}
	command := args[0]
	a, err := parseOAuthClientArgs(args[1:])
	if err != nil {
		return failUsage("%s", errorLine(err))
	}
	if a.help || command == "--help" || command == "-help" {
		say(out, "%s\n", oauthClientUsage)
		return exitOK
	}
	base := strings.TrimSpace(getenv(baseURLVar))
	switch command {
	case "add":
		if p := addProblem(a, base); p != "" {
			return failUsage("%s", p)
		}
	case "list":
	case "disable", "remove":
		if len(a.rest) == 0 {
			return failUsage("%s needs a client_id", command)
		}
	default:
		return failUsage("unknown command %q", command)
	}
	dbURL := strings.TrimSpace(getenv(databaseURLVar))
	if dbURL == "" {
		return fail("%s is not set (Postgres URL of the ctxflow_app role).", databaseURLVar)
	}
	pool, err := db.Open(ctx, db.Config{URL: dbURL})
	if err != nil {
		return fail("%s", strings.ReplaceAll(errorLine(err), dbURL, "<url>"))
	}
	defer pool.Close()
	svc := oauth.NewService(pool, oauth.Config{}, oauth.NewIdentity(base), "", nil, slog.New(slog.DiscardHandler))
	code, err := dispatchOAuthClient(ctx, svc, command, a, out, errOut)
	if err != nil {
		return fail("%s", strings.ReplaceAll(errorLine(err), dbURL, "<url>"))
	}
	return code
}

// dispatchOAuthClient runs one command against the client store.
func dispatchOAuthClient(ctx context.Context, svc *oauth.Service, command string, a oauthClientArgs, out, errOut io.Writer) (int, error) {
	switch command {
	case "add":
		return addOAuthClient(ctx, svc, a, out)
	case "list":
		return listOAuthClients(ctx, svc, out)
	default:
		return changeOAuthClient(ctx, svc, command, a.rest[0], out, errOut)
	}
}

func addOAuthClient(ctx context.Context, svc *oauth.Service, a oauthClientArgs, out io.Writer) (int, error) {
	id, secret, err := svc.AddAdminClient(ctx, oauth.AdminNewClient{Name: a.name, RedirectURIs: a.redirects, Confidential: a.confidential})
	if err != nil {
		return exitFailed, err
	}
	say(out, "client_id      %s\n", id)
	if secret != nil {
		say(out, "client_secret  %s\n", *secret)
		say(out, "Keep the secret now: it is stored hashed and cannot be shown again.\n")
	}
	return exitOK, nil
}

func listOAuthClients(ctx context.Context, svc *oauth.Service, out io.Writer) (int, error) {
	clients, err := svc.ListAdminClients(ctx)
	if err != nil {
		return exitFailed, err
	}
	for _, c := range clients {
		state := "active"
		if c.Disabled {
			state = "disabled"
		}
		say(out, "%s\t%s\t%s\t%s\n", c.ClientID, c.Origin, state, c.Name)
	}
	say(out, "%d client(s).\n", len(clients))
	return exitOK, nil
}

// changeOAuthClient disables or removes the client id.
func changeOAuthClient(ctx context.Context, svc *oauth.Service, command, id string, out, errOut io.Writer) (int, error) {
	change, done := svc.RemoveAdminClient, "removed"
	if command == "disable" {
		change, done = svc.DisableAdminClient, "disabled"
	}
	found, err := change(ctx, id)
	if err != nil {
		return exitFailed, err
	}
	if !found {
		say(errOut, "oauth-client: no client with id %s\n", id)
		return exitFailed, nil
	}
	say(out, "%s %s\n", done, id)
	return exitOK, nil
}
