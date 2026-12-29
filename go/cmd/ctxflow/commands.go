package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
)

// command is a command of the server or the operator.
type command struct {
	name string
	// subcommand is the word that must follow the name, empty when there is none.
	subcommand string
	// arguments and summary are its line in the help.
	arguments, summary string
	// ownHelp is set when the command prints its options with --help.
	ownHelp bool
	// help is what --help prints for a command that does not do it itself; nothing of the command runs then.
	help string
	// noArguments is set when the command takes none; the others check theirs.
	noArguments bool
	// logsToStderr is set when the standard output carries a document.
	logsToStderr bool
	// requestLimits is set when the request limits of the database apply; a command that runs once is not bound by them.
	requestLimits bool
	// run gets the arguments after the name and the subcommand. It returns the exit status, or an error that is still to be logged.
	run func(ctx context.Context, logger *slog.Logger, args []string) (int, error)
}

// serverCommands is the one list of the commands of the server and the operator: the help, the dispatch and the names
// the API commands cannot take come from it. Any other argument list is for the client of the API.
var serverCommands = []command{
	{
		name: "serve", summary: "start the server", help: serveHelp, requestLimits: true, noArguments: true,
		run: func(ctx context.Context, logger *slog.Logger, _ []string) (int, error) {
			return 0, serve(ctx, logger)
		},
	},
	{
		name: "openapi", arguments: "[--public]", summary: "print the OpenAPI document", logsToStderr: true, help: openAPIHelp,
		run: func(ctx context.Context, logger *slog.Logger, args []string) (int, error) {
			return 0, writeOpenAPI(ctx, logger, args, os.Stdout)
		},
	},
	{
		name: "migrate", arguments: "[up|status]", summary: "apply or show the migrations", help: migrateHelp,
		run: func(ctx context.Context, _ *slog.Logger, args []string) (int, error) {
			return 0, migrate.Run(ctx, args, os.Getenv, os.Stdout)
		},
	},
	{
		name: "sweep", arguments: "[job...|runs]", summary: "run the background jobs once", help: sweepHelp,
		run: func(ctx context.Context, logger *slog.Logger, args []string) (int, error) {
			return 0, sweep(ctx, logger, args)
		},
	},
	{
		name: "span", subcommand: "rebuild", arguments: "[options]", summary: "project the ledger into span again", ownHelp: true,
		run: operator(runSpanRebuild),
	},
	{
		name: "oauth-client", arguments: "add|list|disable|remove ...", summary: "manage the OAuth clients", ownHelp: true,
		run: operator(runOAuthClient),
	},
	{
		name: "setup", arguments: "[options]", ownHelp: true,
		summary: "first admin, organization, project, keys and sample data, no browser",
		run:     operator(runSetupCommand),
	},
	{
		name: "reset-password", arguments: "--email <email> [--json]", ownHelp: true,
		summary: "print a single-use password reset link for a user, no mail",
		run:     operator(runResetPassword),
	},
	{
		name: "bootstrap-roles", ownHelp: true,
		summary: "create the database roles (admin connection, run it once per database)",
		run:     operator(runBootstrapRoles),
	},
}

// title is the command as it is typed, without its arguments.
func (c command) title() string {
	return strings.TrimSpace(c.name + " " + c.subcommand)
}

// parse takes the arguments after the name and returns those for run, false when the command does not take them.
func (c command) parse(args []string) ([]string, bool) {
	if c.subcommand != "" {
		if len(args) == 0 || args[0] != c.subcommand {
			return nil, false
		}
		args = args[1:]
	}
	return args, !c.noArguments || len(args) == 0
}

// wantsHelp is true when the command is to print its help and nothing else.
func (c command) wantsHelp(args []string) bool {
	return c.help != "" && slices.ContainsFunc(args, func(a string) bool { return a == "--help" || a == "-h" })
}

// operator adapts a command that prints its own errors and returns its exit status.
func operator(run func(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int) func(context.Context, *slog.Logger, []string) (int, error) {
	return func(ctx context.Context, _ *slog.Logger, args []string) (int, error) {
		return run(ctx, args, os.Getenv, os.Stdout, os.Stderr), nil
	}
}

// findCommand returns the server command that args name.
func findCommand(args []string) (command, bool) {
	if len(args) > 0 {
		for _, c := range serverCommands {
			if c.name == args[0] {
				return c, true
			}
		}
	}
	return command{}, false
}

func commandNames() []string {
	names := make([]string, len(serverCommands))
	for i, c := range serverCommands {
		names[i] = c.name
	}
	return names
}

// usage is the help of the server commands.
func usage() string {
	var text strings.Builder
	line := func(command, summary string) { fmt.Fprintf(&text, "  %-42s  %s\n", command, summary) }
	text.WriteString("usage: ctxflow <command> [options]\n\n")
	var withHelp []string
	for _, c := range serverCommands {
		line(strings.TrimSpace(c.title()+" "+c.arguments), c.summary)
		if c.ownHelp || c.help != "" {
			withHelp = append(withHelp, c.title())
		}
	}
	line("help", "print this text and the API commands")
	line("version", "print the version of this binary (also --version)")
	fmt.Fprintf(&text, "\n  \"ctxflow <command> --help\" has the options of a command (%s).", strings.Join(withHelp, ", "))
	return text.String()
}
