package main

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/oauth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/migrate"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/projection"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/retention"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/versioncheck"
)

// The help of the commands that parse no options of their own.
const (
	serveHelp = `usage: ctxflow serve

  Starts the server: the API, the web app and the background jobs. It takes no options: it is configured with
  environment variables. These are required:

  ` + databaseURLVar + `            Postgres URL of the ctxflow_app role
  CTXFLOW_AUTH_SECRET             32 or more characters: signs the session cookie and seals stored secrets
  ` + baseURLVar + `                public URL of the server: https, or http for localhost
  ` + migrate.URLVar + `  URL of the owner role, direct connection. It is needed unless
                                  ` + projection.UpgradeModeVar + ` is schema-manual or manual, which leave the migrations
                                  to "ctxflow migrate"

  Every variable is listed in docs/configuration.md of the source repository.`

	openAPIHelp = `usage: ctxflow openapi [--public]

  Prints the OpenAPI document of every operation, or with --public the one that the server serves at
  /api/v1/openapi.json. It needs no variable, configuration or database.`

	migrateHelp = `usage: ctxflow migrate [up|status]

  up      apply the pending migrations (the default)
  status  list the migrations and whether they are applied; it changes nothing

  It needs ` + migrate.URLVar + `: the URL of the owner role ctxflow, over a direct connection (not
  a transaction-mode pooler).`

	sweepHelp = `usage: ctxflow sweep [job...|runs]

  Runs the named background jobs once, or all of them when none is named, for an external scheduler. A job that
  another process is running is skipped. The jobs:

  ` + projection.JobName + `   project the chains that are behind into span
  ` + purge.SweepJob + `    remove what was deleted and is past its grace period, end-user erasures included
  ` + retention.TextSweepJob + `     remove the text past its retention
  ` + retention.LedgerSweepJob + `   remove the ledger events, spans and text past the ledger retention
  ` + oauth.SweepJob + `     remove expired sign-in and OAuth data
  ` + versioncheck.JobName + `  look for a newer version (no such job when the check is off or the build has no version)
  ` + runsSweepName + `           work the due background executions

  It needs ` + databaseURLVar + ` (the ctxflow_app role). The evaluator runs advance only with
  CTXFLOW_AUTH_SECRET, the same value as the server.`
)
