package main

import (
	"context"
	"io"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
)

const bootstrapRolesUsage = `usage: ctxflow bootstrap-roles

  Creates the five database roles (ctxflow, ctxflow_app, ctxflow_key_resolver, ctxflow_chain_scanner, ctxflow_purger),
  sets their passwords and grants, and hands the database to ctxflow. One transaction, and safe to run again: the
  roles that exist are kept and set to the same values. The database must exist already. Run it before the first
  "ctxflow migrate".

  ` + migrate.AdminURLVar + `        admin connection: a superuser, or (PostgreSQL 16+) a role with CREATEROLE, BYPASSRLS and
                                CREATEDB. When it is not set the libpq variables (PGHOST, PGUSER, PGPASSWORD,
                                PGDATABASE, PGSSLMODE) name the connection, which keeps the password out of argv.
  ` + migrate.OwnerLoginVar + `   password of the role ctxflow (required)
  ` + migrate.AppLoginVar + `     password of the role ctxflow_app (required)
  ` + migrate.DatabaseNameVar + `                   the database (default ctxflow); the admin connection must point at it

  Percent-encode special characters of a password in every postgres:// URL.`

// runBootstrapRoles is the `ctxflow bootstrap-roles` command.
func runBootstrapRoles(ctx context.Context, args []string, getenv func(string) string, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		say(out, "%s\n", bootstrapRolesUsage)
		return exitOK
	}
	if len(args) > 0 {
		say(errOut, "bootstrap-roles: unexpected argument %q\n%s\n", args[0], bootstrapRolesUsage)
		return exitFailed
	}
	if err := migrate.BootstrapRoles(ctx, getenv, out); err != nil {
		say(errOut, "%s\n", strings.TrimSpace(err.Error()))
		return exitFailed
	}
	return exitOK
}
