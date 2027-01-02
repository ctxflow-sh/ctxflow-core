# Architecture of the Go core

This file covers how the Go code is laid out and which rules the linters enforce. The rules for contributors are in [AGENTS.md](../AGENTS.md).

## Structure

```
cmd/ctxflow/                 the binary (subcommands `serve`, `openapi`, `migrate`, `sweep`, `span rebuild`, `oauth-client`, `setup`,
                             `reset-password`, `bootstrap-roles`, `help`, `version`) and the API client
internal/cli/                the API client: commands built at start from the embedded public OpenAPI document
internal/<module>/           one package per domain module
    service.go               use case: business rules, unit of work
    repo.go                  all database I/O of the module
    rules.go                 pure functions (optional)
    http.go                  transport: reads the request, calls service or repo, writes the response
internal/platform/<x>/       cross-cutting code: config, db, httpserver, logging, api (the HTTP contract layer),
                             apierr (the error catalogue and the domain error)
tools/quality/               the ratchet, its own module (see Gates)
```

Dependencies go one way: `http -> service -> repo`. Rules are pure and any layer may call them. Reads may go `http -> repo`. A module never imports the internals of another module; it defines the small interface it needs (the consumer defines the interface). There is no `utils` package, no global state and no DI framework: `main` builds the objects and passes them down. The one exception is the process-wide settings of huma, set once in `api.installGlobals` (see the contract layer).

Conventions: errors are values (`errors.Is` / `errors.As`, wrapped with `%w`), `context.Context` is the first argument of every I/O call, and loggers are passed in (`log/slog`).

## Layers by file name

The layer of a file is its name. The `layers` analyzer enforces it (see [Enforced rules](#enforced-rules)).

| File                    | May import                                                                        | Must not import                                                 |
| ----------------------- | --------------------------------------------------------------------------------- | --------------------------------------------------------------- |
| `repo*.go`, sqlc output | `pgx`, `go-jet`, the database handle                                              | `net/http`, the contract, other modules' internals              |
| `service*.go`           | the repos and rules of its module, `context`, `slog`                              | `net/http`, the contract, `pgx`, `go-jet`                       |
| `rules*.go`             | the standard library, `internal/platform` helpers, pure packages of other modules | `platform/db`, `os`, `net`, I/O, repos and services: it is pure |
| `http*.go`              | `net/http`, the contract, services, repos                                         | `pgx`, `go-jet`, SQL                                            |

## Libraries

| Need                       | Library                                    |
| -------------------------- | ------------------------------------------ |
| Postgres driver and pool   | `jackc/pgx` v5                             |
| Static SQL                 | `sqlc` (`sqlc.yaml`, `make sqlc`)          |
| Dynamic SQL                | `go-jet` (`make jet`)                      |
| Migrations                 | `goose`                                    |
| OAuth authorization server | `zitadel/oidc` v3 (`op`) and `go-jose` v4  |
| MCP server                 | `modelcontextprotocol/go-sdk`              |
| OTLP types                 | `go.opentelemetry.io/proto/otlp`           |
| JSON Schema validation     | `santhosh-tekuri/jsonschema` v6            |
| Email                      | `wneessen/go-mail`                         |
| Configuration              | `caarlos0/env` v11                         |
| Logging                    | `log/slog` (JSON handler)                  |
| OAuth client               | `golang.org/x/oauth2`                      |
| HTTP contract              | `danielgtaylor/huma` v2 on `go-chi/chi` v5 |
| Command line of the client | `spf13/cobra`                              |
| Client of the ctxflow hub  | `oapi-codegen` (`make hub-gen`)            |

Only the libraries the code uses are in `go.mod`; the rest arrive with the work that needs them.

## The ctxflow hub (`internal/platform/hub`)

The generated client of the ctxflow hub, used for the model prices; `license` and `versioncheck` call the hub with their
own HTTP clients. The contract is the hub's OpenAPI document: `openapi.json` is a copy of it cut to
the operations the core calls and the schemas they use, and `hubapi/gen.go` (the types and the request of each operation)
is generated from that copy by [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen), pinned in `tools.mod`. The
only library it adds to the binary is `oapi-codegen/runtime`.

- **Update the contract.** `make hub-gen HUB_OPENAPI=<the hub's full document>` writes the reduced copy and the client;
  `make hub-gen` alone generates again from the committed copy. Never edit either file by hand. A new operation goes in
  `operations` of `tools/hubgen`.
- **Gate.** `make hub-check`, part of `make check`, fails when the copy is not in the form `hub-gen` writes or the client is stale.
- **Linted like any code.** The linters accept a generated-code header only in sqlc and jet output, so `hubgen` rewrites it,
  rewords four lines of the client template (`lintFixes`), leaves out the `ClientWithResponses` template
  (`oapi-codegen.yaml`) and formats the result. `type-names.yaml` names the inline schemas of the answer.
- **Transport.** No credential but the one written in `CTXFLOW_HUB_URL`, no redirect, 30 seconds per call, at most 5 MB (a longer answer is an error). The message of an
  error names the kind of failure (name lookup, connection, TLS, timeout, status), never the URL nor its host. A failure is a `*hub.Error` with the status and the `Retry-After` of the answer.
- **List prices** (`internal/modelprices`, `Catalog`). The one caller. Each process holds the list in memory behind an
  atomic pointer, indexed by model, and keeps a copy of the download in `TMPDIR`. The hub validates nothing for us:
  `ParsePriceList` takes a list as a whole or not at all. `go run ./tools/pricelist -out <file>` downloads and checks the
  list a release carries. The refresh is not a claimed job: see [Background work](#background-work-without-crons).

## The HTTP contract layer

`internal/platform/api` is the one place that declares, guards, validates, documents and answers an HTTP operation. The OpenAPI document (`openapi.json`) is produced from the operations it registers. A module's `http.go` calls `api.Register`:

```go
api.Register(a, api.Operation{
    ID: "getHealth", Method: http.MethodGet, Path: "/health", Tags: []string{"Health"}, Summary: "...",
    Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeInstance,
    MCP: &api.MCP{Expose: false}, Errors: []apierr.Code{apierr.Degraded},
}, guard.None(), handler) // handler: func(ctx, principal, *Input) (*Output, error)
```

- **Guard.** It is a required argument, so leaving it out does not compile, and the handler receives the principal the guard yields (`guard.Anonymous`, `guard.SessionUser`, `guard.SessionTenant`, `guard.Tenant`, `guard.Caller`), so a handler cannot ask for a principal its guard does not give. `internal/platform/api/guard` has unexported fields and these constructors: `None`, `Session`, `InstanceAdmin`, `OptionalTenant` (a session and, when it has one, the active organization), `Permission(perms)` and `PermissionCaller(perms)` (the same checks as `Permission`; the handler receives the `guard.Caller`, which also names the credential). The credential checks are the `guard.Authenticator` the server is built with: `internal/auth` implements it on the account tables (session cookie, service keys `ctxs_`, personal tokens `ctxp_`), and `auth.Middleware` adds the origin check for cookie mutations. `guard.DenyAll` refuses everything, for a server with no credentials. `Permission` applies the rules for keys: a key reaches only `audience: public` operations, a project-limited key only `scope: project` ones, and gets 404 for another project.
- **Order.** The guard runs before the input is parsed: 401 and 403 come before 400.
- **Metadata.** `Operation` has no defaults: audience, status, and for a public operation scope and `mcp`, are explicit (a wrong declaration panics at boot). They are written to the document as `x-audience`, `x-status`, `x-scope`, `x-guard`, `x-permission`, `x-errors`, `x-mcp-expose`, `x-mcp-description`, `x-large-read`, and `API.Operations()` returns them typed, for the MCP server.
- **Destructive operations and readable output.** `Destructive` (`x-destructive`) marks an operation that removes something or cannot be undone: the command line asks before it sends it, and the MCP tool has `destructiveHint` (a GET has `readOnlyHint`). A public `DELETE` without it panics at boot. `Text` (`x-cli-fields`, `x-cli-layout: blocks`) declares what the command line shows of each item of the list of the answer, as a table or as one block per item; a field that is not in the answer type panics at boot. Without it the command line picks the columns.
- **Descriptions.** In a public operation every path and query parameter and every top-level field of the JSON body has one, from the `doc` tag of its field (`Register` panics otherwise). `projectId` and `environmentId` take theirs from one table in `describe.go`. The public document, the help of the command line and the MCP tools show it, so it is one short sentence, true for that operation, that does not repeat what the schema says (default, bounds, allowed values).
- **Errors.** `internal/platform/apierr` is the catalogue of error codes (code, status, default message, typed data). Services and repos (the data layer included, which knows no HTTP) return `*apierr.Error`; the layer answers `{defined, code, status, message, data?}`. Only a code the operation declared (or its guard raises) is `defined: true`; any other is a logged 500. Everything huma raises on its own (validation as 400 `VALIDATION` with `data.issues`, malformed JSON, 413, 415), unknown routes, wrong methods and panics use the same envelope.
- **Input.** Huma validates the input against the schema of the operation; the layer changes only what the contract needs. Extra body fields are stripped, not rejected; a repeated JSON key takes the last value. A query parameter with an empty value is a value and is validated (`?limit=` is a 400); a scalar given twice is a 400; a boolean is `true`, `false`, `1` or `0`. A failed schema is a 400 `VALIDATION` with `data.issues`, one issue per failed rule, in huma's order and wording; a missing required property is reported at the property (`path` ends with its name), so a form can show it on its field. A body that is empty (when required) or not JSON is a 400 `BAD_REQUEST` with huma's message, and an oversized one a 413. A project-scoped operation may not take `projectId` in the body (`Register` panics): the key rule reads the path and the query.
- **Output check.** `go build -tags testbuild` validates what each handler returns against its response schema and answers a logged 500 on a mismatch; `LargeRead` operations are checked too. A normal build checks nothing. A handler returns non-nil slices (`[]`, not `null`).
- **OpenAPI 3.1.** Built from the same declarations: `API.Spec(view)` returns the `internal` view (every operation) or the `public` one (audience public and status done), and `GET /api/v1/openapi.json` serves the public view. Only the public view declares how to authenticate: the `bearer` security scheme, required by every operation but those with no guard (the web app uses a cookie, so the internal view declares nothing). Schema names are the Go type names, prefixed with the package for types of a domain module. Errors are components (`<Code>Error`, `UndefinedError`).
- **Safety nets.** `Register` records every route in a private registry. `API.Handler()` walks every route of the router (`chi.Walk`) and refuses to build when one is not in the registry: a hidden operation, a HEAD or OPTIONS route, a route added straight on chi, a second huma API. A route that is not a contract operation (a stream, a protocol of its own) goes through `api.Raw`, which also needs a guard.
- **Registration rule.** `huma.Register`, `huma.Get`/`Post`/`Put`/`Patch`/`Delete`, `humachi.New` and any route registration on a chi router (`Get`, `Post`, `Method`, `Handle`, `Mount`, `Route`, ...) are allowed only in `internal/platform/api`. The boot check catches a violation at start.
- **Globals.** huma has process-wide settings (`huma.NewError`, `huma.DefaultArrayNullable`). They are set once, in `api.installGlobals`, and nowhere else.

`HEAD` on a `GET` route is answered like the `GET` without a body (guard included); `OPTIONS` is a 405.

Known limits: numbers in a query follow Go's parsing (`1e3` is not an integer); form-urlencoded and multipart bodies are a 415 (no contract route takes them); when a query parameter is empty or repeated, only those issues are reported, not the ones huma finds in the same request.

## Credential checks (`internal/auth`)

Requests are checked against the account tables and their stored formats. Points to know:

- A bearer `ctxs_` or `ctxp_` is a key and wins over a cookie. A JWT-shaped bearer is an OAuth access token (OAuth is on unless `CTXFLOW_OAUTH=off`, read in `internal/oauth/rules.go`). It is issued for one protected resource (RFC 8707): the MCP endpoint (`<base>/api/v1/mcp`, scope `mcp`) or the API (`<base>/api/v1`, scope `api`), and it is refused on the other one. On the API it acts as the user, with the current role in the organization of the consent, on the operations a personal token reaches; a refused token is a 401 with `error="invalid_token"` in the challenge. Every 401 that the guard of a contract operation or of the export answers has `WWW-Authenticate: Bearer`, written by the contract layer (`api.Config.Challenge`); with OAuth on it names `resource_metadata="<base>/.well-known/oauth-protected-resource/api/v1"`, and `error="invalid_token"` only when an access token was sent and refused. An operation that takes only a session reads the bearer only when there is no valid session cookie: a usable key or access token is then a 403 `FORBIDDEN`, anything else a 401. The scope `api` and the API resource belong to the built-in client `ctxflow-cli` (`oauth.Service.Prepare`) alone, and a request for that scope always shows the consent page. No grant outlives its consent: the code exchange and the refresh lock the consent row (`FOR SHARE`) in the transaction that stores the refresh token, and refuse with `invalid_grant` when it is gone or does not cover the scope of the resource. The locks follow the order of whoever deletes grants (the user, organization and client rows the token refers to, then the consent, then refresh tokens), so neither deadlocks the other. Codes and access tokens name their consent, so a later approval does not revive them. API requests are limited per user and client with the same sliding window as a key, in memory per process (`internal/platform/ratewindow`): 429 with `Retry-After`. MCP requests with a token are not limited. Any other bearer value (for example an ingest key) is ignored and the cookie path applies.
- A key is read in short read-only transactions; one UPDATE counts the rate window and records the use of the key (`last_request`, `updated_at`). A request refused by the rate limit does not record a use A database failure on any path is a 500.
- When a session is renewed on read, the server writes the session cookie again (`Set-Cookie`, same attributes as at sign-in, `Max-Age` 7 days): see `setSessionCookie` in `internal/auth/http.go`.
- `auth.Middleware` carries the origin check for cookie mutations and lets the Authenticator set `Retry-After` and `Set-Cookie`; without it those headers are not sent.

## The web app (`internal/spa`)

`ctxflow serve` serves the Vue app (`app/`).

- **Assets reach the binary** with `go:embed` of `internal/spa/web/`, or from a directory with `CTXFLOW_SPA_DIR` (it wins over the embedded copy; it must exist). The tree is the Vite output (`dist/app`) plus `public/`. `make spa` builds nothing: after `pnpm exec vite build` in the repository root it copies `dist/app` and `public/` into `internal/spa/web/` (git-ignored except `.gitkeep`), and the next `go build` embeds them. Without that step the binary builds (CI, `make check`) with an empty app: every page is a 404.
- **Routing.** `api.Config.Fallback` answers what no route matched and is not under `/api` or `/v1` (those keep the JSON error envelope). It serves, in order: a static file (`/assets/*` with `public, max-age=31536000, immutable`, any other file of the tree with `public, max-age=3600, immutable`, a content-hash `ETag`, 304 and ranges); a missing `/assets/*` file is a 404; then `index.html` for a GET or HEAD that accepts HTML (`text/html`, a wildcard or no `Accept`) with `Cache-Control: no-cache` and `Vary: Accept`, so a deep link such as `/oauth/consent` loads the app. Anything else is a 404 with the JSON error envelope. The OAuth metadata paths (`/.well-known/oauth-authorization-server`, `/.well-known/oauth-protected-resource` and below) are always a 404 when no route answers, never the app shell.
- **Before routing** (`Handler.Wrap`): GET and HEAD of `/docs/**` redirect (301) to the docs site, and `/projects/:p/environments/:e/{actions,catalog,signals}` to `{tools,documents,data-received}` keeping the rest of the path and the query.
- **Already covered elsewhere:** security headers on every response (`httpserver.SecurityHeaders`, wraps the whole server, static files included); `Cache-Control: private, no-store` under `/api` (`api.noStore`); the CSRF check of mutating `/api` routes (`auth.Middleware`); the client address (`CTXFLOW_TRUSTED_IP_HEADER`, `internal/auth`); the database role, the schema version and the license from the environment are checked once at start (`AssertAppRole`, `migrate.Verify`, `InstallEnvCert`).
- **Trace id URLs.** `/projects/:p/environments/:e/turns/<32 hex>[/rest]` (GET, HEAD) redirects with 302 to the same URL with the ref of the earliest turn of the trace, keeping the rest and the query (`trace.TurnResolver`, `Handler.WithTurns`). The trace is read with the caller's session cookie only (`environment:read`; a bearer key is ignored) in the environment of the URL, labelled by the shared labeller. No usable session (none, forbidden, no active organization) leaves the request alone and the app loads; a trace with no turn there, an environment of another project or tenant, or a malformed percent escape is a 404 (`Turn not found`, `Environment not found`, `Not found`). A request with a malformed percent escape in the path never reaches the handler: Go's server answers 400.
- **Static files** carry the security headers; the files of `public/` get a one hour `max-age` and the hashed build assets one year; the 404 body of a missing `/assets/*` file is the plain one.

## Background work without crons

There is no cron, no ticker and no process that polls a queue. Physical clean-up (the purge sweep of what was soft-deleted, the retention
sweeps) runs as named jobs of the process (`internal/platform/jobs`), started by activity (`internal/jobclaim`).
Correctness never depends on a job: what a job does late, or not at all, only delays the removal of data that is
already hidden from every read.

- **The list prices are refreshed per replica**, so the claim below (one replica runs a job) does not fit: each process
  has its own copy. The activity that kicks the jobs also calls `Catalog.Activity`: one comparison with the date the
  next refresh is due, then at most one refresh at a time in the background group, under the context of the process,
  so a stop aborts it. `CTXFLOW_JOBS` does not apply to it; `CTXFLOW_PRICE_LIST_REFRESH_DAYS=0` turns it off.
- A job is a name, an interval and a function (`Run`, or `Report` when it returns the counts of the run, which the test
  build route answers with). A module registers its jobs on the runner when it is built:

  | Job                   | Module          | Interval  | Does                                                                                                                                              |
  | --------------------- | --------------- | --------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
  | `purge:sweep`         | `purge`         | 1 hour    | First erases the end-user data past its grace period (`erasure`), then deletes for good the environments, projects and organizations past theirs. |
  | `text:sweep`          | `retention`     | 1 hour    | Expires the text past its project's retention (the row stays, `value` null) and deletes unused contents.                                          |
  | `ledger:sweep`        | `retention`     | 1 hour    | Deletes `span_text`, its unused contents, `span` and ledger rows below each environment's retention cut.                                          |
  | `auth:sweep`          | `oauth`         | 1 hour    | Deletes expired OAuth tokens, assertions, verification rows and idle clients.                                                                     |
  | `version:check`       | `versioncheck`  | 1 hour    | Asks the ctxflow hub about the running version, at most once a day. Not registered when the check is off.                                         |
  | `span:rebuild`        | `projection`    | on demand | The background rebuild of the span projection (see its package). Not claimed by activity, no `job_run` row.                                       |
  | `notifications.purge` | `notifications` | 24 hours  | Deletes expired and surplus notifications. A periodic kind of `runs` (below), not a job of this runner.                                           |
  | `alerts.evaluate`     | `alerts`        | 1 minute  | Evaluates the due alert rules. A periodic kind of `runs` (below).                                                                                 |
  | `alerts.deliver`      | `alerts`        | 1 minute  | Sends the due alert messages to their channels. A periodic kind of `runs` (below).                                                                |
  | `alerts.purge`        | `alerts`        | 24 hours  | Deletes closed alert episodes and finished deliveries older than 90 days. A periodic kind of `runs`.                                              |

  The erasure runs inside `purge:sweep` (first, in the same locked run) and the report is `{erasures, ...purge}`.

- **Activity starts the jobs.** The table `job_run` (`name`, `started_at`) has one row per job, seeded far in the past,
  so the first activity runs each of them (five rows: the four sweeps and `version:check`, whose row stays unused when the check is off or the build has no version; the on-demand `span:rebuild` has none). It is global (no tenant, no row-level security), and `ctxflow_app` may only
  read and update it. The trigger rule: `Trigger.Kick` is called when (1) a request carries a session cookie that opens
  (any `/api` route, `/api/v1/auth/session` included, but not a request without a valid cookie), (2) a key, personal
  token or OAuth bearer resolves on a contract route, and (3) an OTLP ingest request's key resolves. Static files, the
  app shell and health never reach it. A Kick during a claim in flight is dropped (an atomic flag, no time throttle), so
  one busy client opens at most one claim transaction at a time. Off the response path, one statement sets `started_at = now()` for
  each registered job whose `started_at` is older than its interval and returns the names it claimed; only those run,
  in this process, tracked by the background group so that shutdown waits for them (a claim does not wait for a run in
  progress: the job's own lock decides). Two requests, or two replicas, that race for a job cannot both claim it. A
  request that does not reach the database (static files, the web app shell, health) never claims. A failed claim or run
  is logged, not returned; the job is claimed again after its interval. At start the process warns about a claimed job
  that has no `job_run` row (it would never run).
- **The span rebuild is not claimed.** Ingest projects inline and advances the cursor, so a chain falls behind only when
  the projection version changes (a deploy) or a cursor update loses a race while an old and a new version overlap. The job
  is `OnDemand`: it runs once in the background at start (`Trigger.RunAtStart`, so the work does not wait for the first
  request), when the instance rebuild status finds chains pending (the `Kicker`: it catches what an older instance
  appended after the start run), by `ctxflow span rebuild` and by `ctxflow sweep span:rebuild`. It is not registered when
  `CTXFLOW_UPGRADE_MODE` is `manual`, and `CTXFLOW_JOBS=off` skips the run at start (the status kick still works).
- Every run takes the transaction-level advisory lock `pg_try_advisory_xact_lock(hashtextextended('ctxflow:job:<name>', 0))`
  in a transaction on a dedicated connection that is opened for the run, outside the app pool (a lock held on a pool
  connection could starve the job's own work of connections). That transaction stays open and idle for the whole run,
  while the job works on pool connections, and ends (rollback, then the connection closes) after it. It is not a session-level lock because that is unsafe behind a transaction-mode pooler (PgBouncer):
  the lock could stay on a server connection that the pooler hands to another client, and the unlock could hit another
  backend. A transaction is pinned to one server connection, so this lock is safe there. The claim sets when a job
  starts; the lock keeps a claimed run, a "Delete now" kick, `ctxflow sweep` and the test-build route from running one
  job at once; a run that finds the lock taken skips (it logs `job skipped`). If the process dies, the transaction ends
  and the lock goes; the sweep steps are idempotent, so the next run goes on. The idle transaction has
  `SET LOCAL idle_in_transaction_session_timeout = 30min`, so the server does not kill it mid-run but still ends a hung one.
- Inside one process each job also has a mutex: the claimed run, the "Delete now" kick and the test-build route all go
  through `Runner.Run`, so they never overlap; a caller waits for the run in progress and runs again, so the work it did
  just before is seen.
- `ctxflow sweep [job...]` runs the named jobs (all by default) once, with the same lock, and exits non-zero when one
  fails (2 for an unknown name). A job another process is running is skipped, which is not a failure. It does not touch
  `job_run`. Use it from an external scheduler (a Kubernetes CronJob) with `CTXFLOW_JOBS=off` on the servers.
- `CTXFLOW_JOBS=off` stops `serve` from claiming jobs on activity and from the run at start; any other value than `on` or `off` is refused.

### Executions with state: `internal/platform/runs`

Work that must show its progress, survive a restart and keep a history (the verification of a ledger chain, and later the
sweeps above) is a **kind** of the `runs` library; the package documentation has the API (`Kind`, `Register`, `Start`,
`Get`, `List`). The rules the code relies on:

- **State lives in `job_execution`**, one row per execution: scope (instance, or tenant, project and environment), status
  (`queued`, `running`, `succeeded`, `failed`), the typed `input`, `cursor` and `result`, the phase (`phase`,
  `phase_index`, `phase_count`) with `done` and `total` inside it, an optional `note`, `attempts`, `error` and the times.
  "Paused" is not stored: it is a running execution whose `heartbeat_at` is older than a threshold, derived when it is
  read. The table has row-level security by tenant (forced); an instance execution has no tenant and no tenant sees it.
  `ctxflow_job_execution_scope(id)` (a definer function of the purger role) gives the tenant of an execution from its id,
  because the queue row carries only that id. The app role cannot delete from the table: the clean-up and the purge do
  it through functions of the purger role. Reads narrow with the scope index (`=` on the three ids, `IS NULL` for the
  instance) and the unique active index (one probe), never with `IS NOT DISTINCT FROM`, which cannot use an index.
- **The executor is gue v6** (table `gue_jobs`, owned by the migration, queue `runs`). A step is one transaction: the
  queue row is locked, the execution row is locked, the transaction gets a `statement_timeout` (the kind's
  `StepTimeout`, else `Config.StepTimeout`, one minute; `db.WithStatementTimeout`), the kind's `Step` runs in a savepoint with
  the tenant of the execution set, the cursor, progress and heartbeat are written, and the next step is queued, or the execution is closed.
  All in the same transaction, so a process that dies loses nothing and repeats nothing. `platform/db` makes that possible:
  `Pool.SQL` is a `database/sql` view of the pool for gue, and `Capture` gives the tenant handles on the transaction gue
  began (`db/queue.go`).
- **A step that waits on an external service** declares `External` (prepare, work, save) in place of `Step`, so that no
  transaction or connection is held while it waits: gue's own transaction would otherwise stay idle for the whole call.
  `prepare` commits with a _claim_: the current queue row is replaced by one due at the step timeout plus ten seconds,
  and `heartbeat_at` identifies the claim. `work` runs after that commit and renews `heartbeat_at` while it runs. `save`
  is one transaction that deletes the claim row, locks the execution and writes only when both are still the claim's
  (`heartbeat_at` as this process wrote it, a commit that reported an error included); otherwise it rolls back. A process
  that stops in between leaves the row, and the step runs again from the same cursor (an orderly shutdown makes it due at
  once). While a claim row is pending, a process that looked at the queue keeps a timer for its expiry, so the step needs
  no activity to come back. The claim row counts one failure outside the step, so work that never reaches its save
  stops after eight tries. What `prepare` wrote stays committed, and external calls may be repeated. One worker takes the
  steps of every kind, so a step stays short, external work included.
- **Work runs on demand, never in the background by itself.** `Start` queues and kicks; `Runner.Boot` (server start)
  queues the first execution of each periodic kind and works the queue once; `Runner.Activity` is called with
  `trigger.Kick` on request activity and makes no query: it looks at an in-memory "a step may be due at T" mark that
  the last pass of the queue left, and works the queue when it is due or when the last look is older than five minutes
  (so a step that another process left when it stopped is found while requests arrive). While there is activity that
  costs at most two indexed queries every five minutes (the work of the queue and the look at what is due); an idle
  server makes none.
  `ctxflow sweep` (all jobs, or the name `runs`) queues the periodic kinds that have none and works what is due, with
  `CTXFLOW_JOBS=off` too. A retry or a periodic
  kind waits for the next activity after its time. `CTXFLOW_JOBS=off` turns `Boot`, `Kick` and `Activity` off; `Start`
  still queues.
- **Retries** follow the kind's `Retry` (attempts and backoff); after the last one the execution is `failed` with its
  `error` and `attempts`. A failure outside the step (the database was not reachable, the commit failed) goes to the
  queue's own backoff (5 s doubling to 5 minutes); after eight such tries the execution is closed as `failed` too. Only
  those failures count against the eight: a retry of the kind, or a wait for a kind this process does not know (a
  rolling deploy), queues a new row. A retry waits for activity after its time, and an execution waiting for its retry
  is not reported as paused until the backoff and the pause threshold have both passed. If Neon suspends the database
  while a connection is half open (not verified against Neon yet; the first real use will exercise it), the step ends
  at its context deadline (the statement timeout plus ten seconds) and the client drops the connection; the step
  transaction is short, so Postgres releases its locks when it sees the connection gone, and the queue row is taken
  again. Two active executions of one kind and scope cannot exist (a unique index): `Start` returns the active one.
- **History.** The periodic kind `runs.history` deletes the finished executions older than `CTXFLOW_JOBS_HISTORY_DAYS`
  (default 90), 1000 per step, never an active one and never the latest finished one (succeeded or failed) of each
  kind and scope. It reads the oldest finished rows by their own index. The purge of an environment, a project
  or an organization deletes its executions (`ctxflow_purge_step`).
- **Notifications retention.** The periodic kind `notifications.purge` of `internal/notifications` calls
  `ctxflow_notification_purge` (a definer function of the purger role, the only way the rows are deleted on their own),
  1000 rows per step: first every expired event, then, of the live ones, the oldest above the count of their scope (500
  per organization, 200 for the instance, 100 personal ones per user), then the receipts of conditions not changed for
  180 days. The receipts of a deleted event go with it. There is no counter: a step skips through the index from one
  organization or user to the next, reads and orders the events of each on its own, and ranks against each other only
  those past the count. Its cost grows with the events kept, not only with those to delete. An expired event is hidden from every read
  before any purge. The events of an organization, a project, an environment or a user are also deleted with it, by
  their foreign keys. `runs.history` and this kind share `runs.RegisterCleanup` (a daily clean-up in batches).
- **Chain verification (`ledger.verify`, kind of `internal/ledger`).** An environment kind with three phases: `floor` (the
  first step reads the retention floor and the head: the walk ends at that head), `chain` (each step checks 50,000 events
  from the cursor with the rules of the synchronous check, `VerifyState`, reading the range `(cursor, head]` by the
  `seq` index) and `head` (the last step checks that the end of the walk is the head of the start). The cursor holds
  the next `seq`, the hash before it, the floor in force and the counts; the progress is `done`/`total` events inside
  `chain` and the note is the last event checked. A step rebuilds the set of resources and scopes seen from
  `(floor, cursor]` (the partial content index, a few rows), so a step can run in any process, after a restart too. When
  the retention raises the floor above the cursor the walk goes on from the new floor (its first event must link to the
  floor's stored hash) and the result says `floorRaised`. A chain failure ends the execution as `succeeded` with
  `result.ok: false`; `failed` is for a verification that could not finish. Starting one takes a unit of
  `verify.per_day` (an active one is returned instead, with no unit).
- **Alerts (`internal/alerts`).** An `alert_rule` watches one metric of one environment over a window. The catalogue of
  metrics is code (`rules_metrics.go`): a new metric is an entry, a new family an entry and its reader
  (`service_read.go`, over the `analytics` reads, so a rule sees what the views show). `alerts.evaluate` is an instance
  kind with an external step: `prepare` reads the due rules of every organization (`ctxflow_alert_due_rules`, ids only,
  at most 200), `work` reads **once per group** (environment, family, window; the window ends at the start of the current
  minute) and writes each rule in a transaction of its own (`FOR UPDATE SKIP LOCKED`, still due and not edited):
  outcome, `alert_episode`, and the `alert.fired` notice. An episode resolves after two clean evaluations in a row; no
  data neither fires nor resolves. The evaluator has its own pool of 2 connections, 5 s for the whole reading of a group
  (a deadline, and the statement timeout)
  and starts no read after 40 s: what was not read is `slow` and due again. A rule of a window up to 1 h is evaluated
  every minute, 6 h every 5 and 24 h every 30. The limit `alert_rules.max` counts the rules of the organization
  (`ctxflow_alert_rule_count`). The preview can also return the value over time (`service_series.go`): each family has
  one series read, its window read grouped by the bucket of the time received, never one window read per bucket.
- **Alert channels.** A rule sends to up to 5 channels of its project (`alert_channel`: email, Slack, webhook). The URL
  and the signing secret are sealed with `secretbox`. The evaluation writes one pending `alert_delivery` per channel in
  the transaction of the rule, with the message as it was then; nothing is sent inside it. `alerts.deliver` is an
  instance kind with an external step: `prepare` reads the due deliveries of every organization
  (`ctxflow_alert_due_deliveries`, ids only, at most 100); `work` takes each one with a short lease, sends it with no
  transaction open (5 at a time, no new send after 40 s) and records the outcome. It needs `CTXFLOW_AUTH_SECRET`, so it
  has its own queue. Outbound calls go through `platform/egress` (the address is checked after the name is resolved).
  A delivery is retried after 1 min, 5 min, 30 min, 2 h and 6 h on a network error, a 429 or a 5xx; another answer is
  final. A due delivery of a deleted organization, project or environment is closed as `failed` without being sent, also
  when the deletion is undone later in its grace period: a late alert has little value, and the read of the due
  deliveries stays bounded. A webhook is signed as [Standard Webhooks](https://www.standardwebhooks.com). Receivers order by
  `alert.episodeId` and `occurredAt`. A channel never gets an older event of an episode after a newer one: when an
  episode ends (it resolves, or its rule is disabled or its condition edited) the unsent `firing` and `repeat`
  deliveries close as `failed` with reason `superseded` (the API reads them as `superseded`), and the sender closes in the
  same way one of an ended episode or with a newer delivery. A disable or an edit also queues a `resolved` to the
  channels that were told of the breach, unless the rule is silenced. The sender does not send a delivery while an older
  one of the same episode and channel is being sent (reason `sending`).
- **Test build.** `POST /api/_test/runs/{kind}` works an execution to its end in the request and answers with its final
  state. The execution keeps a queue row (due in five minutes), so one that does not end is resumed by the queue; an
  execution already active for the kind (the periodic one queued at start) is the one that runs.

## Retention and erasure: hidden at read time

Nothing a user can read depends on a job. What is expired is hidden by the read itself; the jobs above only do the
physical clean-up later.

- **Ledger retention (the floor).** An environment with `ledger_retention_days` N has a floor: the start of the UTC day
  N days back, the same boundary the ledger sweep cuts at. `db.WithEnvironment` computes it in the lookup it already
  does and gives it in `db.Environment.Floor` (nil: no retention). A reader of `span`, `span_text`, `evidence_event` or
  any table with `received_at` of one environment must show only rows received at or after the floor:
  - **sqlc:** `AND received_at >= @floor`, with `env.ReceivedFrom()` as the argument (the epoch when there is no floor, so
    the query has one shape and still narrows on the received index).
  - **jet:** `table.ReceivedAt.GT_EQ(postgres.TimestampzT(env.ReceivedFrom()))`.
  - **A window `from`:** `env.RaiseToFloor(from)`, so the window starts no earlier than the floor. The floor goes on the rows of `span` itself, never on a child (`span_document`, `span_chunk`: they
    follow their span through `span_id`).
  - **No environment lookup** (a read of a whole project, as the catalog): read the floor of each live environment
    (`ledger_retention_days` of `environment`, the same `date_trunc('day', now() at time zone 'UTC' - make_interval(...))`)
    and put one range per environment.
  - Already applied: the signals of the environment status (`ReadSignals` in `internal/environments`).
- **Text retention.** `span_text` text is live when it has its value (inline, or a `span_text_content` row for every hash of `content_hashes`) and
  `received_at >= now() - make_interval(days => project.text_retention_days)`. A reader shows a row past it as expired (the state the sweep leaves: `value` null and
  `expired_at` set) even before `text:sweep` runs: take the retention from the same `project` row the reader already
  reads. The export of text hides it the same way (`TextAfter` marks the row `expiring`; the line shows no value and `expired_at` as of the read).
- **Erasure.** A request deletes the `span` rows of the traces in its own transaction and the projection skips the
  traces of a pending erasure (`projection.Service.Reproject` does too), so the data is hidden by the data layer; no
  predicate is needed. `end_user_erasure_trace` lists what a pending request hides; a cancel projects those traces
  again.
- **Deleted environments, projects and organizations** are hidden by the row policies (RLS hides the `environment` row,
  not the rows under it: a read that spans a whole project joins `environment` with `deleted_at IS NULL`).

## Lock order

Saving on an annotation queue locks the items first and then writes the scores of their traces. Everything that changes
or deletes them in one transaction locks in that order: **annotation queues (by id), then queue items (by id when more
than one is locked), then scores, then the turns of the evaluator runs** (a judge step writes its scores before it
stores its turns).

- A deletion that reaches several queues (ledger retention, erasure, purge) locks the queues first (`FOR KEY SHARE`, or
  `FOR UPDATE` in a purge), then deletes the items, then the scores, in separate statements: two data-modifying
  statements in one `WITH` have no defined order.
- A change of several items of a queue (a whole conversation) locks the queue `FOR UPDATE`, then its items by id. It
  waits for a deletion, a deletion waits for it, and two people never reserve the same turn.
- A change of one item locks only that item: it takes nothing that comes before it in the order.
- The requests, cancellations and closings of the end-user erasures of one project take an advisory lock of the project
  before any row lock, so they go one after the other. It blocks neither the ingest nor the writers of scores.
- The text contents (`span_text_content`) are locked in hash order by whoever deletes or touches them. A delete of the
  contents that deleted rows leave unused locks them before it looks for other rows. That look runs in a `SECURITY DEFINER`
  function (`ctxflow_release_contents`, `ctxflow_trim_release_contents` for the ledger trim): under RLS the array operator is
  not leakproof, so the app role cannot use the GIN index of `content_hashes`.

## Account flows (`internal/auth`, `/api/v1/auth/*` and `/api/auth/*`)

The routes the app calls are operations of the API contract under `/api/v1/auth/` (`getSession` on `session`, `sign-in/email`, `sign-up`, `sign-out`, `change-password`, `sign-in/magic-link`, `delete-user`, `sign-in/social`, `request-password-reset`, `reset-password`, `send-verification-email`, and the `organization/*` operations of the organizations module); they are declared with `api.RegisterWire`, which documents the request and the answer in `openapi.json` while the handler writes the cookies and redirects itself. The routes a browser or a provider follows stay under `/api/auth/`: `magic-link/verify`, `delete-user/callback`, `verify-email`, `callback/{provider}` and `error`, and the OAuth server. These routes answer failures with the error envelope of the API (`{ defined: false, code, status, message, data? }`, written by `api.WriteError`): the code of the rule, or the code of the status when the rule has none; each operation lists the statuses it answers (`Operation.Statuses`) as the undefined error of the document. The routes that stay under `/api/auth/` keep their own shapes. The session cookies are `ctxflow.session_token` and `ctxflow.dont_remember` (with `__Secure-` over https). The account entry points of the contract are `getAuthProviders`, `createFirstAdmin`, `joinWithInvitation`, `signUp` (only with `CTXFLOW_SIGNUP=open`, mail and password sign-in) and `getPasswordStatus`. Every other account route is not served: the sign-up routes (`/sign-up/email`, `/verify-password`) stay closed (404), and the raw `/api/auth/` paths of the reset and verification operations too.

**Single sign-on.** `sign-in/sso` takes a work email; the organization is the one whose verified domain is the domain of the email or a parent of it. The browser comes back to `/api/auth/sso/callback`, one address for every organization. The authorization code flow uses PKCE, a single-use state that lives 10 minutes (a `verification` row and a signed cookie) and a nonce; `platform/oidcrp` checks the `id_token` against the keys of the provider. The discovery document and the keys of each issuer are kept 5 minutes per process; an unknown `kid` reads the keys once more. The limit: a key that the provider withdraws is still accepted for up to 5 minutes. The identity is an `account` row with provider id `sso:<organization id>` and account id `<issuer>#<sub>`. Nobody is signed in, linked or created with an email the organization does not own. A new person gets an account, also with `CTXFLOW_SIGNUP=closed`, and a membership with the role of the connection; the session starts in that organization.

**Sign-in and sign-up are separate.** `sign-in/magic-link` and `sign-in/social` take an `intent` (`signin` by default, or `signup`). A sign-in never creates an account: for a magic link of an email with no account the server stores no token and mails a notice that links to `/register?email=`; a provider whose email has no account is sent back with `error=no_account&email=`. A link asked for with `signup` creates the account when `CTXFLOW_SIGNUP` allows it (open, invited, instance admin, first user). The mail of a magic link is sent after the answer (a failed send is logged). While the instance has no user, `sign-up` answers 404 and a `signup` link or provider creates nothing when password sign-in is on: the first account is made at `/setup`. `sign-up` (`Accounts.Register`) creates an unverified user with a password and mails the confirmation link, in the background; it answers the same 200 for an email that has an account (and mails that account a notice), and signs nobody in. `getAuthProviders` tells the app `signupOpen` and `passwordSignup`.

**Password reset and email verification.** Both keep their single-use token in the `verification` table, stored as a hash (`reset-password:<hash>`, `verify-email:<hash>`), and send mail through the `Mailer`. `Accounts.issuePasswordReset(userID, channel)` stores a 30 minute reset token and returns the link `<base>/reset-password?token=`; the email flow (`request-password-reset`, same 200 for any address, mail only for a user with a password) uses it and mails the link in the background group after the answer (the response time does not reveal which emails have an account), and the other channels go through `IssueOperatorReset(email)` (CLI) and `CreateResetLink(userID)` (admin link), which call it with the `operator` channel. The admin link is the contract operation `createPasswordResetLink` (`POST /api/v1/users/{userId}/password-reset-link`, `guard.InstanceAdmin()`, channel `operator`): it answers `{ url, expiresAt }`; 404 when password sign-in is off or the user does not exist, 409 `CREDENTIAL_ACCOUNT_NOT_FOUND` for a user with no password. It ends no session and does not invalidate earlier links. Only a link issued through the `email` channel marks the email verified. `reset-password` consumes the token, sets the password, ends every session of the user and starts a new one. With a mail transport, `join` creates the user unverified and mails a 24 hour confirmation link (`GET /api/auth/verify-email`); `send-verification-email` sends a new one. The link only confirms: it does not sign in, and it redirects to `/?emailVerified=1&email=<email of the account>` (an invalid token: `/login?error=INVALID_TOKEN`); the app shows the confirmation (a bar with a session, a block on `/login` with the email filled in without one).

- **Edge.** `auth.Middleware` rate-limits `/api/auth/*` and `/api/v1/auth/*` in memory (per process: with N replicas the limits are N times higher, and a restart resets them) per client address and path with these rules (3 requests per 10 s for sign-in, sign-up and password change, 3 per minute for the reset and verification mails, 5 per minute for the magic link, 100 per 10 s otherwise, except `session`, which has no limit; 429 with `Retry-After` and `X-Retry-After`), and requires a trusted `Origin` or `Referer` on a mutating request that has a cookie.
- **Mail.** `internal/platform/mail`: SMTP (go-mail) or the `log` transport, which writes `mail: to <address>: <subject>` and the text to the server log (the integration tests read the link there).
- **Social sign-in.** `golang.org/x/oauth2` with PKCE (S256), for Google and GitHub. The state is a `verification` row plus a signed cookie; the provider must vouch for the email.
- **Limits.** The rate-limit store is per process (N replicas allow N times the requests). `delete-user` answers 501 while no deleter is wired, and mails nothing. The `password` field of `delete-user` and `sign-in/social` with an ID token are not supported. The delete-by-link needs the purge module (it marks the organizations the user is alone in); the server wires it. Without a deleter `delete-user/callback` answers 501 and keeps the token.

## MCP endpoint (`internal/mcp`, `/api/v1/mcp`)

Stateless Streamable HTTP (go-sdk), POST only (GET and DELETE are 405), mounted with `api.Raw` and `guard.Bearer()`: the credential is read from `Authorization: Bearer` alone, never from the cookie. Tools are derived at runtime from the public operations that declare `mcp.expose` (`API.Tools()`): the input schema is flat (path, query and body fields in one object). A tool call runs the operation in process through the router (`API.Invoke`) with the Authorization header of the request and no cookie, so the guard and the input validation of the operation apply on every call. A result is the response body as text; a defined error is `{code, message, data?}` as a tool error, any other error is `INTERNAL`.

`Authenticator.Caller` resolves an OAuth access token with the function set by `SetBearerResolver` (`oauth.Service.ResolveOAuthBearer`), and tells it whether `guard.IsMCP(ctx)`: the endpoint takes only a token issued for the MCP resource with the scope `mcp`, never one for the API (see [Credential checks](#credential-checks-internalauth)). The 401 challenge of the endpoint is `oauth.Challenge`.

Points to know:

- The SDK's DNS-rebinding check (403 for a non-localhost `Host` on a loopback connection) is off: the endpoint takes only a bearer, never the cookie, and a reverse proxy on the same host would be refused by it.
- A call to an unknown tool is a tool error `NOT_FOUND`. A request over the size limit of the operation is `PAYLOAD_TOO_LARGE`. The outer MCP request has no size cap of its own.
- A body field with the name of a path or query parameter makes the boot fail: the flat input could not tell them apart.
- **401 in a tool call:** a tool call that fails with 401 does not set `WWW-Authenticate` on the outer response (the header stays on the sub-request, whose status and body are all the tool answer takes); the outer 401 of the endpoint carries the challenge. Other headers a sub-request asks for (`Retry-After`) do reach the outer response.

## Schema changes

`migrations/00001_baseline.sql` is the source of truth of the schema at the 0.6 release; no tool generates or checks it. A schema change is a new goose file after it (`00002_name.sql`, `-- +goose NO TRANSACTION` for `CREATE INDEX CONCURRENTLY`), written by hand. sqlc replays the files in order, so run `make sqlc` after a change, and `make jet` for the go-jet tables. See [README.md](README.md) (Migrations).

## Gates

Run from `go/` with `make check` (CI runs the same):

- `go build ./...`, `go vet ./...`, `go test ./...`.
- `sqlc diff` and `sqlc vet`: the generated `*_sqlc.go` is current and no query touches the tenant scope. No database needed.
- `make migration-check` (`tools/migrationcheck`): the rules for migrations above `00001` (`CREATE INDEX` on the big tables must be `CONCURRENTLY` in a `-- +goose NO TRANSACTION` file, destructive DDL and writes to ledger tables need a `-- migration-check: allow <rule> -- <reason>` annotation) and the hash lock of released migrations (`migrations/migrations.lock.json`; `make migration-lock` adds new files and never rewrites an entry).
- `golangci-lint` v2 (`.golangci.yml`): staticcheck, govet, errcheck, gosec, unused, ineffassign, gocognit (max 15), revive (its default rules, and exported symbols documented), modernize, exhaustive (a `default` counts as exhaustive), errchkjson, unparam, errname (error types are `XxxError`), dupl, misspell, depguard, nolintlint and `layers` (the analyzer below), with gofumpt and goimports as formatters. `make fmt` formats. `make` runs a golangci-lint build with `layers` inside (`bin/custom-gcl`, built from `.custom-gcl.yml`; `make lint-bin`).
- `govulncheck ./...`.
- The ratchet: `make quality` (`tools/quality`, a module of its own so that `dupl` stays out of `go.mod`) counts the suppression directives (nolint, nosec, lint:ignore) and `dupl`, and compares them with `quality-baseline.json`. A metric that rises fails; a baseline above the actual value fails too, so the file only goes down. `make quality-update` lowers every metric that fell; it never raises one. Do not edit the baseline by hand.
  - `dupl` is the number of clone groups of at least 50 tokens (the dupl algorithm, the library that golangci-lint uses, a dependency of `tools/quality` only) in the hand-written Go code. A group is a set of two or more places with the same token sequence, however many places it has. The generated code (`*_sqlc.go`, `internal/platform/db/jet`), `testdata` and test files are not counted. The `dupl` linter of golangci-lint stays at its default threshold and stops large clones; the ratchet catches the small ones.
  - The TypeScript ratchet (`pnpm quality`) also runs jscpd over the Go and SQL sources (`.jscpd.go.json`: hand-written `go/**/*.go` and the `queries*.sql` files; not the generated code, the SPA bundle or the baseline migration). Its metrics are `jscpd-go/clones` and `jscpd-go/duplicatedLinesPct`.

## Enforced rules

`tools/layers` is a `go/analysis` analyzer (its own module, type-aware) that golangci-lint runs as a module plugin. It covers every package of the module. The role of a file is its name: `repo*.go`, `service*.go`, `rules*.go`, `http*.go`, and the sqlc output `*_sqlc.go`. Test files are not analyzed. `tools/layers/testdata` has one case per bypass that the rules close; `go test` there runs in `make lint`.

- **SQL doors.**
  - `db.Q` and `db.Collect` (and the `db.Queryer` type) only in `repo*.go` and `*_sqlc.go`.
  - Every selector that resolves to a method `Exec`, `Query` or `QueryRow` shaped `(context.Context, string, ...)` (`db.Queryer`, sqlc's `DBTX`, the pgx types, a type parameter constrained by such an interface) is checked: calls, method values (`f := q.Exec`) and method expressions alike. Only `*_sqlc.go` may use one, and only as a call whose query is a package-level constant (the shape sqlc emits), so a repo never writes a SQL string. `platform/db` and `platform/migrate` are the low-level exceptions.
  - The statement of `Collect` must be jet's own `SelectStatement`, and no struct outside `platform/db` may embed a jet type: embedding it and overriding `Sql()` would pass the sealed interface with free text.
- **Sqlc output.** A `*_sqlc.go` file gets the same checks as any file, and may import only `context`, `time` and `pgx`. `tools/quality` accepts a `*_sqlc.go` file only in an output directory listed in `sqlc.yaml`, and only as db, models or one file per listed query file. `make sqlc-check` (`tools/sqlccheck`) regenerates into a scratch directory and compares the full file set: a stale, missing or extra file fails. A generated-code header is valid only there and in the jet output; it exempts nothing.
- **Jet.** Only the `postgres` package of `go-jet` may be imported (the other dialects, such as `mysql`, have their own free-text doors), and only from `repo*.go` and `internal/platform/db`; the same for the generated `internal/platform/db/jet`. Outside `internal/platform/db` these identifiers of `postgres` are banned, because they open free text or inline a value:
  - Raw SQL: `RawStatement`, `Raw`, `RawBool`, `RawInt`, `RawFloat`, `RawString`, `RawBytea`, `RawDate`, `RawTime`, `RawTimez`, `RawTimestamp`, `RawTimestampz`.
  - Free function, operator, token and name: `Func` (a function jet lacks gets a wrapper in `platform/db` with a closed list of names), `CustomExpression`, `BinaryOperator`, `Token`, `Window`, `NewTable`, `CTE`, `NewEnumValue`.
  - Free identifiers, quoted by jet without escaping: every `*Column` constructor (`StringColumn`, ...; only the generated tables call them).
  - Every other jet function or method with a `string` parameter, found by its signature (`AS`, `AsTable`, `WINDOW`, `ON_CONSTRAINT`, ...): the argument must be a constant plain identifier, and the method must be called directly, not taken as a value. The exceptions are the constructors that bind a `$n` parameter: `String`, `Text`, `StringArray`.
  - Inlined arguments: `Timestampz` and `Timez` (use `TimestampzT` and the other bound constructors), `Decimal`, `DATE_TRUNC` with a timezone argument, and `CAST(x).AS(type)` (use the typed `AS_*` casts).
  - Allowed on purpose: the generated tables and columns with `.From(derivedTable)`, the `*Exp` casts and every value constructor that binds a `$n` parameter. The list comes from a scan of the exports of jet v2.16; rescan it when jet is upgraded.
- **Roles.**
  - `rules*.go` may not import `platform/db`, `os`, `net`, `io/fs`, `database/sql` or `syscall`, and may not use a function declared in a `repo*.go`, `service*.go` or `*_sqlc.go` file, of its package or of another.
  - `repo*.go`, `service*.go` and `rules*.go` may not import `net/http` or `internal/platform/api`.
  - In a domain module (`internal/<module>`), a file that is not `repo*.go` uses only `db.WithTenant`, `WithEnvironment`, `WithoutTenant`, `Options`, `EnvironmentOptions`, `Environment`, `TenantTx`, `Unscoped`, `Handle`, `Pool`, the errors, `UniqueViolation` and the planner settings from `platform/db`.
- **Imports.** `pgx`, `database/sql` and `lib/pq` only in `internal/platform/db`, `internal/platform/migrate` and sqlc output. `unsafe` only in `internal/platform/db`; `reflect` also in the contract layer (`internal/platform/api`, `apierr`), which builds schemas from Go types, but `reflect` `Method`, `MethodByName`, `Call` and `CallSlice` only in `internal/platform/db`. Dot imports nowhere. `huma` and `chi` only in `internal/platform/api`. `db.WithTenantSwitch` only from `internal/purge`. cgo (`import "C"`) nowhere.
- **Enterprise code.** The root `LICENSE` puts under `ee/LICENSE` the content under any `ee/` directory and every file whose name contains `.ee.`; the rest is under the Elastic License 2.0. In Go, enterprise code goes in `*.ee.go` files inside the package of its module, or in an `ee/` subpackage. Such a file must start with `// SPDX-License-Identifier: LicenseRef-ctxflow-SUL`, and that header is not allowed in any other file. The web app has the same rule (`eslint-rules/enterprise-header.mjs`): files under `app/**/ee/` or named `*.ee.ts` / `*.ee.vue` need the header, and no other file may have it. Paid code never decides its own license:
  - **The checks live in the core.** A paid route is registered only through `license.FeatureRoute` (a raw route), `license.FeatureOperation` (a contract operation, also when it is exposed on MCP: the tool call runs the registered operation) or `license.FeatureSignIn` (the start and the callback of a sign-in, which have no session: the organization is a `license.Organization`, which only core code builds, and none is refused; no enterprise function gets the response writer before the check, and the redirect of a refused callback is written by the wrapper). The wrapper takes a `license.Gate`, not a reader the caller picks: the Gate has unexported fields and the core makes it from the license service (`(*license.Service).Gate()`, wired in `cmd/ctxflow` and handed to the enterprise registration function), so enterprise code cannot build one that grants a feature. The zero `Gate` has no service and refuses every paid request (fail closed, 403 `feature_not_licensed`). Feature names are constants of the type `license.Feature`. The wrapper reads the entitlements of the organization of the request (instance cert or org cert) on every request, after the guard and before the handler, on the server. When the feature is off it answers `LICENSE_REQUIRED` (403) with `{code: "feature_not_licensed", feature}`, and a read error is an error, never a pass. It panics at registration for a feature that is not in `license.ActiveFeatures()`.
  - **The linter enforces it.** In an enterprise file, `layers` reports a direct `api.Register`, `api.RegisterWire` or `api.Raw`; a direct job registration (`Register*` of `platform/jobs` or `platform/runs`); and any use of the `license` package other than an allowlist (`FeatureRoute`, `FeatureOperation`, `FeatureSignIn`, `Organization`, `Gate`, `Feature`, `TenantPrincipal` and any constant of the `Feature` type, so a new feature needs no change to the linter), any use of the `limits` package, a method named `Entitlements`, `HasFeature` or `Limits` on any receiver, and the declaration of such a method (in a type, a generic type or an interface), which closes the forged reader. Core code is free to do all of it.
  - **The scope is per file.** The lint looks only at the enterprise files themselves (`*.ee.go`, `ee/` packages). A core helper that takes a handler and registers it (a function around `api.Raw` or `api.Register` that a paid file could call) would be a bypass, because the registration would happen in a file the rule does not read. Such helpers must not exist outside the license wrapper.
  - **Deleting `ee/` removes features, never unlocks them.** The core has no paid route of its own, and enterprise code has no way to answer without the wrapper's check.
  - **Jobs and MCP.** No wrapper exists for paid jobs: no paid job exists yet, and the linter refuses a direct registration until one does. A paid MCP tool is a paid operation, so `FeatureOperation` covers it.
  - **Keyring.** Only a build with `-tags testbuild` can read public keys from the environment (`keyring_testbuild.go`); the production keyring has the release slots only. `pnpm check:release-build` fails when the `Dockerfile`, the release workflow or `scripts/release-dist.sh` names the `testbuild` tag.
  - The enterprise code is single sign-on, its configuration API and the sign-in (`internal/sso`: `service*.ee.go` and `http*.ee.go`, wired by `registerEnterprise` in `cmd/ctxflow`; its queries, repo and rules are core files, because generated code cannot carry the header) and the paid route of the test build (`internal/testbuild/routes.ee.go`). The count-limit route of the test build (`routes_limit.go`) is not enterprise code: a limit is not a paid feature.
- **General utilities live in `internal/platform`.** A top-level generic function declared outside `internal/platform` whose parameters, results and type-parameter constraints mention only type parameters, predeclared types and standard-library types is a general utility, and the analyzer reports it: move it to `internal/platform`. Methods, functions without type parameters and generic functions that use a type of this module or of a third-party package (`*api.API`, `db.TenantTx`, a domain type) are allowed. The rule is the narrow, checkable part of a wider one: a helper that does not know the domain belongs in `internal/platform`, written general (`encrypt(value, key)`, not `encryptPhone(value)`), in a package of its own concern (`slicesx` for slices and maps, `jsonx` for bulk JSON, `ptrx`, `lookup` for single-row results), and reused by every module. A non-generic helper copied across modules is the same smell, even though the analyzer cannot see it; the `dupl` ratchet is what notices it.
- **Files the linter cannot see.** `tools/quality` fails on a build constraint other than `testbuild`, a GOOS or GOARCH file name, and cgo; `make lint` runs golangci-lint a second time with `--build-tags testbuild`, so the `testbuild` files are analyzed too.
- **No suppression.**
  - A `//nolint` of any linter, including `layers`, counts in the ratchet, whose baseline is 0, so it fails `make check`.
  - `tools/quality` reads `.golangci.yml` and `.custom-gcl.yml`: `layers` must be enabled, no exclusion rule or path may touch it or anything beyond the generated output, the plugin build must be pinned to the golangci-lint version of `tools.mod`, and the Makefile must run the custom binary.
  - golangci-lint does not exclude generated files from `layers`.
  - The role is read from the real file name, not from a `//line` directive.
- **Human names (`make human-check`).** Names must be readable domain names. Two checks, over the hand-written code only (not `*_sqlc.go`, the jet output or a file with a generated header); test files are included.
  - The `humannames` analyzer (`tools/layers`, run by `go vet -vettool` through `tools/layers/cmd/humancheck`, with and without `-tags testbuild`) reports: a name (variable, constant, function, type, field, parameter) with a product taxonomy code as one of its words (`s4Unlock`, `C6Aggregate`, `needsKnownC6`: a word that matches `^[SCMN][0-9]{1,2}$` after the split on `_` and case changes); a numbered variant (a name that ends in a digit when its stem is declared in the same file: `ok2` next to `ok`); a file name with a code (`rules_lineage_c6.go`); guillemets or curly quotes in a comment; and an invisible character written raw in the source (format controls, private use, noncharacters, U+2028/2029: write it as an escape and give it a named constant). Digits that belong to a term are allowed (`sha256`, `base64`, `utf8`, `int64`, `http2`, `oauth2`, `x509`, `ipv4`, `s3`, `e2e`, `i18n`, `v1`, `rfc3339`, `p95`: the list is `realTerms` in `humannames.go`). `testdata/src/humannames` has a positive and a negative case for each rule.
  - `tools/quality -human` applies the same two rules to the names in `queries*.sql`: CTE names, aliases (with or without `AS`) and sqlc query names that have a code word or end in a digit (`calls0`, `k2`, `s1`).
  - The check fails on any hit, and `make check` runs it. It is not part of the golangci plugin; `make human-check` runs it.
- **Owner approval.** A change to `.golangci.yml`, `.custom-gcl.yml`, `tools/layers`, `tools/quality`, `quality-baseline.json` or the lint targets of the `Makefile` needs the owner's approval, like `eslint.config.mjs` for the TypeScript side.

Known gaps: a module importing another module's internals is not checked; SQL can still change the scope inside a transaction (`select set_config('app.tenant_id', ...)` in a query; `sqlc vet` stops it in static SQL, and `Options.VerifyScope` is the insurance); a hand-written file in the jet output directory is held only to the import and identifier rules (`make jet` regenerates it, but `make check` does not diff it).

The database access is described in [internal/platform/db/README.md](internal/platform/db/README.md): the tenant transaction, the opaque handle, `db.Q` and `db.Collect`, PgBouncer, sqlc and go-jet.

The linters, govulncheck, sqlc and the go-jet generator are pinned with the `tool` directive in `tools.mod`, a module apart from `go.mod` so their dependencies stay out of the binary. `make` runs them with `go tool -modfile=tools.mod`; there is nothing to install. Do not edit `.golangci.yml`, `tools/layers`, the ratchet or the baseline to make code pass; fix the code.
